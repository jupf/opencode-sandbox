package oc

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestParseSettings(t *testing.T) {
	in := `# comment
OCBOX_REGISTRY=registry.example.internal/ai/
export OCBOX_MEMORY=4g   # trailing comment
OCBOX_DOCKER_ARGS="-p 127.0.0.1:3000:3000 -e FOO=bar"
OCBOX_CPUS='2'
FOO=bar
garbage
`
	vals, warns, err := ParseSettings(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"OCBOX_REGISTRY":    "registry.example.internal/ai/",
		"OCBOX_MEMORY":      "4g",
		"OCBOX_DOCKER_ARGS": "-p 127.0.0.1:3000:3000 -e FOO=bar",
		"OCBOX_CPUS":        "2",
	}
	if !reflect.DeepEqual(vals, want) {
		t.Errorf("values = %#v, want %#v", vals, want)
	}
	if len(warns) != 2 || warns[0].text() != "unknown setting ignored: FOO\n  line 6" ||
		warns[1].text() != "line ignored: it is not KEY=value\n  line 7" {
		t.Errorf("want 2 warnings (unknown key, garbage), got %v", warns)
	}
}

func TestLoadSettingsEnvWins(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "settings"), []byte("OCBOX_DEFAULT_VARIANT=java\nOCBOX_MEMORY=2g\nOCBOX_REGISTRY=reg.example/x/\n"), 0o644)
	s, _, err := LoadSettings(env(map[string]string{"OCBOX_CONFIG_DIR": dir, "OCBOX_DATA_DIR": "/d", "OCBOX_MEMORY": "16g", "HOME": "/h"}))
	if err != nil {
		t.Fatal(err)
	}
	if s.DefaultVariant != "java" || s.Memory != "16g" || s.Registry != "reg.example/x" || s.DataDir != "/d" || !s.Fetch {
		t.Errorf("unexpected settings: %+v", s)
	}
	if got := s.ImageMain("full"); got != "reg.example/x/opencode-sandbox:full" {
		t.Errorf("ImageMain = %s", got)
	}
}

