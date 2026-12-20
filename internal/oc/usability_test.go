package oc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNearCommand(t *testing.T) {
	for word, want := range map[string]string{
		"statsu": "status", "alow": "allow", "allwo": "allow", "docter": "doctor", "blocke": "blocked",
		"pul": "", "run": "", "stats": "", "models": "", "serve": "", "-c": "", "./x": "", "status": "",
		"sessions": "", "upgrade": "", "export": "", "shel": "shell", "aprovals": "approvals",
	} {
		if got := nearCommand(word); got != want {
			t.Errorf("nearCommand(%q) = %q, want %q", word, got, want)
		}
	}
	// every command of the completion tree is one ocbox handles itself
	for _, c := range completionTree() {
		found := false
		for _, k := range ocCommands {
			found = found || k == c.Name
		}
		if !found {
			t.Errorf("%s is missing in ocCommands", c.Name)
		}
	}
}

func TestTypoDoesNotStartASession(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	err := a.Main([]string{"statsu"})
	if err == nil || !strings.Contains(err.Error(), "ocbox status") || !strings.Contains(err.Error(), "ocbox -- statsu") {
		t.Errorf("err = %v", err)
	}
	if len(f.calls("")) != 0 {
		t.Errorf("docker was called: %v", f.calls(""))
	}
}

func TestAllowArg(t *testing.T) {
	for in, want := range map[string]string{"a.example:443": "a.example", "a.example:80": "a.example",
		"a.example:8443": "a.example:8443", "a.example": "a.example"} {
		if got := allowArg(in); got != want {
			t.Errorf("allowArg(%q) = %q", in, got)
		}
	}
}

func TestBlockedHints(t *testing.T) {
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n")
	a, out := f.app()
	if err := a.Blocked([]string{"2h"}); err != nil || !strings.Contains(out.String(), "in the last 2h") {
		t.Errorf("empty: %v %q", err, out.String())
	}
	out.Reset()
	f2 := newFakeDocker(t)
	f2.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").
		on("logs", 0, "2026-12-09T20:17:20 172.19.0.4 TCP_DENIED/403 CONNECT docs.example.com:443 -\n"+
			"2026-12-09T20:17:21 172.19.0.4 TCP_DENIED/403 CONNECT llm.example.internal:4000 -\n")
	a, out = f2.app()
	if err := a.Blocked([]string{"2h"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"  ocbox allow docs.example.com\n", "  ocbox allow llm.example.internal:4000\n", "no restart needed"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %q", want, out.String())
		}
	}
	f3 := newFakeDocker(t)
	f3.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "false\n")
	a, _ = f3.app()
	if err := a.Blocked([]string{"2h"}); err == nil || !strings.Contains(err.Error(), "ocbox up") {
		t.Errorf("proxy down: %v", err)
	}
}

func TestLLMKeyHint(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	if h := a.llmKeyHint(); !strings.Contains(h, "no OCBOX_LLM_API_KEY") {
		t.Errorf("no env file: %q", h)
	}
	env := filepath.Join(a.S.ConfigDir, "env")
	writeFile(t, env, "OCBOX_SEARCH_API_KEY=s\nOCBOX_LLM_API_KEY=changeme\n")
	if h := a.llmKeyHint(); !strings.Contains(h, "template value") {
		t.Errorf("changeme: %q", h)
	}
	writeFile(t, env, "export OCBOX_LLM_API_KEY = sk-1\n")
	if h := a.llmKeyHint(); h != "" || a.llmKey() != "sk-1" {
		t.Errorf("set: %q %q", h, a.llmKey())
	}
}

