package oc

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestRememberRepo(t *testing.T) {
	cfg := t.TempDir()
	var log bytes.Buffer
	a := &App{S: &Settings{ConfigDir: cfg}, Stdout: &log, Stderr: &log}
	settings := filepath.Join(cfg, "settings")
	read := func() string { data, _ := os.ReadFile(settings); return string(data) }

	// no settings file yet: created with OCBOX_REPO
	if err := a.rememberRepo("/src/one"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(), "\nOCBOX_REPO=/src/one\n") {
		t.Fatalf("settings = %q", read())
	}
	// same checkout again: unchanged
	before := read()
	if err := a.rememberRepo("/src/one"); err != nil || read() != before {
		t.Fatalf("second call changed the file: %q %v", read(), err)
	}

	// setup from another (moved, newer) checkout: OCBOX_REPO follows it, the
	// rest of the file stays as it was
	os.WriteFile(settings, []byte("# mine\nOCBOX_MEMORY=4g\nexport OCBOX_REPO=\"/src/old\"  # moved since\nOCBOX_CPUS=2\n"), 0o644)
	if err := a.rememberRepo("/src/new"); err != nil {
		t.Fatal(err)
	}
	if got, want := read(), "# mine\nOCBOX_MEMORY=4g\nOCBOX_REPO=/src/new\nOCBOX_CPUS=2\n"; got != want {
		t.Errorf("settings = %q, want %q", got, want)
	}
	os.WriteFile(settings, []byte("OCBOX_REPO=/src/old\n"), 0o644)
	if err := a.rememberRepo("/src/new"); err != nil || read() != "OCBOX_REPO=/src/new\n" {
		t.Errorf("stale OCBOX_REPO kept: %q %v", read(), err)
	}
	vals, warns, err := ParseSettings(strings.NewReader(read()))
	if err != nil || len(warns) != 0 || vals["OCBOX_REPO"] != "/src/new" {
		t.Errorf("parsed %v %v %v", vals, warns, err)
	}
}

func TestSetupAsksForTheKey(t *testing.T) {
	a, out := newFakeDocker(t).app()
	env := filepath.Join(a.S.ConfigDir, "env")
	writeFile(t, env, "# keys\nOCBOX_LLM_API_KEY=changeme\nOCBOX_SEARCH_API_KEY=s\n")
	a.tty, a.Stdin = true, strings.NewReader("sk 1\n")
	a.askLLMKey()
	if a.llmKey() != "changeme" || !strings.Contains(out.String(), "not saved") {
		t.Errorf("a key with a space was saved: %q", out.String())
	}
	a.Stdin = strings.NewReader("\n")
	a.askLLMKey()
	if a.llmKey() != "changeme" {
		t.Error("Enter changed the key")
	}
	a.Stdin = strings.NewReader("sk-123\n")
	a.askLLMKey()
	data, _ := os.ReadFile(env)
	if string(data) != "# keys\nOCBOX_LLM_API_KEY=sk-123\nOCBOX_SEARCH_API_KEY=s\n" {
		t.Errorf("env = %q", data)
	}
	out.Reset()
	a.Stdin = strings.NewReader("other\n")
	a.askLLMKey() // a key is set: no question
	if out.Len() != 0 || a.llmKey() != "sk-123" {
		t.Errorf("asked again: %q", out.String())
	}
	a.tty = false
	writeFile(t, env, "OCBOX_LLM_API_KEY=changeme\n")
	a.askLLMKey() // no terminal (curl | bash without a tty): no question
	if out.Len() != 0 {
		t.Errorf("asked without a terminal: %q", out.String())
	}
}

