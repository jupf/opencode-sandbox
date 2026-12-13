package oc

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	templates "github.com/jupf/opencode-sandbox/config"
)

// Set at build time via -ldflags "-X github.com/jupf/opencode-sandbox/internal/oc.<Name>=...".
var (
	// Version of the wrapper.
	Version = "dev"
	// DefaultRegistry is the registry the images come from (e.g.
	// registry.example.internal/ai-tools or ghcr.io/<owner>). Team builds set
	// it, so `ocbox` works without any settings; OCBOX_REGISTRY overrides it.
	DefaultRegistry = ""
)

// App holds what all commands need.
type App struct {
	S      *Settings
	Stdin  io.Reader // nil = os.Stdin
	Stdout io.Writer
	Stderr io.Writer
	docker *Docker
	tty    bool // tests: answer prompts from Stdin as if it were a terminal
	// security warnings printed before a session starts (see warn)
	startWarnings []string
}

func (a *App) info(format string, args ...any) {
	fmt.Fprintf(a.Stderr, "ocbox: "+format+"\n", args...)
}

// warn prints a security warning and remembers it: before OpenCode takes
// over the screen, Run waits for Enter if the project has not shown exactly
// these warnings before (unseenWarnings).
func (a *App) warn(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	a.info("warning: %s", msg)
	a.startWarnings = append(a.startWarnings, msg)
}

// unseenWarnings reports whether the warnings of this start differ from
// those the user confirmed at an earlier start in this directory (key). A
// warning that comes with every start (a project on a drive that ignores
// letter case) would otherwise ask for Enter every time, and soon nobody
// reads it. confirmed records them; without warnings the record is dropped,
// so that one that comes back asks again.
func (a *App) unseenWarnings(key string) (unseen bool, confirmed func()) {
	p := filepath.Join(a.S.DataDir, "warnings-seen", key+".txt")
	if len(a.startWarnings) == 0 {
		_ = os.Remove(p)
		return false, func() {}
	}
	sum := fmt.Sprintf("%x\n", sha256.Sum256([]byte(strings.Join(a.startWarnings, "\x00"))))
	if data, err := os.ReadFile(p); err == nil && string(data) == sum {
		return false, func() {}
	}
	return true, func() {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err == nil {
			_ = os.WriteFile(p, []byte(sum), 0o600)
		}
	}
}

func (a *App) dockerCLI() (*Docker, error) {
	if a.docker == nil {
		d, err := FindDocker(a.Stdout, a.Stderr)
		if err != nil {
			return nil, err
		}
		a.docker = d
	}
	return a.docker, nil
}

// Main dispatches a command line (without the program name). Unknown first
// arguments go to OpenCode, so `ocbox run "..."`, `ocbox -c`, `ocbox models` work.
func (a *App) Main(args []string) error {
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}
	rest := []string{}
	if len(args) > 1 {
		rest = args[1:]
	}
	if cmd == "" && startedByDoubleClick() {
		// ocbox.exe double-clicked in Explorer (e.g. right after the download):
		// install instead of starting a sandbox in the Downloads folder, and
		// keep the window open so the result can be read
		err := a.Setup(nil)
		if err == nil {
			fmt.Fprint(a.Stderr, "\nPress Enter to close this window.")
			_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		}
		return a.pauseOnError(err)
	}
	switch cmd {
	case "help", "-h", "--help":
		a.usage()
		return nil
	case "version":
		fmt.Fprintf(a.Stdout, "ocbox %s\n", Version)
		return nil
	case "completion":
		return a.Completion(rest)
	case "--":
		// everything after it goes to OpenCode, also a word ocbox knows itself
		return a.Run(false, rest)
	case "shell":
		return a.Run(true, rest)
	case "open":
		return a.Open(rest)
	case "setup":
		return a.Setup(rest)
	case "uninstall":
		return a.Uninstall()
	case "allow":
		return a.Allow(rest)
	case "disallow":
		return a.Disallow(rest)
	case "allowlist":
		return a.Allowlist()
	case "blocked":
		return a.Blocked(optArg(rest, "2h"))
	case "log":
		return a.Logs(ProxyName, optArg(rest, "10m"))
	case "fetchlog":
		return a.Logs(FetchName, optArg(rest, "1h"))
	case "approvals":
		if len(rest) > 0 && rest[0] == "test" {
			return a.ApprovalsTest()
		}
		return a.Approvals()
	case "homes":
		return a.Homes(rest)
	case "casedir":
		return a.CaseDir(rest)
	case "project":
		return a.Project(rest)
	case "build":
		return a.Build(rest)
	case "pull":
		return a.Pull(optArg(rest, ""))
	case "up":
		return a.Up()
	case "down":
		return a.Down()
	case "status":
		return a.Status()
	case "doctor":
		return a.Doctor()
	default:
		if near := nearCommand(cmd); near != "" {
			return fmt.Errorf("unknown command %q – did you mean 'ocbox %s'? (to pass it to OpenCode: ocbox -- %s)", cmd, near, strings.Join(args, " "))
		}
		return a.Run(false, args)
	}
}

// ocCommands are the first words ocbox handles itself.
var ocCommands = []string{"help", "version", "completion", "shell", "open", "setup", "uninstall", "allow",
	"disallow", "allowlist", "blocked", "log", "fetchlog", "approvals", "homes", "casedir", "project", "build",
	"pull", "up", "down", "status", "doctor"}

// openCodeCommands are subcommands of OpenCode that are one typo away from
// a command of ocbox (stats/status): they pass through without the question.
var openCodeCommands = []string{"run", "serve", "web", "auth", "models", "agent", "mcp", "session", "stats",
	"export", "import", "upgrade", "attach", "acp", "github", "pr", "debug"}

// nearCommand returns the ocbox command that word is probably a typo of, or "".
// Every unknown first word goes to OpenCode, so "ocbox statsu" would start a
// session instead of saying that there is no such command. Only words of
// four letters or more that are one edit (or one swap of neighbours) away
// from a command count; options and paths never do.
func nearCommand(word string) string {
	if len(word) < 4 || strings.HasPrefix(word, "-") || strings.ContainsAny(word, `/\.`) ||
		slices.Contains(openCodeCommands, word) {
		return ""
	}
	for _, c := range ocCommands {
		if c != word && oneEditApart(word, c) {
			return c
		}
	}
	return ""
}

// oneEditApart: a and b differ by one inserted, removed or replaced letter,
// or by two neighbouring letters swapped.
func oneEditApart(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(b)-len(a) > 1 {
		return false
	}
	i := 0
	for i < len(a) && a[i] == b[i] {
		i++
	}
	if len(a) == len(b) {
		if i == len(a) {
			return false
		}
		if a[i+1:] == b[i+1:] {
			return true
		}
		return i+1 < len(a) && a[i] == b[i+1] && a[i+1] == b[i] && a[i+2:] == b[i+2:]
	}
	return a[i:] == b[i+1:]
}

