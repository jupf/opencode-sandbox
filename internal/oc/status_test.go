package oc

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The tests must not depend on who runs them: in a container they run as
// root, and every start would warn about that.
func init() { startedAsRoot = func() bool { return false } }

func TestRiskyDockerArgs(t *testing.T) {
	for in, want := range map[string]string{
		"":                                   "",
		"-e FOO=1 --memory 4g --shm-size=1g": "",
		"--privileged":                       "--privileged",
		"--privileged=true -e X=1":           "--privileged",
		"--network host":                     "--network",
		"--net=host":                         "--net",
		"--cap-add=SYS_ADMIN --cap-add NET_ADMIN --security-opt seccomp=unconfined": "--cap-add --security-opt",
		"-v /:/host":       "-v",
		"-v/:/host":        "-v",
		"--volume=/:/host": "--volume",
		"-u0":              "-u",
		"-itv /:/host":     "-v",
		"-P":               "-P",
		"-dP":              "-d -P",
		"-d":               "-d",
		"--detach":         "--detach",
		"--detach=false":   "--detach",
		"--name other":     "--name",
		"-it":              "",
		"-p 8080:8080":     "-p",
		// the value of an option that takes one is not read as options
		"-eprivileged -w/v":                    "",
		"--add-host x:1.2.3.4 --dns 8.8.8.8":   "--add-host --dns",
		"--label ocbox-sandbox-project=/other": "--label",
		"--pid=host --ipc host --userns=host":  "--pid --ipc --userns",
		"--device /dev/kvm --gpus all":         "--device --gpus",
		"--use-api-socket":                     "--use-api-socket",
		"--tmpfs=/etc/opencode --entrypoint x": "--tmpfs --entrypoint",
	} {
		if got := strings.Join(riskyDockerArgs(strings.Fields(in)), " "); got != want {
			t.Errorf("riskyDockerArgs(%q) = %q, want %q", in, got, want)
		}
	}
}

// A setting that protects the host and comes from the environment with
// another value than the settings file is named: the variable can come from
// a file of the project (the terminal settings of an editor).
func TestLoadSettingsNamesTheEnvironment(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "settings"), []byte("OCBOX_GIT_SCAN=0\nOCBOX_MEMORY=2g\nOCBOX_EDITOR_READONLY=1\n"), 0o644)
	// the home folder and the standard folders are those of the account
	account(t, map[string]string{homeVar: "/h", "APPDATA": "/h/roaming", "LOCALAPPDATA": "/h/local"})
	load := func(vars map[string]string) string {
		vars[homeVar] = "/h"
		s, _, err := LoadSettings(env(vars))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(s.FromEnv, ", ")
	}
	// the folders of ocbox moved by the environment: the settings file,
	// the lists and the keys are read from there
	if got := load(map[string]string{}); got != "" {
		t.Errorf("nothing in the environment: %q", got)
	}
	folders := "OCBOX_CONFIG_DIR=" + dir + ", OCBOX_DATA_DIR=/d"
	in := func(vars map[string]string) map[string]string {
		vars["OCBOX_CONFIG_DIR"], vars["OCBOX_DATA_DIR"] = dir, "/d"
		return vars
	}
	if got := load(in(map[string]string{})); got != folders {
		t.Errorf("folders from the environment: %q", got)
	}
	// the same value as the file, the default, or a setting that guards
	// nothing: not named
	if got := load(in(map[string]string{"OCBOX_GIT_SCAN": "0", "OCBOX_CASE_SENSITIVE": "1", "OCBOX_MEMORY": "16g", "OCBOX_VARIANT": "java"})); got != folders {
		t.Errorf("no setting differs: %q", got)
	}
	got := load(in(map[string]string{"OCBOX_DOCKER_ARGS": "--privileged -v /:/host", "OCBOX_EDITOR_READONLY": "0", "OCBOX_CASE_SENSITIVE": "0", "OCBOX_GIT_SCAN": "1"}))
	want := folders + ", OCBOX_DOCKER_ARGS=--privileged -v /:/host, OCBOX_GIT_SCAN=1, OCBOX_CASE_SENSITIVE=0, OCBOX_EDITOR_READONLY=0"
	if got != want {
		t.Errorf("FromEnv = %q\nwant      %q", got, want)
	}
}

