//go:build linux

package oc

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// Platform-specific parts. Everything that differs between Linux/WSL and a
// future native Windows build lives behind these functions:
//   - where config and data live
//   - how a host path maps to a container path
//   - which user arguments `docker run` needs
//   - how the final `docker run` is started

// PlatformSupported reports whether this build can run sandboxes.
const PlatformSupported = true

func defaultConfigDir(lookup func(string) (string, bool)) string {
	return filepath.Join(xdgDir(lookup, "XDG_CONFIG_HOME", ".config"), "opencode-sandbox")
}

func defaultDataDir(lookup func(string) (string, bool)) string {
	return filepath.Join(xdgDir(lookup, "XDG_DATA_HOME", filepath.Join(".local", "share")), "opencode-sandbox")
}

// The variables that decide where the home folder and the standard folders
// of ocbox are, the one that wins first (LoadSettings names the one that
// moves a folder).
const homeVar = "HOME"

var (
	configDirVars = []string{"XDG_CONFIG_HOME", "HOME"}
	dataDirVars   = []string{"XDG_DATA_HOME", "HOME"}
)

// accountEnv is the environment as the user account alone gives it: HOME
// as the system has it, and none of the variables that move a folder. A
// login sets HOME like that, but a file of the project can set HOME for the
// terminals of an editor. Only /etc/passwd is asked (ocbox is built without
// cgo): for an account from a directory service the system says nothing
// here, and HOME counts as it is. A variable, so that tests do not depend
// on who runs them.
var accountEnv = func(lookup func(string) (string, bool)) func(string) (string, bool) {
	return func(key string) (string, bool) {
		if key != homeVar {
			return "", false
		}
		if u, err := user.LookupId(strconv.Itoa(os.Getuid())); err == nil && u.HomeDir != "" {
			return u.HomeDir, true
		}
		return lookup(key)
	}
}

func xdgDir(lookup func(string) (string, bool), env, fallback string) string {
	if v, ok := lookup(env); ok && v != "" {
		return v
	}
	home, _ := lookup(homeVar)
	if home == "" {
		// without HOME the folder would count from the start folder, where
		// the sandbox can write
		home, _ = accountEnv(lookup)(homeVar)
	}
	return filepath.Join(home, fallback)
}

// ContainerPath maps a host path to the path inside the container. On Linux
// the project is mounted at the same path, so OpenCode's per-directory
// sessions and git worktree paths stay meaningful.
func ContainerPath(host string) string { return host }

// checkWorkdir refuses directories that must never be mounted (see CheckWorkdir).
// sandboxHome creates the home of a project (bind-mounted to /home/dev),
// see home.go. The project path is kept next to it, outside the sandbox's
// reach.
func (a *App) sandboxHome(_ *Docker, project string) (string, error) {
	return dirHome(a.S.DataDir, project)
}

func (a *App) listHomes(*Docker) ([]HomeEntry, error) { return listDirHomes(a.S.DataDir) }

func (a *App) removeHome(_ *Docker, h HomeEntry) error { return removeDirHome(a.S.DataDir, h.Key) }

func (a *App) homeSizes(_ *Docker, homes []HomeEntry) map[string]string {
	return dirHomeSizes(a.S.DataDir, homes)
}

func checkWorkdir(dir, home string) (*Message, error) { return CheckWorkdir(dir, home) }

// sandboxDocker: the session container is started with this docker CLI.
func sandboxDocker(d *Docker, _ string, _ *RunOptions) (string, []string, error) {
	return d.Path, nil, nil
}

// pathsFoldCase: Linux paths are case-sensitive.
const pathsFoldCase = false

const ()

var (
	dockerMissing = note("docker not found").do("install Docker (in WSL: enable the WSL integration of Docker Desktop)")
	dockerDown    = note("docker daemon not reachable").do("start it (Docker Desktop, or: sudo systemctl start docker); 'docker info' says more")
)

// homesAreDirs: the home of a project is a folder in the data directory
// (dirHome), not a Docker volume.
const homesAreDirs = true

// platformCommandLineLimit: Linux takes 2 MB of arguments, no session comes near.
const platformCommandLineLimit = 0

const exeName = "ocbox"

