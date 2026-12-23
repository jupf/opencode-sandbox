package oc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Run starts OpenCode (or bash) in a sandbox for the current directory.
// It is four steps, each a function below: look at the place and decide what
// the session gets (planSession), let the user see the warnings
// (confirmStart), put the docker call together (sessionOptions), and run it
// in a network of its own with the checks after it (runSession).
func (a *App) Run(shell bool, args []string) error {
	if !PlatformSupported {
		return execDocker("", nil)
	}
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	cwd, err := mountedDir()
	if err != nil {
		return err
	}
	p, err := a.planSession(d, cwd)
	if err != nil {
		return err
	}
	a.confirmStart(p, shell)
	if err := a.Up(); err != nil {
		return err
	}
	launch, err := a.sessionOptions(d, p, shell, args)
	if err != nil {
		return err
	}
	return a.runSession(d, p, launch)
}

// mountedDir is the directory the session mounts: the current one, without
// symlinks.
func mountedDir() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = real
	} else if _, _, inWSL := ParseWSLPath(cwd); !inWSL {
		return "", err
	}
	return cwd, nil
}

// sessionPlan is what a start decided before anything runs: where the
// session is, which image it gets, what is mounted over the project to
// protect it, and what the checks after it compare with.
type sessionPlan struct {
	cwd, home, root string
	image           string
	hostPorts       []int
	// mounts that protect the project; protect is all of them but the
	// aliasMounts
	projectMounts, editorMounts, protect, aliasMounts []string
	// for the checks after the session
	caseDirs, editorMissing []string
	walk                    *gitWalk
	scan                    *gitScan
	// the start waits for Enter after these
	warnedGit, caughtUp bool
	// the approval dialog, or why there is none
	ask      AskFunc
	noDialog string
}

