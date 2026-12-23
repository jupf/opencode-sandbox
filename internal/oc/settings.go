package oc

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Settings is the effective configuration of the wrapper: defaults, then the
// settings file (~/.config/opencode-sandbox/settings), then OCBOX_* environment
// variables (the environment wins, except for a fileOnly setting).
type Settings struct {
	ConfigDir string // OCBOX_CONFIG_DIR (env only)
	DataDir   string // OCBOX_DATA_DIR (env only)
	Repo      string // OCBOX_REPO (settings file only): repo checkout for `ocbox build`

	// AccountDataDir is set when the environment moves the data folder: the
	// one that the user account alone gives. What a start must not find in
	// a folder of the environment's choice is kept there (seenDir).
	AccountDataDir string

	Registry       string // OCBOX_REGISTRY, e.g. registry.example.internal/ai-tools
	Variant        string // OCBOX_VARIANT (environment only) or --variant: this start runs the variant, whatever the project names
	DefaultVariant string // OCBOX_DEFAULT_VARIANT
	Memory         string // OCBOX_MEMORY
	CPUs           string // OCBOX_CPUS
	Pids           string // OCBOX_PIDS
	TmpSize        string // OCBOX_TMP_SIZE
	// OCBOX_NETWORK_POOL: address range of the docker networks, instead of the
	// one the images name; "docker" = Docker picks (see netpool.go)
	NetworkPool string
	DockerArgs  []string // OCBOX_DOCKER_ARGS: extra arguments of docker run for the sandbox
	Fetch       bool     // OCBOX_FETCH (default 1): start the research fetcher
	// OCBOX_DIALOG_POSITION (default 1): with xdotool, run the approval dialog
	// via X11 and reopen it at its last position (0 = Wayland, no position)
	DialogPosition bool
	// OCBOX_DIALOG_KEYBOARD (default 0): the approval dialog can be answered
	// by keyboard, Enter = Deny. Off: mouse only (see dialogKeyboard)
	DialogKeyboard bool
	// OCBOX_DIALOG_BELL (default 1): a web request that has waited 30 seconds
	// for an answer rings the terminal bell of its session once
	DialogBell bool
	// OCBOX_GIT_SCAN (default 1): protect and watch all git repositories below
	// the project directory, not only its own .git (see gitscan.go)
	GitScan bool
	// OCBOX_EDITOR_READONLY (default 0): mount the editor folders of the
	// project (.vscode, .idea) read-only, see editor.go
	EditorReadOnly bool
	// OCBOX_CASE_SENSITIVE (default 1): on a drive that ignores letter case
	// (NTFS), make the folders with protected names case-sensitive, so that
	// .GIT/config is not a way past the mounts (see caseguard.go)
	CaseSensitive bool
	// OCBOX_GITCONFIG: what the sandbox gets of the host's git config (system and global):
	// "safe" (default: identity, line endings and other harmless settings,
	// see safeGitKeys), "full" (all of it) or "none"
	GitConfig string
	// OCBOX_UPDATE_CHECK (default 1): at a session start ask the registry at
	// most once a day for newer images and offer to pull (see update.go)
	UpdateCheck bool
	// OCBOX_FETCH_SEARCH_RESULTS (default 1): the pages an approved search
	// returned are read without another question. 0 = every fetch asks.
	// The fetcher reads it when it starts (ocbox down, ocbox up).
	FetchSearchResults bool

	// FromEnv names the settings that protect the host (the guards in settings) and
	// that the environment sets to something else than the settings file
	// or the default, as "OCBOX_GIT_SCAN=0", and the folders of ocbox
	// (OCBOX_CONFIG_DIR, OCBOX_DATA_DIR) when the environment moves them. A session start shows them: a
	// variable can come from a file of the project (the terminal settings
	// of an editor), and it wins over the settings file without a word.
	FromEnv []string
}

