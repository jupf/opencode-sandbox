package oc

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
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
	// it, so `ocbox` works without any settings. OCBOX_REGISTRY can then only
	// be empty (images built on this computer), see checkRegistry.
	DefaultRegistry = ""
	// ImageTag overrides the tag of all images (the sandbox images are
	// <tag>-<variant>). Empty: a release build (Version v1.2.3) uses its
	// version, so the binary only runs the images released with it; any
	// other build the floating tags (<variant>, latest). For tests.
	ImageTag = ""
	// DownloadURL is where the installers get ocbox and SHA256SUMS (the
	// newest release), for `ocbox update`. Set by CI; empty: no update.
	DownloadURL = ""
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
	// proxy or fetcher run with an older image or older settings and could
	// not be restarted because sessions are running (see startInfra)
	infraStale []string
	// the LLM server of the gateway image, asked once (llmHost)
	llmHostKnown bool
	llmHostValue string
}

// What ocbox says goes to two places. The result of a command that was asked
// for one (doctor, status, blocked, forward, homes) goes to the standard
// output, its last line included, so that a redirected output is complete:
// say and report. Everything else goes to the error output: what happens
// around a session (the standard output belongs to OpenCode there), notes,
// warnings, questions and errors: info, tell, caution and warn.

// info is a note of one line.
func (a *App) info(format string, args ...any) {
	fmt.Fprintf(a.Stderr, "ocbox: "+format+"\n", args...)
}

// tell is a note with more than its first line (see Message).
func (a *App) tell(m *Message) {
	fmt.Fprintf(a.Stderr, "ocbox: %s\n", m.text())
}

// say is one line of a result.
func (a *App) say(format string, args ...any) {
	fmt.Fprintf(a.Stdout, "ocbox: "+format+"\n", args...)
}

// report is a message that belongs to a result.
func (a *App) report(m *Message) {
	fmt.Fprintf(a.Stdout, "ocbox: %s\n", m.text())
}

// caution is a warning that does not hold up a start.
func (a *App) caution(m *Message) {
	fmt.Fprintf(a.Stderr, "ocbox: warning: %s\n", m.text())
}

// slow runs f and says what ocbox is doing when that takes longer than two
// seconds: a start that is silent for a while looks as if it hangs. f itself
// prints nothing, and slow only returns when the line is either written or
// will not come: what ocbox says next never gets mixed up with it.
func (a *App) slow(what string, f func()) {
	done, said := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(said)
		t := time.NewTimer(slowAfter)
		defer t.Stop()
		select {
		case <-done:
		case <-t.C:
			a.info("%s …", what)
		}
	}()
	defer func() { close(done); <-said }()
	f()
}

var slowAfter = 2 * time.Second