func TestUninstallAllAsksFirst(t *testing.T) {
	f := newFakeDocker(t).on("image ls", 0, "reg.example/x/opencode-sandbox:full\t2GB\nopencode-sandbox-proxy:latest\t40MB\nnode:24\t1GB\n")
	a, out := f.app()
	a.Stdin = strings.NewReader("n\n")
	if ok, err := a.removeEverything(); ok || err == nil {
		t.Errorf("removed without a terminal: %v %v", ok, err)
	}
	a.tty = true
	writeFile(t, filepath.Join(a.S.ConfigDir, "env"), "OCBOX_LLM_API_KEY=sk-1\n")
	if ok, err := a.removeEverything(); ok || err != nil {
		t.Errorf("n: %v %v", ok, err)
	}
	if !fileExists(filepath.Join(a.S.ConfigDir, "env")) || len(f.calls("rmi")) != 0 {
		t.Error("removed after a no")
	}
	if !strings.Contains(out.String(), "reg.example/x/opencode-sandbox:full  (2GB)") || strings.Contains(out.String(), "node:24") {
		t.Errorf("list:\n%s", out)
	}
	a.Stdin = strings.NewReader("y\n")
	if ok, err := a.removeEverything(); !ok || err != nil {
		t.Fatalf("y: %v %v", ok, err)
	}
	c := f.calls("rmi")
	if fileExists(a.S.ConfigDir) || fileExists(a.S.DataDir) || len(c) != 1 ||
		!hasArgs(c[0].Args, "reg.example/x/opencode-sandbox:full", "opencode-sandbox-proxy:latest") {
		t.Errorf("after yes: %v", c)
	}
	// not under a running session
	f = newFakeDocker(t).on("ps -q --filter label=ocbox-sandbox-session=1", 0, "abc\n")
	a, _ = f.app()
	a.tty, a.Stdin = true, strings.NewReader("y\n")
	if ok, err := a.removeEverything(); ok || err == nil || !strings.Contains(err.Error(), "sessions are still running") {
		t.Errorf("under a session: %v %v", ok, err)
	}
}

// OCBOX_CONFIG_DIR and OCBOX_DATA_DIR can name a folder with other things in
// it: they stay, and the question says so.
func TestUninstallAllLeavesOtherFiles(t *testing.T) {
	a, out := newFakeDocker(t).app()
	shared := t.TempDir()
	a.S.ConfigDir, a.S.DataDir = shared, filepath.Join(shared, "data")
	for _, p := range []string{"env", "settings", "allowlist.d/user.txt", "forward/k.txt", "data/run/llm.env", "data/update-check", "data/homes/k.project"} {
		writeFile(t, filepath.Join(shared, p), "x\n")
	}
	photos, notes := filepath.Join(shared, "photos", "a.jpg"), filepath.Join(shared, "data", "notes.txt")
	writeFile(t, photos, "x")
	writeFile(t, notes, "x")
	a.tty, a.Stdin = true, strings.NewReader("y\n")
	if ok, err := a.removeEverything(); !ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	if !fileExists(photos) || !fileExists(notes) {
		t.Error("removed files that are not from ocbox")
	}
	want := "Not from ocbox, stays (2):\n      " + notes + "\n      " + filepath.Dir(photos) + "\n"
	if !strings.Contains(out.String(), want) {
		t.Errorf("not named:\n%s", out)
	}
	for _, dir := range []string{shared, filepath.Join(shared, "data")} {
		if entries, _ := os.ReadDir(dir); len(entries) > 2 || fileExists(filepath.Join(dir, "env")) || fileExists(filepath.Join(dir, "run")) {
			t.Errorf("left in %s: %v", dir, entries)
		}
	}
}

// The confirmed warnings are with the account when the environment moves
// the data folder. They go too, and what else is in that folder stays: it
// belongs to an ocbox that runs without the variable.
func TestUninstallAllRemovesTheConfirmedWarningsOfTheAccount(t *testing.T) {
	a, _ := newFakeDocker(t).app()
	a.S.AccountDataDir = t.TempDir()
	record, other := filepath.Join(a.S.AccountDataDir, "warnings-seen", "k.txt"), filepath.Join(a.S.AccountDataDir, "homes", "k.project")
	writeFile(t, record, "x\n")
	writeFile(t, other, "x\n")
	a.tty, a.Stdin = true, strings.NewReader("y\n")
	if ok, err := a.removeEverything(); !ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	if fileExists(filepath.Dir(record)) || !fileExists(other) {
		t.Errorf("record left: %v, other file left: %v", fileExists(filepath.Dir(record)), fileExists(other))
	}
}

