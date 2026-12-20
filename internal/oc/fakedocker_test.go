package oc

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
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
// into the call's log entry and exit (the approval bridge).
type fakeRule struct {
	Prefix    string `json:"prefix"`
	Exit      int    `json:"exit"`
	Out       string `json:"out"`
	ReadLines int    `json:"read_lines"`
}

// fakeCall is one logged call.
type fakeCall struct {
	Args  []string `json:"args"`
	Stdin []byte   `json:"stdin,omitempty"` // build contexts ("-") and bridge answers
}

func (c fakeCall) String() string { return strings.Join(c.Args, " ") }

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

type fakeDocker struct {
	t     *testing.T
	dir   string
	mu    sync.Mutex
	rules []fakeRule
	d     *Docker
}

// newFakeDocker returns a Docker that runs the fake. Not for parallel tests
// (it sets an environment variable).
func newFakeDocker(t *testing.T) *fakeDocker {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeDocker{t: t, dir: t.TempDir()}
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
func (f *fakeDocker) calls(prefix string) []fakeCall {
	data, _ := os.ReadFile(filepath.Join(f.dir, "calls.log"))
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

// app returns an App with temp config/data dirs that uses the fake.
func (f *fakeDocker) app() (*App, *strings.Builder) {
	var out strings.Builder
	s := defaultSettings()
	s.ConfigDir, s.DataDir = f.t.TempDir(), f.t.TempDir()
	return &App{S: s, Stdout: &out, Stderr: &out, docker: f.d}, &out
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
