package oc

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// A fake docker CLI for the code that drives docker. The test binary plays
// docker itself: with OCBOX_FAKE_DOCKER=<dir> set, TestMain does not run the
// tests but answers like docker would, following the rules in <dir>, and
// logs every call. Works on every platform (also in the Windows CI job).

const fakeDockerEnv = "OCBOX_FAKE_DOCKER"

func TestMain(m *testing.M) {
	if dir := os.Getenv(fakeDockerEnv); dir != "" {
		os.Exit(runFakeDocker(dir, os.Args[1:]))
	}
	os.Exit(m.Run())
}

// fakeRule answers every call whose arguments (joined by spaces) start with
// Prefix. ReadLines > 0: print Out, then read that many lines from stdin
// into the call's log entry and exit (the approval bridge). Until: the call
// stays, like a session that runs, until a call that starts with it is in
// the log; the file fakeWaiting says that it has begun to wait.
type fakeRule struct {
	Prefix    string `json:"prefix"`
	Exit      int    `json:"exit"`
	Out       string `json:"out"`
	ReadLines int    `json:"read_lines"`
	Until     string `json:"until"`
}

const fakeWaiting = "waiting"

// fakeCall is one logged call.
type fakeCall struct {
	Args  []string `json:"args"`
	Stdin []byte   `json:"stdin,omitempty"` // build contexts ("-") and bridge answers
}

func (c fakeCall) String() string { return strings.Join(c.Args, " ") }

// ownImageName matches the image names of ocbox, with or without a registry.
var ownImageName = regexp.MustCompile(`^([^:]+/)?opencode-sandbox(-[a-z]+)?:[^/]+$`)