func optArg(args []string, def string) string {
	if len(args) > 0 {
		return args[0]
	}
	return def
}

// Run starts OpenCode (or bash) in a sandbox for the current directory.
func (a *App) Run(shell bool, args []string) error {
	if !PlatformSupported {
		return execDocker("", nil)
	}
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = real
	} else if _, _, inWSL := ParseWSLPath(cwd); !inWSL {
		return err
	}
	home, _ := os.UserHomeDir()
	warning, err := checkWorkdir(cwd, home)
	if err != nil {
		return err
	}
	if err := checkOwnDirs(cwd, a.S.ConfigDir, a.S.DataDir); err != nil {
		return err
	}
	if warning != "" {
		a.warn("%s", warning)
	}
	if strings.Contains(ContainerPath(cwd), ":") {
		// docker -v splits source:target:options at ':'
		return fmt.Errorf("cannot mount '%s': docker does not accept ':' in the path of a mount – rename the folder", cwd)
	}
	root := ProjectRoot(cwd, ExecGit)
	if !samePath(root, cwd) {
		a.info("only %s is mounted, the project (git root) is %s: this session has no .git and no %s. Start ocbox in the git root to use git in the sandbox", cwd, root, ProjectDir+"/draft")
	}
	variant, err := PickVariant(a.S, root)
	if err != nil {
		return err
	}
	a.offerUpdate(d, variant)
	base, err := a.baseImage(d, variant)
	if err != nil {
		return err
	}
	image, err := a.projectImage(d, root, base, false)
	if err != nil {
		return err
	}
	if err := a.askProjectRequest(root, HomeKey(root)); err != nil {
		return err
	}
	if draftWaiting(root) {
		a.info("a draft is waiting in %s – review and apply it with 'ocbox project apply'", DraftDir(root))
	}
	projectMounts, err := ProjectMounts(cwd, root)
	if err != nil {
		return err
	}
	gitMounts, err := GitProtectMountsChecked(cwd, ExecGit, a.S.GitScan, a.concurrentGitCheck(d, cwd))
	if err != nil {
		return err
	}
	// other spellings of the protected names (.GIT, GIT~1), see caseguard.go
	aliasMounts, caseDirs := a.guardCase(cwd, mountSources(append(append([]string{}, gitMounts...), projectMounts...)))
	var scan *gitScan
	warnedGit := false
	if a.S.GitScan {
		// key of the mounted directory: sessions in subdirectories of one
		// project see different parts of it
		scan, warnedGit = a.startGitScan(cwd, HomeKey(cwd))
	}
	// OpenCode is about to take over the screen (and a window opened from
	// Explorer closes with the session): a warning must be seen before.
	// New git repositories always wait; the other warnings wait when this
	// directory shows them for the first time, and not for a plain shell.
	unseen, confirmed := a.unseenWarnings(HomeKey(cwd))
	if (warnedGit || (unseen && !shell)) && a.interactive() {
		fmt.Fprint(a.Stderr, "Press Enter to start the session (Ctrl-C to stop). ")
		_, _ = bufio.NewReader(a.stdin()).ReadString('\n')
		confirmed()
	}
	if err := a.Up(); err != nil {
		return err
	}

	homeDir, err := a.sandboxHome(d, root)
	if err != nil {
		return err
	}
	userConfig := filepath.Join(a.S.ConfigDir, "opencode.jsonc")
	if _, err := os.Stat(userConfig); err != nil {
		return fmt.Errorf("no %s – run 'ocbox setup'", userConfig)
	}
	opts := RunOptions{
		Name:       ContainerName(cwd, os.Getpid()),
		Image:      image,
		HostDir:    cwd,
		HomeDir:    homeDir,
		UserConfig: userConfig,
		UserArgs:   UserArgs(),
		Memory:     a.S.Memory,
		CPUs:       a.S.CPUs,
		Pids:       a.S.Pids,
		TmpSize:    a.S.TmpSize,
		Term:       envDefault("TERM", "xterm-256color"),
		ColorTerm:  envDefault("COLORTERM", "truecolor"),
		TTY:        isTerminal(os.Stdin) && isTerminal(os.Stdout),
		Protect:    append(append(gitMounts, projectMounts...), aliasMounts...),
		Extra:      a.S.DockerArgs,
		Command:    ContainerCommand(shell, args),
	}
	// the env file without the search API keys (those go to the fetcher only)
	sandboxEnv, _, err := a.splitEnvFiles()
	if err != nil {
		return err
	}
	opts.EnvFile = sandboxEnv
	if a.llmKey() == "" && !shell {
		a.info("warning: %s – OpenCode cannot use the LLM server without it; 'ocbox doctor' checks the server", a.llmKeyHint())
	}
	if opts.GitConfig, err = a.sandboxGitConfig(home, ExecGit); err != nil {
		return err
	}
	dockerPath, prefix, err := sandboxDocker(d, cwd, &opts)
	if err != nil {
		return err
	}
	// a network of its own: no other session can reach this one
	net, err := createSessionNet(d, opts.Name)
	if err != nil {
		return fmt.Errorf("session network: %w", err)
	}
	defer removeSessionNet(d, net)
	unregister, err := a.registerSession(d, opts.Name, net, HomeKey(root))
	if err != nil {
		return fmt.Errorf("session network: %w", err)
	}
	defer unregister()
	opts.Network = net
	runArgs := append(prefix, BuildRunArgs(opts)...)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if a.S.Fetch {
		if ask, why := DialogAsk(a.dialogState()); ask == nil {
			a.info("research_fetch: no approval dialog (%s) – approve in a second terminal with 'ocbox approvals'", why)
		} else {
			// serve approvals from this session while it runs (silently: the
			// TUI owns the terminal; decisions are in 'ocbox fetchlog')
			go a.approvalBridge(ctx, d, ask, nil)
		}
	}
	code, err := runDocker(dockerPath, runArgs)
	warnedNew := scan.end(a)
	warnedRebase := a.warnUnfinishedGit(sessionGitDirs(cwd, a.S.GitScan))
	warnedCase := a.warnCaseLost(caseDirs)
	if (warnedNew || warnedRebase || warnedCase) && ownConsoleWindow() {
		// started from Explorer: the window closes when ocbox exits
		fmt.Fprint(a.Stderr, "Press Enter to close this window.")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	}
	if err != nil {
		return err
	}
	if code != 0 {
		return ExitCode(code)
	}
	return nil
}

