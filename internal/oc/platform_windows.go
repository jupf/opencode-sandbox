//go:build windows

package oc

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"unsafe"
)

// Native Windows: docker is Docker Desktop's docker.exe, the project folder
// (C:\...) is mounted at /c/... in the Linux container, the approval dialog
// is a Windows message box shown by oc.exe itself (dialog_windows.go), and
// `oc setup` installs oc.exe for the user (setup_windows.go). No PowerShell,
// no helper processes besides docker.exe.

// PlatformSupported reports whether this build can run sandboxes.
const PlatformSupported = true

// pathsFoldCase: NTFS paths are case-insensitive.
const pathsFoldCase = true

const (
	dockerMissingHint = "docker not found – install Docker Desktop, then open a new terminal"
	dockerDownHint    = "Docker Desktop not reachable – is it running?"
	setupUsage        = "  oc setup | uninstall      install oc.exe for this user (PATH, Explorer context menu)\n"
)

// %APPDATA%\opencode-sandbox (roams with the profile, small text files)
func defaultConfigDir(lookup func(string) (string, bool)) string {
	return filepath.Join(winDir(lookup, "APPDATA", os.UserConfigDir), "opencode-sandbox")
}

// %LOCALAPPDATA%\opencode-sandbox (caches, OpenCode state: must not roam)
func defaultDataDir(lookup func(string) (string, bool)) string {
	return filepath.Join(winDir(lookup, "LOCALAPPDATA", os.UserCacheDir), "opencode-sandbox")
}

func winDir(lookup func(string) (string, bool), env string, fallback func() (string, error)) string {
	if v, ok := lookup(env); ok && v != "" {
		return v
	}
	d, _ := fallback()
	return d
}

// ContainerPath maps C:\Users\me\proj to /c/Users/me/proj.
func ContainerPath(host string) string { return WindowsContainerPath(host) }

func checkWorkdir(dir, home string) (string, error) {
	return "", CheckWorkdirWindows(dir, WindowsDirs{Home: home, System: []string{
		os.Getenv("SystemRoot"), os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramData"),
	}})
}

// UserArgs: there is no Windows UID to pass on. Docker Desktop shows Windows
// folders to the container as writable for every user, so the sandbox runs
// as an unprivileged user instead of root (override: OC_DOCKER_ARGS="--user 0:0").
func UserArgs() []string { return []string{"--user", "1000:1000"} }

// execDocker: Windows has no exec(), docker runs as a child process.
func execDocker(dockerPath string, args []string) error {
	code, err := runDocker(dockerPath, args)
	if err != nil {
		return err
	}
	if code != 0 {
		return ExitCode(code)
	}
	return nil
}

// isTerminal reports whether f is a console.
func isTerminal(f *os.File) bool {
	var mode uint32
	return syscall.GetConsoleMode(syscall.Handle(f.Fd()), &mode) == nil
}

// runDocker starts docker as a child process and returns its exit code.
// Ctrl+C reaches every process of the console, docker forwards it into the
// container – oc ignores it. When the terminal window is closed, Windows
// ends all its processes; oc removes the session container first, or it
// would keep running without a terminal.
func runDocker(dockerPath string, args []string) (int, error) {
	cmd := exec.Command(dockerPath, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)
	if err := cmd.Start(); err != nil {
		return 1, err
	}
	name := argValue(args, "--name")
	go func() {
		for s := range sigs {
			if s == syscall.SIGTERM && name != "" {
				_ = exec.Command(dockerPath, "rm", "-f", name).Run()
			}
		}
	}()
	err := cmd.Wait()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	if err != nil {
		return 1, err
	}
	return 0, nil
}

func argValue(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

var (
	kernel32                  = syscall.NewLazyDLL("kernel32.dll")
	procGetConsoleProcessList = kernel32.NewProc("GetConsoleProcessList")
	procGetCurrentThreadId    = kernel32.NewProc("GetCurrentThreadId")
)

// ownConsole: oc is the only process in its console, i.e. Windows opened the
// terminal window just for oc (double-click, Explorer context menu). Measured
// at start, before docker joins the console.
var ownConsole = func() bool {
	if procGetConsoleProcessList.Find() != nil {
		return false
	}
	var pids [4]uint32
	n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	return n == 1
}()

func ownConsoleWindow() bool { return ownConsole }

// startedByDoubleClick: oc.exe without arguments in its own window.
func startedByDoubleClick() bool { return ownConsole }
