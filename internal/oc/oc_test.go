package oc

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestParseSettings(t *testing.T) {
	in := `# comment
OC_REGISTRY=registry.example.internal/ai/
export OC_MEMORY=4g   # trailing comment
OC_DOCKER_ARGS="-p 127.0.0.1:3000:3000 -e FOO=bar"
OC_CPUS='2'
FOO=bar
garbage
`
	vals, warns, err := ParseSettings(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"OC_REGISTRY":    "registry.example.internal/ai/",
		"OC_MEMORY":      "4g",
		"OC_DOCKER_ARGS": "-p 127.0.0.1:3000:3000 -e FOO=bar",
		"OC_CPUS":        "2",
	}
	if !reflect.DeepEqual(vals, want) {
		t.Errorf("values = %#v, want %#v", vals, want)
	}
	if len(warns) != 2 {
		t.Errorf("want 2 warnings (unknown key, garbage), got %v", warns)
	}
}

func TestLoadSettingsEnvWins(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "settings"), []byte("OC_DEFAULT_VARIANT=java\nOC_MEMORY=2g\nOC_REGISTRY=reg.example/x/\n"), 0o644)
	s, _, err := LoadSettings(env(map[string]string{"OC_CONFIG_DIR": dir, "OC_DATA_DIR": "/d", "OC_MEMORY": "16g", "HOME": "/h"}))
	if err != nil {
		t.Fatal(err)
	}
	if s.DefaultVariant != "java" || s.Memory != "16g" || s.Registry != "reg.example/x" || s.DataDir != "/d" || !s.Fetch {
		t.Errorf("unexpected settings: %+v", s)
	}
	if got := s.ImageMain("full"); got != "reg.example/x/opencode-sandbox:full" {
		t.Errorf("ImageMain = %s", got)
	}
	s.Version = "2.5.0"
	if got := s.ImageMain("node"); got != "reg.example/x/opencode-sandbox:2.5.0-node" {
		t.Errorf("ImageMain with version = %s", got)
	}
}

func TestDefaultRegistry(t *testing.T) {
	old := DefaultRegistry
	defer func() { DefaultRegistry = old }()
	DefaultRegistry = "registry.example.internal/ai/"
	s, _, err := LoadSettings(env(map[string]string{"OC_CONFIG_DIR": t.TempDir(), "HOME": "/h"}))
	if err != nil || s.ImageProxy() != "registry.example.internal/ai/opencode-sandbox-proxy:latest" {
		t.Errorf("baked-in registry not used: %v %s", err, s.ImageProxy())
	}
	s, _, _ = LoadSettings(env(map[string]string{"OC_CONFIG_DIR": t.TempDir(), "HOME": "/h", "OC_REGISTRY": ""}))
	if s.Registry != "" {
		t.Errorf("OC_REGISTRY= (empty) should switch to local images, got %q", s.Registry)
	}
}

func TestPickVariant(t *testing.T) {
	root := t.TempDir()
	s := defaultSettings()
	if v, _ := PickVariant(s, root); v != "full" {
		t.Errorf("default = %s", v)
	}
	os.MkdirAll(filepath.Join(root, ".opencode"), 0o755)
	os.WriteFile(filepath.Join(root, ".opencode", "sandbox"), []byte("# x\nvariant = java\n"), 0o644)
	if v, _ := PickVariant(s, root); v != "java" {
		t.Errorf("project file = %s", v)
	}
	s.Variant = "node"
	if v, _ := PickVariant(s, root); v != "node" {
		t.Errorf("OC_VARIANT should win, got %s", v)
	}
	s.Variant = ""
	os.WriteFile(filepath.Join(root, ".opencode", "sandbox"), []byte("variant=evil:latest\n"), 0o644)
	if _, err := PickVariant(s, root); err == nil {
		t.Error("project file must not pick arbitrary images")
	}
}