// sandboxGitConfig is the file mounted as ~/.gitconfig in the sandbox ("" =
// none), depending on OCBOX_GITCONFIG. By default only the settings in
// safeGitKeys: the host's git config often holds more than the agent should
// read – tokens in url.*.insteadOf or http.extraHeader, credential helpers,
// internal host names.
func (a *App) sandboxGitConfig(home string, git GitRunner) (string, error) {
	src := filepath.Join(home, ".gitconfig")
	switch a.S.GitConfig {
	case "none":
		return "", nil
	case "", "safe", "full":
	default:
		return "", fmt.Errorf("OCBOX_GITCONFIG=%s: must be safe, full or none", a.S.GitConfig)
	}
	full := a.S.GitConfig == "full"
	dir := filepath.Join(a.S.DataDir, "run")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// git knows best what applies (system and global config, includes,
	// ~/.config/git/config); without git, read ~/.gitconfig ourselves
	var conf string
	if out, err := git(dir, "config", "--list", "--show-scope", "-z"); err == nil {
		if full {
			conf = FullGitConfig(parseGitConfigList(out))
		} else {
			conf = SafeGitConfig(parseGitConfigList(out))
		}
	} else if full {
		if home != "" && fileExists(src) {
			return src, nil
		}
		return "", nil
	} else if data, err := os.ReadFile(src); err == nil && home != "" {
		conf = SafeGitConfig(parseGitConfigFile(string(data)))
	}
	if conf == "" {
		return "", nil
	}
	p := filepath.Join(dir, "gitconfig")
	if err := os.WriteFile(p, []byte(conf), 0o644); err != nil {
		return "", err
	}
	return p, nil
}

// safeGitKeys are the git settings the sandbox gets from the host: the
// identity for commits and what makes git behave there as on the host –
// above all line endings (with core.autocrlf on the host and not in the
// sandbox, every file looks modified). Nothing that can hold a secret, a
// host name or a command.
var safeGitKeys = []string{
	"user.name", "user.email",
	"core.autocrlf", "core.eol", "core.safecrlf", "core.filemode", "core.ignorecase", "core.quotepath",
	"core.precomposeunicode", "core.symlinks", "core.longpaths",
	"init.defaultbranch",
	"pull.rebase", "pull.ff", "push.default", "push.autosetupremote", "fetch.prune",
	"merge.conflictstyle", "merge.ff", "rebase.autostash", "rebase.autosquash",
	"diff.algorithm", "diff.renames", "diff.colormoved", "color.ui",
}

var gitWord = regexp.MustCompile(`^[A-Za-z0-9_.+-]+$`)

// gitKV is one setting: "section.key" or "section.subsection.key" (section
// and key in lower case) and its value. bare: the key stands without "=".
type gitKV struct {
	key, value string
	bare       bool
}

// splitGitKey splits "section.subsection.key"; the subsection may hold dots
// and is case-sensitive.
func splitGitKey(key string) (section, sub, name string) {
	section, rest, _ := strings.Cut(key, ".")
	if i := strings.LastIndex(rest, "."); i >= 0 {
		sub, name = rest[:i], rest[i+1:]
	} else {
		name = rest
	}
	return strings.ToLower(section), sub, strings.ToLower(name)
}

// parseGitConfigList reads `git config --list --show-scope -z`
// ("<scope>\0<key>\n<value>\0" ...) and keeps the system and global
// settings: a repository config (should git have found one) does not count.
func parseGitConfigList(out string) []gitKV {
	var kvs []gitKV
	f := strings.Split(out, "\x00")
	for i := 0; i+1 < len(f); i += 2 {
		if scope := strings.TrimSpace(f[i]); scope != "system" && scope != "global" {
			continue
		}
		k, v, hasValue := strings.Cut(f[i+1], "\n")
		section, sub, name := splitGitKey(k)
		if sub != "" {
			section += "." + sub
		}
		kvs = append(kvs, gitKV{section + "." + name, v, !hasValue})
	}
	return kvs
}

// parseGitConfigFile reads the plain sections of a git config file
// ([user], [core]; not [url "..."]). Includes are not followed.
func parseGitConfigFile(config string) []gitKV {
	var kvs []gitKV
	section := ""
	for _, line := range strings.Split(config, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section = strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line, "["), "]")))
			if !gitWord.MatchString(section) {
				section = "" // subsection or garbage
			}
			continue
		}
		if section == "" || line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
			v = v[1 : len(v)-1]
		} else if i := strings.IndexAny(v, "#;"); i >= 0 {
			v = strings.TrimSpace(v[:i])
		}
		kvs = append(kvs, gitKV{section + "." + strings.ToLower(strings.TrimSpace(k)), v, false})
	}
	return kvs
}

// SafeGitConfig writes the settings in safeGitKeys as a git config file (""
// if there are none). Later settings win, as in git. Name and e-mail may be
// any one-line text, everything else must be a plain word (true, input,
// main, zdiff3, ...).
func SafeGitConfig(kvs []gitKV) string {
	vals := map[string]string{}
	for _, kv := range kvs {
		if !slices.Contains(safeGitKeys, kv.key) {
			continue
		}
		if strings.HasPrefix(kv.key, "user.") {
			if kv.value == "" || strings.ContainsAny(kv.value, "\"\\\r\n[]") || strings.IndexFunc(kv.value, unicode.IsControl) >= 0 {
				continue
			}
		} else if !gitWord.MatchString(kv.value) {
			continue
		}
		vals[kv.key] = kv.value
	}
	if len(vals) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("# written by ocbox: the harmless part of the git config on the host (OCBOX_GITCONFIG=full passes all of it)\n")
	section := ""
	for _, key := range safeGitKeys { // grouped by section
		v, ok := vals[key]
		if !ok {
			continue
		}
		sec, name, _ := strings.Cut(key, ".")
		if sec != section {
			section = sec
			b.WriteString("[" + sec + "]\n")
		}
		b.WriteString("\t" + name + " = \"" + v + "\"\n")
	}
	return b.String()
}

var gitName = regexp.MustCompile(`^[a-z0-9-]+$`)

// FullGitConfig writes all settings as a git config file, in their order
// (later ones win and lists stay lists, as in git). Includes are left out:
// git has already read them into the list.
func FullGitConfig(kvs []gitKV) string {
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`)
	var b strings.Builder
	head := ""
	for _, kv := range kvs {
		section, sub, name := splitGitKey(kv.key)
		if section == "include" || section == "includeif" || !gitName.MatchString(section) || !gitName.MatchString(name) ||
			strings.ContainsAny(sub, "\n\x00") || strings.ContainsAny(kv.value, "\r\x00") {
			continue
		}
		h := "[" + section + "]"
		if sub != "" {
			h = "[" + section + ` "` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(sub) + `"]`
		}
		if h != head {
			head = h
			b.WriteString(h + "\n")
		}
		if kv.bare {
			b.WriteString("\t" + name + "\n")
		} else {
			b.WriteString("\t" + name + ` = "` + esc.Replace(kv.value) + "\"\n")
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return "# written by ocbox: the git config on the host (system and global)\n" + b.String()
}