func TestSetupNextSteps(t *testing.T) {
	// a team install (registry built in, images pulled) needs no LLM host and no pull
	f := newFakeDocker(t)
	a, out := f.app()
	a.S.Registry = "reg.example/x"
	t.Setenv("OCBOX_INSTALL_DIR", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	if err := a.Setup(nil); err != nil {
		t.Skipf("setup not possible here: %v", err)
	}
	steps := out.String()[strings.Index(out.String(), "Next steps"):]
	if strings.Contains(steps, "ocbox allow") || strings.Contains(steps, "ocbox pull") || !strings.Contains(steps, "3. start:") || !strings.Contains(steps, "All commands: ocbox help") {
		t.Errorf("steps = %q", steps)
	}
}

func TestPullAllLocalVariants(t *testing.T) {
	f := newFakeDocker(t)
	// only node and java are present locally
	for _, v := range []string{"base", "dotnet", "full", "browser"} {
		f.on("image inspect reg.example/x/opencode-sandbox:"+v, 1, "")
	}
	a, out := f.app()
	a.S.Registry = "reg.example/x"
	if err := a.Pull(""); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range f.calls("pull") {
		got = append(got, strings.TrimPrefix(c.Args[1], "reg.example/x/"))
	}
	if strings.Join(got, " ") != "opencode-sandbox-proxy:latest opencode-sandbox-fetch:latest opencode-sandbox-llm:latest opencode-sandbox:node opencode-sandbox:java" {
		t.Errorf("pulled %v", got)
	}
	if !strings.Contains(out.String(), "node, java") {
		t.Errorf("out = %q", out.String())
	}
}

func TestRestartStaleInfra(t *testing.T) {
	// the proxy runs an older image: restarted when no session runs
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").
		on("inspect -f {{.Image}} ocbox-proxy", 0, "sha256:old\n").
		on("image inspect -f {{.Id}}", 0, "sha256:new\n")
	a, out := f.app()
	a.restartStaleInfra(f.d)
	if len(f.calls("rm -f ocbox-proxy ocbox-fetch ocbox-llm ocbox-fetch-egress")) != 1 || !strings.Contains(out.String(), "restarted with the new images") {
		t.Errorf("calls %v, out %q", f.calls("rm"), out.String())
	}
	// with a session running it only says so
	f = newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").
		on("inspect -f {{.Image}} ocbox-proxy", 0, "sha256:old\n").
		on("image inspect -f {{.Id}}", 0, "sha256:new\n").
		on("ps -q --filter label=ocbox-sandbox-session=1", 0, "abc123\n")
	a, out = f.app()
	a.restartStaleInfra(f.d)
	if len(f.calls("rm -f")) != 0 || !strings.Contains(out.String(), "sessions are running") {
		t.Errorf("calls %v, out %q", f.calls("rm"), out.String())
	}
}

func updateFixture(t *testing.T, answer string) (*fakeDocker, *App, *strings.Builder) {
	f := newFakeDocker(t)
	f.on("image inspect -f {{json .RepoDigests}}", 0, `["reg.example/x/opencode-sandbox@sha256:aaa"]`+"\n").
		on("buildx imagetools inspect reg.example/x/opencode-sandbox:full", 0, `{"mediaType":"x","digest":"sha256:bbb","size":1}`+"\n").
		on("buildx imagetools inspect reg.example/x/opencode-sandbox-proxy:release --format {{json .Image}}", 0, `{"config":{"Labels":{"ocbox-version":"v1.5.0"}}}`+"\n").
		on("buildx imagetools inspect", 0, `{"mediaType":"x","digest":"sha256:aaa","size":1}`+"\n")
	a, out := f.app()
	a.S.Registry = "reg.example/x"
	a.tty = true
	a.Stdin = strings.NewReader(answer)
	return f, a, out
}

func TestOfferUpdate(t *testing.T) {
	f, a, out := updateFixture(t, "n\n")
	a.offerUpdate(f.d, "full")
	if !strings.Contains(out.String(), "reg.example/x/opencode-sandbox:full\n") || strings.Contains(out.String(), "proxy:latest\n") ||
		len(f.calls("pull")) != 0 || !strings.Contains(out.String(), "asks again tomorrow") {
		t.Errorf("declined: out %q, pulls %v", out.String(), f.calls("pull"))
	}
	// the answer holds for a day: no second question, no call to the registry
	n := len(f.calls("buildx"))
	out.Reset()
	a.Stdin = strings.NewReader("y\n")
	a.offerUpdate(f.d, "full")
	if out.Len() != 0 || len(f.calls("buildx")) != n {
		t.Errorf("asked again within a day: %q", out.String())
	}
	// the next day
	next := time.Now().Add(-time.Minute).Format(time.RFC3339)
	writeFile(t, a.updateStamp(), next+"\n")
	a.offerUpdate(f.d, "full")
	if len(f.calls("pull")) == 0 {
		t.Errorf("yes did not pull: %q", out.String())
	}
}

func TestOfferUpdateSilent(t *testing.T) {
	// up to date, switched off, no terminal, registry not reachable: no question
	for name, prep := range map[string]func(*fakeDocker, *App){
		"off":         func(_ *fakeDocker, a *App) { a.S.UpdateCheck = false },
		"no terminal": func(_ *fakeDocker, a *App) { a.tty = false },
		"no registry": func(_ *fakeDocker, a *App) { a.S.Registry = "" },
	} {
		f, a, out := updateFixture(t, "y\n")
		prep(f, a)
		if name == "no terminal" && isTerminal(os.Stdin) {
			continue
		}
		a.offerUpdate(f.d, "full")
		if out.Len() != 0 || len(f.calls("pull")) != 0 {
			t.Errorf("%s: %q", name, out.String())
		}
	}
	f := newFakeDocker(t)
	f.on("image inspect -f {{json .RepoDigests}}", 0, `["r@sha256:aaa"]`).on("buildx", 1, "")
	a, out := f.app()
	a.S.Registry, a.tty, a.Stdin = "reg.example/x", true, strings.NewReader("y\n")
	a.offerUpdate(f.d, "full")
	if out.Len() != 0 {
		t.Errorf("registry down: %q", out.String())
	}
	// a failed check is repeated after an hour, not after a day
	data, _ := os.ReadFile(a.updateStamp())
	next, err := time.Parse(time.RFC3339, strings.TrimSpace(string(data)))
	if err != nil || time.Until(next) > 2*time.Hour {
		t.Errorf("stamp %q %v", data, err)
	}
}

func TestHomesSizeAndGone(t *testing.T) {
	if pathsFoldCase {
		t.Skip("Windows homes are docker volumes")
	}
	f := newFakeDocker(t)
	a, out := f.app()
	here, gone := t.TempDir(), filepath.Join(t.TempDir(), "gone")
	for _, p := range []string{here, gone} {
		home, err := dirHome(a.S.DataDir, p)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(home, ".cache", "blob"), strings.Repeat("x", 2048))
	}
	if err := a.Homes(nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "2.0 KB") || !strings.Contains(out.String(), "ocbox homes rm --gone") {
		t.Errorf("list = %q", out.String())
	}
	if err := a.Homes([]string{"rm", "--gone"}); err != nil {
		t.Fatal(err)
	}
	homes, _ := a.listHomes(f.d)
	if len(homes) != 1 || homes[0].Project != here {
		t.Errorf("left: %v", homes)
	}
}