func TestNormalizeHost(t *testing.T) {
	ok := map[string]string{
		"api.example.com":                    "api.example.com",
		"https://API.example.com:8443/v1/x":  "api.example.com",
		".example.com":                       ".example.com",
		"10.0.0.0/8":                         "10.0.0.0/8",
		"http://192.168.1.10:8000/v1/models": "192.168.1.10",
		"mock-llm":                           "mock-llm",
	}
	for in, want := range ok {
		got, err := NormalizeHost(in)
		if err != nil || got != want {
			t.Errorf("NormalizeHost(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "*.example.com", "exa mple.com", "-bad.com", "a..b", "x;rm -rf /"} {
		if got, err := NormalizeHost(bad); err == nil {
			t.Errorf("NormalizeHost(%q) = %q, want error", bad, got)
		}
	}
}

func TestAddRemoveHosts(t *testing.T) {
	p := filepath.Join(t.TempDir(), "allowlist.d", "user.txt")
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	added, err := AddHosts(p, []string{"a.example.com", "b.example.com"}, now)
	if err != nil || len(added) != 2 {
		t.Fatalf("add: %v %v", added, err)
	}
	added, _ = AddHosts(p, []string{"a.example.com", "c.example.com"}, now)
	if !reflect.DeepEqual(added, []string{"c.example.com"}) {
		t.Errorf("second add = %v", added)
	}
	removed, err := RemoveHosts(p, []string{"a.example.com", "nope.example.com"})
	if err != nil || !reflect.DeepEqual(removed, []string{"a.example.com"}) {
		t.Errorf("remove = %v %v", removed, err)
	}
	data, _ := os.ReadFile(p)
	if string(data) != "b.example.com  # added 2026-12-09\nc.example.com  # added 2026-12-09\n" {
		t.Errorf("file content:\n%s", data)
	}
}

func TestParseBlocked(t *testing.T) {
	logs := `2026/12/09 20:17:19| WARNING: HTTP requires the use of Via
2026-12-09T20:17:20 172.19.0.4 TCP_DENIED/403 CONNECT example.com:443 -
2026-12-09T20:17:21 172.19.0.4 TCP_TUNNEL/200 CONNECT registry.npmjs.org:443 registry.npmjs.org
2026-12-09T20:17:22 172.19.0.4 TCP_DENIED/403 GET http://evil.example.org/x?data=1 -
2026-12-09T20:17:23 172.19.0.4 TCP_DENIED/403 CONNECT example.com:443 -
2026-12-09T20:17:24 172.19.0.4 TCP_DENIED/403 POST http://llm.example.internal:11434/v1/chat/completions -
`
	got := ParseBlocked(logs)
	want := []HostCount{{"example.com:443", 2, "2026-12-09T20:17:23"}, {"evil.example.org:80", 1, "2026-12-09T20:17:22"}, {"llm.example.internal:11434", 1, "2026-12-09T20:17:24"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParseBlocked = %v, want %v", got, want)
	}
}

func TestContainerCommand(t *testing.T) {
	cases := []struct {
		shell bool
		args  []string
		want  []string
	}{
		{false, nil, []string{"opencode", "--standalone"}},
		{false, []string{"-c"}, []string{"opencode", "--standalone", "-c"}},
		{false, []string{"run", "hi"}, []string{"opencode", "run", "hi"}},
		{true, []string{"-c", "id"}, []string{"bash", "-c", "id"}},
	}
	for _, c := range cases {
		if got := ContainerCommand(c.shell, c.args); !reflect.DeepEqual(got, c.want) {
			t.Errorf("ContainerCommand(%v,%v) = %v", c.shell, c.args, got)
		}
	}
}

func TestContainerName(t *testing.T) {
	if got := ContainerName("/x/my project (copy)", 42); got != "oc-my-project--copy--42" {
		t.Errorf("got %s", got)
	}
	if got := ContainerName("/x/"+strings.Repeat("a", 50), 1); len(got) != len("oc-")+30+len("-1") {
		t.Errorf("not truncated: %s", got)
	}
}

func TestBuildRunArgs(t *testing.T) {
	o := RunOptions{
		Name: "oc-app-1", Image: "opencode-sandbox:full", HostDir: "/home/u/app", HomeDir: "/d/home",
		UserConfig: "/c/opencode.jsonc", EnvFile: "/c/env", UserArgs: []string{"--user", "1000:1000"},
		Memory: "8g", Pids: "4096", TmpSize: "4g", Term: "xterm", ColorTerm: "truecolor", TTY: true,
		Protect: []string{"-v", "/home/u/app/.git/hooks:/home/u/app/.git/hooks:ro"},
		Extra:   []string{"-p", "127.0.0.1:3000:3000"},
		Command: []string{"opencode", "--standalone"},
	}
	args := BuildRunArgs(o)
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"run --rm -it --name oc-app-1",
		"--network oc-internal",
		"--label oc-sandbox-project=/home/u/app",
		"--user 1000:1000",
		"--cap-drop ALL --security-opt no-new-privileges",
		"--read-only",
		"-v /home/u/app:/home/u/app -w /home/u/app",
		"-e HTTPS_PROXY=http://oc-proxy:3128",
		"--env-file /c/env",
		"/home/u/app/.git/hooks:/home/u/app/.git/hooks:ro",
		"-p 127.0.0.1:3000:3000 opencode-sandbox:full opencode --standalone",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "--cpus") || strings.Contains(joined, ".gitconfig") {
		t.Errorf("unexpected optional args in %s", joined)
	}
	// the image must come after all docker options and before the command
	img := -1
	for i, a := range args {
		if a == o.Image {
			img = i
		}
	}
	if img == -1 || !reflect.DeepEqual(args[img+1:], o.Command) {
		t.Errorf("image/command order wrong: %v", args)
	}
}

func gitInit(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
}

func TestGitProtectMounts(t *testing.T) {
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, repo)
	os.MkdirAll(filepath.Join(repo, ".husky"), 0o755)
	exec.Command("git", "-C", repo, "config", "core.hooksPath", ".husky").Run()

	got := strings.Join(GitProtectMounts(repo, ExecGit), " ")
	ro := func(parts ...string) string {
		p := filepath.Join(append([]string{repo}, parts...)...)
		return p + ":" + ContainerPath(p) + ":ro"
	}
	for _, want := range []string{ro(".git", "hooks"), ro(".git", "config"), ro(".husky")} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}

	// started in a subdirectory: .git is outside the mount, nothing to protect
	sub := filepath.Join(repo, "pkg")
	os.MkdirAll(sub, 0o755)
	if got := GitProtectMounts(sub, ExecGit); len(got) != 0 {
		t.Errorf("subdir: want no mounts, got %v", got)
	}

	// not a repo
	if got := GitProtectMounts(t.TempDir(), ExecGit); len(got) != 0 {
		t.Errorf("non-repo: want no mounts, got %v", got)
	}
}