// warn prints a security warning and remembers it: before OpenCode takes
// over the screen, Run waits for Enter if the project has not shown exactly
// these warnings before (unseenWarnings).
func (a *App) warn(m *Message) {
	a.caution(m)
	a.startWarnings = append(a.startWarnings, m.text())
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

// Main dispatches a command line (without the program name). Words and
// options are those of ocbox; only what follows `--` goes to OpenCode
// (`ocbox -- -c`, `ocbox -- run "..."`).
func (a *App) Main(args []string) error {
	// --variant <v> before everything else: the image variant of this start
	for len(args) > 0 {
		v, ok := strings.CutPrefix(args[0], "--variant=")
		n := 1
		if !ok && args[0] == "--variant" {
			if len(args) < 2 {
				return note("--variant needs a variant").at("one of: " + strings.Join(Variants, " "))
			}
			v, ok, n = args[1], true, 2
		}
		if !ok {
			break
		}
		if !validVariant(v) {
			return unknownVariant(v)
		}
		a.S.Variant = v
		args = args[n:]
	}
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
	if wantsHelp(cmd, rest) {
		return a.CommandHelp(cmd)
	}
	if max, ok := maxArgs[cmd]; ok && len(rest) > max {
		return usageError(cmd, "unexpected argument %q", rest[max])
	}
	switch cmd {
	case "help", "-h", "--help":
		if len(rest) > 0 {
			return a.CommandHelp(rest[0])
		}
		a.usage()
		return nil
	case "version":
		return a.VersionInfo()
	case "restart":
		return a.Restart()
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
		return a.Uninstall(rest)
	case "allow":
		return a.Allow(rest)
	case "disallow":
		return a.Disallow(rest)
	case "allowlist":
		return a.Allowlist()
	case "forward":
		return a.Forward(rest)
	case "unforward":
		return a.Unforward(rest)
	case "blocked":
		return a.Blocked(rest)
	case "log":
		return a.Logs(ProxyName, optArg(rest, "10m"))
	case "fetchlog":
		return a.Logs(FetchName, optArg(rest, "1h"))
	case "approvals":
		if len(rest) > 0 && rest[0] == "test" {
			return a.ApprovalsTest()
		}
		if len(rest) > 0 {
			return usageError(cmd, "unknown word %q", rest[0])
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
	case "update":
		return a.Update(rest)
	case "up":
		return a.Up()
	case "down":
		return a.Down()
	case "status":
		return a.Status()
	case "doctor":
		return a.Doctor()
	default:
		// Everything in front of `--` belongs to ocbox, everything behind it
		// to OpenCode. Nothing is passed on because ocbox does not know it:
		// neither a word (`ocbox statsu`, `ocbox run`) nor an option
		// (`ocbox -c`), so an option ocbox gains later changes nothing.
		if cmd == "" {
			return a.Run(false, nil)
		}
		pass := "ocbox -- " + strings.Join(args, " ")
		if strings.HasPrefix(cmd, "-") {
			return note("unknown option %q", cmd).do("options of OpenCode go behind --: %s", pass)
		}
		if slices.Contains(openCodeCommands, cmd) {
			return note("command of OpenCode, not of ocbox: %s", cmd).do("pass it on with: %s", pass)
		}
		if near := nearCommand(cmd); near != "" {
			return note("unknown command %q", cmd).do("ocbox %s (to pass the word to OpenCode: %s)", near, pass)
		}
		return note("unknown command %q", cmd).do("'ocbox help' lists the commands (to pass the word to OpenCode: %s)", pass)
	}
}

// maxArgs: how many arguments the commands take that do not look at each of
// them. One more is an error, like an unknown command; before, 'ocbox doctor
// --fix' and 'ocbox up extra' ran as if nothing stood behind them.
var maxArgs = map[string]int{"version": 0, "restart": 0, "allowlist": 0, "up": 0, "down": 0, "status": 0, "doctor": 0,
	"log": 1, "fetchlog": 1, "pull": 1, "update": 2, "approvals": 1, "help": 1, "completion": 1}

// ocCommands are the first words ocbox handles itself.
var ocCommands = []string{"help", "version", "completion", "shell", "open", "setup", "uninstall", "allow",
	"disallow", "allowlist", "forward", "unforward", "blocked", "log", "fetchlog", "approvals", "homes", "casedir", "project", "build",
	"pull", "update", "up", "down", "restart", "status", "doctor"}

// openCodeCommands are subcommands of OpenCode: the error for them says
// how to pass them on, and none of them counts as a typo (stats/status).
var openCodeCommands = []string{"run", "serve", "web", "auth", "models", "agent", "mcp", "session", "stats",
	"export", "import", "upgrade", "attach", "acp", "github", "pr", "debug"}

// nearCommand returns the ocbox command that word is probably a typo of, or
// "", for the error message about an unknown command. Only words of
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
	if warning != nil {
		a.warn(warning)
	}
	a.warnWeakened()
	// a session here that ended without ocbox: its end checks first
	caughtUp := a.catchUp(d, cwd)
	if strings.Contains(ContainerPath(cwd), ":") {
		// docker -v splits source:target:options at ':'
		return note("docker cannot mount a path with ':' in it").at(cwd).do("rename the folder")
	}
	root := ProjectRoot(cwd, ExecGit)
	// what a session left in the home that OpenCode loads again now: said
	// before this start when the end of that session could not say it
	a.warnHomeConfig(root, "since the last session", true)
	if !samePath(root, cwd) {
		a.tell(note("only a subfolder is mounted: no .git and no %s here", ProjectDir+"/draft").
			at("mounted: "+cwd, "project: "+root).do("start ocbox in the project folder to use git in the sandbox"))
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
	if llm, remove := a.llmHostAllowed(HomeKey(root)); len(remove) > 0 {
		a.warn(note("the LLM server is on the allowlist, past the LLM gateway").at(llm).do("%s", strings.Join(remove, "; ")).why("warnings"))
	}
	hostPorts := ForwardedPorts(a.S.ConfigDir, HomeKey(root))
	if len(hostPorts) > 0 {
		// like a warning, without the word: the start waits for Enter when
		// this list is new for the directory or has changed. The status
		// line below shows it.
		a.startWarnings = append(a.startWarnings, "host ports: "+strings.Join(portWords(hostPorts), ", "))
	}
	if draftWaiting(root) {
		a.tell(note("a draft of the agent is waiting").at(DraftDir(root)).do("review and apply it with 'ocbox project apply'"))
	}
	projectMounts, err := ProjectMounts(cwd, root)
	if err != nil {
		return err
	}
	walk := &gitWalk{a: a}
	gitMounts, err := gitProtectMounts(cwd, ExecGit, a.S.GitScan, a.concurrentGitCheck(d, cwd), walk.find)
	if err != nil {
		return err
	}
	var editorMounts, editorMissing []string
	if a.S.EditorReadOnly {
		if editorMounts, editorMissing, err = EditorMounts(cwd); err != nil {
			return err
		}
	}
	if unused := unusedWorktreeConfigs(mountSources(gitMounts)); len(unused) > 0 {
		a.warn(note("unused config.worktree with content (%s)", counted(len(unused), "file")).
			at(unused...).do("look at it, and empty it if you did not write it").why("warnings"))
	}
	protect := append(append(append([]string{}, gitMounts...), projectMounts...), editorMounts...)
	// other spellings of the protected names (.GIT, GIT~1), see caseguard.go
	aliasMounts, caseDirs := a.guardCase(cwd, mountSources(protect))
	var scan *gitScan
	warnedGit := false
	if a.S.GitScan {
		// key of the mounted directory: sessions in subdirectories of one
		// project see different parts of it
		scan, warnedGit = a.startGitScan(cwd, HomeKey(cwd), walk.find)
	}
	// what applies to this session, in one line (status.go)
	status := sessionStatus{Project: ProjectName(root), Image: variant, Hosts: countEntries(ProjectAllowlist(a.S.ConfigDir, HomeKey(root))),
		HostPorts: portWords(hostPorts), WebTools: "off", Extra: a.S.DockerArgs, FromEnv: a.S.FromEnv, Root: startedAsRoot()}
	if image != base {
		status.Image += " + project image"
	}
	var ask AskFunc
	var noDialog string
	if a.S.Fetch {
		if ask, noDialog = DialogAsk(a.dialogState()); ask != nil {
			status.WebTools = "dialog"
		} else {
			status.WebTools = "ocbox approvals"
		}
	}
	a.info("%s", status.line())
	// OpenCode is about to take over the screen (and a window opened from
	// Explorer closes with the session): a warning must be seen before.
	// New git repositories always wait; the other warnings wait when this
	// directory shows them for the first time, and not for a plain shell.
	unseen, confirmed := a.unseenWarnings(HomeKey(cwd))
	if (warnedGit || caughtUp || (unseen && !shell)) && a.interactive() {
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
		return note("the OpenCode config of ocbox is missing").at(userConfig).do("ocbox setup")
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
		Protect:    append(protect, aliasMounts...),
		Extra:      a.S.DockerArgs,
		Command:    ContainerCommand(shell, args),
	}
	// the env file without the keys: the search API key goes to the fetcher
	// only, the LLM key to the LLM gateway only
	sandboxEnv, _, err := a.splitEnvFiles()
	if err != nil {
		return err
	}
	opts.EnvFile = sandboxEnv
	if a.llmKey() == "" && !shell {
		a.caution(note("no key for the LLM server: OpenCode cannot use it").at(a.llmKeyHint()).do("'ocbox doctor' checks the server"))
	}
	if opts.GitConfig, err = a.sandboxGitConfig(home, ExecGit); err != nil {
		return err
	}
	if opts.GitConfig != "" && homesAreDirs {
		if err := homeMountPoint(homeDir, HomeKey(root), ".gitconfig"); err != nil {
			return err
		}
	}
	dockerPath, prefix, err := sandboxDocker(d, cwd, &opts)
	if err != nil {
		return err
	}
	// a network of its own: no other session can reach this one
	pool, _, err := a.networkPool(d)
	if err != nil {
		return err
	}
	net, err := createSessionNet(d, pool, opts.Name)
	if err != nil {
		return fmt.Errorf("session network: %w", err)
	}
	defer removeSessionNet(d, net)
	unregister, err := a.registerSession(d, opts.Name, net, HomeKey(root))
	if _, said := err.(*Message); said {
		return err // a proxy that did not load its lists: the message says it all
	} else if err != nil {
		return fmt.Errorf("session network: %w", err)
	}
	defer unregister()
	subnet, _ := sessionSubnet(d, net)
	// the session's own token for the LLM gateway, good from this network
	tokenFile, tokenDone, err := a.llmSession(opts.Name, subnet, LLMLimits{})
	if err != nil {
		return err
	}
	defer tokenDone()
	opts.TokenFile = tokenFile
	started := time.Now()
	ended, checked := a.recordSession(sessionRecord{Container: opts.Name, Subnet: subnet, Key: HomeKey(root), Root: root,
		Dir: cwd, CaseDirs: caseDirs, EditorMissing: editorMissing})
	defer ended()
	opts.Network = net
	runArgs := append(prefix, BuildRunArgs(opts)...)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if a.S.Fetch {
		if ask == nil {
			a.tell(note("web tools: no approval dialog").at(noDialog).do("answer in a second terminal with 'ocbox approvals'"))
		} else {
			// serve approvals from this session while it runs (silently: the
			// TUI owns the terminal; decisions are in 'ocbox fetchlog')
			if a.S.DialogBell && isTerminal(os.Stderr) {
				ask = withBell(ask, bellAfter, os.Stderr)
			}
			go a.approvalBridge(ctx, d, ask, nil)
		}
	}
	stopForwards := a.startForwards(ctx, d, opts.Name, hostPorts)
	// the last thing before Docker mounts the folders
	if err := mountsUnchanged(cwd, root, projectMounts, editorMounts, a.S.EditorReadOnly, protect); err != nil {
		stopForwards()
		checked() // no session ran: nothing a later start has to catch up on
		return err
	}
	code, err := runDocker(dockerPath, runArgs)
	cancel() // no dialog or bell after the session
	// what follows is ocbox speaking again: not in the colours, on the screen
	// or behind the pending input the session left (terminal.go)
	resetTerminal(os.Stdin, os.Stderr, os.Stdout)
	forwardProblem, forwardUsed := stopForwards()
	if forwardProblem != "" {
		a.info("host ports not forwarded: %s", forwardProblem)
	}
	if forwardUsed != "" {
		a.info("host ports used: %s", forwardUsed)
	}
	ended()
	tokenDone()
	summed := a.sessionSummary(d, root, subnet, started)
	walk.again()
	warnedNew := scan.end(a, walk.find)
	warnedRebase := a.warnUnfinishedGit(cwd, sessionGitDirs(cwd, a.S.GitScan, walk.find))
	warnedCase := a.warnCaseLost(cwd, caseDirs)
	warnedEditor := a.warnEditorDirs(cwd, editorMissing)
	warnedHome := a.warnHomeConfig(root, "during this session", false)
	checked()
	if (summed || forwardProblem != "" || warnedNew || warnedRebase || warnedCase || warnedEditor || warnedHome) && ownConsoleWindow() {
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
	if err := os.WriteFile(p, []byte(conf), 0o600); err != nil {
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
			return neverMounted(dir, "ocbox's own files").at("holds: " + o)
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
		return "", note("image missing").at(image).do("ocbox build %s", variant)
	}
	return image, d.Run("pull", image)
}

// Open runs OpenCode in dir (the Explorer context menu calls
// `ocbox open "<folder>"`). Errors stay on screen until Enter, because the
// terminal window closes when ocbox exits.
func (a *App) Open(args []string) error {
	if len(args) == 0 || (len(args) > 1 && args[1] != "--") {
		return usageError("open", "ocbox open needs one directory")
	}
	if err := os.Chdir(args[0]); err != nil {
		return a.pauseOnError(err)
	}
	var pass []string
	if len(args) > 2 {
		pass = args[2:]
	}
	return a.pauseOnError(a.Run(false, pass))
}

// pauseOnError shows err and waits for Enter where ocbox runs in its own
// terminal window (Windows: started from Explorer). Elsewhere it returns err.
func (a *App) pauseOnError(err error) error {
	var code ExitCode
	if err == nil || errors.As(err, &code) || !ownConsoleWindow() {
		return err
	}
	fmt.Fprintf(a.Stderr, "%s\n\nPress Enter to close this window.", ErrorText(err))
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
	pruneLLMSessions(d, a.S.DataDir)
	pruneForwards(d)
	pool, _, err := a.networkPool(d)
	if err != nil {
		return err
	}
	infraNets := []struct {
		name string
		args []string
	}{{NetEgress, []string{"network", "create", "--label", "ocbox-sandbox=1", NetEgress}}}
	if a.S.Fetch {
		infraNets = append(infraNets, struct {
			name string
			args []string
		}{NetFetch, FetchNetworkArgs()})
	}
	var stale []string
	for _, n := range infraNets {
		old, err := a.ensureInfraNet(d, pool, n.name, n.args)
		if err != nil {
			return err
		}
		if old {
			stale = append(stale, n.name)
		}
	}
	if len(stale) > 0 {
		a.tell(note("networks still in the old address range (%s)", counted(len(stale), "network")).
			at(strings.Join(stale, ", ") + " (sessions are running)").
			do("ocbox restart (a running session keeps its network until it ends)"))
	}
	if !a.S.Fetch {
		return nil
	}
	// A network of this name that ocbox did not create (or an old one) may
	// have a route out: the fetcher would be past its egress container.
	if internal, err := d.Output(false, "network", "inspect", "-f", "{{.Internal}}", NetFetch); err == nil && strings.TrimSpace(internal) == "false" {
		return note("the fetcher's network is not internal: it would have a route out").at(NetFetch).do("ocbox down, then: docker network rm %s", NetFetch)
	}
	return nil
}

// infraConfigLabel holds a hash of what proxy, fetcher or LLM gateway was
// started with: its image, its arguments and (fetcher, gateway) its env file.
const infraConfigLabel = "ocbox-config"

// startInfra starts proxy, fetcher or LLM gateway if it is not running. A
// running one is replaced when its image or its settings changed since it
// started (a new key in the env file, OCBOX_FETCH_SEARCH_RESULTS, a pulled or built
// image) – nobody remembers `ocbox restart` after editing a file. With a
// session running it stays, because a restart cuts that session's
// downloads and waiting web requests; Up says so once.
func (a *App) startInfra(d *Docker, name, image, config string, extra ...string) error {
	return a.startInfraOn(d, NetEgress, nil, name, image, config, extra...)
}

// startInfraOn is startInfra with the first network of the container and
// the command to run instead of the image's own (nil: that one).
func (a *App) startInfraOn(d *Docker, network string, command []string, name, image, config string, extra ...string) error {
	id, _ := d.Output(false, "image", "inspect", "-f", "{{.Id}}", image)
	want := hashOf([]byte(strings.TrimSpace(id) + "\x00" + strings.Join(extra, "\x00") + "\x00" + config +
		"\x00" + network + "\x00" + strings.Join(command, "\x00")))
	if d.Running(name) {
		have, err := d.Output(false, "inspect", "-f", `{{index .Config.Labels "`+infraConfigLabel+`"}}`, name)
		if err != nil || strings.TrimSpace(id) == "" || strings.TrimSpace(have) == want {
			return nil
		}
		if out, _ := d.Output(false, "ps", "-q", "--filter", "label=ocbox-sandbox-session=1"); strings.TrimSpace(out) != "" {
			a.infraStale = append(a.infraStale, name)
			return nil
		}
		a.info("restarting %s: its image or settings changed", name)
	}
	_ = d.Quiet("rm", "-f", name)
	args := []string{"run", "-d", "--name", name, "--label", "ocbox-sandbox=1", "--label", infraConfigLabel + "=" + want,
		"--restart", "unless-stopped",
		"--network", network, "--security-opt", "no-new-privileges",
		"--memory", "512m", "--pids-limit", "256",
		// bounded logs (docker's default json-file grows forever)
		"--log-driver", "local", "--log-opt", "max-size=10m", "--log-opt", "max-file=3"}
	args = append(args, extra...)
	args = append(args, image)
	args = append(args, command...)
	if out, err := d.Output(true, args...); err != nil {
		return note("container did not start: %s", name).at(most(strings.Split(strings.TrimSpace(out), "\n"), 8)...).at(err.Error())
	}
	if slices.Contains(infraNames, name) {
		connectInfra(d, name) // sessions that kept running across ocbox down / ocbox up
	}
	return nil
}

// startFetchEgress starts the fetcher's way out: a container from the
// fetcher image that runs egress.py instead of the fetcher, without its
// env file (no search key) and in no session network. It is the only one
// in both NetEgress and NetFetch.
func (a *App) startFetchEgress(d *Docker) error {
	if err := a.startInfraOn(d, NetEgress, []string{"python", "-I", "/app/egress.py"}, FetchEgressName, a.S.ImageFetch(), "",
		"--cap-drop", "ALL", "--read-only"); err != nil {
		return err
	}
	nets, _ := d.Output(false, "inspect", "-f", "{{range $k, $v := .NetworkSettings.Networks}}{{println $k}}{{end}}", FetchEgressName)
	if slices.Contains(strings.Fields(nets), NetFetch) {
		return nil
	}
	if out, err := d.Output(true, "network", "connect", "--alias", FetchEgressName, NetFetch, FetchEgressName); err != nil {
		return wrapOut(err, out)
	}
	return nil
}

// Up starts the egress proxy, the LLM gateway and the research fetcher (if
// not running).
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
	a.infraStale = nil
	defer func() {
		// Every time, not only after ocbox started a container again itself:
		// Docker does that too after a crash (restart policy), and the
		// container can come back with another address in the network of a
		// session. The list of the proxy would then keep the old one.
		a.refreshSessionInfra(d)
		if len(a.infraStale) > 0 {
			a.tell(note("old image or settings still running (%s)", counted(len(a.infraStale), "container")).
				at(strings.Join(a.infraStale, ", ") + " (sessions are running)").do("ocbox restart"))
		}
	}()
	if err := a.startInfra(d, ProxyName, a.S.ImageProxy(), "",
		"--cap-drop", "ALL", "--cap-add", "SETUID", "--cap-add", "SETGID", "--cap-add", "CHOWN",
		"--cap-add", "DAC_OVERRIDE", "--cap-add", "KILL",
		"-v", allowDir+":/etc/squid/allowlist.user.d:ro",
		"-v", sessDir+":/etc/squid/sessions:ro"); err != nil {
		return err
	}
	_, fetchEnv, err := a.splitEnvFiles()
	if err != nil {
		return err
	}
	// the LLM gateway: the only one that holds the key of the LLM server.
	// host.docker.internal: an LLM server on this computer (e.g. Ollama) is
	// reachable for the gateway under that name, also on Linux.
	// It reads the tokens of the sessions from a directory that only this
	// user opens, so it runs as this user.
	llmEnv := a.llmEnvFile()
	env, _ := os.ReadFile(llmEnv)
	llmSessions := llmSessionDir(a.S.DataDir)
	llmCounts := llmCountDir(a.S.DataDir)
	for _, dir := range []string{llmSessions, llmCounts} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	llmArgs := append([]string{"--cap-drop", "ALL", "--read-only", "--env-file", llmEnv,
		"--add-host", "host.docker.internal:host-gateway",
		"-v", llmSessions + ":" + LLMSessionsMount + ":ro",
		"-v", llmCounts + ":" + LLMCountsMount}, UserArgs()...)
	if err := a.startInfra(d, LLMName, a.S.ImageLLM(), string(env), llmArgs...); err != nil {
		return err
	}
	if a.S.Fetch {
		if err := a.startFetchEgress(d); err != nil {
			return err
		}
		// OCBOX_FETCH_EGRESS after the env file: a line there cannot point
		// the fetcher somewhere else. OCBOX_LLM_HOST: research_fetch refuses
		// the LLM server, the sandbox reaches it only through the gateway
		// (also set when empty, so the env file cannot name another one).
		// A new gateway image with another server changes these arguments,
		// and startInfraOn starts the fetcher again.
		args := []string{"--cap-drop", "ALL", "--read-only", "--tmpfs", "/tmp", "--env-file", fetchEnv,
			"-e", "OCBOX_FETCH_EGRESS=" + FetchEgressAddr,
			"-e", "OCBOX_LLM_HOST=" + upstreamHostName(a.llmUpstream(d))}
		if !a.S.FetchSearchResults {
			args = append(args, "-e", "APPROVE_SEARCH_RESULTS=0")
		}
		env, _ := os.ReadFile(fetchEnv)
		// no NetEgress: the fetcher's networks are all internal
		return a.startInfraOn(d, NetFetch, nil, FetchName, a.S.ImageFetch(), string(env), args...)
	}
	return nil
}

// Restart stops proxy, fetcher and LLM gateway and starts them again. Open
// sessions are connected again (connectInfra).
func (a *App) Restart() error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	_ = d.Quiet(append([]string{"rm", "-f"}, allInfra...)...)
	if err := a.Up(); err != nil {
		return err
	}
	a.info("proxy, fetcher and LLM gateway restarted")
	return nil
}

// VersionInfo prints the version of ocbox and, when docker answers, the
// OpenCode version and age of the default variant's image – without
// starting a container.
func (a *App) VersionInfo() error {
	fmt.Fprintf(a.Stdout, "ocbox %s\n", Version)
	d, err := FindDocker(a.Stdout, a.Stderr)
	if err != nil {
		return nil
	}
	image := a.S.ImageMain(a.S.DefaultVariant)
	out, err := d.Output(false, "image", "inspect", "-f", `{{index .Config.Labels "`+OpenCodeLabel+`"}}	{{.Created}}`, image)
	if err != nil {
		fmt.Fprintf(a.Stdout, "image %s: not present\n", image)
		return nil
	}
	oc, created, _ := strings.Cut(strings.TrimSpace(out), "\t")
	line := "image " + image
	if oc != "" {
		line += ": OpenCode " + oc
	}
	if t, err := time.Parse(time.RFC3339Nano, created); err == nil {
		line += ", built " + ago(time.Since(t))
	}
	fmt.Fprintln(a.Stdout, line)
	return nil
}

// Down stops proxy, fetcher and LLM gateway.
func (a *App) Down() error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	// sessions that still run are not stopped, but they are cut off: say so,
	// OpenCode in them only shows connection errors
	sessions := runningSessions(d)
	_ = d.Quiet(append([]string{"rm", "-f"}, allInfra...)...)
	a.info("proxy, fetcher and LLM gateway stopped")
	if len(sessions) > 0 {
		a.tell(note("running sessions are without network and model now (%d)", len(sessions)).do("'ocbox up' connects them again"))
	}
	return nil
}