func runFakeDocker(dir string, args []string) int {
	var rules []fakeRule
	if data, err := os.ReadFile(filepath.Join(dir, "rules.json")); err == nil {
		_ = json.Unmarshal(data, &rules)
	}
	call := fakeCall{Args: args}
	joined := strings.Join(args, " ")
	rule := fakeRule{}
	if len(args) == 2 && args[0] == "logs" && strings.HasSuffix(args[1], "-probe") {
		// the helper of doctor's host check listens and saw no connection
		// (hostProbe); a rule of the test wins
		rule.Out = "listening 4711\n"
	}
	for _, r := range rules {
		if strings.HasPrefix(joined, r.Prefix) {
			rule = r
			break
		}
	}
	// what starts is the ID that was compared, never a name (images.go)
	if strings.HasPrefix(joined, "run ") && slices.ContainsFunc(args, ownImageName.MatchString) {
		rule = fakeRule{Exit: 125, Out: "started by its name and not by its ID: " + joined + "\n"}
	}
	// every image has an ID, also where the rules of a test only say that it
	// is there or what its config holds
	const askID = "image inspect -f {{.Id}} "
	if name, ok := strings.CutPrefix(joined, askID); ok {
		switch {
		case rule.Exit != 0 && fakeImageCame(dir, name):
			rule = fakeRule{Out: fakeImageID(name) + "\n"}
		case rule.Exit == 0 && !strings.HasPrefix(rule.Prefix, strings.TrimSpace(askID)):
			rule.Out = fakeImageID(name) + "\n"
		}
	}
	if rule.Exit == 0 && len(args) > 1 {
		if args[0] == "pull" {
			fakeImageComes(dir, args[1])
		}
		if i := slices.Index(args, "-t"); args[0] == "build" && i >= 0 {
			fakeImageComes(dir, args[i+1])
			if at := slices.Index(args, "--iidfile"); at >= 0 {
				if err := os.WriteFile(args[at+1], []byte(fakeImageID(args[i+1])), 0o600); err != nil {
					return 1
				}
			}
		}
	}
	if rule.Until != "" {
		_ = os.WriteFile(filepath.Join(dir, fakeWaiting), nil, 0o644)
		for start := time.Now(); len(fakeCalls(dir, rule.Until)) == 0; time.Sleep(10 * time.Millisecond) {
			if time.Since(start) > time.Minute {
				return 98 // the test never made that call: do not stay for good
			}
		}
	}
	fmt.Fprint(os.Stdout, rule.Out)
	switch {
	case rule.ReadLines > 0:
		sc := bufio.NewScanner(os.Stdin)
		for i := 0; i < rule.ReadLines && sc.Scan(); i++ {
			call.Stdin = append(call.Stdin, append(sc.Bytes(), '\n')...)
		}
	case len(args) > 0 && args[len(args)-1] == "-":
		call.Stdin, _ = io.ReadAll(os.Stdin)
	}
	line, _ := json.Marshal(call)
	f, err := os.OpenFile(filepath.Join(dir, "calls.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		fmt.Fprintf(f, "%s\n", line)
		f.Close()
	}
	return rule.Exit
}

// fakeImageComes notes that an image was built or pulled, fakeImageCame says
// so later: it is then there, also where a rule says that it was missing.
func fakeImageComes(dir, name string) {
	f, err := os.OpenFile(filepath.Join(dir, "images.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		fmt.Fprintln(f, name)
		f.Close()
	}
}

func fakeImageCame(dir, name string) bool {
	data, _ := os.ReadFile(filepath.Join(dir, "images.log"))
	return slices.Contains(strings.Split(string(data), "\n"), name)
}

type fakeDocker struct {
	t     *testing.T
	dir   string
	mu    sync.Mutex
	rules []fakeRule
	d     *Docker
	over  chan struct{} // closed when the test ends
}

// newFakeDocker returns a Docker that runs the fake. Not for parallel tests
// (it sets an environment variable).
func newFakeDocker(t *testing.T) *fakeDocker {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeDocker{t: t, dir: t.TempDir(), over: make(chan struct{})}
	t.Cleanup(func() { close(f.over) })
	t.Setenv(fakeDockerEnv, f.dir)
	// with -race every fake call would otherwise sleep 1 s before it exits
	t.Setenv("GORACE", strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0"))
	f.d = &Docker{Path: exe, Stdout: io.Discard, Stderr: io.Discard}
	f.save()
	return f
}

// on adds a rule; earlier rules win, so add specific prefixes first.
func (f *fakeDocker) on(prefix string, exit int, out string) *fakeDocker {
	return f.add(fakeRule{Prefix: prefix, Exit: exit, Out: out})
}

func (f *fakeDocker) add(r fakeRule) *fakeDocker {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rules = append(f.rules, r)
	f.save()
	return f
}

func (f *fakeDocker) save() {
	data, _ := json.Marshal(f.rules)
	if err := os.WriteFile(filepath.Join(f.dir, "rules.json"), data, 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// calls returns the logged calls whose arguments start with prefix ("" = all).
func (f *fakeDocker) calls(prefix string) []fakeCall { return fakeCalls(f.dir, prefix) }

// waiting waits until a call with a rule that has Until has begun to wait,
// and reports whether one has. For a goroutine next to the test: it gives up
// when the test is over.
func (f *fakeDocker) waiting() bool {
	for {
		if _, err := os.Stat(filepath.Join(f.dir, fakeWaiting)); err == nil {
			return true
		}
		select {
		case <-f.over:
			return false
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func fakeCalls(dir, prefix string) []fakeCall {
	data, _ := os.ReadFile(filepath.Join(dir, "calls.log"))
	var out []fakeCall
	for _, l := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var c fakeCall
		if l == "" || json.Unmarshal([]byte(l), &c) != nil {
			continue
		}
		if strings.HasPrefix(c.String(), prefix) {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeDocker) reset() { _ = os.Remove(filepath.Join(f.dir, "calls.log")) }

// fakeImageID is the ID the fake gives an image, built, pulled or just there.
func fakeImageID(name string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(name)))
}

// app returns an App with temp config/data dirs that uses the fake. Its
// images are recorded, as after `ocbox build` or `ocbox pull`: with the IDs
// of the fake, also for the registry the tests use.
func (f *fakeDocker) app() (*App, *strings.Builder) {
	var out strings.Builder
	s := defaultSettings()
	s.ConfigDir, s.DataDir = f.t.TempDir(), f.t.TempDir()
	a := &App{S: s, Stdout: &out, Stderr: &out, docker: f.d}
	known := map[string]knownImage{}
	for _, registry := range []string{"", "reg.example/x"} {
		s.Registry = registry
		for _, name := range a.infraImages() {
			known[name] = knownImage{ID: fakeImageID(name), From: fromPull}
		}
		for _, v := range Variants {
			known[s.ImageMain(v)] = knownImage{ID: fakeImageID(s.ImageMain(v)), From: fromPull}
		}
	}
	s.Registry = ""
	data, err := json.Marshal(known)
	if err == nil {
		err = writePrivate(imagesFile(s.DataDir), string(data))
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return a, &out
}

// infraRuns lets the fake answer as if proxy, LLM gateway and fetcher had been
// started by this ocbox with these settings: nothing about them changed.
func (f *fakeDocker) infraRuns(a *App) {
	f.t.Helper()
	rules := f.rules
	f.rules = nil
	f.save()
	if err := a.Up(); err != nil {
		f.t.Fatal(err)
	}
	for _, c := range f.calls("run -d --name ") {
		config := ""
		for _, arg := range c.Args {
			if v, ok := strings.CutPrefix(arg, infraConfigLabel+"="); ok {
				config = v
			}
		}
		image := c.Args[slices.IndexFunc(c.Args, func(s string) bool { return strings.HasPrefix(s, "sha256:") })]
		f.on(infraInspect+" "+c.Args[3], 0, config+" "+image+"\n")
	}
	f.rules = append(f.rules, rules...)
	f.save()
	f.reset()
}

// infraInspect is the question startInfraOn asks about a running container.
const infraInspect = `inspect -f {{index .Config.Labels "ocbox-config"}} {{.Image}}`

// setImageID gives an image another ID than the fake does on its own;
// record: ocbox knows it.
func (f *fakeDocker) setImageID(a *App, name, id string, record bool) {
	f.t.Helper()
	f.rules = append([]fakeRule{{Prefix: "image inspect -f {{.Id}} " + name, Out: id + "\n"}}, f.rules...)
	f.save()
	if record {
		a.recordImage(name, id, fromBuild)
	}
	delete(a.imageIDs, name) // as a later start of ocbox
}

// hasArgs reports whether args contains want as consecutive elements.
func hasArgs(args []string, want ...string) bool {
	for i := 0; i+len(want) <= len(args); i++ {
		match := true
		for j, w := range want {
			if args[i+j] != w {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func TestFakeDocker(t *testing.T) {
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").on("image inspect missing", 1, "")
	if !f.d.Running(ProxyName) || f.d.Running(FetchName) {
		t.Error("Running")
	}
	if f.d.Exists("image", "missing") || !f.d.Exists("image", "there") {
		t.Error("Exists")
	}
	if out, err := f.d.OutputInput(strings.NewReader("ctx"), "build", "-t", "x", "-"); err != nil || out != "" {
		t.Errorf("build: %q %v", out, err)
	}
	c := f.calls("build")
	if len(c) != 1 || string(c[0].Stdin) != "ctx" {
		t.Errorf("calls = %+v", c)
	}
	if err := f.on("pull bad", 3, "").d.Run("pull", "bad"); err == nil || !strings.Contains(err.Error(), "docker pull") {
		t.Errorf("error = %v", err)
	}
}

func TestDoctorSearchTool(t *testing.T) {
	cases := []struct {
		env        string
		fetcherKey int // exit code of the key check in the fetcher
		want       string
	}{
		{"OCBOX_SEARCH_API_KEY=k\nOCBOX_SEARCH_PROVIDER=tavily\n", 0, "ok (provider tavily"},
		{"OCBOX_SEARCH_API_KEY=k\nOCBOX_SEARCH_PROVIDER=Brave\n", 0, "ok (provider brave"},
		{"OCBOX_SEARCH_API_KEY=k\nOCBOX_SEARCH_PROVIDER=exa\n", 1, "not in the running fetcher"},
		{"OCBOX_SEARCH_PROVIDER=exa\n", 1, "off, tool not offered (no OCBOX_SEARCH_API_KEY"},
		{"OCBOX_SEARCH_API_KEY=k\nOCBOX_SEARCH_PROVIDER=\n", 0, "off, tool not offered (no OCBOX_SEARCH_PROVIDER"},
		{"OCBOX_LLM_API_KEY=x\n", 1, "off, tool not offered (no search set up"},
		{"OCBOX_SEARCH_API_KEY=k\nOCBOX_SEARCH_PROVIDER=bing\n", 0, "off, tool not offered (unknown OCBOX_SEARCH_PROVIDER bing"},
	}
	for _, c := range cases {
		f := newFakeDocker(t).on("exec "+FetchName+" sh", c.fetcherKey, "")
		a, out := f.app()
		if err := os.WriteFile(filepath.Join(a.S.ConfigDir, "env"), []byte(c.env), 0o600); err != nil {
			t.Fatal(err)
		}
		a.doctorApprovals(f.d, nil)
		if !strings.Contains(out.String(), c.want) {
			t.Errorf("env %q: want %q in\n%s", c.env, c.want, out)
		}
	}
}