// TestImageTags: a release build runs only the images released with it, any
// other build the floating tags; the setting OCBOX_VERSION is gone.
func TestImageTags(t *testing.T) {
	oldV, oldT := Version, ImageTag
	defer func() { Version, ImageTag = oldV, oldT }()
	s := &Settings{Registry: "reg.example/x"}
	for _, c := range []struct{ version, tag, main, proxy string }{
		{"v1.4.0", "", "reg.example/x/opencode-sandbox:v1.4.0-node", "reg.example/x/opencode-sandbox-proxy:v1.4.0"},
		{"v12.0.3", "", "reg.example/x/opencode-sandbox:v12.0.3-node", "reg.example/x/opencode-sandbox-proxy:v12.0.3"},
		// git describe after the tag, dirty checkout, no tag, rc: floating
		{"v1.4.0-3-gabc1234", "", "reg.example/x/opencode-sandbox:node", "reg.example/x/opencode-sandbox-proxy:latest"},
		{"v1.4.0-dirty", "", "reg.example/x/opencode-sandbox:node", "reg.example/x/opencode-sandbox-proxy:latest"},
		{"abc1234", "", "reg.example/x/opencode-sandbox:node", "reg.example/x/opencode-sandbox-proxy:latest"},
		{"dev", "", "reg.example/x/opencode-sandbox:node", "reg.example/x/opencode-sandbox-proxy:latest"},
		{"v1.4", "", "reg.example/x/opencode-sandbox:node", "reg.example/x/opencode-sandbox-proxy:latest"},
		// set at build time, wins over the version
		{"v1.4.0", "isolation-test", "reg.example/x/opencode-sandbox:isolation-test-node", "reg.example/x/opencode-sandbox-proxy:isolation-test"},
	} {
		Version, ImageTag = c.version, c.tag
		if got := s.ImageMain("node"); got != c.main {
			t.Errorf("%s/%s: ImageMain = %s, want %s", c.version, c.tag, got, c.main)
		}
		if got := s.ImageProxy(); got != c.proxy {
			t.Errorf("%s/%s: ImageProxy = %s, want %s", c.version, c.tag, got, c.proxy)
		}
		if s.ImageFetch() != strings.Replace(c.proxy, "-proxy:", "-fetch:", 1) || s.ImageLLM() != strings.Replace(c.proxy, "-proxy:", "-llm:", 1) {
			t.Errorf("%s/%s: fetch %s, llm %s", c.version, c.tag, s.ImageFetch(), s.ImageLLM())
		}
	}

	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "settings"), []byte("OCBOX_VERSION=2.5.0\n"), 0o644)
	Version, ImageTag = "v1.4.0", ""
	s, warnings, err := LoadSettings(env(map[string]string{"OCBOX_CONFIG_DIR": dir, "HOME": "/h", "OCBOX_VERSION": "2.4.0"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := s.ImageMain("full"); !strings.HasSuffix(got, "opencode-sandbox:v1.4.0-full") {
		t.Errorf("OCBOX_VERSION still changes the image: %s", got)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "unknown setting ignored: OCBOX_VERSION") {
		t.Errorf("OCBOX_VERSION in the file should be an unknown setting: %q", warnings)
	}
}

func TestDefaultRegistry(t *testing.T) {
	old := DefaultRegistry
	defer func() { DefaultRegistry = old }()
	DefaultRegistry = "registry.example.internal/ai/"
	s, _, err := LoadSettings(env(map[string]string{"OCBOX_CONFIG_DIR": t.TempDir(), "HOME": "/h"}))
	if err != nil || s.ImageProxy() != "registry.example.internal/ai/opencode-sandbox-proxy:latest" {
		t.Errorf("baked-in registry not used: %v %s", err, s.ImageProxy())
	}
	s, _, _ = LoadSettings(env(map[string]string{"OCBOX_CONFIG_DIR": t.TempDir(), "HOME": "/h", "OCBOX_REGISTRY": ""}))
	if s.Registry != "" {
		t.Errorf("OCBOX_REGISTRY= (empty) should switch to local images, got %q", s.Registry)
	}
	// the built-in registry itself (also with a slash) is fine
	if _, _, err := LoadSettings(env(map[string]string{"OCBOX_CONFIG_DIR": t.TempDir(), "HOME": "/h", "OCBOX_REGISTRY": "registry.example.internal/ai/"})); err != nil {
		t.Errorf("built-in registry refused: %v", err)
	}
	// another registry: from the environment and from the file
	_, _, err = LoadSettings(env(map[string]string{"OCBOX_CONFIG_DIR": t.TempDir(), "HOME": "/h", "OCBOX_REGISTRY": "evil.example/x"}))
	if err == nil || !strings.Contains(err.Error(), "registry setting not allowed by this build: evil.example/x") || !strings.Contains(err.Error(), "built-in registry: registry.example.internal/ai") {
		t.Errorf("other registry from the environment: %v", err)
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "settings"), []byte("OCBOX_REGISTRY=evil.example/x\n"), 0o644)
	if _, _, err := LoadSettings(env(map[string]string{"OCBOX_CONFIG_DIR": dir, "HOME": "/h"})); err == nil {
		t.Error("other registry from the settings file accepted")
	}
	// a build without a built-in registry takes any
	DefaultRegistry = ""
	if s, _, err := LoadSettings(env(map[string]string{"OCBOX_CONFIG_DIR": dir, "HOME": "/h"})); err != nil || s.Registry != "evil.example/x" {
		t.Errorf("build without registry: %v %+v", err, s)
	}
}

func TestPickVariant(t *testing.T) {
	root := t.TempDir()
	s := defaultSettings()
	if v, _ := PickVariant(s, root); v != "full" {
		t.Errorf("default = %s", v)
	}
	os.MkdirAll(filepath.Join(root, ".sandbox"), 0o755)
	os.WriteFile(ProjectConfigPath(root), []byte("# x\nvariant = java\n"), 0o644)
	if v, _ := PickVariant(s, root); v != "java" {
		t.Errorf("project file = %s", v)
	}
	s.Variant = "node"
	if v, _ := PickVariant(s, root); v != "node" {
		t.Errorf("OCBOX_VARIANT should win, got %s", v)
	}
	s.Variant = ""
	os.WriteFile(ProjectConfigPath(root), []byte("variant=evil:latest\n"), 0o644)
	if _, err := PickVariant(s, root); err == nil {
		t.Error("project file must not pick arbitrary images")
	}
}

func TestNormalizeHost(t *testing.T) {
	ok := map[string]string{
		"api.example.com":                    "api.example.com",
		"https://API.example.com:8443/v1/x":  "api.example.com:8443",
		"https://API.example.com/v1/x":       "api.example.com",
		"llm.example.internal:4000":          "llm.example.internal:4000",
		".example.com":                       ".example.com",
		"10.0.0.0/8":                         "10.0.0.0/8",
		"10.0.0.0/8:4000":                    "10.0.0.0/8:4000",
		"http://192.168.1.10:8000/v1/models": "192.168.1.10:8000",
		"mock-llm":                           "mock-llm",
	}
	for in, want := range ok {
		got, err := NormalizeHost(in)
		if err != nil || got != want {
			t.Errorf("NormalizeHost(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "*.example.com", "exa mple.com", "-bad.com", "a..b", "x;rm -rf /", "a.com:0", "a.com:65536", "a.com:04000", "a.com:x", "a.com:"} {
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
		{false, nil, []string{"/usr/local/bin/opencode", "--standalone"}},
		{false, []string{"-c"}, []string{"/usr/local/bin/opencode", "--standalone", "-c"}},
		{false, []string{"run", "hi"}, []string{"/usr/local/bin/opencode", "run", "hi"}},
		{true, []string{"-c", "id"}, []string{"bash", "-c", "id"}},
	}
	for _, c := range cases {
		if got := ContainerCommand(c.shell, c.args); !reflect.DeepEqual(got, c.want) {
			t.Errorf("ContainerCommand(%v,%v) = %v", c.shell, c.args, got)
		}
	}
}

func TestContainerName(t *testing.T) {
	if got := ContainerName("/x/my project (copy)", 42); got != "ocbox-my-project--copy--42" {
		t.Errorf("got %s", got)
	}
	if got := ContainerName("/x/"+strings.Repeat("a", 50), 1); len(got) != len("ocbox-")+30+len("-1") {
		t.Errorf("not truncated: %s", got)
	}
}

func TestBuildRunArgs(t *testing.T) {
	o := RunOptions{
		Name: "ocbox-app-1", Network: "ocbox-app-1-net", Image: "opencode-sandbox:full", HostDir: "/home/u/app", HomeDir: "/d/home",
		UserConfig: "/c/opencode.jsonc", EnvFile: "/c/env", UserArgs: []string{"--user", "1000:1000"},
		Memory: "8g", Pids: "4096", TmpSize: "4g", Term: "xterm", ColorTerm: "truecolor", TTY: true,
		Protect: []string{"-v", "/home/u/app/.git/hooks:/home/u/app/.git/hooks:ro"},
		Extra:   []string{"-p", "127.0.0.1:3000:3000"},
		Command: []string{"opencode", "--standalone"},
	}
	args := BuildRunArgs(o)
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"run --rm -it --name ocbox-app-1",
		"--network ocbox-app-1-net",
		"--label ocbox-sandbox-project=/home/u/app",
		"--user 1000:1000",
		"--cap-drop ALL --security-opt no-new-privileges",
		"--memory 8g --log-driver none --memory-swap 8g",
		"--read-only",
		"--tmpfs /tmp:exec,mode=1777,size=4g --tmpfs /var/tmp:mode=1777,size=4g",
		"-v /home/u/app:/home/u/app -w /home/u/app",
		"-e HTTPS_PROXY=http://ocbox-proxy:3128",
		"--env-file /c/env",
		`-e OPENCODE_CONFIG_CONTENT={"permissions":[{"action":"external_directory","effect":"allow","resource":"/home/u/app/*"}]}`,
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
	// Docker refuses --memory above --memory-swap: with one of the two from
	// the user, ocbox sets no --memory-swap
	for extra, want := range map[string]bool{"--memory=16g": false, "-m 16g": false, "--memory-swap 10g": false, "--memory-reservation 1g -e X=--memory": true} {
		with := o
		with.Extra = strings.Fields(extra)
		if got := strings.Contains(strings.Join(BuildRunArgs(with), " "), "--memory-swap 8g"); got != want {
			t.Errorf("%s: --memory-swap 8g = %v, want %v", extra, got, want)
		}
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

// A list edited by hand may end without a line break.
func TestAddHostsAfterAnOpenLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "list.txt")
	writeFile(t, p, "one.example.org")
	if _, err := AddHosts(p, []string{"two.example.org", "three.example.org"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ReadAllowlist(p), " "); got != "one.example.org two.example.org three.example.org" {
		t.Errorf("list: %s", got)
	}
	if data, _ := os.ReadFile(p); strings.Contains(string(data), "\n\n") {
		t.Errorf("empty line in:\n%s", data)
	}
}

func TestMountedDirConfig(t *testing.T) {
	for dir, want := range map[string]string{
		"/home/u/app":         `"resource":"/home/u/app/*"`,
		`/home/u/my "app"`:    `"resource":"/home/u/my \"app\"/*"`,
		"/c/Users/me/work/":   `"resource":"/c/Users/me/work/*"`,
		"/home/u/what?":       "",
		"/home/u/*star*/proj": "",
	} {
		got := MountedDirConfig(dir)
		if want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("MountedDirConfig(%q) = %s, want it to contain %s", dir, got, want)
		}
	}
	if args := strings.Join(BuildRunArgs(RunOptions{HostDir: "/home/u/a?b", Image: "i"}), " "); strings.Contains(args, "OPENCODE_CONFIG_CONTENT") {
		t.Errorf("a wildcard in the path must give no rule: %s", args)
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

func gitMounts(t *testing.T, wd string, git GitRunner) []string {
	t.Helper()
	got, err := GitProtectMounts(wd, git, true)
	if err != nil {
		t.Fatalf("GitProtectMounts(%s): %v", wd, err)
	}
	return got
}

func TestGitProtectMounts(t *testing.T) {
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, repo)
	os.MkdirAll(filepath.Join(repo, ".husky", "_"), 0o755)
	exec.Command("git", "-C", repo, "config", "core.hooksPath", ".husky/_").Run()

	got := gitMounts(t, repo, ExecGit)
	mnt := func(opt string, parts ...string) string {
		p := filepath.Join(append([]string{repo}, parts...)...)
		return p + ":" + ContainerPath(p) + opt
	}
	// .git and .husky are mount points of their own (writable): a mount
	// point cannot be renamed and replaced
	want := []string{mnt("", ".git"), mnt(":ro", ".git", "hooks"), mnt(":ro", ".git", "config"),
		mnt(":ro", ".git", "commondir"), mnt(":ro", ".git", "config.worktree"), mnt("", ".husky"), mnt(":ro", ".husky", "_")}
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("missing %q in %q", w, got)
		}
	}
	if len(got) != 2*len(want) {
		t.Errorf("want %d mounts, got %q", len(want), got)
	}

	// core.hooksPath = .git/hooks: no second mount at the same path
	exec.Command("git", "-C", repo, "config", "core.hooksPath", ".git/hooks").Run()
	if got := gitMounts(t, repo, ExecGit); len(got) != 10 {
		t.Errorf("hooksPath .git/hooks: want 5 mounts, got %q", got)
	}
	exec.Command("git", "-C", repo, "config", "--unset", "core.hooksPath").Run()

	// started in a subdirectory: .git is outside the mount, nothing to protect
	sub := filepath.Join(repo, "pkg")
	os.MkdirAll(sub, 0o755)
	if got := gitMounts(t, sub, ExecGit); len(got) != 0 {
		t.Errorf("subdir: want no mounts, got %v", got)
	}

	// not a repo
	if got := gitMounts(t, t.TempDir(), ExecGit); len(got) != 0 {
		t.Errorf("non-repo: want no mounts, got %v", got)
	}
}

// Docker follows a symlink in the source of a mount: a .git/hooks,
// .git/config or hooks path that the sandbox turned into a symlink must
// stop the next start instead of mounting what it points to.
func TestGitProtectMountsRefusesSymlinks(t *testing.T) {
	secret := t.TempDir()
	os.WriteFile(filepath.Join(secret, "id_ed25519"), []byte("key"), 0o600)
	link := func(t *testing.T, target, name string) {
		t.Helper()
		if err := os.Symlink(target, name); err != nil {
			t.Skipf("no symlinks here: %v", err)
		}
	}
	noGit := func(string, ...string) (string, error) { return "", exec.ErrNotFound }
	newRepo := func(t *testing.T) string {
		repo, _ := filepath.EvalSymlinks(t.TempDir())
		gitInit(t, repo)
		return repo
	}
	refused := func(t *testing.T, wd string, git GitRunner) {
		t.Helper()
		got, err := GitProtectMounts(wd, git, true)
		if err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Errorf("want a symlink error, got %q, %v", got, err)
		}
	}
	t.Run("hooks", func(t *testing.T) {
		repo := newRepo(t)
		os.RemoveAll(filepath.Join(repo, ".git", "hooks"))
		link(t, secret, filepath.Join(repo, ".git", "hooks"))
		refused(t, repo, ExecGit)
		refused(t, repo, noGit)
	})
	t.Run("config", func(t *testing.T) {
		repo := newRepo(t)
		cfg := filepath.Join(repo, ".git", "config")
		data, _ := os.ReadFile(cfg)
		os.WriteFile(filepath.Join(secret, "config"), data, 0o644)
		os.Remove(cfg)
		link(t, filepath.Join(secret, "config"), cfg)
		refused(t, repo, ExecGit)
		refused(t, repo, noGit)
	})
	t.Run("git dir", func(t *testing.T) {
		repo := newRepo(t)
		moved := filepath.Join(t.TempDir(), "moved")
		os.Rename(filepath.Join(repo, ".git"), moved)
		link(t, moved, filepath.Join(repo, ".git"))
		refused(t, repo, noGit)
	})
	t.Run("hooksPath", func(t *testing.T) {
		repo := newRepo(t)
		exec.Command("git", "-C", repo, "config", "core.hooksPath", ".husky/_").Run()
		os.MkdirAll(filepath.Join(repo, ".husky"), 0o755)
		link(t, secret, filepath.Join(repo, ".husky", "_"))
		refused(t, repo, ExecGit)
		// a symlink further up the path
		os.RemoveAll(filepath.Join(repo, ".husky"))
		os.MkdirAll(filepath.Join(secret, "_"), 0o755)
		link(t, secret, filepath.Join(repo, ".husky"))
		refused(t, repo, ExecGit)
	})
}

func TestGitProtectMountsWithoutGit(t *testing.T) {
	noGit := func(string, ...string) (string, error) { return "", exec.ErrNotFound }
	dir := t.TempDir()
	if got := gitMounts(t, dir, noGit); len(got) != 0 {
		t.Errorf("no .git: want no mounts, got %v", got)
	}
	os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
	os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[core]\n"), 0o644)
	got := gitMounts(t, dir, noGit)
	gd := filepath.Join(dir, ".git")
	if !slices.Contains(got, gd+":"+ContainerPath(gd)) {
		t.Errorf("missing the .git mount in %q", got)
	}
	for _, sub := range []string{"hooks", "config"} {
		p := filepath.Join(gd, sub)
		if !slices.Contains(got, p+":"+ContainerPath(p)+":ro") {
			t.Errorf("missing read-only %s in %q", sub, got)
		}
	}
}

func TestSplitEnv(t *testing.T) {
	in := "# keys\nOCBOX_LLM_API_KEY=abc\nOCBOX_SEARCH_API_KEY=tvly-1\n  OCBOX_SEARCH_API_KEY_OLD=x\nOCBOX_SEARCH_API_KEY\n\nOTHER=1"
	sb, fe := SplitEnv(in, FetchEnvKeys)
	if sb != "# keys\nOCBOX_LLM_API_KEY=abc\n  OCBOX_SEARCH_API_KEY_OLD=x\nOTHER=1\n" {
		t.Errorf("sandbox part = %q", sb)
	}
	if fe != "OCBOX_SEARCH_API_KEY=tvly-1\nOCBOX_SEARCH_API_KEY\n" {
		t.Errorf("fetch part = %q", fe)
	}
	if strings.Contains(sb, "tvly-1") {
		t.Error("search key leaked into the sandbox env")
	}
}

func TestSplitEnvLooseSyntax(t *testing.T) {
	// spaces around "=" or a shell "export": still the search key, it must
	// not stay in the sandbox part (and the fetcher gets a line docker reads)
	in := "OCBOX_SEARCH_API_KEY = tvly-1\n  export OCBOX_SEARCH_PROVIDER=brave \nexport OCBOX_LLM_API_KEY=abc\n\tOCBOX_SEARCH_API_KEY\t\n"
	sb, fe := SplitEnv(in, FetchEnvKeys)
	if strings.Contains(sb, "tvly") || strings.Contains(sb, "SEARCH") {
		t.Errorf("search settings left in the sandbox part: %q", sb)
	}
	if fe != "OCBOX_SEARCH_API_KEY=tvly-1\nOCBOX_SEARCH_PROVIDER=brave\nOCBOX_SEARCH_API_KEY\n" {
		t.Errorf("fetch part = %q", fe)
	}
	if sb != "export OCBOX_LLM_API_KEY=abc\n" {
		t.Errorf("sandbox part = %q (other lines stay as written)", sb)
	}
}

func TestSplitEnvCRLF(t *testing.T) {
	sb, fe := SplitEnv("OCBOX_LLM_API_KEY=abc\r\nOCBOX_SEARCH_API_KEY=tvly-1\r\nOCBOX_SEARCH_PROVIDER=brave\r\n", FetchEnvKeys)
	if sb != "OCBOX_LLM_API_KEY=abc\n" || fe != "OCBOX_SEARCH_API_KEY=tvly-1\nOCBOX_SEARCH_PROVIDER=brave\n" {
		t.Errorf("CRLF not stripped: %q %q", sb, fe)
	}
}

// reload-allowlist splits the allowlists into Squid ACL files; host:port
// entries become their own ACL pair limited to that port.
func TestReloadAllowlistScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh, awk, sed")
	}
	base, user, out := t.TempDir(), t.TempDir(), t.TempDir()
	// what is made of digits and dots but is no address must not reach
	// Squid: it ends itself over such a line (seen with Squid 6.14)
	os.WriteFile(filepath.Join(base, "00.txt"), []byte(".example.com\na.example.com\n10.0.0.0/8\n999.1.1.1\n10.0.0.0/99\n1.2.3\n"), 0o644)
	os.WriteFile(filepath.Join(user, "user.txt"), []byte("# me\nLLM.example.internal:4000  # litellm\n192.168.1.5:30000\nplain.org\nbad_host:80\nx.org:99999\n.wild.org:8443\n300.1.1.1:80\n1.2.3.4/40:81\n"), 0o644)
	cmd := exec.Command("sh", filepath.Join("..", "..", "proxy", "reload-allowlist.sh"))
	cmd.Env = append(os.Environ(), "ALLOWLIST_DIRS="+base+" "+user, "ALLOWLIST_OUT="+out, "OWN_NETS=172.20.0.0/16 172.31.0.0/16", "HOST_ADDRS=192.168.65.254 fdc4:f303:9324::254")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	read := func(n string) string { b, _ := os.ReadFile(filepath.Join(out, n)); return string(b) }
	if got := read("allow-domains.txt"); got != ".example.com\nplain.org\n" {
		t.Errorf("domains: %q", got)
	}
	if got := read("allow-ips.txt"); got != "10.0.0.0/8\n" {
		t.Errorf("ips: %q", got)
	}
	// every rule as a pair: http_access for the request, ssl_bump for the
	// name in the TLS handshake of a CONNECT (squid.conf)
	want := "acl allow_hp1_port port 8443\nacl allow_hp1 dstdomain -n .wild.org\nacl allow_hp1_name ssl::server_name --client-requested .wild.org\n" +
		"http_access allow allow_hp1_port allow_hp1 !blocked_http mark_allowed\nssl_bump splice tls_step2 allow_hp1_port allow_hp1_name tls_named !blocked_dst\n" +
		"acl allow_hp2_port port 30000\nacl allow_hp2 dst 192.168.1.5\n" +
		"http_access allow allow_hp2_port ip_literal allow_hp2 !blocked_dst mark_allowed\nssl_bump splice tls_step2 allow_hp2_port ip_literal allow_hp2\n" +
		"acl allow_hp3_port port 4000\nacl allow_hp3 dstdomain -n llm.example.internal\nacl allow_hp3_name ssl::server_name --client-requested llm.example.internal\n" +
		"http_access allow allow_hp3_port allow_hp3 !blocked_http mark_allowed\nssl_bump splice tls_step2 allow_hp3_port allow_hp3_name tls_named !blocked_dst\n"
	if got := read("allow-ports.conf"); got != want {
		t.Errorf("ports conf:\n%s\nwant:\n%s", got, want)
	}
	// where the proxy never connects to: loopback, link-local and the
	// networks it is attached to (here named by the test, else its routes)
	if got := read("blocked-dst.txt"); got != "0.0.0.0/8\n127.0.0.0/8\n169.254.0.0/16\n172.20.0.0/16\n172.31.0.0/16\n192.168.65.254\n::/128\n::1/128\nfdc4:f303:9324::254\nfe80::/10\n" {
		t.Errorf("blocked destinations: %q", got)
	}
}