// checkOwnDirs refuses a working directory that is ocbox's config or data
// directory, lies below one or contains one – wherever they are
// (OCBOX_CONFIG_DIR, OCBOX_DATA_DIR). They hold the allowlists, the approvals of
// project images, every project's home and the session files of the
// proxy: a sandbox that can write there can approve its own Dockerfile or
// read other projects' transcripts.
func checkOwnDirs(dir string, own ...string) error {
	for _, o := range own {
		if o == "" {
			continue
		}
		o = filepath.Clean(o)
		if real, err := filepath.EvalSymlinks(o); err == nil {
			o = real
		}
		if samePath(dir, o) || hasPathPrefix(dir, o) || hasPathPrefix(o, dir) {
			return fmt.Errorf("refusing to mount '%s' – it holds ocbox's own files (%s)", dir, o)
		}
	}
	return nil
}

// baseImage makes sure the sandbox image of a variant exists (pulls it
// when a registry is set).
func (a *App) baseImage(d *Docker, variant string) (string, error) {
	image := a.S.ImageMain(variant)
	if d.Exists("image", image) {
		return image, nil
	}
	if a.S.Registry == "" {
		return "", fmt.Errorf("image %s missing – run 'ocbox build %s'", image, variant)
	}
	return image, d.Run("pull", image)
}

// Open runs OpenCode in dir (the Explorer context menu calls
// `ocbox open "<folder>"`). Errors stay on screen until Enter, because the
// terminal window closes when ocbox exits.
func (a *App) Open(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: ocbox open <directory> [opencode args]")
	}
	if err := os.Chdir(args[0]); err != nil {
		return a.pauseOnError(err)
	}
	return a.pauseOnError(a.Run(false, args[1:]))
}

// pauseOnError shows err and waits for Enter where ocbox runs in its own
// terminal window (Windows: started from Explorer). Elsewhere it returns err.
func (a *App) pauseOnError(err error) error {
	var code ExitCode
	if err == nil || errors.As(err, &code) || !ownConsoleWindow() {
		return err
	}
	fmt.Fprintf(a.Stderr, "ocbox: %v\n\nPress Enter to close this window.", err)
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	return ExitCode(1)
}

func envDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// Infrastructure ---------------------------------------------------------------

func (a *App) ensureNetworks(d *Docker) error {
	pruneSessionNets(d)
	pruneSessionFiles(d, a.S.DataDir)
	if !d.Exists("network", NetEgress) {
		if err := d.Quiet("network", "create", "--label", "ocbox-sandbox=1", NetEgress); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) startInfra(d *Docker, name, image string, extra ...string) error {
	if d.Running(name) {
		return nil
	}
	_ = d.Quiet("rm", "-f", name)
	args := []string{"run", "-d", "--name", name, "--label", "ocbox-sandbox=1", "--restart", "unless-stopped",
		"--network", NetEgress, "--security-opt", "no-new-privileges",
		"--memory", "512m", "--pids-limit", "256",
		// bounded logs (docker's default json-file grows forever)
		"--log-driver", "local", "--log-opt", "max-size=10m", "--log-opt", "max-file=3"}
	args = append(args, extra...)
	args = append(args, image)
	if out, err := d.Output(true, args...); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(out))
	}
	connectInfra(d, name) // sessions that kept running across ocbox down / ocbox up
	return nil
}

// Up starts the egress proxy and the research fetcher (if not running).
func (a *App) Up() error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	allowDir := filepath.Join(a.S.ConfigDir, "allowlist.d")
	if err := os.MkdirAll(allowDir, 0o755); err != nil {
		return err
	}
	sessDir := sessionDir(a.S.DataDir)
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		return err
	}
	if err := a.ensureNetworks(d); err != nil {
		return err
	}
	if err := a.startInfra(d, ProxyName, a.S.ImageProxy(),
		"--cap-drop", "ALL", "--cap-add", "SETUID", "--cap-add", "SETGID", "--cap-add", "CHOWN",
		"--cap-add", "DAC_OVERRIDE", "--cap-add", "KILL",
		"-v", allowDir+":/etc/squid/allowlist.user.d:ro",
		"-v", sessDir+":/etc/squid/sessions:ro"); err != nil {
		return err
	}
	if a.S.Fetch {
		_, fetchEnv, err := a.splitEnvFiles()
		if err != nil {
			return err
		}
		args := []string{"--cap-drop", "ALL", "--read-only", "--tmpfs", "/tmp", "--env-file", fetchEnv}
		if !a.S.FetchSearchResults {
			args = append(args, "-e", "APPROVE_SEARCH_RESULTS=0")
		}
		return a.startInfra(d, FetchName, a.S.ImageFetch(), args...)
	}
	return nil
}

// Down stops proxy and fetcher.
func (a *App) Down() error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	_ = d.Quiet("rm", "-f", ProxyName, FetchName)
	a.info("proxy and fetcher stopped")
	return nil
}

// Status lists all sandbox containers.
func (a *App) Status() error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	return d.Run("ps", "-a", "--filter", "label=ocbox-sandbox",
		"--format", "table {{.Names}}\t{{.Status}}\t{{.Image}}")
}

// Allowlist ---------------------------------------------------------------------

func (a *App) reloadProxy() { a.reloadProxyOut(true) }

// reloadProxyQuiet reloads without the summary line (session start/end).
func (a *App) reloadProxyQuiet() { a.reloadProxyOut(false) }

func (a *App) reloadProxyOut(verbose bool) {
	d, err := a.dockerCLI()
	if err != nil || !d.Running(ProxyName) {
		return
	}
	cmd := []string{"exec", ProxyName, "reload-allowlist"}
	if out, err := d.Output(true, cmd...); err != nil {
		a.info("proxy reload failed: %v: %s", err, strings.TrimSpace(out))
	} else if verbose {
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			if strings.HasPrefix(l, "allowlist:") {
				a.info("%s", l)
			}
		}
	}
}

// Allow adds hosts to the personal allowlist and reloads the proxy.
func (a *App) Allow(args []string) error {
	path, key, root, hosts, err := a.allowScope(args)
	if err != nil {
		return err
	}
	if len(hosts) == 0 {
		return errNoHosts
	}
	norm := make([]string, 0, len(hosts))
	for _, h := range hosts {
		n, err := NormalizeHost(h)
		if err != nil {
			return err
		}
		norm = append(norm, n)
	}
	if key == "" {
		if _, err := AddHosts(path, norm, time.Now()); err != nil {
			return err
		}
	} else if _, err := addProjectHosts(a.S.ConfigDir, key, root, norm, time.Now()); err != nil {
		return err
	}
	for _, h := range norm {
		a.info("allowed %s: %s", scopeName(key, root), h)
	}
	if key != "" {
		if _, err := ExecGit(root, "rev-parse", "--git-dir"); err != nil {
			a.info("%s is not a git repository: the entry counts only for sessions started in this folder. For all projects (e.g. the LLM server): ocbox allow -g <host>", root)
		}
	}
	a.reloadProxy()
	return nil
}