// runningSessions are the names of the session containers that run.
func runningSessions(d *Docker) []string {
	out, err := d.Output(false, "ps", "--filter", "label=ocbox-sandbox-session=1", "--format", "{{.Names}}")
	if err != nil {
		return nil
	}
	return strings.Fields(out)
}

// Allowlist ---------------------------------------------------------------------

func (a *App) reloadProxy() { a.reloadProxyOut(true) }

// reloadProxyQuiet reloads without the summary line (session start/end).
func (a *App) reloadProxyQuiet() { a.reloadProxyOut(false) }

func (a *App) reloadProxyOut(verbose bool) {
	out, err := a.reloadProxyErr()
	if err != nil {
		a.caution(messageOf(err).do("ocbox restart"))
	} else if verbose {
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			if strings.HasPrefix(l, "allowlist:") {
				a.info("%s", l)
			}
		}
	}
}

// reloadProxyErr makes the proxy read the allowlists and session files
// again and returns what it printed. A proxy that is not running is no
// error: there is nothing to reload, and a session has no way out.
func (a *App) reloadProxyErr() (string, error) {
	d, err := a.dockerCLI()
	if err != nil || !d.Running(ProxyName) {
		return "", nil
	}
	out, err := d.Output(true, "exec", ProxyName, "reload-allowlist")
	if err != nil {
		return "", note("proxy did not load the allowlists").at(most(strings.Split(strings.TrimSpace(out), "\n"), 8)...).at(err.Error())
	}
	return out, nil
}

