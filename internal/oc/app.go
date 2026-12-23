package oc

import (
	"bufio"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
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
	// the ID to start for each image name, checked or recorded by this
	// process (checkImages, recordImage)
	imageIDs map[string]string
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
	p := filepath.Join(a.seenDir(), key+".txt")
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

// seenDir is where the confirmed warnings are recorded: in the data folder,
// and when the environment moves that, in the one of the user account. A
// record in a folder that the environment chose could come with the folder,
// and the start that names the folder would not wait.
func (a *App) seenDir() string {
	dataDir := a.S.DataDir
	if a.S.AccountDataDir != "" {
		dataDir = a.S.AccountDataDir
	}
	return filepath.Join(dataDir, "warnings-seen")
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
		if near := nearCommand(cmd, a.commands()); near != "" {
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

// checkoutCommands are of use only with a checkout of this repo. Help and
// completion leave them out without one, so that nobody who only uses ocbox
// takes them for something they need.
var checkoutCommands = []string{"build"}

// commandsFor are the commands help and completion offer.
func commandsFor(checkout bool) []string {
	return slices.DeleteFunc(slices.Clone(ocCommands), func(c string) bool {
		return !checkout && slices.Contains(checkoutCommands, c)
	})
}

func (a *App) commands() []string { return commandsFor(a.checkout() != "") }

// openCodeCommands are subcommands of OpenCode: the error for them says
// how to pass them on, and none of them counts as a typo (stats/status).
var openCodeCommands = []string{"run", "serve", "web", "auth", "models", "agent", "mcp", "session", "stats",
	"export", "import", "upgrade", "attach", "acp", "github", "pr", "debug"}

// nearCommand returns the ocbox command that word is probably a typo of, or
// "", for the error message about an unknown command. Only words of
// four letters or more that are one edit (or one swap of neighbours) away
// from a command count; options and paths never do.
func nearCommand(word string, commands []string) string {
	if len(word) < 4 || strings.HasPrefix(word, "-") || strings.ContainsAny(word, `/\.`) ||
		slices.Contains(openCodeCommands, word) {
		return ""
	}
	for _, c := range commands {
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