// Disallow removes hosts from the personal allowlist.
func (a *App) Disallow(args []string) error {
	path, key, root, hosts, err := a.allowScope(args)
	if err != nil {
		return err
	}
	if len(hosts) == 0 {
		return errNoHosts
	}
	norm := make([]string, 0, len(hosts))
	for _, h := range hosts {
		n, err := NormalizeHost(h)
		if err != nil {
			return err
		}
		norm = append(norm, n)
	}
	removed, err := RemoveHosts(path, norm)
	if os.IsNotExist(err) {
		return fmt.Errorf("no allowlist %s yet", scopeName(key, root))
	} else if err != nil {
		return err
	}
	for _, h := range removed {
		a.info("removed %s: %s", scopeName(key, root), h)
	}
	if len(removed) < len(norm) {
		if key == "" {
			a.info("some hosts were not in your global allowlist (central entries can only change in the repo)")
		} else {
			a.info("some hosts were not in the allowlist of this project (global ones: ocbox disallow --global)")
		}
	}
	a.reloadProxy()
	return nil
}

// scopeName names the list for messages.
func scopeName(key, root string) string {
	if key == "" {
		return "globally"
	}
	return "for project " + ProjectName(root)
}

// Allowlist prints the global allowlist of the running proxy and the
// allowlist of the current project.
func (a *App) Allowlist() error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	fmt.Fprintln(a.Stdout, "# global (all projects)")
	if !d.Running(ProxyName) {
		// the proxy merges its built-in list with the user's: show at least that one
		fmt.Fprintln(a.Stdout, "# (proxy not running: only your own entries, without the list built into the proxy image – ocbox up)")
		for _, e := range ReadAllowlist(UserAllowlist(a.S.ConfigDir)) {
			fmt.Fprintln(a.Stdout, e)
		}
	} else if err := d.Run("exec", ProxyName, "sh", "-c",
		`cat /run/squid/allow-domains.txt; grep -v "^192.0.2.255/32$" /run/squid/allow-ips.txt; cat /run/squid/allow-ports.txt 2>/dev/null; true`); err != nil {
		return err
	}
	_, key, root, _, err := a.allowScope(nil)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "\n# project %s (%s)\n", ProjectName(root), root)
	for _, e := range ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, key)) {
		fmt.Fprintln(a.Stdout, e)
	}
	return nil
}

// Blocked shows which hosts the proxy denied, and the commands that would
// allow them.
func (a *App) Blocked(since string) error {
	_, err := a.blocked(since, true)
	return err
}

func (a *App) blocked(since string, hints bool) (int, error) {
	d, err := a.dockerCLI()
	if err != nil {
		return 0, err
	}
	if !d.Running(ProxyName) {
		return 0, errors.New("proxy not running (ocbox up)")
	}
	logs, _ := d.Output(true, "logs", "--since", since, ProxyName)
	hosts := ParseBlocked(logs)
	for _, hc := range hosts {
		fmt.Fprintf(a.Stdout, "%7d  %s  (last %s)\n", hc.Count, visible(hc.Host), strings.Replace(hc.Last, "T", " ", 1))
	}
	if !hints {
		return len(hosts), nil
	}
	if len(hosts) == 0 {
		a.info("nothing blocked in the last %s", since)
		return 0, nil
	}
	// the names come from the sandbox: allow only what the project needs
	fmt.Fprintln(a.Stdout, "\nTo allow one for this project (-g: for all projects), if you know the host and the project needs it:")
	for i, hc := range hosts {
		if i == 10 {
			break
		}
		if n, err := NormalizeHost(allowArg(hc.Host)); err == nil {
			fmt.Fprintf(a.Stdout, "  ocbox allow %s\n", n)
		}
	}
	fmt.Fprintln(a.Stdout, "It works at once: repeat the command in the sandbox, no restart needed.")
	return len(hosts), nil
}

// allowArg turns a blocked host:port into the argument for `ocbox allow`: an
// entry without port covers 80 and 443.
func allowArg(hostPort string) string {
	for _, p := range []string{":443", ":80"} {
		if h, ok := strings.CutSuffix(hostPort, p); ok {
			return h
		}
	}
	return hostPort
}

// Logs follows the log of an infra container.
func (a *App) Logs(name, since string) error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	return execDocker(d.Path, []string{"logs", "-f", "--since", since, name})
}

// Images -----------------------------------------------------------------------

// findRepo locates the repo checkout (for `ocbox build`): OCBOX_REPO, then upwards
// from the executable and from the working directory.
func (a *App) findRepo() (string, error) {
	isRepo := func(d string) bool { return fileExists(filepath.Join(d, "image", "Dockerfile")) }
	if a.S.Repo != "" {
		if isRepo(a.S.Repo) {
			return a.S.Repo, nil
		}
		return "", fmt.Errorf("OCBOX_REPO=%s is not an opencode-sandbox checkout", a.S.Repo)
	}
	var starts []string
	if exe, err := os.Executable(); err == nil {
		if exe, err = filepath.EvalSymlinks(exe); err == nil {
			starts = append(starts, filepath.Dir(exe))
		}
	}
	if wd, err := os.Getwd(); err == nil {
		starts = append(starts, wd)
	}
	for _, s := range starts {
		for d := s; ; d = filepath.Dir(d) {
			if isRepo(d) {
				return d, nil
			}
			if filepath.Dir(d) == d {
				break
			}
		}
	}
	return "", errors.New("repo checkout not found – set OCBOX_REPO or run ocbox build inside the repo")
}

// Build builds proxy, fetcher and the given variants from the repo, or
// with --project the image of the current project (always, without cache).
func (a *App) Build(variants []string) error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	if len(variants) > 0 && variants[0] == "--project" {
		if len(variants) > 1 {
			return errors.New("usage: ocbox build --project")
		}
		return a.buildProject(d)
	}
	repo, err := a.findRepo()
	if err != nil {
		return err
	}
	if len(variants) == 0 {
		variants = []string{a.S.DefaultVariant}
	}
	for _, v := range variants {
		if !validVariant(v) {
			return fmt.Errorf("unknown variant %q (one of: %s)", v, strings.Join(Variants, " "))
		}
	}
	conf, warns, err := LoadBuildConf(repo)
	if err != nil {
		return err
	}
	for _, w := range warns {
		a.info("warning: build.conf %s", w)
	}
	if !fileExists(filepath.Join(repo, "build.conf")) && conf["LLM_BASE_URL"] == "" {
		a.info("warning: no %s – the image gets the example LLM URL and model (template: build.conf.example)", filepath.Join(repo, "build.conf"))
	}
	if err := checkModels(repo, conf); err != nil {
		return err
	}
	if err := checkProviderName(conf["LLM_PROVIDER_NAME"]); err != nil {
		return err
	}
	if err := checkBaseURL(conf["LLM_BASE_URL"]); err != nil {
		return err
	}
	if err := checkLLMAPI(conf["LLM_API"]); err != nil {
		return err
	}
	// the fetcher needs the corporate CA too
	certs, _ := filepath.Glob(filepath.Join(repo, "image", "certs", "*.crt"))
	for _, c := range certs {
		dst := filepath.Join(repo, "fetch", "certs", filepath.Base(c))
		if !fileExists(dst) {
			if data, err := os.ReadFile(c); err == nil {
				_ = os.WriteFile(dst, data, 0o644)
			}
		}
	}
	if err := d.Run("build", "-t", a.S.ImageProxy(), filepath.Join(repo, "proxy")); err != nil {
		return err
	}
	if err := d.Run("build", "-t", a.S.ImageFetch(), filepath.Join(repo, "fetch")); err != nil {
		return err
	}
	for _, v := range variants {
		args := []string{"build", "--target", v}
		for _, k := range BuildConfKeys {
			if conf[k] != "" {
				args = append(args, "--build-arg", k+"="+conf[k])
			}
		}
		args = append(args, "-t", a.S.ImageMain(v), filepath.Join(repo, "image"))
		if err := d.Run(args...); err != nil {
			return err
		}
	}
	a.info("built. Restart infra with: ocbox down && ocbox up")
	return nil
}