// Allow adds hosts to the personal allowlist and reloads the proxy.
func (a *App) Allow(args []string) error {
	path, key, root, hosts, err := a.allowScope(args)
	if err != nil {
		return err
	}
	named := len(hosts) > 0
	if !named {
		if hosts, err = a.pickBlocked(key, root); err != nil || len(hosts) == 0 {
			return err
		}
	}
	norm := make([]string, 0, len(hosts))
	for _, h := range hosts {
		n, err := NormalizeHost(h)
		if err != nil {
			return err
		}
		norm = append(norm, n)
	}
	if llm := a.llmHost(); llm != "" {
		for _, h := range norm {
			if coversHost(h, llm) {
				return note("LLM server not added: it never goes on the allowlist").at(h).why("warnings")
			}
		}
	}
	if err := a.confirmEntries(norm, key, root); err != nil {
		return err
	}
	if key == "" {
		if _, err := AddHosts(path, norm, time.Now()); err != nil {
			return err
		}
	} else if _, err := addProjectHosts(a.S.ConfigDir, key, root, norm, time.Now()); err != nil {
		return err
	}
	// what the proxy saw of a host the user named: the list offered by
	// pickBlocked holds nothing else
	var hits []blockedHit
	seen := false
	if d, err := a.dockerCLI(); named && err == nil && d.Running(ProxyName) {
		if hits, seen = blockedHits(d, "2h"), true; key != "" {
			hits, _ = a.projectHits(hits, key)
		}
	}
	for _, h := range norm {
		m := note("allowed %s: %s", scopeName(key, root), h)
		if seen {
			m.at(blockedBefore(hits, h))
		}
		a.tell(m)
	}
	if key != "" {
		if _, err := ExecGit(root, "rev-parse", "--git-dir"); err != nil {
			a.tell(note("no git repository here: the entry counts for this folder only").at(root).do("for all projects: ocbox allow -g <host>"))
		}
	}
	a.reloadProxy()
	return nil
}

// confirmEntries looks at the entries `ocbox allow` is about to add
// (EntryRisk). One the proxy never connects to is refused: it would look
// allowed and not work. One that opens more than a host on the internet is
// added only after a yes in the terminal that names what it opens: the
// request often comes from the agent ("please run ocbox allow …").
func (a *App) confirmEntries(entries []string, key, root string) error {
	for _, h := range entries {
		if never, _ := EntryRisk(h); never != "" {
			return note("not added: the proxy never connects to %s", never).at(h).do("%s", forwardHint(h))
		}
	}
	for _, h := range entries {
		_, broad := EntryRisk(h)
		if broad == "" {
			continue
		}
		if !a.interactive() {
			return note("broad entry not added without a terminal").at(h+": "+broad).do("run 'ocbox allow %s' in a terminal", h)
		}
		a.tell(note("this entry %s", broad).at(visible(h)))
		fmt.Fprintf(a.Stderr, "Allow it %s? [y/N] ", scopeName(key, root))
		if !isYes(readLine(a.stdin())) {
			return errors.New("nothing allowed")
		}
	}
	return nil
}

// readLine reads one line without reading ahead, so that the next question
// finds the rest of the input.
func readLine(r io.Reader) string {
	var line []byte
	b := make([]byte, 1)
	for {
		n, err := r.Read(b)
		if n == 1 && b[0] == '\n' {
			break
		}
		if n == 1 {
			line = append(line, b[0])
		}
		if err != nil {
			break
		}
	}
	return strings.TrimSpace(string(line))
}