// setting is one key of the settings file and of the environment. The
// table below is the only place a setting is declared: its key, its default,
// how its value is read, and whether it guards the host. The field it sets
// is in Settings; config/settings.example and docs/reference/configuration.md
// describe it (TestSettingsAreDocumented).
type setting struct {
	key string
	// def is the default, written like a value in the file ("": the zero
	// value of the field)
	def string
	set func(*Settings, string)
	// guard gives the value as text when the setting decides what protects
	// the host or which images run, nil otherwise. A session start names
	// such a setting when the environment sets it to something else than
	// the settings file or the default (Settings.FromEnv).
	guard func(*Settings) string
	// envOnly is set for a key that holds for one start and is therefore
	// read from the environment only. In the settings file it would hold
	// for every start without a word; the text says what the file has for
	// that instead.
	envOnly string
	// fileOnly is set for a key the environment must not decide, not even
	// with a warning at a session start: it holds for a command that starts
	// none. The text says how the file gets the key.
	fileOnly string
}

// yes reads a switch that is on by default, onlyYes one that is off.
func yes(v string) bool     { return v != "0" && v != "false" }
func onlyYes(v string) bool { return v == "1" || v == "true" }

// settings are the keys accepted in the settings file and environment. The
// order of the guards is the order a session start names them in.
var settings = []setting{
	{key: "OCBOX_DOCKER_ARGS", set: func(s *Settings, v string) { s.DockerArgs = SplitArgs(v) },
		guard: func(s *Settings) string { return strings.Join(s.DockerArgs, " ") }},
	{key: "OCBOX_GIT_SCAN", def: "1", set: func(s *Settings, v string) { s.GitScan = yes(v) },
		guard: func(s *Settings) string { return fmt.Sprint(s.GitScan) }},
	{key: "OCBOX_CASE_SENSITIVE", def: "1", set: func(s *Settings, v string) { s.CaseSensitive = yes(v) },
		guard: func(s *Settings) string { return fmt.Sprint(s.CaseSensitive) }},
	{key: "OCBOX_EDITOR_READONLY", set: func(s *Settings, v string) { s.EditorReadOnly = onlyYes(v) },
		guard: func(s *Settings) string { return fmt.Sprint(s.EditorReadOnly) }},
	{key: "OCBOX_GITCONFIG", def: "safe", set: func(s *Settings, v string) { s.GitConfig = strings.ToLower(strings.TrimSpace(v)) },
		guard: func(s *Settings) string { return s.GitConfig }},
	{key: "OCBOX_DIALOG_KEYBOARD", set: func(s *Settings, v string) { s.DialogKeyboard = onlyYes(v) },
		guard: func(s *Settings) string { return fmt.Sprint(s.DialogKeyboard) }},
	{key: "OCBOX_FETCH_SEARCH_RESULTS", def: "1", set: func(s *Settings, v string) { s.FetchSearchResults = yes(v) },
		guard: func(s *Settings) string { return fmt.Sprint(s.FetchSearchResults) }},
	// the default of OCBOX_REGISTRY is built in (DefaultRegistry), see defaultSettings
	{key: "OCBOX_REGISTRY", set: func(s *Settings, v string) { s.Registry = strings.TrimSuffix(v, "/") },
		guard: func(s *Settings) string { return s.Registry }},
	{key: "OCBOX_REPO", set: func(s *Settings, v string) { s.Repo = v },
		fileOnly: "run install.sh or install.cmd in the checkout: ocbox setup writes it"},

	{key: "OCBOX_VARIANT", set: func(s *Settings, v string) { s.Variant = v },
		envOnly: "the variant of the projects that name none: OCBOX_DEFAULT_VARIANT"},
	{key: "OCBOX_DEFAULT_VARIANT", def: "full", set: func(s *Settings, v string) { s.DefaultVariant = v }},
	{key: "OCBOX_MEMORY", def: "8g", set: func(s *Settings, v string) { s.Memory = v }},
	{key: "OCBOX_CPUS", set: func(s *Settings, v string) { s.CPUs = v }},
	{key: "OCBOX_PIDS", def: "4096", set: func(s *Settings, v string) { s.Pids = v }},
	{key: "OCBOX_TMP_SIZE", def: "4g", set: func(s *Settings, v string) { s.TmpSize = v }},
	{key: "OCBOX_NETWORK_POOL", set: func(s *Settings, v string) { s.NetworkPool = strings.ToLower(strings.TrimSpace(v)) }},
	{key: "OCBOX_FETCH", def: "1", set: func(s *Settings, v string) { s.Fetch = yes(v) }},
	{key: "OCBOX_DIALOG_POSITION", def: "1", set: func(s *Settings, v string) { s.DialogPosition = yes(v) }},
	{key: "OCBOX_DIALOG_BELL", def: "1", set: func(s *Settings, v string) { s.DialogBell = yes(v) }},
	{key: "OCBOX_UPDATE_CHECK", def: "1", set: func(s *Settings, v string) { s.UpdateCheck = yes(v) }},
}