// Every name the code puts into one of the two folders is on the list of
// what uninstall --all removes.
func TestOwnEntriesAreComplete(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	re := regexp.MustCompile(`(?i)(config|data)Dir, "([a-z.-]+)"`)
	found := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(data), -1) {
			own := map[string][]string{"config": configEntries, "data": dataEntries}[strings.ToLower(m[1])]
			found[m[2]] = true
			if !slices.Contains(own, m[2]) {
				t.Errorf("%s: %s is not on the list", f, m[0])
			}
		}
	}
	for _, name := range slices.Concat(configEntries, dataEntries) {
		if !found[name] {
			t.Errorf("%s: not found in the code", name)
		}
	}
}

// Without --all the containers with the keys go too, unless a session runs.
func TestUninstallEndsTheInfrastructure(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	key := filepath.Join(a.S.DataDir, "run", "llm.env")
	home := filepath.Join(a.S.DataDir, "homes", "k.project")
	writeFile(t, key, "OCBOX_LLM_API_KEY=sk-1\n")
	writeFile(t, home, "/p\n")
	a.removeInfra()
	if c := f.calls("rm"); len(c) != 1 || !hasArgs(c[0].Args, append([]string{"-f"}, allInfra...)...) {
		t.Errorf("containers: %v", c)
	}
	if fileExists(key) || !fileExists(home) {
		t.Errorf("copy of the key kept = %v, home kept = %v", fileExists(key), fileExists(home))
	}
	f = newFakeDocker(t).on("ps --filter label=ocbox-sandbox-session=1", 0, "ocbox-app-1\n")
	a, out := f.app()
	key = filepath.Join(a.S.DataDir, "run", "llm.env")
	writeFile(t, key, "OCBOX_LLM_API_KEY=sk-1\n")
	a.removeInfra()
	if len(f.calls("rm")) != 0 || !fileExists(key) || !strings.Contains(out.String(), "a session is running") {
		t.Errorf("under a session: %v\n%s", f.calls("rm"), out)
	}
}

// Setup checks the installation only when it has just pulled the images.
// Images that are merely there may be older than this ocbox.
func TestSetupRunsDoctorOnlyAfterAPull(t *testing.T) {
	for _, pull := range []bool{true, false} {
		f := newFakeDocker(t)
		a, out := f.app()
		a.S.Registry = "reg.example/x"
		t.Setenv("OCBOX_INSTALL_DIR", t.TempDir())
		t.Setenv("HOME", t.TempDir())
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("XDG_DATA_HOME", t.TempDir())
		var args []string
		if !pull {
			args = []string{"--no-pull"}
		}
		if err := a.Setup(args); err != nil {
			t.Skipf("setup not possible here: %v", err)
		}
		if got := strings.Contains(out.String(), "Checking the installation"); got != pull {
			t.Errorf("pull=%v: doctor ran = %v\n%s", pull, got, out.String())
		}
		if !pull && !strings.Contains(out.String(), "check:             ocbox doctor") {
			t.Errorf("no doctor step:\n%s", out.String())
		}
	}
}

// From a checkout, setup names the build.conf step while it holds no URL of
// the LLM server. The server needs no allowlist entry: only the LLM gateway
// talks to it.
func TestSetupChecksTheLLMHost(t *testing.T) {
	a, _ := newFakeDocker(t).app()
	repo := t.TempDir()
	if s := a.llmHostSteps(repo); len(s) != 1 || !strings.Contains(s[0], "build.conf") {
		t.Errorf("no build.conf: %q", s)
	}
	writeFile(t, filepath.Join(repo, "build.conf"), "LLM_BASE_URL=http://llm.example.internal:4000/v1\n")
	if s := a.llmHostSteps(repo); s != nil {
		t.Errorf("URL in build.conf: %q", s)
	}
	for _, c := range []struct {
		entry, host string
		want        bool
	}{{".example.com", "example.com", true}, {".example.com", "badexample.com", false}, {".example.com", "a.example.com:4000", false}, {"a.example.com", "b.a.example.com", false}} {
		if got := allowlistCovers(c.entry, c.host); got != c.want {
			t.Errorf("allowlistCovers(%q, %q) = %v", c.entry, c.host, got)
		}
	}
}