// pickBlocked is `ocbox allow` without a host: it lists what the proxy denied
// in the last 2 hours (for the project key, or with -g for all projects)
// and asks which of these hosts to allow. The names come from the sandbox,
// so nothing is preselected and Enter allows none.
func (a *App) pickBlocked(key, root string) ([]string, error) {
	d, err := a.dockerCLI()
	if err != nil {
		return nil, err
	}
	if !a.interactive() || !d.Running(ProxyName) {
		return nil, errNoHosts
	}
	hits := blockedHits(d, "2h")
	scope := "for all projects"
	if key != "" {
		hits, _ = a.projectHits(hits, key)
		scope = "for project " + ProjectName(root)
	}
	var hosts []string
	for _, hc := range countHits(hits) {
		n, err := NormalizeHost(allowArg(hc.Host))
		if err != nil || slices.Contains(hosts, n) || len(hosts) >= 20 {
			continue
		}
		// not what `ocbox allow` refuses anyway (loopback, ocbox's own containers)
		if never, _ := EntryRisk(n); never == "" {
			hosts = append(hosts, n)
		}
	}
	if len(hosts) == 0 {
		return nil, note("nothing was blocked %s in the last 2h", scope).do("name the host: ocbox allow [-g] <host>[:port]")
	}
	fmt.Fprintf(a.Stderr, "ocbox: the proxy blocked these hosts %s in the last 2h:\n\n", scope)
	for i, h := range hosts {
		fmt.Fprintf(a.Stderr, "  %2d  %s\n", i+1, visible(h))
	}
	fmt.Fprint(a.Stderr, "\nThe names come from the sandbox: allow only hosts you know and the project needs.\nAllow which? (numbers like 1 3, a = all, Enter = none) ")
	line := readLine(a.stdin())
	var picked []string
	for _, f := range strings.FieldsFunc(line, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' || r == '\r' || r == '\n' }) {
		if f == "a" || f == "all" {
			return hosts, nil
		}
		n, err := strconv.Atoi(f)
		if err != nil || n < 1 || n > len(hosts) {
			return nil, note("nothing allowed: %q is not a number from the list", f)
		}
		if !slices.Contains(picked, hosts[n-1]) {
			picked = append(picked, hosts[n-1])
		}
	}
	if len(picked) == 0 {
		a.info("nothing allowed")
	}
	return picked, nil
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
			// whatever stands in the file can be taken out of it, also a
			// line from before the entries were checked this strictly
			n = strings.ToLower(strings.TrimSpace(h))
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
	var missing []string
	for _, h := range norm {
		if h = visible(h); !slices.Contains(removed, h) && !slices.Contains(missing, h) {
			missing = append(missing, h)
		}
	}
	if len(missing) > 0 {
		if key == "" {
			a.tell(note("not on your global allowlist (%d)", len(missing)).at(missing...).
				do("an entry of the list in the proxy image changes in the repo only"))
		} else {
			a.tell(note("not on the allowlist of this project (%d)", len(missing)).at(missing...).
				do("a global entry: ocbox disallow --global <host>"))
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
	// an entry `ocbox allow` wrote shows since when it is on the list
	list := func(entries []string, path string) {
		dates := addedDates(path)
		for _, e := range entries {
			if day := dates[e]; day != "" {
				e += "  # added " + day
			}
			fmt.Fprintln(a.Stdout, e)
		}
	}
	user := UserAllowlist(a.S.ConfigDir)
	fmt.Fprintln(a.Stdout, "# global (all projects)")
	if !d.Running(ProxyName) {
		// the proxy merges its built-in list with the user's: show at least that one
		fmt.Fprintln(a.Stdout, "# (proxy not running: only your own entries, without the list built into the proxy image – ocbox up)")
		list(ReadAllowlist(user), user)
	} else {
		out, err := d.Output(false, "exec", ProxyName, "sh", "-c",
			`cat /run/squid/allow-domains.txt; grep -v "^192.0.2.255/32$" /run/squid/allow-ips.txt; cat /run/squid/allow-ports.txt 2>/dev/null; true`)
		if err != nil {
			return err
		}
		list(strings.Fields(out), user)
	}
	_, key, root, _, err := a.allowScope(nil)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "\n# project %s (%s)\n", ProjectName(root), root)
	project := ProjectAllowlist(a.S.ConfigDir, key)
	list(ReadAllowlist(project), project)
	return nil
}

// Blocked shows which hosts the proxy denied for the current project (-a:
// for all projects), and the commands that would allow them.
func (a *App) Blocked(args []string) error {
	since, all := "2h", false
	for _, x := range args {
		switch x {
		case "-a", "--all":
			all = true
		default:
			if strings.HasPrefix(x, "-") {
				return usageError("blocked", "unknown option %q", x)
			}
			since = x
		}
	}
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	if !d.Running(ProxyName) {
		return note("proxy not running").do("ocbox up")
	}
	hits := blockedHits(d, since)
	if all {
		hosts := a.printBlockedByProject(hits)
		if hosts == 0 {
			a.say("nothing blocked in the last %s", since)
		}
		return nil
	}
	_, key, root, _, err := a.allowScope(nil)
	if err != nil {
		return err
	}
	mine, others := a.projectHits(hits, key)
	hosts := countHits(mine)
	a.printBlocked(a.Stdout, hosts)
	if len(hosts) == 0 {
		a.say("nothing blocked for project %s in the last %s", ProjectName(root), since)
	} else {
		a.printAllowHints(a.Stdout, hosts)
	}
	if others > 0 {
		a.report(note("more requests were blocked for other projects (%d)", others).do("all of them: ocbox blocked -a"))
	}
	return nil
}

// projectHits splits the hits: those of the project key, and the number of
// the others. A hit ocbox cannot place (no record of its session) counts
// for the project when no session of another project had that address, so
// that nothing gets lost.
func (a *App) projectHits(hits []blockedHit, key string) (mine []blockedHit, others int) {
	recs := loadSessionRecords(a.S.DataDir)
	for _, hit := range hits {
		if r := recordFor(recs, hit.IP, hit.Time); r == nil || r.Key == key {
			mine = append(mine, hit)
		} else {
			others++
		}
	}
	return mine, others
}

// printBlockedByProject lists the hits of every project under its name and
// returns the number of lines.
func (a *App) printBlockedByProject(hits []blockedHit) int {
	recs := loadSessionRecords(a.S.DataDir)
	byProject := map[string][]blockedHit{}
	var order []string
	for _, hit := range hits {
		name := "(unknown session)"
		if r := recordFor(recs, hit.IP, hit.Time); r != nil {
			name = r.Root
		}
		if _, ok := byProject[name]; !ok {
			order = append(order, name)
		}
		byProject[name] = append(byProject[name], hit)
	}
	slices.Sort(order)
	n := 0
	for _, name := range order {
		fmt.Fprintf(a.Stdout, "# %s\n", visible(name))
		hosts := countHits(byProject[name])
		a.printBlocked(a.Stdout, hosts)
		n += len(hosts)
	}
	if n > 0 {
		fmt.Fprintln(a.Stdout, "\nTo allow a host, run 'ocbox allow <host>' in the folder of its project (ocbox blocked there shows the lines to copy).")
	}
	return n
}

// recentlyBlocked are the hosts the proxy denied lately, for all projects
// (ocbox doctor).
func (a *App) recentlyBlocked(d *Docker, since string) []HostCount {
	if !d.Running(ProxyName) {
		return nil
	}
	return countHits(blockedHits(d, since))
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

// Logs follows the log of an infra container. The lines hold what the
// sandbox sent (URLs, also refused ones), so they are not passed to the
// terminal as they are: control and invisible characters are shown as
// escapes (visible).
func (a *App) Logs(name, since string) error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	return runFiltered(d.Path, []string{"logs", "-f", "--since", since, name}, a.Stdout, a.Stderr)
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
	return "", note("repo checkout not found").do("set OCBOX_REPO or run 'ocbox build' inside the repo")
}

// Build builds proxy, fetcher, LLM gateway and the given variants from the repo, or
// with --project the image of the current project (always, without cache).
func (a *App) Build(variants []string) error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	if len(variants) > 0 && variants[0] == "--project" {
		if len(variants) > 1 {
			return usageError("build", "--project takes no other argument")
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
			return unknownVariant(v)
		}
	}
	conf, warns, err := LoadBuildConf(repo)
	if err != nil {
		return err
	}
	for _, w := range warns {
		a.caution(w.at("in " + filepath.Join(repo, "build.conf")))
	}
	if !fileExists(filepath.Join(repo, "build.conf")) && conf["LLM_BASE_URL"] == "" {
		a.caution(note("no build.conf: the image gets the example LLM URL and model").at(filepath.Join(repo, "build.conf")).
			do("copy build.conf.example to build.conf and fill it in"))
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
	for _, e := range teamAllowlistCovers(repo, conf["LLM_BASE_URL"]) {
		a.caution(note("an allowlist file of the proxy image names the LLM server").at("proxy/allowlist.d/" + e).do("remove the entry").why("warnings"))
	}
	if err := checkLLMAPI(conf["LLM_API"]); err != nil {
		return err
	}
	for _, k := range []string{"LLM_SERVER_TOOLS", "LLM_STRICT"} {
		if v := conf[k]; v != "" && v != "0" && v != "1" {
			return fmt.Errorf("build.conf: %s must be 0 or 1 (got %q)", k, visible(v))
		}
	}
	if v := conf["NETWORK_POOL"]; v != "" {
		if _, err := parseNetworkPool(v); err != nil {
			return fmt.Errorf("build.conf: NETWORK_POOL %s: %w", visible(v), err)
		}
	}
	if conf["LLM_SERVER_TOOLS"] == "1" && conf["LLM_STRICT"] == "1" {
		return note("build.conf: LLM_STRICT=1 has no effect with LLM_SERVER_TOOLS=1").
			at("LLM_SERVER_TOOLS=1 turns the check of requests off").do("set one of them")
	}
	// fetcher and LLM gateway need the corporate CA too
	certs, _ := filepath.Glob(filepath.Join(repo, "image", "certs", "*.crt"))
	for _, c := range certs {
		for _, dir := range []string{"fetch", "llm"} {
			dst := filepath.Join(repo, dir, "certs", filepath.Base(c))
			if !fileExists(dst) {
				if data, err := os.ReadFile(c); err == nil {
					_ = os.WriteFile(dst, data, 0o644)
				}
			}
		}
	}
	if err := d.Run("build", "-t", a.S.ImageProxy(), filepath.Join(repo, "proxy")); err != nil {
		return err
	}
	if err := d.Run("build", "-t", a.S.ImageFetch(), filepath.Join(repo, "fetch")); err != nil {
		return err
	}
	// the URL of the LLM server is in the gateway image only: the sandbox
	// images name the gateway
	llm := []string{"build"}
	for _, k := range GatewayConfKeys {
		if conf[k] != "" {
			llm = append(llm, "--build-arg", k+"="+conf[k])
		}
	}
	if err := d.Run(append(llm, "-t", a.S.ImageLLM(), filepath.Join(repo, "llm"))...); err != nil {
		return err
	}
	for _, v := range variants {
		args := []string{"build", "--target", v}
		for _, k := range BuildConfKeys {
			if conf[k] != "" && !slices.Contains(GatewayConfKeys, k) {
				args = append(args, "--build-arg", k+"="+conf[k])
			}
		}
		args = append(args, "-t", a.S.ImageMain(v), filepath.Join(repo, "image"))
		if err := d.Run(args...); err != nil {
			return err
		}
	}
	a.tell(note("images built").at("proxy, fetcher and LLM gateway use them from the next start on").do("ocbox restart, to use them now"))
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
		return note("no Dockerfile of the project").at(filepath.Join(root, ProjectDir, "Dockerfile")).do("ocbox project init")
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

// checkBaseURL: the URL of the LLM server becomes OCBOX_LLM_UPSTREAM of the
// gateway image, readable for everyone who has the image, and the gateway
// refuses to start with one it cannot use (llm/main.go). So the same rules
// apply here, before anything is built: an http(s) URL with a host, without
// user or password (the key belongs in the env file), query or fragment, and
// without quotes, backslashes or whitespace. Empty = the image's example
// URL. The messages do not repeat the URL: it may hold a password.
func checkBaseURL(u string) error {
	if u == "" {
		return nil
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return errors.New("build.conf: LLM_BASE_URL must start with http:// or https://")
	}
	if strings.ContainsAny(u, "\"\\#& ") || strings.IndexFunc(u, unicode.IsSpace) >= 0 || strings.IndexFunc(u, unicode.IsControl) >= 0 {
		return errors.New("build.conf: LLM_BASE_URL must not contain \" \\ # & or spaces")
	}
	p, err := url.Parse(u)
	switch {
	case err != nil || p.Hostname() == "":
		return errors.New("build.conf: LLM_BASE_URL names no host")
	case p.User != nil:
		return note("build.conf: LLM_BASE_URL must not contain a user or password").do("put the key of the server into the env file (OCBOX_LLM_API_KEY)")
	case p.RawQuery != "" || p.ForceQuery:
		return errors.New("build.conf: LLM_BASE_URL must not contain a query (?...)")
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
# the root file system is read-only and OpenCode creates its data directory
# even for --version: it gets a home under /tmp
echo "--- opencode: $(HOME=/tmp/home XDG_DATA_HOME=/tmp/home/data XDG_CONFIG_HOME=/tmp/home/config XDG_STATE_HOME=/tmp/home/state XDG_CACHE_HOME=/tmp/home/cache opencode --version 2>&1 | tail -n 1)"
printf "%-40s" "direct (no proxy) https://example.com:"; if curl -s -o /dev/null -m 5 --noproxy "*" https://example.com; then echo "REACHABLE (bad!)"; bad=1; else echo "blocked (good)"; fi
printf "%-40s" "via proxy https://example.com:"; c=$(curl -s -o /dev/null -w "%{http_code}" -m 10 https://example.com); [ "$c" = 000 ] || [ "$c" = 403 ] && echo "blocked (good, not allowlisted)" || echo "HTTP $c (allowlisted?)"
printf "%-40s" "DNS example.com inside sandbox:"; if getent hosts example.com >/dev/null; then echo "RESOLVES (bad: data can leave in DNS queries)"; bad=1; else echo "no external DNS (good)"; fi
printf "%-40s" "fetcher http://ocbox-fetch:8000:"; for i in 1 2 3 4 5 6 7 8 9 10; do c=$(curl -s -o /dev/null -w "%{http_code}" -m 5 http://ocbox-fetch:8000/mcp); [ "$c" != 000 ] && break; sleep 1; done; [ "$c" != 000 ] && echo "up (HTTP $c)" || echo "DOWN"
# the LLM server, the way OpenCode reaches it: through the LLM gateway, which puts in the key of the env file
# (-m: longer than the 30 seconds the gateway tries to connect, so that its answer arrives)
url=$(sed -n 's/^ *"baseURL": *"\([^"]*\)".*/\1/p' /etc/opencode/opencode.jsonc | head -n 1)
up=${OCBOX_LLM_UPSTREAM:-the LLM server}
printf "%-40s" "LLM server:"
if [ "$url" != "$OCBOX_LLM_URL" ]; then echo "this image does not use the LLM gateway (!) (baseURL '$url') – image too old or not built from this version: ocbox build / ocbox pull"
else
  if grep -q 'anthropic-compatible' /etc/opencode/opencode.jsonc; then
    r=$(curl -s -o /dev/null -w "%{http_code} %header{x-ocbox-llm}" --connect-timeout 10 -m 40 -H "x-api-key: $OCBOX_LLM_API_KEY" -H "anthropic-version: 2023-06-01" "$url/models")
  else
    r=$(curl -s -o /dev/null -w "%{http_code} %header{x-ocbox-llm}" --connect-timeout 10 -m 40 -H "Authorization: Bearer $OCBOX_LLM_API_KEY" "$url/models")
  fi
  c=${r%% *}; gw=${r#* }
  case "$c/$gw" in
    000/*) echo "LLM gateway ocbox-llm NOT reachable (!) – ocbox restart, then: docker logs ocbox-llm" ;;
    */upstream) echo "$up NOT reachable from the LLM gateway (!) (host name, port, certificate or server down? details: docker logs ocbox-llm)" ;;
    */token) echo "the LLM gateway does not accept the token of this session (!) – ocbox restart; if that does not help, ocbox and the gateway image are of different versions: ocbox build / ocbox pull" ;;
    */?*) echo "the LLM gateway refused the request (!) ($gw, HTTP $c)" ;;
    2*/) echo "$up ok (HTTP $c, key accepted)" ;;
    401/) echo "$up reachable, but the key was rejected (!) (HTTP 401) – check OCBOX_LLM_API_KEY in the env file" ;;
    403/) echo "$up HTTP 403 (!) – the key has no access" ;;
    404/|405/) echo "$up reachable (HTTP $c for /models, this server has no model list; key not checked)" ;;
    *) echo "$up HTTP $c (!)" ;;
  esac