// settingKeys are the settings by key.
var settingKeys = func() map[string]func(*Settings, string) {
	m := map[string]func(*Settings, string){}
	for _, st := range settings {
		m[st.key] = st.set
	}
	return m
}()

func defaultSettings() *Settings {
	s := &Settings{}
	for _, st := range settings {
		if st.def != "" {
			st.set(s, st.def)
		}
	}
	s.Registry = strings.TrimSuffix(DefaultRegistry, "/")
	return s
}

// ParseSettings reads KEY=value lines. It accepts the format of the former
// bash-sourced settings file (comments, `export`, quoted values) but never
// executes anything. Unknown or malformed lines produce warnings.
func ParseSettings(r io.Reader) (map[string]string, []*Message, error) {
	values, warnings, err := parseKV(r, func(k string) bool { _, ok := settingKeys[k]; return ok }, "setting")
	for _, st := range settings {
		if _, ok := values[st.key]; ok && st.envOnly != "" {
			delete(values, st.key)
			warnings = append(warnings, note("setting for one start ignored: only the environment sets it").
				at(st.key).do("%s", st.envOnly))
		}
	}
	return values, warnings, err
}

// parseKV reads KEY=value lines (comments, `export`, quotes) without
// executing anything; keys that known rejects produce warnings. A warning
// says where with the number of the line, the caller adds the file.
func parseKV(r io.Reader, known func(string) bool, what string) (map[string]string, []*Message, error) {
	values := map[string]string{}
	var warnings []*Message
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, val, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			warnings = append(warnings, note("line ignored: it is not KEY=value").at(fmt.Sprintf("line %d", n)))
			continue
		}
		if !known(key) {
			warnings = append(warnings, note("unknown %s ignored: %s", what, visible(key)).at(fmt.Sprintf("line %d", n)))
			continue
		}
		values[key] = unquote(strings.TrimSpace(val))
	}
	return values, warnings, sc.Err()
}

// SplitArgs splits a command line at spaces; single and double quotes
// group (-e "FOO=a b"). Nothing else is special: no escapes (a backslash is
// part of a Windows path), nothing is expanded.
func SplitArgs(v string) []string {
	var args []string
	var cur strings.Builder
	have := false
	var quote rune
	for _, r := range v {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, have = r, true
		case r == ' ' || r == '\t':
			if have {
				args = append(args, cur.String())
				cur.Reset()
				have = false
			}
		default:
			cur.WriteRune(r)
			have = true
		}
	}
	if have {
		args = append(args, cur.String())
	}
	return args
}

func unquote(v string) string {
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') {
		if end := strings.IndexByte(v[1:], v[0]); end >= 0 {
			return v[1 : end+1]
		}
	}
	// unquoted: a " #" starts a trailing comment, like in the shell
	if i := strings.Index(v, " #"); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