// installDir: where `ocbox setup` puts ocbox (OCBOX_INSTALL_DIR, else ~/.local/bin).
func installDir() string {
	if d := os.Getenv("OCBOX_INSTALL_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "bin")
}

// setupPlatform: on Linux a shell finds ocbox through PATH; ~/.local/bin is in
// it on most distributions once it exists (after a new login).
func (a *App) setupPlatform(dir, _ string) error {
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if samePath(filepath.Clean(p), filepath.Clean(dir)) {
			return nil
		}
	}
	a.tell(note("not in your PATH yet").at(dir).do("open a new terminal, or: export PATH=\"%s:$PATH\"", dir))
	return nil
}

func (a *App) uninstallPlatform() error { return nil }

// installHint is the command that installs packages with the package
// manager of this distribution; the packages have the same names on
// Debian/Ubuntu, Arch, Fedora and openSUSE.
func installHint(pkgs ...string) string {
	list := strings.Join(pkgs, " ")
	for _, pm := range []struct{ bin, cmd string }{
		{"apt-get", "sudo apt install "}, {"pacman", "sudo pacman -S "}, {"dnf", "sudo dnf install "}, {"zypper", "sudo zypper install "},
	} {
		if _, err := exec.LookPath(pm.bin); err == nil {
			return pm.cmd + list
		}
	}
	return "install the package(s) " + list
}

// dialogHints: what is missing for the approval dialog.
func dialogHints() []*Message {
	if _, err := exec.LookPath("zenity"); err != nil {
		return []*Message{note("no approval dialog for the web tools: zenity not found").
			do("%s (until then: 'ocbox approvals' in a second terminal)", installHint("zenity", "xdotool"))}
	}
	if _, err := exec.LookPath("xdotool"); err != nil {
		return []*Message{note("approval dialog without xdotool: the keyboard answers it too").
			at("with xdotool it also reopens where you last put it and stays above other windows").do("%s", installHint("xdotool"))}
	}
	return nil
}

// startedByDoubleClick and ownConsoleWindow only apply to Windows.
func startedByDoubleClick() bool { return false }
func ownConsoleWindow() bool     { return false }

// UserArgs runs the container as the calling user, so files created in the
// project belong to that user.
func UserArgs() []string {
	return []string{"--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())}
}

// execDocker replaces the ocbox process with docker (signals, TTY and exit code
// then behave exactly as if docker had been started directly).
func execDocker(dockerPath string, args []string) error {
	return syscall.Exec(dockerPath, append([]string{"docker"}, args...), os.Environ())
}

// isTerminal reports whether f is a character device (a TTY).
func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// termWrite writes control sequences to the terminal f.
func termWrite(f *os.File, s string) { _, _ = f.WriteString(s) }

// flushInput discards what was typed (or answered by the terminal) on f and
// not read yet.
func flushInput(f *os.File) {
	// ioctl TCFLSH with TCIFLUSH. The number is the one of the common ioctl
	// list (x86, ARM, RISC-V); where Linux numbers it differently, the
	// input stays.
	switch runtime.GOARCH {
	case "amd64", "arm64", "386", "arm", "riscv64", "loong64":
		const tcflsh, tciflush = 0x540b, 0
		_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), tcflsh, tciflush)
	}
}