// planSession checks the place, says what the user has to know before the
// session takes the screen, and ends with the status line.
func (a *App) planSession(d *Docker, cwd string) (*sessionPlan, error) {
	home, _ := os.UserHomeDir()
	warning, err := checkWorkdir(cwd, home)
	if err != nil {
		return nil, err
	}
	if err := checkOwnDirs(cwd, a.S.ConfigDir, a.S.DataDir, a.S.AccountDataDir); err != nil {
		return nil, err
	}
	if warning != nil {
		a.warn(warning)
	}
	a.warnWeakened()
	// a session here that ended without ocbox: its end checks first
	caughtUp := a.catchUp(d, cwd)
	if strings.Contains(ContainerPath(cwd), ":") {
		// docker -v splits source:target:options at ':'
		return nil, note("docker cannot mount a path with ':' in it").at(cwd).do("rename the folder")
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
		return nil, err
	}
	a.offerUpdate(d, variant)
	// all images of this start at once: one question for what is unknown
	if err := a.checkImages(d, append(a.infraImages(), a.S.ImageMain(variant))...); err != nil {
		return nil, err
	}
	base, err := a.baseImage(d, variant)
	if err != nil {
		return nil, err
	}
	image, err := a.projectImage(d, root, base, false)
	if err != nil {
		return nil, err
	}
	if err := a.askProjectRequest(root, HomeKey(root)); err != nil {
		return nil, err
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
		return nil, err
	}
	walk := &gitWalk{a: a}
	gitMounts, err := gitProtectMounts(cwd, ExecGit, a.S.GitScan, a.concurrentGitCheck(d, cwd), walk.find)
	if err != nil {
		return nil, err
	}
	var editorMounts, editorMissing []string
	if a.S.EditorReadOnly {
		if editorMounts, editorMissing, err = EditorMounts(cwd); err != nil {
			return nil, err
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
	return &sessionPlan{cwd: cwd, home: home, root: root, image: image, hostPorts: hostPorts,
		projectMounts: projectMounts, editorMounts: editorMounts, protect: protect, aliasMounts: aliasMounts,
		caseDirs: caseDirs, editorMissing: editorMissing, walk: walk, scan: scan,
		warnedGit: warnedGit, caughtUp: caughtUp, ask: ask, noDialog: noDialog}, nil
}

// confirmStart waits for Enter when the start said something the user has
// to see.
func (a *App) confirmStart(p *sessionPlan, shell bool) {
	// OpenCode is about to take over the screen (and a window opened from
	// Explorer closes with the session): a warning must be seen before.
	// New git repositories always wait; the other warnings wait when this
	// directory shows them for the first time, and not for a plain shell.
	unseen, confirmed := a.unseenWarnings(HomeKey(p.cwd))
	if (p.warnedGit || p.caughtUp || (unseen && !shell)) && a.interactive() {
		fmt.Fprint(a.Stderr, "Press Enter to start the session (Ctrl-C to stop). ")
		_, _ = bufio.NewReader(a.stdin()).ReadString('\n')
		confirmed()
	}
}

// sessionLaunch is the docker call of a session, but for its network.
type sessionLaunch struct {
	opts       RunOptions
	dockerPath string
	prefix     []string
	gitConfig  string // what the session's own ~/.gitconfig holds ("" = ocbox writes none)
}

// sessionOptions puts the docker call together. The infrastructure runs.
func (a *App) sessionOptions(d *Docker, p *sessionPlan, shell bool, args []string) (*sessionLaunch, error) {
	cwd, home, root, image, protect, aliasMounts := p.cwd, p.home, p.root, p.image, p.protect, p.aliasMounts
	homeDir, err := a.sandboxHome(d, root)
	if err != nil {
		return nil, err
	}
	userConfig := filepath.Join(a.S.ConfigDir, "opencode.jsonc")
	if _, err := os.Stat(userConfig); err != nil {
		return nil, note("the OpenCode config of ocbox is missing").at(userConfig).do("ocbox setup")
	}
	imageID, err := a.imageID(d, image)
	if err != nil {
		return nil, err
	}
	opts := RunOptions{
		Name:       ContainerName(cwd, os.Getpid()),
		Image:      imageID,
		ImageName:  image,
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
		return nil, err
	}
	opts.EnvFile = sandboxEnv
	// Where runSession puts the token of the session. It is named here: for
	// a project in a WSL distribution, sandboxDocker below rewrites the
	// paths of the call, and docker there finds no file under a Windows path.
	opts.TokenFile = llmTokenFile(a.S.DataDir, opts.Name)
	if a.llmKey() == "" && !shell {
		a.caution(note("no key for the LLM server: OpenCode cannot use it").at(a.llmKeyHint()).do("'ocbox doctor' checks the server"))
	}
	gitConfig := ""
	if opts.GitConfig, gitConfig, err = a.sandboxGitConfig(home, ExecGit, opts.Name); err != nil {
		return nil, err
	}
	if opts.GitConfig != "" && homesAreDirs {
		if err := homeMountPoint(homeDir, HomeKey(root), ".gitconfig"); err != nil {
			return nil, err
		}
	}
	dockerPath, prefix, err := sandboxDocker(d, cwd, &opts)
	if err != nil {
		return nil, err
	}
	return &sessionLaunch{opts: opts, dockerPath: dockerPath, prefix: prefix, gitConfig: gitConfig}, nil
}

// runSession gives the session its network, its token for the LLM gateway,
// its git config and its record, runs it, and runs the checks after it.
func (a *App) runSession(d *Docker, p *sessionPlan, l *sessionLaunch) error {
	cwd, root, hostPorts, projectMounts, editorMounts, protect := p.cwd, p.root, p.hostPorts, p.projectMounts, p.editorMounts, p.protect
	caseDirs, editorMissing, ask, noDialog := p.caseDirs, p.editorMissing, p.ask, p.noDialog
	opts, dockerPath := l.opts, l.dockerPath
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
	_, tokenDone, err := a.llmSession(opts.Name, subnet, LLMLimits{})
	if err != nil {
		return err
	}
	defer tokenDone()
	// its own ~/.gitconfig, too: what one start is given (OCBOX_GITCONFIG)
	// must not reach the session of another
	if l.gitConfig != "" {
		file := gitConfigFile(a.S.DataDir, opts.Name)
		if err := writePrivate(file, l.gitConfig); err != nil {
			return err
		}
		defer os.Remove(file)
	}
	rec := sessionRecord{Container: opts.Name, Subnet: subnet, Key: HomeKey(root), Root: root, Start: time.Now(),
		Dir: cwd, CaseDirs: caseDirs, EditorMissing: editorMissing}
	ended, checked := a.recordSession(rec)
	defer ended()
	opts.Network = net
	unchanged := func() error {
		return mountsUnchanged(cwd, root, projectMounts, editorMounts, a.S.EditorReadOnly, protect)
	}
	// Docker may look at a source already when a helper is created: the check
	// before the start of the session would come too late for those
	if err := unchanged(); err != nil {
		checked() // no session ran: nothing a later start has to catch up on
		return err
	}
	runArgs, removeHelpers, err := shortenRun(d, l, opts)
	if err != nil {
		checked()
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer removeOnceRunning(ctx, d, opts.Name, removeHelpers)()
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
	if err := unchanged(); err != nil {
		stopForwards()
		checked()
		return err
	}
	// d and not dockerPath removes the container: for a project in a WSL
	// distribution that one is wsl.exe (sandboxDocker)
	code, closed, err := runDocker(dockerPath, runArgs, func() { _ = d.Quiet("rm", "-f", opts.Name) })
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
	// Not after a session that was ended from outside: nobody reads the
	// checks then, and Windows leaves ocbox only a few seconds. The record
	// stays without the note that they ran, and the next start in this
	// directory catches up on them (catchUp).
	if !closed {
		p.walk.again()
		warned := a.runEndChecks(&sessionEnd{d: d, rec: rec, find: p.walk.find, scan: p.scan}, false)
		checked()
		if (warned || forwardProblem != "") && ownConsoleWindow() {
			// started from Explorer: the window closes when ocbox exits
			fmt.Fprint(a.Stderr, "Press Enter to close this window.")
			_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		}
	}
	if err != nil {
		return err
	}
	if code != 0 {
		return ExitCode(code)
	}
	return nil
}

// sessionNotify sends the signals of the platform to c until stop is called.
// A variable for the tests.
var sessionNotify = func(c chan os.Signal) (stop func()) {
	signal.Notify(c, sessionSignals...)
	return func() { signal.Stop(c) }
}

// removeAgain: how long runDocker waits for docker to end after it removed
// the container, before it removes it once more.
var removeAgain = time.Second

// runDocker starts the docker call of a session as a child process (instead
// of replacing ocbox), so that ocbox can keep serving approvals while the
// session runs. It returns the exit code of docker.
//
// closed: the session had to end from outside. The terminal was closed, or
// ocbox was told to end (endsSession of the platform says which signals
// these are). ocbox does not pass such a signal on and wait: a program in the
// session that is stopped reacts to none, and the session would work on
// without a terminal. It calls remove, which takes the container away, on
// every platform alike. The exit code is then that of a program the signal
// ended (128 + its number), not that of docker, whose container was killed.
func runDocker(dockerPath string, args []string, remove func()) (code int, closed bool, err error) {
	cmd := exec.Command(dockerPath, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	sigs := make(chan os.Signal, 4)
	stop := sessionNotify(sigs)
	if err := cmd.Start(); err != nil {
		stop()
		return 1, false, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var end os.Signal          // the signal that ended the session
	var again <-chan time.Time // nil: the session has not been told to end
	for waiting := true; waiting; {
		select {
		case s := <-sigs:
			if end != nil || !endsSession(s) {
				continue
			}
			end = s
			remove()
			again = time.After(removeAgain)
		case <-again:
			// docker is still there: the signal came before the container
			remove()
			again = time.After(removeAgain)
		case err = <-done:
			waiting = false
		}
	}
	// A closed terminal signals docker as well, and docker can be gone before
	// ocbox has looked at its own signal. stop returns when what arrived is
	// in sigs.
	stop()
	for pending := end == nil; pending; {
		select {
		case s := <-sigs:
			if endsSession(s) {
				end, pending = s, false
			}
		default:
			pending = false
		}
	}
	if end != nil {
		// docker ended on its own, or right after the signal: the container
		// may still be there, or the daemon may be about to start it
		remove()
		code = 1
		if n, ok := end.(syscall.Signal); ok {
			code = 128 + int(n)
		}
		return code, true, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), false, nil
	}
	if err != nil {
		return 1, false, err
	}
	return 0, false, nil
}

// checkOwnDirs refuses a working directory that is ocbox's config or data
// directory, lies below one or contains one – wherever they are
// (OCBOX_CONFIG_DIR, OCBOX_DATA_DIR). They hold the allowlists, the approvals of
// project images, every project's home and the session files of the
// proxy: a sandbox that can write there can approve its own Dockerfile or
// read other projects' transcripts. The data folder of the user account
// counts too when the environment moves the one in use: the confirmed
// warnings stay there (seenDir).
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

// baseImage is the name of the sandbox image of a variant. The image is there
// and checked (checkImages).
func (a *App) baseImage(d *Docker, variant string) (string, error) {
	image := a.S.ImageMain(variant)
	return image, a.checkImages(d, image)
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