fi
# the TLS name check of the proxy: a CONNECT to a host that ocbox allowed for this check alone, with another
# name in the TLS handshake. ocbox reads in the proxy log what became of it (tlsNameVerdict). 403: the proxy
# has not loaded the entry yet
if [ -n "$OCBOX_TLS_ALLOWED" ]; then for i in 1 2 3 4 5 6 7 8 9 10; do c=$(curl -sk -o /dev/null -w "%{http_connect}" -m 10 --connect-to "$OCBOX_TLS_OTHER:443:$OCBOX_TLS_ALLOWED:443" "https://$OCBOX_TLS_OTHER/"); [ "$c" != 403 ] && [ "$c" != 000 ] && break; sleep 1; done; fi
# the host itself: a helper in the host's network listens on OCBOX_PROBE_PORT on all addresses and counts who gets through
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
	a.say("variant: %s  image: %s", variant, a.S.ImageMain(variant))
	name := fmt.Sprintf("ocbox-doctor-%d", os.Getpid())
	pool, poolFrom, err := a.networkPool(d)
	if err != nil {
		return err
	}
	network, err := createSessionNet(d, pool, name)
	if err != nil {
		return fmt.Errorf("session network: %w", err)
	}
	defer removeSessionNet(d, network)
	if subnet, err := sessionSubnet(d, network); err == nil {
		// so that what the checks below get denied shows up under no project
		ended, _ := a.recordSession(sessionRecord{Container: name, Subnet: subnet, Root: "(ocbox doctor)"})
		defer ended()
	}
	// Does the proxy check the name in a TLS handshake? The session of this
	// check gets an allowlist of its own with one host that does not exist.
	tlsAllowed, tlsOther, tlsDone, tlsErr := a.doctorTLSEntry(d, name, network)
	defer tlsDone()
	// Can the session reach the host? Without inhibit_ipv4 (older Docker)
	// the bridge of the network has an address on the host, and everything
	// listening on 0.0.0.0 there is reachable. A helper listens where the
	// bridges are and counts (hostProbe).
	probePort, probeHits, probeDone, probeErr := hostProbe(d, a.S.ImageLLM(), name+"-probe")
	defer probeDone()
	// the same limits as a session (BuildRunArgs), and the same extra
	// arguments: what they switch off is switched off for the checks too
	args := []string{"run", "--rm", "--name", name, "--network", network}
	args = append(args, UserArgs()...)
	if sandboxEnv, _, err := a.splitEnvFiles(); err == nil {
		args = append(args, "--env-file", sandboxEnv)
	}
	// a token for the LLM gateway, as in a session, for the LLM check
	if subnet, err := sessionSubnet(d, network); err == nil {
		if tokenFile, tokenDone, err := a.llmSession(name, subnet, LLMLimits{}); err == nil {
			defer tokenDone()
			args = append(args, "--env-file", tokenFile)
		}
	}
	args = append(args, "-e", "OCBOX_LLM_URL="+LLMURL, "-e", "OCBOX_LLM_UPSTREAM="+a.llmUpstream(d))
	args = append(args, "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--read-only", "--tmpfs", "/tmp:mode=1777",
		"-e", "HTTP_PROXY="+ProxyURL, "-e", "HTTPS_PROXY="+ProxyURL, "-e", "NO_PROXY="+NoProxy,
		"-e", "OCBOX_PROBE_ADDRS="+strings.Join(probeAddrs(d, network), " "), "-e", fmt.Sprintf("OCBOX_PROBE_PORT=%d", probePort),
		"-e", "OCBOX_TLS_ALLOWED="+tlsAllowed, "-e", "OCBOX_TLS_OTHER="+tlsOther)
	args = append(args, a.S.DockerArgs...)
	args = append(args, "--entrypoint", "sh", a.S.ImageMain(variant), "-c", doctorScript)
	// the checks print as they go; a copy tells the summary what they found
	var checks, rest strings.Builder
	shown := d.Stdout
	d.Stdout = io.MultiWriter(shown, &checks)
	runErr := d.Run(args...)
	d.Stdout = shown
	failed := false
	line := func(k, v string) {
		fmt.Fprintf(a.Stdout, "%-40s%s\n", k, v)
		fmt.Fprintln(&rest, v)
	}
	if strings.Contains(checks.String(), llmNotReached) {
		label := "LLM server, cause:"
		for _, l := range a.llmCause(d, pool) {
			line(label, l)
			label = ""
		}
	}
	switch {
	case probeErr != nil:
		line("host via the session network:", "not tested (!) ("+probeErr.Error()+")")
	case probeHits() > 0:
		line("host via the session network:", "REACHABLE (bad! services on this computer are open to the sandbox – Docker too old for inhibit_ipv4?)")
		failed = true
	default:
		line("host via the session network:", "not reachable (good)")
	}
	if pool.IsValid() {
		line("address range of the networks:", pool.String()+" ("+poolFrom+")")
	} else {
		line("address range of the networks:", "chosen by Docker")
	}
	// what changes the sandbox from outside (status.go)
	if len(a.S.DockerArgs) > 0 {
		extra := visible(strings.Join(a.S.DockerArgs, " "))
		if risky := riskyDockerArgs(a.S.DockerArgs); len(risky) > 0 {
			extra += " (!) – " + strings.Join(risky, ", ") + " switch off parts of the sandbox; the checks above ran with them"
		}
		line("extra docker arguments:", extra)
	}
	if len(a.S.FromEnv) > 0 {
		line("settings from the environment:", visible(strings.Join(a.S.FromEnv, ", "))+" – they win over the settings file")
	}
	if startedAsRoot() {
		line("user of the sandbox:", "root (!) – ocbox was started as root; start it as your own user")
	}
	switch verdict, state := a.doctorTLSName(d, tlsAllowed, tlsOther, tlsErr); state {
	case tlsNameBad:
		line("TLS name check of the proxy:", verdict)
		failed = true
	default:
		line("TLS name check of the proxy:", verdict)
	}
	if hint := a.llmKeyHint(); hint != "" {
		line("LLM API key:", hint)
	}
	key := ""
	if root := ProjectRoot(cwd, ExecGit); root != "" {
		key = HomeKey(root)
	}
	if env, ok := a.llmImageEnv(d); ok {
		line("requests to the model:", llmFilterInfo(env))
	}
	if llm, remove := a.llmHostAllowed(key); len(remove) > 0 {
		line("LLM server on the allowlist:", llm+" (!) – the agent reaches every path of it past the LLM gateway: "+strings.Join(remove, "; "))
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
		// also with a fetcher too old for the approval bridge: that one has
		// a route out of its own
		state, routeOut := fetchEgressState(d)
		line("fetcher egress:", state)
		failed = failed || routeOut
		a.doctorApprovals(d, line)
	}
	if hosts := withoutDoctorHosts(a.recentlyBlocked(d, "10m")); len(hosts) > 0 {
		a.say("blocked by the proxy in the last 10 minutes:")
		a.printBlocked(a.Stdout, hosts)
	}
	if failed || runErr != nil {
		return note("a check of the isolation failed").do("see the lines marked bad above")
	}
	// the last line is the answer to "can I start?"
	if n := strings.Count(checks.String()+rest.String(), "(!)"); n > 0 {
		a.report(note("problems found (%d)", n).do("see the lines marked (!) above"))
	} else {
		a.report(note("all good").do("cd <project> && ocbox"))
	}
	return nil
}