// LoadSettings builds the effective settings. lookup is os.LookupEnv in
// production and a map in tests.
func LoadSettings(lookup func(string) (string, bool)) (*Settings, []string, error) {
	s := defaultSettings()
	s.ConfigDir = absolute(envOr(lookup, "OCBOX_CONFIG_DIR", defaultConfigDir(lookup)))
	s.DataDir = absolute(envOr(lookup, "OCBOX_DATA_DIR", defaultDataDir(lookup)))

	var warnings []string
	f, err := os.Open(filepath.Join(s.ConfigDir, "settings"))
	switch {
	case err == nil:
		values, w, perr := ParseSettings(f)
		f.Close()
		if perr != nil {
			return nil, nil, fmt.Errorf("reading settings: %w", perr)
		}
		for _, m := range w {
			warnings = append(warnings, m.at("in "+filepath.Join(s.ConfigDir, "settings")).text())
		}
		keys := make([]string, 0, len(values))
		for k := range values {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			settingKeys[k](s, values[k])
		}
	case !os.IsNotExist(err):
		return nil, nil, err
	}

	fromFile := *s
	for _, st := range settings {
		v, ok := lookup(st.key)
		if !ok {
			continue
		}
		if st.fileOnly != "" {
			warnings = append(warnings, note("environment variable ignored: only the settings file sets it").
				at(st.key+"="+visible(v)).do("%s", st.fileOnly).text())
			continue
		}
		st.set(s, v)
	}
	// The folders themselves: the settings file, the allowlists, the keys
	// and the forwarded ports are read from there, and the home folder
	// decides which places a start refuses and whose git configuration a
	// session gets. A folder that is not where the user account alone has
	// it is named with the variable that moves it: the first of its
	// variables that is set, or the last one, which is then missing.
	account := accountEnv(lookup)
	home, _ := lookup(homeVar)
	atHome, _ := account(homeVar)
	accountData := defaultDataDir(account)
	for _, dir := range []struct {
		is, account string
		vars        []string
	}{
		{home, atHome, []string{homeVar}},
		{s.ConfigDir, absolute(defaultConfigDir(account)), append([]string{"OCBOX_CONFIG_DIR"}, configDirVars...)},
		{s.DataDir, absolute(accountData), append([]string{"OCBOX_DATA_DIR"}, dataDirVars...)},
	} {
		if samePath(filepath.Clean(dir.is), filepath.Clean(dir.account)) {
			continue
		}
		name, value := dir.vars[len(dir.vars)-1], ""
		for _, key := range dir.vars {
			if v, ok := lookup(key); ok && v != "" {
				name, value = key, v
				break
			}
		}
		if moved := name + "=" + value; !slices.Contains(s.FromEnv, moved) {
			s.FromEnv = append(s.FromEnv, moved)
		}
	}
	// An account without a home folder has no data folder of its own: its
	// path would count from the start folder.
	if filepath.IsAbs(accountData) && !samePath(filepath.Clean(s.DataDir), filepath.Clean(accountData)) {
		s.AccountDataDir = filepath.Clean(accountData)
	}
	for _, g := range settings {
		if g.guard == nil {
			continue
		}
		if v, ok := lookup(g.key); ok && g.guard(s) != g.guard(&fromFile) {
			s.FromEnv = append(s.FromEnv, g.key+"="+v)
		}
	}
	if err := checkRegistry(s.Registry); err != nil {
		return nil, nil, err
	}
	return s, warnings, nil
}

func envOr(lookup func(string) (string, bool), key, def string) string {
	if v, ok := lookup(key); ok && v != "" {
		return v
	}
	return def
}