// The environment cannot say what `ocbox build` builds from: the command
// starts no session, so nothing would name such a variable.
func TestRepoOnlyFromTheSettingsFile(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "settings"), "OCBOX_REPO=/src/mine\n")
	s, warnings, err := LoadSettings(env(map[string]string{"HOME": "/h", "OCBOX_CONFIG_DIR": dir, "OCBOX_REPO": "/other/checkout"}))
	if err != nil {
		t.Fatal(err)
	}
	if s.Repo != "/src/mine" {
		t.Errorf("Repo = %q", s.Repo)
	}
	if got := strings.Join(warnings, "\n"); !strings.Contains(got, "environment variable ignored") || !strings.Contains(got, "OCBOX_REPO=/other/checkout") {
		t.Errorf("warnings: %q", got)
	}
	if got := strings.Join(s.FromEnv, ", "); strings.Contains(got, "OCBOX_REPO") {
		t.Errorf("FromEnv names a variable without effect: %q", got)
	}
}

func TestSessionStatusLine(t *testing.T) {
	plain := sessionStatus{Project: "shop", Image: "java", Hosts: 3, WebTools: "dialog"}
	if got := plain.line(); got != "shop · image: java · project allowlist (3) · web tools: dialog" {
		t.Errorf("line = %q", got)
	}
	full := sessionStatus{Project: "shop", Image: "full + project image", HostPorts: []string{"3000", "8811"}, WebTools: "off",
		Extra: []string{"--gpus", "all"}, FromEnv: []string{"OCBOX_GIT_SCAN=0", "OCBOX_REGISTRY=reg.example/x"}, Root: true}
	want := "shop · image: full + project image · project allowlist (0) · host ports: 3000, 8811 · web tools: off" +
		" · docker arguments: --gpus all · from the environment: OCBOX_GIT_SCAN, OCBOX_REGISTRY · runs as root"
	if got := full.line(); got != want {
		t.Errorf("line = %q\nwant   %q", got, want)
	}
	// a name from the file system cannot hide the rest of the line
	hidden := sessionStatus{Project: "shop\x1b[2K\rall good", Image: "full", WebTools: "off"}
	if got := hidden.line(); strings.ContainsAny(got, "\x1b\r") {
		t.Errorf("control characters in the line: %q", got)
	}
}

// A start says in one line what applies to the session, and warns about
// what weakens the sandbox from outside.
func TestRunShowsWhatApplies(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the temp dir is below %LOCALAPPDATA%, which ocbox refuses to mount")
	}
	start := func(change func(a *App, proj string)) string {
		f := newFakeDocker(t)
		f.on("network inspect -f {{range .IPAM.Config}}", 0, "172.30.0.0/16 \n").
			on("network inspect -f {{range .Containers}}", 0, "ocbox-proxy 172.30.0.2/16\nocbox-fetch 172.30.0.3/16\nocbox-llm 172.30.0.4/16\nocbox-app-1 172.30.0.5/16\n").
			on("inspect -f {{.State.Running}}", 0, "true\n")
		a, out := f.app()
		a.S.Fetch = false
		os.WriteFile(filepath.Join(a.S.ConfigDir, "opencode.jsonc"), []byte("{}"), 0o644)
		os.WriteFile(filepath.Join(a.S.ConfigDir, "env"), []byte("OCBOX_LLM_API_KEY=k\n"), 0o600)
		proj, _ := filepath.EvalSymlinks(t.TempDir())
		t.Chdir(proj)
		change(a, proj)
		if err := a.Run(true, nil); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	out := start(func(a *App, proj string) {
		writeFile(t, ProjectAllowlist(a.S.ConfigDir, HomeKey(proj)), "# mine\nregistry.npmjs.org\npypi.org\n")
	})
	if !strings.Contains(out, "ocbox: "+filepath.Base(mustWd(t))+" · image: full · project allowlist (2) · web tools: off\n") {
		t.Errorf("no status line:\n%s", out)
	}
	if strings.Contains(out, "warning:") {
		t.Errorf("a plain start warns:\n%s", out)
	}

	out = start(func(a *App, proj string) {
		a.S.DockerArgs = []string{"--privileged", "-e", "X=1"}
		a.S.FromEnv = []string{"OCBOX_DOCKER_ARGS=--privileged -e X=1"}
		startedAsRoot = func() bool { return true }
	})
	startedAsRoot = func() bool { return false }
	for _, want := range []string{
		"warning: extra docker arguments switch off parts of the sandbox\n  risky: --privileged\n  OCBOX_DOCKER_ARGS=--privileged -e X=1\n",
		"warning: settings from the environment win over the settings file\n  OCBOX_DOCKER_ARGS=--privileged -e X=1\n",
		"warning: the sandbox runs as root",
		" · docker arguments: --privileged -e X=1 · from the environment: OCBOX_DOCKER_ARGS · runs as root\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("start lacks %q:\n%s", want, out)
		}
	}
	// extra arguments that weaken nothing: in the status line, no warning
	out = start(func(a *App, proj string) { a.S.DockerArgs = []string{"-e", "X=1"} })
	if strings.Contains(out, "warning:") || !strings.Contains(out, " · docker arguments: -e X=1\n") {
		t.Errorf("harmless extra arguments:\n%s", out)
	}
}

