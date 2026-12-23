package oc

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestSplitArgs(t *testing.T) {
	for in, want := range map[string][]string{
		`-p 127.0.0.1:3000:3000 -e FOO=bar`: {"-p", "127.0.0.1:3000:3000", "-e", "FOO=bar"},
		`-e "FOO=a b"  -e 'BAR=c "d"'`:      {"-e", "FOO=a b", "-e", `BAR=c "d"`},
		`-e FOO="a b" -e EMPTY=""`:          {"-e", "FOO=a b", "-e", "EMPTY="},
		`-v C:\data:/data ""`:               {"-v", `C:\data:/data`, ""},
		"  ":                                nil,
	} {
		if got := SplitArgs(in); !slices.Equal(got, want) {
			t.Errorf("SplitArgs(%q) = %q, want %q", in, got, want)
		}
	}
}

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

// account sets what the user account gives without the environment
// (accountEnv), so that a test does not depend on who runs it.
func account(t *testing.T, vars map[string]string) {
	t.Helper()
	old := accountEnv
	accountEnv = func(func(string) (string, bool)) func(string) (string, bool) { return env(vars) }
	t.Cleanup(func() { accountEnv = old })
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
	data := filepath.Join(t.TempDir(), "d")
	s, _, err := LoadSettings(env(map[string]string{"OCBOX_CONFIG_DIR": dir, "OCBOX_DATA_DIR": data, "OCBOX_MEMORY": "16g", "HOME": "/h"}))
	if err != nil {
		t.Fatal(err)
	}
	if s.DefaultVariant != "java" || s.Memory != "16g" || s.Registry != "reg.example/x" || s.DataDir != data || !s.Fetch {
		t.Errorf("unexpected settings: %+v", s)
	}
	if got := s.ImageMain("full"); got != "reg.example/x/opencode-sandbox:full" {
		t.Errorf("ImageMain = %s", got)
	}
}

// A folder of ocbox that the environment gives as a relative path counts
// from the folder ocbox is started in. The settings have its full path, so
// that a start sees that the start folder holds ocbox's own files.
func TestLoadSettingsMakesItsFoldersAbsolute(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := LoadSettings(env(map[string]string{homeVar: "/h", "OCBOX_CONFIG_DIR": filepath.Join("own", "config"), "OCBOX_DATA_DIR": "data"}))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(wd, "own", "config"); s.ConfigDir != want {
		t.Errorf("config folder %q, want %q", s.ConfigDir, want)
	}
	if want := filepath.Join(wd, "data"); s.DataDir != want {
		t.Errorf("data folder %q, want %q", s.DataDir, want)
	}
	if err := checkOwnDirs(wd, s.ConfigDir, s.DataDir); err == nil {
		t.Error("a start in the folder that holds them is not refused")
	}
}