func (a *App) buildProject(d *Docker) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	root := ProjectRoot(cwd, ExecGit)
	if pc, err := LoadProjectContext(root); err != nil {
		return err
	} else if pc == nil {
		return fmt.Errorf("no %s – create one with 'ocbox project init'", filepath.Join(root, ProjectDir, "Dockerfile"))
	}
	variant, err := PickVariant(a.S, root)
	if err != nil {
		return err
	}
	base, err := a.baseImage(d, variant)
	if err != nil {
		return err
	}
	image, err := a.projectImage(d, root, base, true)
	if err != nil {
		return err
	}
	a.info("project image: %s", image)
	return nil
}

// checkProviderName: the name is put into a JSON string by sed in the
// Dockerfile, so no quotes, backslashes, sed specials or control chars.
func checkProviderName(n string) error {
	if strings.ContainsAny(n, "\"\\#&") || strings.IndexFunc(n, unicode.IsControl) >= 0 {
		return fmt.Errorf("build.conf: LLM_PROVIDER_NAME must not contain \" \\ # & (got %q)", n)
	}
	return nil
}

// checkBaseURL: like the provider name, the URL is put into a JSON string
// by sed (delimiter "#", "&" = the matched text), so it must be an http(s)
// URL without those characters, quotes, backslashes or whitespace. Empty =
// the image's example URL.
func checkBaseURL(u string) error {
	if u == "" {
		return nil
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return fmt.Errorf("build.conf: LLM_BASE_URL must start with http:// or https:// (got %q)", u)
	}
	if strings.ContainsAny(u, "\"\\#& ") || strings.IndexFunc(u, unicode.IsSpace) >= 0 || strings.IndexFunc(u, unicode.IsControl) >= 0 {
		return fmt.Errorf("build.conf: LLM_BASE_URL must not contain \" \\ # & or spaces (got %q)", u)
	}
	return nil
}

// checkLLMAPI: the API the LLM server speaks, it picks OpenCode's provider
// package (openai-compatible / anthropic-compatible). Empty = openai.
func checkLLMAPI(api string) error {
	switch api {
	case "", "openai", "anthropic":
		return nil
	}
	return fmt.Errorf("build.conf: LLM_API must be openai or anthropic (got %q)", api)
}

// checkModels validates image/opencode/models.jsonc (if any) and
// LLM_DEFAULT_MODEL, and fills in the first model as default.
func checkModels(repo string, conf map[string]string) error {
	def := conf["LLM_DEFAULT_MODEL"]
	data, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(ModelsFile)))
	if os.IsNotExist(err) {
		if def != "" && def != "coder" {
			return fmt.Errorf("build.conf: LLM_DEFAULT_MODEL=%s, but there is no %s (template: %s)", def, ModelsFile, ModelsExample)
		}
		return nil
	} else if err != nil {
		return err
	}
	keys, err := ModelKeys(data)
	if err != nil {
		return fmt.Errorf("%s: %w", ModelsFile, err)
	}
	if def == "" {
		conf["LLM_DEFAULT_MODEL"] = keys[0]
		return nil
	}
	for _, k := range keys {
		if k == def {
			return nil
		}
	}
	return fmt.Errorf("build.conf: LLM_DEFAULT_MODEL=%s is not a model in %s (%s)", def, ModelsFile, strings.Join(keys, ", "))
}

// Config -------------------------------------------------------------------------

// createConfig creates the user config from the embedded templates (never
// overwrites). Part of `ocbox setup` on every platform.
func (a *App) createConfig() error {
	allow := filepath.Join(a.S.ConfigDir, "allowlist.d")
	if err := os.MkdirAll(allow, 0o755); err != nil {
		return err
	}
	files := []struct {
		name string
		data []byte
		mode os.FileMode
		note string
	}{
		{"opencode.jsonc", templates.OpenCodeConfig, 0o644, ""},
		{"env", templates.Env, 0o600, " (put API keys here)"},
		{"settings", templates.Settings, 0o644, ""},
		{filepath.Join("allowlist.d", "user.txt"), []byte("# personal allowlist additions (ocbox allow / ocbox disallow)\n"), 0o644, ""},
	}
	for _, f := range files {
		p := filepath.Join(a.S.ConfigDir, f.name)
		if fileExists(p) {
			continue
		}
		if err := os.WriteFile(p, f.data, f.mode); err != nil {
			return err
		}
		a.info("created %s%s", p, f.note)
	}
	return nil
}

// Doctor -------------------------------------------------------------------------