// llmKey is OCBOX_LLM_API_KEY of the user's env file.
func (a *App) llmKey() string {
	data, _ := os.ReadFile(filepath.Join(a.S.ConfigDir, "env"))
	_, llm := SplitEnv(string(data), LLMEnvKeys)
	for _, l := range strings.Split(llm, "\n") {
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

// splitEnvFiles writes the user's env file as three files under DataDir/run:
// one for the sandbox without the keys, one for the fetcher with the search
// API keys and one for the LLM gateway with the LLM key (llmEnvFile). What
// the sandbox presents to the gateway instead of the key is not in here:
// every session gets a token of its own (llmSession). All are rewritten on
// every call (0600), each in one step: a container that starts at the same
// moment reads the old file or the new one, never half of one.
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
	sb, llm := SplitEnv(sb, LLMEnvKeys)
	sandbox, fetch = filepath.Join(dir, "sandbox.env"), filepath.Join(dir, "fetch.env")
	for p, data := range map[string]string{sandbox: sb, fetch: fe, a.llmEnvFile(): llm} {
		if err := writePrivate(p, data); err != nil {
			return "", "", err
		}
	}
	return sandbox, fetch, nil
}

// llmEnvFile is the env file of the LLM gateway (written by splitEnvFiles).
func (a *App) llmEnvFile() string { return filepath.Join(a.S.DataDir, "run", "llm.env") }

// llmUpstream is the LLM server the gateway image forwards to ("" = image
// missing or without one), for the messages of `ocbox doctor`.
func (a *App) llmUpstream(d *Docker) string {
	env, _ := a.llmImageEnv(d)
	if v := env["OCBOX_LLM_UPSTREAM"]; visible(v) == v {
		return v
	}
	return ""
}

// llmImageEnv are the build settings in the image of the LLM gateway (its
// ENV line, llm/Dockerfile). false: there is no such image.
func (a *App) llmImageEnv(d *Docker) (map[string]string, bool) {
	out, err := d.Output(false, "image", "inspect", "-f", "{{range .Config.Env}}{{println .}}{{end}}", a.S.ImageLLM())
	if err != nil {
		return nil, false
	}
	env := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			env[k] = v
		}
	}
	return env, true
}