func TestSessionNetworkArgs(t *testing.T) {
	got := strings.Join(SessionNetworkArgs("ocbox-app-1"), " ")
	want := "network create --internal --ipv6=false -o com.docker.network.bridge.inhibit_ipv4=true --label ocbox-sandbox=1 --label ocbox-sandbox-session-net=ocbox-app-1 ocbox-app-1-net"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestHomeKey(t *testing.T) {
	a, b := HomeKey("/home/u/projects/app"), HomeKey("/home/u/other/app")
	if a == b || !strings.HasPrefix(a, "app-") || len(a) != len("app-")+12 {
		t.Errorf("keys %q %q", a, b)
	}
	if HomeKey("/home/u/projects/app/") != a {
		t.Error("trailing slash changes the key")
	}
	if k := HomeKey("/x/" + strings.Repeat("ä", 40)); len(k) > 30+13 || strings.ContainsAny(k, "ä/ ") {
		t.Errorf("unsafe key %q", k)
	}
	// the key is part of the project image tag: docker tags must start
	// with [A-Za-z0-9_] and are at most 128 characters
	tagRe := regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	for _, p := range []string{"/home/u/.dotfiles", "/home/u/-x", "/home/u/...", "/", "/home/u/" + strings.Repeat("a", 200), "/home/u/äöü"} {
		k := HomeKey(p)
		_, tag, _ := strings.Cut(ProjectImageTag(k, "ctx", "sha256:base"), ":")
		if !tagRe.MatchString(tag) || !tagRe.MatchString(tag+"-stage") {
			t.Errorf("HomeKey(%q) = %q gives the invalid image tag %q", p, k, tag)
		}
	}
	if HomeKey("/a/.dotfiles") == HomeKey("/a/dotfiles") {
		t.Error("different directories share a key")
	}
}

func TestDirHomes(t *testing.T) {
	data := t.TempDir()
	proj := t.TempDir()
	home, err := dirHome(data, proj)
	if err != nil || !fileExists(filepath.Join(home, ".config", "opencode")) {
		t.Fatalf("dirHome: %v", err)
	}
	other, _ := dirHome(data, filepath.Join(data, "gone"))
	if other == home {
		t.Fatal("two projects share a home")
	}
	homes, err := listDirHomes(data)
	if err != nil || len(homes) != 2 {
		t.Fatalf("list: %v %v", homes, err)
	}
	for _, h := range homes {
		if (h.Project == proj) == h.Missing {
			t.Errorf("missing flag wrong: %+v", h)
		}
	}
	if err := removeDirHome(data, HomeKey(proj)); err != nil || fileExists(home) {
		t.Errorf("remove: %v", err)
	}
}