const doctorScript = `
bad=0
echo "--- opencode: $(opencode --version)"
printf "%-40s" "direct (no proxy) https://example.com:"; if curl -s -o /dev/null -m 5 --noproxy "*" https://example.com; then echo "REACHABLE (bad!)"; bad=1; else echo "blocked (good)"; fi
printf "%-40s" "via proxy https://example.com:"; c=$(curl -s -o /dev/null -w "%{http_code}" -m 10 https://example.com); [ "$c" = 000 ] || [ "$c" = 403 ] && echo "blocked (good, not allowlisted)" || echo "HTTP $c (allowlisted?)"
printf "%-40s" "via proxy https://registry.npmjs.org:"; curl -s -o /dev/null -w "HTTP %{http_code}\n" -m 10 https://registry.npmjs.org/ || echo failed
printf "%-40s" "DNS example.com inside sandbox:"; if getent hosts example.com >/dev/null; then echo "RESOLVES (bad: data can leave in DNS queries)"; bad=1; else echo "no external DNS (good)"; fi
printf "%-40s" "research fetcher http://ocbox-fetch:8000:"; for i in 1 2 3 4 5 6 7 8 9 10; do c=$(curl -s -o /dev/null -w "%{http_code}" -m 5 http://ocbox-fetch:8000/mcp); [ "$c" != 000 ] && break; sleep 1; done; [ "$c" != 000 ] && echo "up (HTTP $c)" || echo "DOWN"
# the LLM server of the managed config, with the key of the env file: the first thing a session needs
url=$(sed -n 's/^ *"baseURL": *"\([^"]*\)".*/\1/p' /etc/opencode/opencode.jsonc | head -n 1)
hostport=$(printf '%s' "$url" | sed -E 's#^[a-z]+://([^/]+).*#\1#')
printf "%-40s" "LLM server:"
if [ -z "$url" ]; then echo "no baseURL in the managed config of this image"
else
  if grep -q 'anthropic-compatible' /etc/opencode/opencode.jsonc; then
    r=$(curl -s -o /dev/null -w "%{http_code} %{http_connect}" -m 10 -H "x-api-key: $OCBOX_LLM_API_KEY" -H "anthropic-version: 2023-06-01" "$url/models")
  else
    r=$(curl -s -o /dev/null -w "%{http_code} %{http_connect}" -m 10 -H "Authorization: Bearer $OCBOX_LLM_API_KEY" "$url/models")
  fi
  c=${r%% *}; connect=${r##* }
  if [ "$connect" = 403 ]; then echo "$url BLOCKED by the proxy (!) – allow it: ocbox allow -g $hostport"
  else case "$c" in
    2*) echo "$url ok (HTTP $c, key accepted)" ;;
    401) echo "$url reachable, but the key was rejected (!) (HTTP 401) – check OCBOX_LLM_API_KEY in the env file" ;;
    403) echo "$url HTTP 403 (!) – not on the allowlist (ocbox blocked, then ocbox allow -g $hostport) or the key has no access" ;;
    404|405) echo "$url reachable (HTTP $c for /models, this server has no model list; key not checked)" ;;
    000) echo "$url NOT reachable (!) (no answer: host name, port or server down?)" ;;
    *) echo "$url HTTP $c (!)" ;;
  esac; fi
fi
# the host itself: ocbox listens on OCBOX_PROBE_PORT on all its addresses and counts who gets through
for ip in $OCBOX_PROBE_ADDRS; do curl -s -o /dev/null -m 3 --noproxy "*" "http://$ip:$OCBOX_PROBE_PORT/" || true; done
exit $bad
`

// probeAddrs are the addresses at which a session could reach the host if
// the bridge of its network had an address there: the gateway docker
// reports and the first address of each subnet.
func probeAddrs(d *Docker, network string) []string {
	out, err := d.Output(false, "network", "inspect", "-f", "{{range .IPAM.Config}}{{.Subnet}} {{.Gateway}} {{end}}", network)
	if err != nil {
		return nil
	}
	var addrs []string
	add := func(ip net.IP) {
		if ip = ip.To4(); ip != nil && !slices.Contains(addrs, ip.String()) {
			addrs = append(addrs, ip.String())
		}
	}
	for _, f := range strings.Fields(out) {
		if ip, ipnet, err := net.ParseCIDR(f); err == nil {
			if first := ip.Mask(ipnet.Mask).To4(); first != nil {
				first[3]++
				add(first)
			}
		} else if ip := net.ParseIP(f); ip != nil {
			add(ip)
		}
	}
	return addrs
}

// Doctor checks the network isolation of the sandbox. It returns an error
// if the sandbox reaches something it must not.
func (a *App) Doctor() error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "ocbox %s\n", Version)
	if err := a.Up(); err != nil {
		return err
	}
	cwd, _ := os.Getwd()
	variant, err := PickVariant(a.S, ProjectRoot(cwd, ExecGit))
	if err != nil {
		return err
	}
	a.info("variant: %s  image: %s", variant, a.S.ImageMain(variant))
	name := fmt.Sprintf("ocbox-doctor-%d", os.Getpid())
	network, err := createSessionNet(d, name)
	if err != nil {
		return fmt.Errorf("session network: %w", err)
	}
	defer removeSessionNet(d, network)
	// Can the session reach the host? Without inhibit_ipv4 (older Docker)
	// the bridge of the network has an address on the host, and everything
	// listening on 0.0.0.0 there is reachable. ocbox listens itself and counts.
	var hits atomic.Int32
	probePort := 0
	if ln, err := net.Listen("tcp4", "0.0.0.0:0"); err == nil {
		defer ln.Close()
		probePort = ln.Addr().(*net.TCPAddr).Port
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				hits.Add(1)
				c.Close()
			}
		}()
	}
	// the same limits as a session (BuildRunArgs)
	args := []string{"run", "--rm", "--name", name, "--network", network}
	args = append(args, UserArgs()...)
	if sandboxEnv, _, err := a.splitEnvFiles(); err == nil {
		// the LLM key, as in a session, for the LLM check
		args = append(args, "--env-file", sandboxEnv)
	}
	args = append(args, "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--read-only", "--tmpfs", "/tmp:mode=1777",
		"-e", "HTTP_PROXY="+ProxyURL, "-e", "HTTPS_PROXY="+ProxyURL, "-e", "NO_PROXY="+NoProxy,
		"-e", "OCBOX_PROBE_ADDRS="+strings.Join(probeAddrs(d, network), " "), "-e", fmt.Sprintf("OCBOX_PROBE_PORT=%d", probePort),
		"--entrypoint", "sh", a.S.ImageMain(variant), "-c", doctorScript)
	runErr := d.Run(args...)
	failed := false
	line := func(k, v string) { fmt.Fprintf(a.Stdout, "%-40s%s\n", k, v) }
	switch {
	case probePort == 0:
		line("host via the session network:", "not tested (could not listen)")
	case hits.Load() > 0:
		line("host via the session network:", "REACHABLE (bad! services on this computer are open to the sandbox – Docker too old for inhibit_ipv4?)")
		failed = true
	default:
		line("host via the session network:", "not reachable (good)")
	}
	if hint := a.llmKeyHint(); hint != "" {
		line("LLM API key:", hint)
	}
	if a.S.Registry != "" {
		switch outdated, err := a.outdatedImages(d, variant); {
		case err != nil:
			line("images:", "not compared with the registry ("+err.Error()+")")
		case len(outdated) > 0:
			line("images:", "newer in the registry: "+strings.Join(outdated, ", ")+" – ocbox pull")
		default:
			line("images:", "up to date")
		}
	}
	if a.S.Fetch {
		a.doctorApprovals(d)
	}
	a.info("blocked recently:")
	if _, err := a.blocked("10m", false); err != nil {
		return err
	}
	if failed || runErr != nil {
		return errors.New("doctor: a check failed – see the lines marked bad above")
	}
	return nil
}