func TestOneQuestionForImageAndHosts(t *testing.T) {
	for answer, want := range map[string]struct {
		built bool
		hosts string
	}{"y\n": {true, "repo.example.org"}, "i\n": {true, ""}, "n\n": {false, ""}} {
		f := newFakeDocker(t)
		f.on("image inspect -f {{.Id}}", 0, "sha256:base\n").on("image inspect opencode-sandbox-project", 1, "")
		a, out := f.app()
		a.tty, a.Stdin = true, strings.NewReader(answer)
		root := t.TempDir()
		writeFile(t, filepath.Join(root, ProjectDir, "Dockerfile"), "ARG OCBOX_BASE\nFROM ${OCBOX_BASE}\nRUN true\n")
		writeFile(t, filepath.Join(root, ProjectDir, "allowlist.txt"), "repo.example.org\n")
		key := HomeKey(root)
		_, err := a.projectImage(f.d, root, "opencode-sandbox:full", false)
		if (err == nil) != want.built {
			t.Errorf("%q: err %v", answer, err)
		}
		if strings.Count(out.String(), "[y/N") != 1 || !strings.Contains(out.String(), "repo.example.org") {
			t.Errorf("%q: one question with the hosts expected: %q", answer, out.String())
		}
		if got := strings.Join(ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, key)), " "); got != want.hosts {
			t.Errorf("%q: allowlist %q", answer, got)
		}
		// no second question at the same start (after a "n" nothing starts anyway)
		if want.built {
			a.tty = false
			out.Reset()
			if err := a.askProjectRequest(root, key); err != nil || strings.Contains(out.String(), "asks for") {
				t.Errorf("%q: asked again: %v %q", answer, err, out.String())
			}
		}
	}
}