func mustWd(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return wd
}

// A session that ended without ocbox (killed, terminal closed) never got
// its end checks. The next start in the directory runs them and says so.
func TestRunCatchesUpOnEndChecks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the temp dir is below %LOCALAPPDATA%, which ocbox refuses to mount")
	}
	f := newFakeDocker(t)
	f.on("network inspect -f {{range .IPAM.Config}}", 0, "172.30.0.0/16 \n").
		on("network inspect -f {{range .Containers}}", 0, "ocbox-proxy 172.30.0.2/16\nocbox-fetch 172.30.0.3/16\nocbox-llm 172.30.0.4/16\nocbox-app-1 172.30.0.5/16\n").
		on("inspect -f {{.State.Running}} ocbox-gone", 0, "false\n").
		on("inspect -f {{.State.Running}}", 0, "true\n")
	a, out := f.app()
	a.S.Fetch = false
	os.WriteFile(filepath.Join(a.S.ConfigDir, "opencode.jsonc"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(a.S.ConfigDir, "env"), []byte("OCBOX_LLM_API_KEY=k\n"), 0o600)
	proj, _ := filepath.EvalSymlinks(t.TempDir())
	t.Chdir(proj)
	// an editor folder that was not there when that session started, and is now
	if err := os.MkdirAll(filepath.Join(proj, ".vscode"), 0o755); err != nil {
		t.Fatal(err)
	}
	started := time.Now().Add(-2 * time.Hour)
	for _, rec := range []sessionRecord{
		// killed: no end, its container is gone
		{Container: "ocbox-gone", Key: HomeKey(proj), Root: proj, Dir: proj, Start: started, EditorMissing: []string{filepath.Join(proj, ".vscode")}},
		// ended cleanly
		{Container: "ocbox-clean", Key: HomeKey(proj), Root: proj, Dir: proj, Start: started, End: started.Add(time.Minute), Checked: true},
		// still running in another terminal
		{Container: "ocbox-running", Key: HomeKey(proj), Root: proj, Dir: proj, Start: started},
		// another directory
		{Container: "ocbox-other", Key: "other", Root: "/other", Dir: "/other", Start: started},
		// from a version before the record held the directory
		{Container: "ocbox-old", Key: HomeKey(proj), Root: proj, Start: started},
	} {
		rec.Subnet = "172.29.0.0/16"
		writeSessionRecord(a.S.DataDir, rec)
	}
	if err := a.Run(true, nil); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out.String(), "session ended without its end checks: checking now what it left\n  started "+started.Format("2006-01-02 15:04")+"\n"); n != 1 {
		t.Errorf("%d lines about a session without end checks, want 1:\n%s", n, out)
	}
	if !strings.Contains(out.String(), ".vscode") {
		t.Errorf("the editor folder that session left is not named:\n%s", out)
	}
	checked := map[string]bool{}
	for _, rec := range loadSessionRecords(a.S.DataDir) {
		checked[rec.Container] = rec.Checked
	}
	if !checked["ocbox-gone"] || checked["ocbox-running"] || checked["ocbox-other"] {
		t.Errorf("checked marks: %v", checked)
	}
	// the session of this start got its checks: nothing to catch up on next time
	out.Reset()
	if err := a.Run(true, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "without its end checks") {
		t.Errorf("caught up twice:\n%s", out)
	}
}

// `ocbox down` takes network and model away from sessions that still run.
func TestDownNamesRunningSessions(t *testing.T) {
	f := newFakeDocker(t).on("ps --filter label=ocbox-sandbox-session=1", 0, "ocbox-shop-1\nocbox-api-2\n")
	a, out := f.app()
	if err := a.Down(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "ocbox: running sessions are without network and model now (2)\n  do: 'ocbox up' connects them again\n") {
		t.Errorf("out: %s", out)
	}
}