// DialogAsk returns an AskFunc that shows a zenity dialog for research_fetch
// approvals (under WSL via WSLg), or nil and the reason why there is none.
// No Windows processes are started. With xdotool installed, the dialog runs
// via X11 (XWayland under WSLg) and reopens where it was last closed; the
// position is kept in stateDir. Wayland lets no app read or set its window
// position, so without xdotool the compositor places the dialog.
//
// stateDir == "" turns the X11/position mode off (OCBOX_DIALOG_POSITION=0).
// Under X11 the dialog may look blurry with Windows display scaling of 200%
// and more (XWayland is upscaled); GDK_SCALE=2 in the environment helps.
func DialogAsk(stateDir string) (AskFunc, string) {
	zenity, err := exec.LookPath("zenity")
	if err != nil {
		return nil, "zenity not installed (" + installHint("zenity") + ")"
	}
	if os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DISPLAY") == "" {
		return nil, "no graphical display (WSLg off? WAYLAND_DISPLAY and DISPLAY are empty)"
	}
	xdotool, _ := exec.LookPath("xdotool")
	if os.Getenv("DISPLAY") == "" || stateDir == "" {
		xdotool = "" // no X11 server or turned off: the compositor places the dialog
	}
	posFile := filepath.Join(stateDir, "dialog-position")
	return func(ctx context.Context, req ApprovalRequest) Answer {
		cmd := exec.CommandContext(ctx, zenity, ZenityArgs(req)...)
		cmd.Env = DialogEnv(os.Environ())
		// stdin and stderr stay unconnected: the TUI owns the terminal.
		// stdout carries the label of the extra button ("Allow all n").
		var stdout strings.Builder
		cmd.Stdout = &stdout
		// exit 0 = "Allow"; Deny, closed window, withdrawn (killed) = error;
		// the extra button also exits with 1 and prints its label
		answer := func(err error) Answer {
			if ctx.Err() != nil {
				return Deny
			}
			if err != nil && len(req.Also) > 0 && strings.TrimSpace(stdout.String()) == allowAllLabel(req) {
				return AllowAll
			}
			return allowIf(err == nil)
		}
		if xdotool == "" {
			return answer(cmd.Run())
		}
		cmd.Env = append(cmd.Env, "GDK_BACKEND=x11")
		guard := newKeyboardGuard(xdotool)
		if err := cmd.Start(); err != nil {
			guard.release()
			return Deny
		}
		done := make(chan struct{})
		go keepDialogPosition(xdotool, cmd.Process.Pid, posFile, guard, done)
		err := cmd.Wait()
		close(done)
		return answer(err)
	}, ""
}

// keyboardGuard keeps the keyboard away from the dialog (the default, see
// dialogKeyboard). zenity has no switch for that, so whenever a key could
// reach the dialog, the focus goes to the window that had it before the
// dialog opened. Enter, Space and Esc then never reach the dialog, a click
// on its buttons still does. Between two looks (100 ms) a key can get
// through.
//
// Without a window that had the focus (WSLg: the keyboard is in a Windows
// program; a bare X server: the focus follows the pointer), the focus is set
// to None, where X drops the keys. The root window is no place for it: X
// hands the keys of a focused ancestor to the window under the pointer,
// which is the dialog as soon as the mouse is on it.
type keyboardGuard struct {
	xdotool string
	back    string // window that gets the focus: an id, or "0" (None)
	root    string
	before  string // focus before the dialog, as X reported it
	setNone bool
}

func newKeyboardGuard(xdotool string) *keyboardGuard {
	if dialogKeyboard.Load() {
		return nil
	}
	g := &keyboardGuard{xdotool: xdotool, back: "0"}
	out, _ := exec.Command(xdotool, "search", "--maxdepth", "0", "--name", ".*").Output()
	g.root, _, _ = strings.Cut(strings.TrimSpace(string(out)), "\n")
	g.before = g.focus()
	switch {
	case g.follows(g.before):
		// before the dialog is there: it would have the keys at once
		_ = exec.Command(xdotool, "windowfocus", "0").Run()
		g.setNone = true
	case g.before != "" && g.before != "0":
		g.back = g.before
	}
	return g
}

// focus is the X window with the keyboard focus: an id, "0" (None), "1"
// (PointerRoot) or "" (unknown).
func (g *keyboardGuard) focus() string {
	out, err := exec.Command(g.xdotool, "getwindowfocus", "-f").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// follows: with this focus the keys go to the window under the pointer.
func (g *keyboardGuard) follows(focus string) bool {
	return focus == "1" || (g.root != "" && focus == g.root)
}

// look takes the keyboard away if the dialog wid has it or could get it.
func (g *keyboardGuard) look(wid string) {
	if g == nil || g.back == wid {
		return
	}
	if f := g.focus(); f == wid || g.follows(f) {
		_ = exec.Command(g.xdotool, "windowfocus", g.back).Run()
		g.setNone = g.setNone || g.back == "0"
	}
}

// release: the dialog is gone. A focus of None would leave the keyboard
// dead on an X server without a window manager, so it goes back to what it
// was (a window manager has given it to a window by now).
func (g *keyboardGuard) release() {
	if g == nil || !g.setNone || g.before == "" || g.before == "0" {
		return
	}
	if g.focus() == "0" {
		_ = exec.Command(g.xdotool, "windowfocus", g.before).Run()
	}
}

// DialogEnv: zenity refuses every argument that is not valid in the
// locale's charset ("This option is not available") – without a UTF-8
// locale, a project path or URL with an umlaut would make the dialog fail,
// i.e. deny the request. Without one, C.UTF-8 is added.
func DialogEnv(env []string) []string {
	for _, key := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		for _, e := range env {
			if v, ok := strings.CutPrefix(e, key+"="); ok && v != "" {
				if l := strings.ToLower(v); strings.Contains(l, "utf-8") || strings.Contains(l, "utf8") {
					return env
				}
				return append(env, "LC_ALL=C.UTF-8") // the first one set wins, and it is not UTF-8
			}
		}
	}
	return append(env, "LC_ALL=C.UTF-8")
}