// From a checkout, setup names models.jsonc as a step while it is missing.
func TestSetupNamesTheModelsFile(t *testing.T) {
	repo := t.TempDir()
	if s := modelsSteps(repo); len(s) != 1 || !strings.Contains(s[0], "copy models.example.jsonc to models.jsonc in "+filepath.Join(repo, "image", "opencode")) {
		t.Errorf("missing file: %q", s)
	}
	writeFile(t, filepath.Join(repo, "image", "opencode", "models.jsonc"), "{}")
	if s := modelsSteps(repo); s != nil {
		t.Errorf("file is there: %q", s)
	}
}

// From a checkout, setup names the folder for a company CA while it holds none.
func TestSetupNamesTheCertsFolder(t *testing.T) {
	repo := t.TempDir()
	if s := certSteps(repo); len(s) != 1 || !strings.Contains(s[0], filepath.Join(repo, "image", "certs")) {
		t.Errorf("no certificate: %q", s)
	}
	writeFile(t, filepath.Join(repo, "image", "certs", "company-ca.crt"), "x")
	if s := certSteps(repo); s != nil {
		t.Errorf("a certificate is there: %q", s)
	}
}

func TestSetupOffersTheSearch(t *testing.T) {
	a, out := newFakeDocker(t).app()
	env := filepath.Join(a.S.ConfigDir, "env")
	writeFile(t, env, "OCBOX_LLM_API_KEY=changeme\nOCBOX_SEARCH_PROVIDER=tavily\nOCBOX_SEARCH_API_KEY=\n")
	a.tty = true
	// both questions from one reader: the first must not eat the second line
	a.Stdin = strings.NewReader("sk-1\n2\nbr-1\n")
	a.askLLMKey()
	a.askSearch()
	data, _ := os.ReadFile(env)
	if string(data) != "OCBOX_LLM_API_KEY=sk-1\nOCBOX_SEARCH_PROVIDER=brave\nOCBOX_SEARCH_API_KEY=br-1\n" {
		t.Errorf("env = %q", data)
	}
	out.Reset()
	a.Stdin = strings.NewReader("exa\nx\n")
	a.askSearch() // provider and key are set: no question
	if out.Len() != 0 {
		t.Errorf("asked again: %q", out.String())
	}

	writeFile(t, env, "OCBOX_LLM_API_KEY=k\n") // an env file without the search lines
	a.Stdin = strings.NewReader("Kagi\nkg-1\n")
	a.askSearch()
	data, _ = os.ReadFile(env)
	if string(data) != "OCBOX_LLM_API_KEY=k\nOCBOX_SEARCH_API_KEY=kg-1\nOCBOX_SEARCH_PROVIDER=kagi\n" {
		t.Errorf("env = %q", data)
	}

	for _, in := range []string{"\n", "tavily\n\n", "bing\n", "exa\nk 1\n"} {
		writeFile(t, env, "OCBOX_SEARCH_API_KEY=\n")
		out.Reset()
		a.Stdin = strings.NewReader(in)
		a.askSearch()
		if envValue(env, "OCBOX_SEARCH_API_KEY") != "" {
			t.Errorf("%q saved a key", in)
		}
		if in == "bing\n" && !strings.Contains(out.String(), "unknown search provider") {
			t.Errorf("no word on the unknown provider: %q", out.String())
		}
	}

	a.tty = false
	out.Reset()
	a.askSearch() // no terminal: no question
	if out.Len() != 0 {
		t.Errorf("asked without a terminal: %q", out.String())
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