// llmFilterInfo says which requests the LLM gateway forwards (llm/body.go):
// the two build settings change it, and nothing else shows them.
func llmFilterInfo(env map[string]string) string {
	switch {
	case env["OCBOX_LLM_SERVER_TOOLS"] == "1":
		return "also requests that make the LLM server act itself: its own tools, MCP servers, files by address (LLM_SERVER_TOOLS=1 of the build)"
	case env["OCBOX_LLM_STRICT"] == "1":
		return "strict: only known keys and block types, nothing that makes the LLM server act itself (LLM_STRICT=1 of the build)"
	}
	return "nothing that makes the LLM server act itself (its own tools, MCP servers, files by address)"
}

// dialogState is where the dialog keeps its position, "" = position mode off.
func (a *App) dialogState() string {
	dialogKeyboard.Store(a.S.DialogKeyboard)
	if !a.S.DialogPosition {
		return ""
	}
	return filepath.Join(a.S.DataDir, "run")
}

// hostProbe starts the stand-in for a service of the host: a container of
// the LLM gateway image in the mode "probe", in the host's network. That is
// where the bridges of the docker networks are, also when docker runs in a
// virtual machine (Docker Desktop) or on another computer: a listener in
// the process ocbox would sit elsewhere there, and the check would say
// "not reachable" whatever is the case. Returns the port it listens on, how
// to count the connections that got through, and how to remove it.
func hostProbe(d *Docker, image, name string) (port int, hits func() int, done func(), err error) {
	done = func() { _ = d.Quiet("rm", "-f", name) }
	logs := func() string {
		out, _ := d.Output(true, "logs", name)
		return out
	}
	hits = func() int { return strings.Count("\n"+logs(), "\nhit") }
	// The empty OCBOX_LLM_UPSTREAM is for an image from before this mode:
	// it would take "probe" for nothing and start the gateway itself in the
	// host's network. Without an upstream it ends at once.
	if err := d.Quiet("run", "-d", "--rm", "--name", name, "--network", "host",
		"--cap-drop", "ALL", "--read-only", "--security-opt", "no-new-privileges",
		"--memory", "64m", "--pids-limit", "64", "-e", "OCBOX_LLM_UPSTREAM=", image, "probe"); err != nil {
		return 0, hits, done, errors.New("the helper for this check did not start")
	}
	for i := 0; i < 30; i++ {
		for _, l := range strings.Split(logs(), "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(l), "listening "); ok {
				if port, err := strconv.Atoi(v); err == nil && port > 0 {
					return port, hits, done, nil
				}
			}
		}
		if !d.Running(name) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	return 0, hits, done, errors.New("the LLM gateway image is too old (ocbox build or ocbox pull)")
}

// fetchEgressState says whether the fetcher's only way out is its egress
// container: every network of the fetcher must be internal (no route out,
// no external DNS), and the egress must run. routeOut is the case that
// breaks the isolation: the fetcher is in a network that is not internal.
func fetchEgressState(d *Docker) (state string, routeOut bool) {
	nets, err := d.Output(false, "inspect", "-f", "{{range $k, $v := .NetworkSettings.Networks}}{{println $k}}{{end}}", FetchName)
	if err != nil || len(strings.Fields(nets)) == 0 {
		return "not checked (!) (docker inspect " + FetchName + " failed)", false
	}
	for _, net := range strings.Fields(nets) {
		internal, err := d.Output(false, "network", "inspect", "-f", "{{.Internal}}", net)
		if err != nil || strings.TrimSpace(internal) != "true" {
			return "the fetcher is in the network " + net + ", which HAS A ROUTE OUT (bad! it would reach private addresses on its own): ocbox restart", true
		}
	}
	if !slices.Contains(strings.Fields(nets), NetFetch) || !d.Running(FetchEgressName) {
		return FetchEgressName + " not running or not connected (!) – the web tools cannot connect: ocbox restart", false
	}
	return "ok (the fetcher has no route out, it connects through " + FetchEgressName + ", public addresses only)", false
}

// doctorApprovals reports how research_fetch requests get approved.
func (a *App) doctorApprovals(d *Docker, line func(k, v string)) {
	if line == nil {
		line = func(k, v string) { fmt.Fprintf(a.Stdout, "%-40s%s\n", k, v) }
	}
	if d.Quiet("exec", FetchName, "test", "-f", "/app/approve_bridge.py") != nil {
		line("fetch approval bridge:", "MISSING (!) – fetcher image too old, the web tools are always denied (ocbox build / ocbox pull)")
		return
	}
	line("fetch approval bridge:", "ok")
	_, fetchEnv, _ := a.splitEnvFiles()
	data, _ := os.ReadFile(fetchEnv)
	hostKey, provider := false, ""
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
	case provider == "" && hostKey:
		line("research_search:", "off, tool not offered (no OCBOX_SEARCH_PROVIDER in the env file: "+strings.Join(SearchProviders, ", ")+")")
	case provider == "":
		line("research_search:", "off, tool not offered (no search set up: ocbox setup)")
	case !slices.Contains(SearchProviders, provider):
		line("research_search:", "off, tool not offered (unknown OCBOX_SEARCH_PROVIDER "+provider+": "+strings.Join(SearchProviders, ", ")+")")
	case fetcherKey:
		line("research_search:", "ok (provider "+provider+", OCBOX_SEARCH_API_KEY in the fetcher)")
	case hostKey:
		line("research_search:", "key in env file, but not in the running fetcher (!) – restart: ocbox restart")
	default:
		line("research_search:", "off, tool not offered (no OCBOX_SEARCH_API_KEY in the env file)")
	}
	line("fetch approval dialog:", DialogInfo(a.dialogState()))
}