// DialogInfo describes the approval dialog for `ocbox doctor`.
func DialogInfo(stateDir string) string {
	ask, why := DialogAsk(stateDir)
	if ask == nil {
		return "none (" + why + ") – use 'ocbox approvals'"
	}
	_, toolErr := exec.LookPath("xdotool")
	return dialogInfo(toolErr == nil, os.Getenv("DISPLAY") != "", stateDir != "", dialogKeyboard.Load())
}

// dialogInfo: the line for a dialog that is there. Without the X11 mode
// (xdotool, an X11 server, OCBOX_DIALOG_POSITION not 0) zenity is an
// ordinary window and nothing keeps the keyboard away from it: Enter and
// Esc deny, but Tab moves to "Allow", and Tab and Enter are keys typed into
// OpenCode all the time. That is marked, with what is missing.
func dialogInfo(xdotool, display, position, keyboard bool) string {
	keys := "answered with the mouse only"
	if keyboard {
		keys = "keyboard works, Enter = Deny (OCBOX_DIALOG_KEYBOARD=1)"
	}
	if xdotool && display && position {
		return "zenity (X11, reopens at its last position, " + keys + ")"
	}
	if keyboard {
		return "zenity (placed by the desktop, " + keys + ")"
	}
	missing := "xdotool: " + installHint("xdotool")
	switch {
	case !display:
		missing = "an X11 server (XWayland), DISPLAY is empty"
	case xdotool:
		missing = "OCBOX_DIALOG_POSITION=1, it is 0"
	}
	return "zenity (placed by the desktop) (!) – the keyboard answers it too (Enter and Esc deny, Tab and Enter allow); keeping the keyboard away needs " + missing
}

// keepDialogPosition moves the dialog window of pid to the saved position,
// then follows where the user drags it and saves the last position when the
// dialog closes (done).
//
// guard != nil: the dialog must not be answered by keyboard, see keyboardGuard.
func keepDialogPosition(xdotool string, pid int, posFile string, guard *keyboardGuard, done <-chan struct{}) {
	defer guard.release()
	x := func(args ...string) string {
		out, _ := exec.Command(xdotool, args...).Output()
		return strings.TrimSpace(string(out))
	}
	var wid string
	for i := 0; i < 50 && wid == ""; i++ { // up to 5 s for the window to appear
		select {
		case <-done:
			return
		case <-time.After(100 * time.Millisecond):
		}
		wid, _, _ = strings.Cut(x("search", "--onlyvisible", "--pid", strconv.Itoa(pid)), "\n")
	}
	if wid == "" {
		return
	}
	// The dialog gets no keyboard focus, so nothing brings it to the front:
	// keep it above the other windows and mark it in the task bar, or it
	// waits unseen behind the terminal. xdotool before 2021 (Debian 12,
	// Ubuntu 22.04) has no windowstate; there the loop below raises it
	// once a second instead.
	x("windowstate", "--add", "ABOVE", wid)
	x("set_window", "--urgency", "1", wid)
	// windowmove places the frame, getwindowgeometry reports the client area:
	// measure the difference once, or the dialog creeps with every reopen
	offX, offY := 0, 0
	if px, py, ok := loadDialogPosition(posFile); ok {
		geo := x("getwindowgeometry", "--shell", wid)
		px, py, ok = placeDialog(x("getdisplaygeometry"), px, py, geometryValue(geo, "WIDTH"), geometryValue(geo, "HEIGHT"))
		if ok { // otherwise no part of it is on the screen: the window manager places it
			moveDialog(x, wid, px, py, &offX, &offY)
		}
	}
	lastX, lastY, have := 0, 0, false
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for n := 0; ; n++ {
		select {
		case <-done:
			if have {
				_ = os.WriteFile(posFile, []byte(fmt.Sprintf("%d %d\n", lastX-offX, lastY-offY)), 0o600)
			}
			return
		case <-tick.C:
			guard.look(wid)
			if n%10 == 0 {
				x("windowraise", wid)
			}
			if n%3 != 0 {
				continue
			}
			if gx, gy, ok := ParseGeometry(x("getwindowgeometry", "--shell", wid)); ok {
				lastX, lastY, have = gx, gy, true
			}
		}
	}
}