// When the environment moves the data folder, the settings keep the one of
// the user account: what the user confirmed at a start is recorded there
// (seenDir), not in a folder that came with the environment.
func TestLoadSettingsKeepsTheDataFolderOfTheAccount(t *testing.T) {
	home := t.TempDir()
	account(t, map[string]string{homeVar: home, "APPDATA": filepath.Join(home, "roaming"), "LOCALAPPDATA": filepath.Join(home, "local")})
	load := func(vars map[string]string) *Settings {
		t.Helper()
		vars[homeVar] = home
		s, _, err := LoadSettings(env(vars))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	own := load(map[string]string{})
	if own.AccountDataDir != "" {
		t.Errorf("nothing moved, but the account has another data folder: %q", own.AccountDataDir)
	}
	moved := load(map[string]string{"OCBOX_DATA_DIR": filepath.Join(home, "elsewhere")})
	if moved.AccountDataDir != own.DataDir {
		t.Errorf("data folder of the account %q, want %q", moved.AccountDataDir, own.DataDir)
	}
	a := &App{S: moved}
	if want := filepath.Join(own.DataDir, "warnings-seen"); a.seenDir() != want {
		t.Errorf("confirmed warnings in %q, want %q", a.seenDir(), want)
	}
	if err := checkOwnDirs(own.DataDir, moved.ConfigDir, moved.DataDir, moved.AccountDataDir); err == nil {
		t.Error("a start in the data folder of the account is not refused")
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
		t.Errorf("--variant and OCBOX_VARIANT should win, got %s", v)
	}
	s.Variant = ""
	os.WriteFile(ProjectConfigPath(root), []byte("variant=evil:latest\n"), 0o644)
	if _, err := PickVariant(s, root); err == nil {
		t.Error("project file must not pick arbitrary images")
	}
}

// settingsNotInTemplate are the settings config/settings.example leaves out
// on purpose, with the reason.
var settingsNotInTemplate = map[string]string{
	"OCBOX_REPO":    "ocbox setup writes it when it runs from a checkout",
	"OCBOX_VARIANT": "read from the environment only (envOnly)",
}

// A setting is declared once (settings), but described in two more files
// nothing else ties to the table: the template ocbox setup writes and the
// user documentation.
func TestSettingsAreDocumented(t *testing.T) {
	read := func(parts ...string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, parts...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	template := read("config", "settings.example")
	docs := read("docs", "reference", "configuration.md")
	source := read("internal", "oc", "settings.go")

	// KEY=value lines of the template, commented out or not
	line := regexp.MustCompile(`(?m)^#?(OCBOX_[A-Z_]+)=(.*)$`)
	inTemplate := map[string]string{}
	for _, m := range line.FindAllStringSubmatch(template, -1) {
		if _, twice := inTemplate[m[1]]; twice {
			t.Errorf("config/settings.example sets %s twice", m[1])
		}
		inTemplate[m[1]] = m[2]
	}

	known := map[string]bool{}
	for _, st := range settings {
		if known[st.key] {
			t.Errorf("%s is in the settings table twice", st.key)
		}
		known[st.key] = true
		value, ok := inTemplate[st.key]
		switch reason := settingsNotInTemplate[st.key]; {
		case ok && reason != "":
			t.Errorf("%s is in config/settings.example and in settingsNotInTemplate", st.key)
		case !ok && reason == "":
			t.Errorf("%s is not in config/settings.example (a commented line with its default and what it does)", st.key)
		case ok && st.def != "" && value != st.def:
			t.Errorf("config/settings.example shows %s=%s, the default is %s", st.key, value, st.def)
		}
		if !regexp.MustCompile(`\b` + st.key + `\b`).MatchString(docs) {
			t.Errorf("%s is not in docs/reference/configuration.md", st.key)
		}
		// the field in Settings names its key in the comment
		if !regexp.MustCompile(`// ` + st.key + `\b`).MatchString(source) {
			t.Errorf("no field of Settings names %s in its comment", st.key)
		}
	}
	for key := range inTemplate {
		if !known[key] {
			t.Errorf("config/settings.example sets %s, which is no setting", key)
		}
	}
	for key := range settingsNotInTemplate {
		if !known[key] {
			t.Errorf("settingsNotInTemplate names %s, which is no setting", key)
		}
	}
	// the template is what a new installation runs with: it changes no default
	values, _, err := ParseSettings(strings.NewReader(template))
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range settings {
		if v, ok := values[st.key]; ok && v != st.def {
			t.Errorf("config/settings.example sets %s=%s, not the default %q", st.key, v, st.def)
		}
	}
}

// OCBOX_VARIANT overrules the variant a project names. From the settings
// file it would do that at every start, for every project.
func TestVariantForOneStartComesFromTheEnvironmentOnly(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings"), []byte("OCBOX_VARIANT=node\nOCBOX_DEFAULT_VARIANT=java\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"OCBOX_CONFIG_DIR": dir, "OCBOX_DATA_DIR": t.TempDir()}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }

	s, warnings, err := LoadSettings(lookup)
	if err != nil {
		t.Fatal(err)
	}
	if s.Variant != "" || s.DefaultVariant != "java" {
		t.Errorf("from the file: Variant %q, DefaultVariant %q, want none and java", s.Variant, s.DefaultVariant)
	}
	want := "setting for one start ignored: only the environment sets it\n  OCBOX_VARIANT\n  in " +
		filepath.Join(dir, "settings") + "\n  do: the variant of the projects that name none: OCBOX_DEFAULT_VARIANT"
	if len(warnings) != 1 || warnings[0] != want {
		t.Errorf("warnings = %q\nwant        %q", warnings, want)
	}

	env["OCBOX_VARIANT"] = "base"
	if s, _, err = LoadSettings(lookup); err != nil || s.Variant != "base" {
		t.Errorf("from the environment: Variant %q, %v", s.Variant, err)
	}
}

// .sandbox/config comes with the project, also with one from elsewhere. It
// is read only as a regular file of a size a settings file can have:
// through a symlink ocbox would read a file outside the project.
func TestPickVariantReadsOnlyARegularFile(t *testing.T) {
	s := &Settings{DefaultVariant: "base"}
	root := t.TempDir()
	config := ProjectConfigPath(root)
	if v, err := PickVariant(s, root); err != nil || v != "base" {
		t.Errorf("without the file: %q, %v", v, err)
	}
	writeFile(t, config, "variant=java\n")
	if v, err := PickVariant(s, root); err != nil || v != "java" {
		t.Errorf("a regular file: %q, %v", v, err)
	}
	if err := os.Truncate(config, maxProjectSetting+1); err != nil {
		t.Fatal(err)
	}
	if _, err := PickVariant(s, root); err == nil || !strings.Contains(err.Error(), "file too large for ocbox to check\n  "+config+"\n  it has more than 256 KiB\n") {
		t.Errorf("a file above the limit: want the refusal with the file, got %v", err)
	}
	// a folder of that name belongs to the build context
	os.Remove(config)
	writeFile(t, filepath.Join(config, "app.conf"), "variant=java\n")
	if v, err := PickVariant(s, root); err != nil || v != "base" {
		t.Errorf("a folder: %q, %v, want it to count as no settings file", v, err)
	}
	if runtime.GOOS == "windows" {
		return // symlinks need privileges there
	}
	os.RemoveAll(config)
	elsewhere := filepath.Join(t.TempDir(), "config")
	writeFile(t, elsewhere, "variant=java\n")
	if err := os.Symlink(elsewhere, config); err != nil {
		t.Fatal(err)
	}
	if v, err := PickVariant(s, root); err == nil || !strings.Contains(err.Error(), "only regular files are allowed here (no symlinks)\n  "+config) {
		t.Errorf("a symlink: want the refusal with the path, got %q, %v", v, err)
	}
	// OCBOX_VARIANT decides without the file
	if v, err := PickVariant(&Settings{DefaultVariant: "base", Variant: "node"}, root); err != nil || v != "node" {
		t.Errorf("with the variant set: %q, %v", v, err)
	}
}