// OCBOX_FETCH_SEARCH_RESULTS=0 reaches the fetcher as APPROVE_SEARCH_RESULTS=0;
// by default the fetcher keeps its own default.
func TestFetchSearchResultsSwitch(t *testing.T) {
	for _, off := range []bool{false, true} {
		f := newFakeDocker(t)
		a, _ := f.app()
		a.S.FetchSearchResults = !off
		if err := a.Up(); err != nil {
			t.Fatal(err)
		}
		var run string
		for _, c := range f.calls("run -d --name " + FetchName) {
			run = c.String()
		}
		if run == "" {
			t.Fatal("fetcher not started")
		}
		if got := strings.Contains(run, "-e APPROVE_SEARCH_RESULTS=0"); got != off {
			t.Errorf("off=%v: %s", off, run)
		}
	}
	s := defaultSettings()
	if !s.FetchSearchResults {
		t.Error("default must be on")
	}
	settingKeys["OCBOX_FETCH_SEARCH_RESULTS"](s, "0")
	if s.FetchSearchResults {
		t.Error("0 does not switch it off")
	}
}

// TestNewerRelease: a release build names a newer ocbox from the version
// label of the proxy image under the release tag, other builds ask nothing.
func TestNewerRelease(t *testing.T) {
	oldV, oldT := Version, ImageTag
	defer func() { Version, ImageTag = oldV, oldT }()
	multi := `{"linux/amd64":{"config":{"Labels":{"ocbox-version":"v1.10.0"}}},"linux/arm64":{"config":{"Labels":{"ocbox-version":"v1.10.0"}}}}`
	for _, c := range []struct {
		version, tag, answer, want string
	}{
		{"v1.4.0", "", `{"config":{"Labels":{"ocbox-version":"v1.5.0"}}}`, "v1.5.0"},
		{"v1.9.3", "", multi, "v1.10.0"}, // numbers, not text
		{"v1.10.0", "", multi, ""},       // the same
		{"v2.0.0", "", multi, ""},        // older
		{"v1.4.0", "", `{"config":{"Labels":{}}}`, ""},
		{"v1.4.0", "", `{"config":{"Labels":{"ocbox-version":"latest"}}}`, ""},
		{"v1.4.0", "", `not json`, ""},
		{"dev", "", multi, ""},
		{"v1.4.0", "isolation-test", multi, ""},
	} {
		Version, ImageTag = c.version, c.tag
		f := newFakeDocker(t)
		f.on("buildx imagetools inspect reg.example/x/opencode-sandbox-proxy:release --format {{json .Image}}", 0, c.answer+"\n")
		a, _ := f.app()
		a.S.Registry = "reg.example/x"
		if got := a.newerRelease(f.d); got != c.want {
			t.Errorf("%s %s %s: %q, want %q", c.version, c.tag, c.answer, got, c.want)
		}
		if (c.version == "dev" || c.tag != "") && len(f.calls("buildx")) != 0 {
			t.Errorf("%s %s asked the registry", c.version, c.tag)
		}
	}
	// in the daily check, next to the question about images
	Version, ImageTag = "v1.4.0", ""
	f, a, out := updateFixture(t, "n\n")
	a.offerUpdate(f.d, "full")
	if !strings.Contains(out.String(), "newer ocbox release: v1.5.0") || !strings.Contains(out.String(), "this ocbox: v1.4.0") || !strings.Contains(out.String(), "run the installer again") {
		t.Errorf("no note about the release: %q", out.String())
	}
}