// moveDialog moves the window and measures the offset between frame
// (windowmove) and client area (getwindowgeometry).
func moveDialog(x func(...string) string, wid string, px, py int, offX, offY *int) {
	x("windowmove", "--sync", wid, strconv.Itoa(px), strconv.Itoa(py))
	if gx, gy, ok := ParseGeometry(x("getwindowgeometry", "--shell", wid)); ok {
		*offX, *offY = gx-px, gy-py
	}
}

// placeDialog: where a w×h dialog saved at px,py opens on a screen of
// displayGeometry ("width height", from xdotool). No part of it on the
// screen (a removed monitor): false, the window manager places it. Pushed
// almost completely out: pulled back just far enough to grab it again
// (KeepVisible). Unknown display size: the saved position as it is.
func placeDialog(displayGeometry string, px, py, w, h int) (int, int, bool) {
	var sw, sh int
	if _, err := fmt.Sscanf(displayGeometry, "%d %d", &sw, &sh); err != nil {
		return px, py, true
	}
	if w <= 0 || h <= 0 {
		w, h = 400, 200
	}
	if px >= sw || py >= sh || px+w <= 0 || py+h <= 0 {
		return 0, 0, false
	}
	x, y := KeepVisible(int32(px), int32(py), int32(w), int32(h), 0, 0, int32(sw), int32(sh))
	return int(x), int(y), true
}

// geometryValue reads one value (WIDTH, HEIGHT) from
// `xdotool getwindowgeometry --shell`; 0 if missing.
func geometryValue(out, key string) int {
	for _, line := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), key+"="); ok {
			n, _ := strconv.Atoi(v)
			return n
		}
	}
	return 0
}

func loadDialogPosition(posFile string) (int, int, bool) {
	data, err := os.ReadFile(posFile)
	if err != nil {
		return 0, 0, false
	}
	var px, py int
	if _, err := fmt.Sscanf(string(data), "%d %d", &px, &py); err != nil {
		return 0, 0, false
	}
	return px, py, true
}

// sessionSignals are the signals ocbox catches while the docker call of a
// session runs (runDocker). Ctrl-C without a TTY reaches docker directly
// (same process group), docker forwards it into the container. ocbox must
// not die first, so it catches the signals (caught, not ignored: ignoring
// would be inherited by docker).
var sessionSignals = []os.Signal{syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP}

// endsSession: the terminal was closed (SIGHUP), or ocbox was told to end
// (SIGTERM, also when the computer shuts down).
func endsSession(s os.Signal) bool { return s == syscall.SIGHUP || s == syscall.SIGTERM }

// readSecret reads a line from the terminal f without showing it.
func readSecret(f *os.File) string {
	fd := f.Fd()
	var old syscall.Termios
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TCGETS, uintptr(unsafe.Pointer(&old))); e == 0 {
		quiet := old
		quiet.Lflag &^= syscall.ECHO
		restore := func() {
			_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TCSETS, uintptr(unsafe.Pointer(&old)))
		}
		if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TCSETS, uintptr(unsafe.Pointer(&quiet))); e == 0 {
			defer restore()
			// Ctrl-C must not leave the terminal without echo
			sigs, done := make(chan os.Signal, 1), make(chan struct{})
			signal.Notify(sigs, os.Interrupt)
			defer signal.Stop(sigs)
			defer close(done)
			go func() {
				select {
				case <-sigs:
					restore()
					os.Exit(130)
				case <-done:
				}
			}()
		}
	}
	line, _ := bufio.NewReader(f).ReadString('\n')
	return strings.TrimSpace(line)
}

// completionHint: nothing is left to do, setup writes the completion files
// for bash and fish (zsh: ocbox help completion).
func completionHint() string { return "" }

// colorConsole reports whether f is a terminal that gets colours.
func colorConsole(f *os.File) (restore func(), ok bool) {
	return func() {}, isTerminal(f)
}