func TestGitProtectMountsWithoutGit(t *testing.T) {
	noGit := func(string, ...string) (string, error) { return "", exec.ErrNotFound }
	dir := t.TempDir()
	if got := GitProtectMounts(dir, noGit); len(got) != 0 {
		t.Errorf("no .git: want no mounts, got %v", got)
	}
	os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
	os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[core]\n"), 0o644)
	got := strings.Join(GitProtectMounts(dir, noGit), " ")
	for _, sub := range []string{"hooks", "config"} {
		p := filepath.Join(dir, ".git", sub)
		if !strings.Contains(got, p+":"+ContainerPath(p)+":ro") {
			t.Errorf("missing read-only %s in %q", sub, got)
		}
	}
}

func TestSplitEnv(t *testing.T) {
	in := "# keys\nOC_LLM_API_KEY=abc\nTAVILY_API_KEY=tvly-1\n  TAVILY_API_KEY_OLD=x\nTAVILY_API_KEY\n\nOTHER=1"
	sb, fe := SplitEnv(in, FetchEnvKeys)
	if sb != "# keys\nOC_LLM_API_KEY=abc\n  TAVILY_API_KEY_OLD=x\nOTHER=1\n" {
		t.Errorf("sandbox part = %q", sb)
	}
	if fe != "TAVILY_API_KEY=tvly-1\nTAVILY_API_KEY\n" {
		t.Errorf("fetch part = %q", fe)
	}
	if strings.Contains(sb, "tvly-1") {
		t.Error("search key leaked into the sandbox env")
	}
}

func TestSplitEnvCRLF(t *testing.T) {
	sb, fe := SplitEnv("OC_LLM_API_KEY=abc\r\nTAVILY_API_KEY=tvly-1\r\n", FetchEnvKeys)
	if sb != "OC_LLM_API_KEY=abc\n" || fe != "TAVILY_API_KEY=tvly-1\n" {
		t.Errorf("CRLF not stripped: %q %q", sb, fe)
	}
}
