package oc

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// `ocbox open <dir>` passes on only what follows --, like ocbox itself.
func TestOpenPassesOnOnlyBehindDashes(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	if err := a.Open([]string{t.TempDir(), "-c"}); err == nil || !strings.Contains(err.Error(), "[-- <opencode args>]") {
		t.Errorf("err = %v", err)
	}
	if len(f.calls("")) != 0 {
		t.Errorf("docker was called: %v", f.calls(""))
	}
}

func TestBaseImage(t *testing.T) {
	f := newFakeDocker(t)
	f.on("image inspect -f {{.Id}} opencode-sandbox:full", 1, "").on("image inspect -f {{.Id}} reg.example/x/opencode-sandbox:full", 1, "")
	a, _ := f.app()
	a.S.Registry = ""
	if _, err := a.baseImage(f.d, "full"); err == nil || !strings.Contains(err.Error(), "docker load") ||
		!strings.Contains(err.Error(), "OCBOX_REGISTRY") || strings.Contains(err.Error(), "ocbox build") {
		t.Errorf("local image missing: %v", err)
	}
	a.S.Repo = "/src/opencode-sandbox"
	if _, err := a.baseImage(f.d, "full"); err == nil || !strings.Contains(err.Error(), "do: ocbox build full") {
		t.Errorf("local image missing, with a checkout: %v", err)
	}
	a.S.Repo = ""
	a.S.Registry = "reg.example/x"
	if img, err := a.baseImage(f.d, "full"); err != nil || img != "reg.example/x/opencode-sandbox:full" || len(f.calls("pull")) != 1 {
		t.Errorf("pulled %q %v", img, err)
	}
}

func TestRunSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the temp dir is below %LOCALAPPDATA%, which ocbox refuses to mount")
	}
	f := newFakeDocker(t)
	f.on("network inspect -f {{range .IPAM.Config}}", 0, "172.30.0.0/16 \n").
		on("network inspect -f {{range .Containers}}", 0, "ocbox-proxy 172.30.0.2/16\nocbox-fetch 172.30.0.3/16\nocbox-llm 172.30.0.4/16\nocbox-app-1 172.30.0.5/16\n").
		on("inspect -f {{.State.Running}}", 0, "true\n").
		on("run --rm", 3, "")
	a, _ := f.app()
	a.S.Fetch = false // no approval dialog in tests
	os.WriteFile(filepath.Join(a.S.ConfigDir, "opencode.jsonc"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(a.S.ConfigDir, "env"), []byte("OCBOX_LLM_API_KEY=k\nOCBOX_SEARCH_API_KEY=s\n"), 0o600)
	proj, _ := filepath.EvalSymlinks(t.TempDir())
	t.Chdir(proj)

	err := a.Run(false, []string{"run", "hello"})
	if code, ok := err.(ExitCode); !ok || code != 3 {
		t.Fatalf("want the session's exit code 3, got %v", err)
	}
	runs := f.calls("run --rm")
	if len(runs) != 1 {
		t.Fatalf("runs = %v", f.calls(""))
	}
	args := runs[0].Args
	name := ContainerName(proj, os.Getpid())
	home := filepath.Join(a.S.DataDir, "homes", HomeKey(proj))
	for _, want := range [][]string{
		{"--name", name}, {"--network", SessionNetwork(name)},
		{"--label", ProjectLabel + "=" + proj},
		{"-v", proj + ":" + proj}, {"-w", proj},
		{"-v", home + ":/home/dev"},
		{"-v", filepath.Join(a.S.ConfigDir, "opencode.jsonc") + ":/home/dev/.config/opencode/opencode.jsonc:ro"},
		{"--env-file", filepath.Join(a.S.DataDir, "run", "sandbox.env")},
		{"--env-file", filepath.Join(llmTokenDir(a.S.DataDir), name+".env")},
		{"-v", filepath.Join(proj, ProjectDir) + ":" + filepath.Join(proj, ProjectDir) + ":ro"},
		{"-v", DraftDir(proj) + ":" + DraftDir(proj)},
		{fakeImageID(a.S.ImageMain("full")), "/usr/local/bin/opencode", "run", "hello"}, {"--label", ImageLabel + "=" + a.S.ImageMain("full")},
	} {
		if !hasArgs(args, want...) {
			t.Errorf("docker run lacks %v:\n%v", want, args)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(a.S.DataDir, "run", "sandbox.env")); strings.Contains(string(data), "OCBOX_SEARCH_API_KEY") {
		t.Error("the search key reached the sandbox env file")
	}
	// cleaned up after the session: network and the proxy's session entry
	if c := f.calls("network rm " + SessionNetwork(name)); len(c) != 1 {
		t.Error("session network not removed")
	}
	if files, _ := filepath.Glob(filepath.Join(sessionDir(a.S.DataDir), "*.txt")); len(files) != 0 {
		t.Errorf("session files left: %v", files)
	}
	// and the session's token for the LLM gateway
	for _, dir := range []string{llmSessionDir(a.S.DataDir), llmTokenDir(a.S.DataDir)} {
		if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 0 {
			t.Errorf("token files left: %v", files)
		}
	}
}

func TestRunRefusesHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux paths")
	}
	f := newFakeDocker(t)
	a, _ := f.app()
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	t.Chdir(home)
	if err := a.Run(false, nil); err == nil || !strings.Contains(err.Error(), "this folder is never mounted\n  "+home) {
		t.Errorf("error = %v", err)
	}
	if len(f.calls("run")) != 0 {
		t.Error("started a session in $HOME")
	}
}

func TestRunNeedsUserConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the temp dir is below %LOCALAPPDATA%, which ocbox refuses to mount")
	}
	f := newFakeDocker(t)
	a, _ := f.app()
	a.S.Fetch = false
	t.Chdir(t.TempDir())
	if err := a.Run(false, nil); err == nil || !strings.Contains(err.Error(), "ocbox setup") {
		t.Errorf("error = %v", err)
	}
	if len(f.calls("run --rm")) != 0 {
		t.Error("session started without config")
	}
}

func TestCheckOwnDirs(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	cfg, data := filepath.Join(base, "cfg", "opencode-sandbox"), filepath.Join(base, "data", "opencode-sandbox")
	os.MkdirAll(cfg, 0o755)
	os.MkdirAll(data, 0o755)
	for _, dir := range []string{cfg, data, filepath.Join(data, "homes", "x"), filepath.Join(data, "project-images"),
		filepath.Join(base, "data"), base} {
		if err := checkOwnDirs(dir, cfg, data); err == nil {
			t.Errorf("%s should be refused", dir)
		}
	}
	for _, dir := range []string{filepath.Join(base, "proj"), filepath.Join(base, "data", "opencode-sandbox-tools"), filepath.Join(base, "cfgx")} {
		if err := checkOwnDirs(dir, cfg, data); err != nil {
			t.Errorf("%s should be allowed: %v", dir, err)
		}
	}
	// a symlink to the data dir: ocbox compares resolved paths
	link := filepath.Join(base, "link")
	if os.Symlink(data, link) == nil {
		if err := checkOwnDirs(filepath.Join(base, "data", "opencode-sandbox", "homes"), cfg, link); err == nil {
			t.Error("data dir given as symlink not recognized")
		}
	}
}

func TestRunRefusesOwnDataDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the temp dir is below %LOCALAPPDATA%, which ocbox refuses to mount anyway")
	}
	f := newFakeDocker(t)
	a, _ := f.app()
	a.S.DataDir, _ = filepath.EvalSymlinks(a.S.DataDir)
	homes := filepath.Join(a.S.DataDir, "homes")
	os.MkdirAll(homes, 0o755)
	t.Chdir(homes)
	if err := a.Run(false, nil); err == nil || !strings.Contains(err.Error(), "ocbox's own files") {
		t.Errorf("error = %v", err)
	}
	if len(f.calls("")) != 0 {
		t.Errorf("docker called: %v", f.calls(""))
	}
}

// docker -v splits at ':': a clear error instead of docker's.
func TestRunRefusesColonInPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("':' is no valid file name character on Windows")
	}
	f := newFakeDocker(t)
	a, _ := f.app()
	dir := filepath.Join(t.TempDir(), "a:b")
	os.Mkdir(dir, 0o755)
	t.Chdir(dir)
	if err := a.Run(false, nil); err == nil || !strings.Contains(err.Error(), "':'") {
		t.Errorf("error = %v", err)
	}
	if len(f.calls("run")) != 0 {
		t.Error("started a session")
	}
}