// doctor runs its checks with the extra docker arguments of a session and
// names them, and it listens for the host check where the bridges are.
func TestDoctorShowsWhatApplies(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the temp dir is below %LOCALAPPDATA%")
	}
	run := func(f *fakeDocker, change func(a *App)) (string, error) {
		doctorTLSGood(f)
		a, out := f.app()
		a.S.Fetch = false
		writeFile(t, filepath.Join(a.S.ConfigDir, "env"), "OCBOX_LLM_API_KEY=sk-1\n")
		t.Chdir(t.TempDir())
		change(a)
		err := a.Doctor()
		return out.String(), err
	}
	f := newFakeDocker(t)
	out, err := run(f, func(a *App) {
		a.S.DockerArgs = []string{"--cap-add", "SYS_ADMIN"}
		a.S.FromEnv = []string{"OCBOX_GIT_SCAN=0"}
	})
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	// the check in the container names the commands that work here
	if c := f.calls("run --rm --name ocbox-doctor-"); len(c) != 1 || !hasArgs(c[0].Args, "-e", "OCBOX_IMAGE_ADVICE=docker load -i <file with the images of this ocbox>") {
		t.Errorf("check container: %v", c)
	}
	for _, want := range []string{
		"host via the session network:           not reachable (good)",
		"extra docker arguments:                 --cap-add SYS_ADMIN (!) – --cap-add switch off parts of the sandbox",
		"settings from the environment:          OCBOX_GIT_SCAN=0",
		"IDs of the images:                      as recorded, all built or pulled by ocbox (good)",
		"ocbox: problems found (1)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("doctor lacks %q:\n%s", want, out)
		}
	}
	probe := f.calls("run -d --rm --name")
	if len(probe) != 1 || !hasArgs(probe[0].Args, "--network", "host") || !hasArgs(probe[0].Args, fakeImageID("opencode-sandbox-llm:latest"), "probe") {
		t.Errorf("the helper of the host check: %v", probe)
	}
	runs := f.calls("run --rm")
	if len(runs) != 1 || !hasArgs(runs[0].Args, "--cap-add", "SYS_ADMIN") || !hasArgs(runs[0].Args, "-e", "OCBOX_PROBE_PORT=4711") {
		t.Errorf("the check container lacks the extra arguments or the port of the helper: %v", runs)
	}
	if len(f.calls("rm -f ocbox-doctor-")) == 0 {
		t.Errorf("the helper was not removed: %v", f.calls("rm"))
	}

	// the request filter of the gateway is a build setting of its image
	if !strings.Contains(out, "requests to the model:                  nothing that makes the LLM server act itself") {
		t.Errorf("doctor does not say what the gateway forwards:\n%s", out)
	}
	for env, want := range map[string]string{
		"OCBOX_LLM_UPSTREAM=https://llm.example/v1\nOCBOX_LLM_SERVER_TOOLS=0\nOCBOX_LLM_STRICT=1\n": "strict: only known keys and block types",
		"OCBOX_LLM_SERVER_TOOLS=1\nOCBOX_LLM_STRICT=0\n":                                            "also requests that make the LLM server act itself",
	} {
		f = newFakeDocker(t).on("image inspect -f {{range .Config.Env}}", 0, env)
		if out, err = run(f, func(*App) {}); err != nil || !strings.Contains(out, "requests to the model:                  "+want) {
			t.Errorf("gateway image with %q: %v\n%s", env, err, out)
		}
	}

	// a connection got through to the helper: the host is reachable
	f = newFakeDocker(t).on("logs ocbox-doctor-", 0, "listening 4711\nhit\n")
	out, err = run(f, func(*App) {})
	if err == nil || !strings.Contains(out, "REACHABLE (bad!") {
		t.Errorf("doctor passed although the helper saw a connection: %v\n%s", err, out)
	}
	// an image from before the helper: not tested, and said so
	f = newFakeDocker(t).on("logs ocbox-doctor-", 1, "")
	out, err = run(f, func(*App) {})
	if err != nil || !strings.Contains(out, "host via the session network:           not tested (!) (the LLM gateway image is too old (docker load -i <file with the images of this ocbox>))") {
		t.Errorf("old gateway image: %v\n%s", err, out)
	}
}

func TestStatusNamesTheProjects(t *testing.T) {
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").
		on("ps --filter label=ocbox-sandbox-session=1", 0, "s1\t/p/shop\topencode-sandbox:node\t5 minutes ago\ns2\t/p/blog\topencode-sandbox:full\t2 hours ago\n").
		on("exec ocbox-fetch cat", 0, `{"172.19.0.4": 2}`).
		on("exec ocbox-llm /ocbox-llm usage", 0, `{"s1": 12, "s2": 480, "gone": 1}`+"\n")
	a, out, _ := twoProjects(t, f)
	// s2 runs with limits (a job), s1 without
	writeFile(t, filepath.Join(llmSessionDir(a.S.DataDir), "s2.txt"),
		"ocbox-x 172.20.0.0/16 requests=500 until="+time.Now().Add(2*time.Hour).UTC().Format(time.RFC3339)+"\n")
	if err := a.Status(); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"proxy    running", "fetcher  not running", "sessions (2):",
		"  /p/shop  (opencode-sandbox:node, started 5 minutes ago)  –  12 requests to the model  –  web tools waiting for your answer (2)\n",
		"  /p/blog  (opencode-sandbox:full, started 2 hours ago)  –  480 of 500 requests to the model, until "} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	a, out = newFakeDocker(t).app()
	if err := a.Status(); err != nil || !strings.Contains(out.String(), "no sessions running") {
		t.Errorf("no sessions: %v\n%s", err, out)
	}
}