// llmKey is OCBOX_LLM_API_KEY of the user's env file.
func (a *App) llmKey() string {
	data, _ := os.ReadFile(filepath.Join(a.S.ConfigDir, "env"))
	sb, _ := SplitEnv(string(data), FetchEnvKeys)
	for _, l := range strings.Split(sb, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok && strings.TrimSpace(strings.TrimPrefix(k, "export ")) == "OCBOX_LLM_API_KEY" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// llmKeyHint says what is wrong with the LLM key in the env file ("" =
// nothing). The template value is fine for a server that needs no key.
func (a *App) llmKeyHint() string {
	env := filepath.Join(a.S.ConfigDir, "env")
	switch a.llmKey() {
	case "":
		return "no OCBOX_LLM_API_KEY in " + env + " (!)"
	case "changeme":
		return "OCBOX_LLM_API_KEY in " + env + " is still the template value 'changeme' (fine only if your server needs no key)"
	}
	return ""
}

// splitEnvFiles writes the user's env file as two files under DataDir/run:
// one for the sandbox without the search API keys, one for the fetcher with
// only those. Both are rewritten on every call (0600).
func (a *App) splitEnvFiles() (sandbox, fetch string, err error) {
	dir := filepath.Join(a.S.DataDir, "run")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	var content []byte
	if data, err := os.ReadFile(filepath.Join(a.S.ConfigDir, "env")); err == nil {
		content = data
	} else if !os.IsNotExist(err) {
		return "", "", err
	}
	sb, fe := SplitEnv(string(content), FetchEnvKeys)
	sandbox, fetch = filepath.Join(dir, "sandbox.env"), filepath.Join(dir, "fetch.env")
	for p, data := range map[string]string{sandbox: sb, fetch: fe} {
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			return "", "", err
		}
		if err := os.Chmod(p, 0o600); err != nil {
			return "", "", err
		}
	}
	return sandbox, fetch, nil
}

// dialogState is where the dialog keeps its position, "" = position mode off.
func (a *App) dialogState() string {
	dialogKeyboard.Store(a.S.DialogKeyboard)
	if !a.S.DialogPosition {
		return ""
	}
	return filepath.Join(a.S.DataDir, "run")
}

// doctorApprovals reports how research_fetch requests get approved.
func (a *App) doctorApprovals(d *Docker) {
	line := func(k, v string) { fmt.Fprintf(a.Stdout, "%-40s%s\n", k, v) }
	if d.Quiet("exec", FetchName, "test", "-f", "/app/approve_bridge.py") != nil {
		line("fetch approval bridge:", "MISSING – fetcher image too old, research_fetch is always denied (ocbox build / ocbox pull)")
		return
	}
	line("fetch approval bridge:", "ok")
	_, fetchEnv, _ := a.splitEnvFiles()
	data, _ := os.ReadFile(fetchEnv)
	hostKey, provider := false, "tavily"
	for _, l := range strings.Split(string(data), "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
		switch v = strings.TrimSpace(v); {
		case k == "OCBOX_SEARCH_API_KEY" && v != "":
			hostKey = true
		case k == "OCBOX_SEARCH_PROVIDER" && v != "":
			provider = strings.ToLower(v)
		}
	}
	fetcherKey := d.Quiet("exec", FetchName, "sh", "-c", `test -n "$OCBOX_SEARCH_API_KEY"`) == nil
	switch {
	case !slices.Contains(SearchProviders, provider):
		line("research_search:", "off, tool not offered (unknown OCBOX_SEARCH_PROVIDER "+provider+": "+strings.Join(SearchProviders, ", ")+")")
	case fetcherKey:
		line("research_search:", "ok (provider "+provider+", OCBOX_SEARCH_API_KEY in the fetcher)")
	case hostKey:
		line("research_search:", "key in env file, but not in the running fetcher – restart: ocbox down && ocbox up")
	default:
		line("research_search:", "off, tool not offered (no OCBOX_SEARCH_API_KEY in the env file)")
	}
	line("fetch approval dialog:", DialogInfo(a.dialogState()))
}

func (a *App) usage() {
	fmt.Fprintf(a.Stdout, `ocbox %s – OpenCode in a Docker sandbox (only the current directory is mounted)

  ocbox [opencode args]        run OpenCode in the current directory
  ocbox run "prompt"           any opencode subcommand works the same way
  ocbox -- <args>              pass everything to OpenCode, also a word ocbox knows
                               itself (ocbox -- --help is the help of OpenCode)
  ocbox shell                  bash in the same sandbox (debugging)
  ocbox open <dir> [args]      run OpenCode in <dir> (Explorer context menu)

  ocbox allow <host>[:port]... allow egress to a host for this project (.domain =
                               incl. subdomains; without port: 80 and 443 only)
  ocbox allow -g <host>...     the same for all projects (global)
  ocbox disallow [-g] <host>.. remove a host from the project's (global) allowlist
  ocbox allowlist              show the global and this project's allowlist
  ocbox blocked [since]        hosts the proxy denied (default: last 2h), with the
                               ocbox allow commands for them
  ocbox log [since]            follow the proxy log
  ocbox fetchlog [since]       follow the research fetcher log
  ocbox approvals              approve the requests of the web tools in this terminal
  ocbox approvals test         show a sample approval dialog (nothing is fetched)

  ocbox setup [--no-pull]      install ocbox for this user, create missing config in
                               %s, pull the images
                               (Windows: also PATH entry and Explorer menu)
  ocbox uninstall              remove the installed ocbox (Windows: PATH entry and
                               Explorer menu); config and data stay
  ocbox build [variant...]     build images locally from the repo checkout
  ocbox build --project        rebuild this project's image (.sandbox/Dockerfile, no cache)
  ocbox project                show variant, allowlist, image and a waiting draft of this project
  ocbox project init [variant] create .sandbox/ with Dockerfile and config templates
  ocbox project apply          take over the agent's draft from .sandbox/draft/
                               (shows the changes, asks once, builds the image)
  ocbox pull [variant]         pull proxy, fetcher and the variants you have (or one
                               variant) from OCBOX_REGISTRY; ocbox checks for newer ones
                               once a day at a session start and asks
  ocbox homes                  list the project homes (/home/dev of each project) with their size
  ocbox homes rm <name|dir>    remove one (rm --gone: those of projects that are gone)
  ocbox casedir <folder>       create an empty case-sensitive folder for a project (Windows drives)
  ocbox up | down | status     manage proxy + fetcher containers
  ocbox doctor                 check sandbox network isolation
  ocbox version                version of this wrapper
  ocbox completion bash|zsh|fish  shell completion script (ocbox setup installs bash
                               and fish; zsh: source <(ocbox completion zsh) in .zshrc)

Variants: %s (default: %s; per project via .sandbox/config
containing "variant=java", or OCBOX_VARIANT=... ocbox)
`, Version, a.S.ConfigDir, strings.Join(Variants, " "), a.S.DefaultVariant)
}