// absolute gives the full path of a folder of ocbox. The environment can
// name a relative one, which counts from the start folder: only with the
// full path a start sees that the start folder holds ocbox's own files
// (checkOwnDirs).
func absolute(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

// Image names -----------------------------------------------------------------

// Variants are the build targets of image/Dockerfile.
var Variants = []string{"base", "node", "java", "dotnet", "full", "browser"}

func validVariant(v string) bool {
	for _, x := range Variants {
		if x == v {
			return true
		}
	}
	return false
}

func (s *Settings) registryPrefix() string {
	if s.Registry == "" {
		return ""
	}
	return s.Registry + "/"
}

// checkRegistry: a build with a registry built in pulls only from that one.
// The images are what isolates a session (the proxy enforces the allowlist,
// the LLM gateway holds the key), so a setting must not swap them for images
// from somewhere else. Empty stays possible: images that are on this computer
// already, built (ocbox build) or loaded (docker load).
func checkRegistry(registry string) error {
	builtIn := strings.TrimSuffix(DefaultRegistry, "/")
	if builtIn == "" || registry == "" || registry == builtIn {
		return nil
	}
	return note("registry setting not allowed by this build: %s", visible(registry)).
		at("built-in registry: " + builtIn).
		do("remove OCBOX_REGISTRY, or set it empty for the images on this computer")
}

// releaseVersion matches the version of a release build (a git tag such as
// v1.4.0, built exactly at that tag).
var releaseVersion = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

// imageTag is the tag of the images that belong to this build of ocbox:
// ImageTag when set at build time, the version of a release build, else
// empty (floating tags: the newest images, for builds from a checkout).
func imageTag() string {
	if ImageTag != "" {
		return ImageTag
	}
	if releaseVersion.MatchString(Version) {
		return Version
	}
	return ""
}

// ImageMain is the sandbox image of a variant: reg/opencode-sandbox:v1.4.0-full
// for a release build, reg/opencode-sandbox:full otherwise.
func (s *Settings) ImageMain(variant string) string {
	tag := variant
	if t := imageTag(); t != "" {
		tag = t + "-" + variant
	}
	return s.registryPrefix() + "opencode-sandbox:" + tag
}

// sideTag is the tag of proxy, fetcher and LLM gateway.
func sideTag() string {
	if t := imageTag(); t != "" {
		return t
	}
	return "latest"
}

func (s *Settings) ImageProxy() string {
	return s.registryPrefix() + "opencode-sandbox-proxy:" + sideTag()
}
func (s *Settings) ImageFetch() string {
	return s.registryPrefix() + "opencode-sandbox-fetch:" + sideTag()
}
func (s *Settings) ImageLLM() string { return s.registryPrefix() + "opencode-sandbox-llm:" + sideTag() }

// PickVariant: OCBOX_VARIANT, else the project's .sandbox/config file
// ("variant=java"), else the default. The project file can only pick one of
// the known variants.
func PickVariant(s *Settings, projectRoot string) (string, error) {
	v := s.Variant
	if v == "" && projectRoot != "" {
		if err := checkProjectDir(projectRoot); err != nil {
			return "", err
		}
		data, err := readProjectSetting(ProjectConfigPath(projectRoot))
		if err != nil {
			return "", err
		}
		v = configVariant(data)
	}
	return checkedVariant(s, v)
}

// configVariant is the variant a project config names ("" = none).
func configVariant(data []byte) string {
	for _, line := range strings.Split(string(data), "\n") {
		key, val, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && strings.TrimSpace(key) == "variant" {
			return unquote(strings.TrimSpace(val))
		}
	}
	return ""
}

// checkedVariant is v, or the default variant for "", if it is known.
func checkedVariant(s *Settings, v string) (string, error) {
	if v == "" {
		v = s.DefaultVariant
	}
	if !validVariant(v) {
		return "", fmt.Errorf("unknown variant %q (one of: %s)", v, strings.Join(Variants, " "))
	}
	return v, nil
}

var modelKey = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// ModelsFile is the git-ignored models file of the image build (OpenCode
// "models" map of the selfhosted provider, JSONC); ModelsExample its template.
const (
	ModelsFile    = "image/opencode/models.jsonc"
	ModelsExample = "image/opencode/models.example.jsonc"
)

// ModelKeys parses a models file (JSONC: an object of model objects) and
// returns its keys in file order. It checks what OpenCode cannot tell us
// before a long image build: valid JSON, each entry an object with a
// modelID, keys usable as selfhosted/<key>.
func ModelKeys(data []byte) ([]string, error) {
	data = StripJSONC(data)
	if !json.Valid(data) {
		var v any
		err := json.Unmarshal(data, &v)
		var se *json.SyntaxError
		if errors.As(err, &se) {
			line := 1 + bytes.Count(data[:se.Offset], []byte("\n"))
			return nil, fmt.Errorf("line %d: %v (comments are fine, trailing commas are not)", line, err)
		}
		return nil, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, errors.New("must be an object of models: { \"key\": { \"modelID\": ... } }")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if _, err := dec.Token(); err != nil { // {
		return nil, err
	}
	var keys []string
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		k := t.(string)
		var e struct {
			ModelID string `json:"modelID"`
		}
		if err := dec.Decode(&e); err != nil {
			return nil, fmt.Errorf("model %q: must be an object", k)
		}
		if !modelKey.MatchString(k) {
			return nil, fmt.Errorf("model key %q: only letters, digits, . _ -", k)
		}
		if e.ModelID == "" {
			return nil, fmt.Errorf("model %q: modelID missing (what the server lists under /v1/models)", k)
		}
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return nil, errors.New("no models")
	}
	return keys, nil
}

// StripJSONC blanks // and /* */ comments outside strings (newlines are
// kept, so JSON error offsets still give the right line).
func StripJSONC(data []byte) []byte {
	out := make([]byte, len(data))
	copy(out, data)
	inStr, esc := false, false
	for i := 0; i < len(out); i++ {
		c := out[i]
		switch {
		case inStr:
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
		case c == '"':
			inStr = true
		case c == '/' && i+1 < len(out) && out[i+1] == '/':
			for ; i < len(out) && out[i] != '\n'; i++ {
				out[i] = ' '
			}
		case c == '/' && i+1 < len(out) && out[i+1] == '*':
			end := bytes.Index(out[i+2:], []byte("*/"))
			stop := len(out)
			if end >= 0 {
				stop = i + 2 + end + 2
			}
			for ; i < stop; i++ {
				if out[i] != '\n' {
					out[i] = ' '
				}
			}
			i--
		}
	}
	return out
}

// BuildConfKeys are the build arguments of the sandbox image that build.conf
// (repo root, git-ignored; template build.conf.example) can set. They end
// up in the managed OpenCode config. CI passes the same names as variables.
var BuildConfKeys = []string{"LLM_API", "LLM_BASE_URL", "LLM_PROVIDER_NAME", "LLM_DEFAULT_MODEL"}

// GatewayConfKeys are the keys of build.conf that go into the image of the
// LLM gateway, not into the sandbox images: the server it forwards to,
// whether it forwards requests that make the server act itself, and whether
// it forwards only what is on its lists (llm/body.go). NETWORK_POOL is for
// ocbox, which reads it from there (netpool.go).
var GatewayConfKeys = []string{"LLM_BASE_URL", "LLM_SERVER_TOOLS", "LLM_STRICT", "NETWORK_POOL"}

// LoadBuildConf reads <repo>/build.conf. A missing file is no error: the
// image then keeps its example values.
func LoadBuildConf(repo string) (map[string]string, []*Message, error) {
	f, err := os.Open(filepath.Join(repo, "build.conf"))
	if os.IsNotExist(err) {
		return map[string]string{}, nil, nil
	} else if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	known := func(k string) bool {
		return slices.Contains(BuildConfKeys, k) || slices.Contains(GatewayConfKeys, k)
	}
	return parseKV(f, known, "key")
}
