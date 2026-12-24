//go:build windows

package oc

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// Native Windows: docker is Docker Desktop's docker.exe, the project folder
// (C:\...) is mounted at /c/... in the Linux container, the approval dialog
// is a Windows message box shown by ocbox.exe itself (dialog_windows.go), and
// `ocbox setup` installs ocbox.exe for the user (setup_windows.go). No PowerShell,
// no helper processes besides docker.exe.

// PlatformSupported reports whether this build can run sandboxes.
const PlatformSupported = true

// pathsFoldCase: NTFS paths are case-insensitive.
const pathsFoldCase = true

const ()

var (
	dockerMissing = note("docker not found").do("install Docker Desktop, then open a new terminal")
	dockerDown    = note("Docker Desktop not reachable").do("start Docker Desktop and wait until it is running")
)

// homesAreDirs: the home of a project is a Docker volume here (sandboxHome),
// not a folder in the data directory.
const homesAreDirs = false

// platformCommandLineLimit: CreateProcess takes 32,767 characters, some of
// them kept in reserve.
const platformCommandLineLimit = 32000

// %APPDATA%\opencode-sandbox (roams with the profile, small text files)
func defaultConfigDir(lookup func(string) (string, bool)) string {
	return filepath.Join(winDir(lookup, "APPDATA"), "opencode-sandbox")
}

// %LOCALAPPDATA%\opencode-sandbox (caches, OpenCode state: must not roam)
func defaultDataDir(lookup func(string) (string, bool)) string {
	return filepath.Join(winDir(lookup, "LOCALAPPDATA"), "opencode-sandbox")
}

func winDir(lookup func(string) (string, bool), env string) string {
	if v, ok := lookup(env); ok && v != "" {
		return v
	}
	// without the variable the folder would count from the start folder,
	// where the sandbox can write
	v, _ := accountEnv(lookup)(env)
	return v
}

// The variables that decide where the home folder and the standard folders
// of ocbox are, the one that wins first (LoadSettings names the one that
// moves a folder).
const homeVar = "USERPROFILE"

var (
	configDirVars = []string{"APPDATA"}
	dataDirVars   = []string{"LOCALAPPDATA"}
)

// accountHome is the profile folder of the user account as the system has
// it for the token of this process, "" when it does not say.
func accountHome() string {
	t, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return ""
	}
	defer t.Close()
	dir, err := t.GetUserProfileDirectory()
	if err != nil {
		return ""
	}
	return dir
}

// The folders the system keeps for the account (KNOWNFOLDERID).
var (
	folderRoamingAppData = syscall.GUID{Data1: 0x3eb685db, Data2: 0x65f9, Data3: 0x4cf6, Data4: [8]byte{0xa0, 0x3a, 0xe3, 0xef, 0x65, 0x72, 0x9f, 0x3d}}
	folderLocalAppData   = syscall.GUID{Data1: 0xf1b32785, Data2: 0x6fba, Data3: 0x4fcf, Data4: [8]byte{0x9d, 0x55, 0x7b, 0x8e, 0x7f, 0x15, 0x70, 0x91}}
)

var (
	shell32                  = syscall.NewLazyDLL("shell32.dll")
	procSHGetKnownFolderPath = shell32.NewProc("SHGetKnownFolderPath")
	ole32                    = syscall.NewLazyDLL("ole32.dll")
	procCoTaskMemFree        = ole32.NewProc("CoTaskMemFree")
)

// knownFolder asks the system where it has a folder of the account, "" when
// it does not say. This is where APPDATA and LOCALAPPDATA come from at the
// logon, also for a folder that is redirected to a network share. The
// folder is not looked at (KF_FLAG_DONT_VERIFY): a start does not wait for
// a share.
func knownFolder(id *syscall.GUID) string {
	const dontVerify = 0x4000
	if procSHGetKnownFolderPath.Find() != nil || procCoTaskMemFree.Find() != nil {
		return ""
	}
	var path *uint16
	// the system allocates the path, also when it fails
	r, _, _ := procSHGetKnownFolderPath.Call(uintptr(unsafe.Pointer(id)), dontVerify, 0, uintptr(unsafe.Pointer(&path)))
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(path)))
	if uint32(r) != 0 || path == nil {
		return ""
	}
	n := 0
	for p := unsafe.Pointer(path); *(*uint16)(p) != 0; p = unsafe.Add(p, 2) {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(path, n))
}

// accountEnv is the environment as the user account alone gives it: the
// profile folder and the two folders for programs as the system has them.
// A logon sets the three variables like that, but a file of the project can
// set them for the terminals of an editor. The system works out the two
// folders from USERPROFILE as this process has it, so the profile folder
// is asked from the token of the process. A variable, so that tests do not
// depend on who runs them.
var accountEnv = func(lookup func(string) (string, bool)) func(string) (string, bool) {
	return func(key string) (string, bool) {
		at := ""
		switch key {
		case homeVar:
			at = accountHome()
		case "APPDATA":
			at = knownFolder(&folderRoamingAppData)
		case "LOCALAPPDATA":
			at = knownFolder(&folderLocalAppData)
		default:
			return "", false
		}
		if at != "" {
			return at, true
		}
		return lookup(key)
	}
}

// ContainerPath maps C:\Users\me\proj to /c/Users/me/proj.
func ContainerPath(host string) string { return WindowsContainerPath(host) }

// sandboxHome creates the docker volume with the home of a project, see
// home.go. A bind mount of %LOCALAPPDATA% goes through Docker Desktop's file
// sharing, where SQLite locking does not work: OpenCode's database got
// corrupted ("database disk image is malformed"). A volume lives in the ext4
// of the Docker VM; a new one is filled from the image's /home/dev.
func (a *App) sandboxHome(d *Docker, project string) (string, error) {
	name := "ocbox-home-" + HomeKey(project)
	if d.Exists("volume", name) {
		return name, nil
	}
	if out, err := d.Output(true, "volume", "create", "--label", "ocbox-sandbox=1",
		"--label", HomeLabel+"="+project, name); err != nil {
		return "", wrapOut(err, out)
	}
	return name, nil
}

func (a *App) listHomes(d *Docker) ([]HomeEntry, error) {
	out, err := d.Output(false, "volume", "ls", "--filter", "label="+HomeLabel,
		"--format", `{{.Name}}	{{.Label "`+HomeLabel+`"}}`)
	if err != nil {
		return nil, err
	}
	var homes []HomeEntry
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		name, project, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		homes = append(homes, HomeEntry{Key: strings.TrimPrefix(name, "ocbox-home-"), Project: project, Missing: !projectExists(project)})
	}
	return homes, nil
}

func (a *App) removeHome(d *Docker, h HomeEntry) error {
	if out, err := d.Output(true, "volume", "rm", "ocbox-home-"+h.Key); err != nil {
		return wrapOut(err, out)
	}
	return nil
}

// homeSizes asks docker for the sizes of the home volumes ("" where it does
// not say).
func (a *App) homeSizes(d *Docker, _ []HomeEntry) map[string]string {
	sizes := map[string]string{}
	out, err := d.Output(false, "system", "df", "-v", "--format", "{{range .Volumes}}{{.Name}}\t{{.Size}}\n{{end}}")
	if err != nil {
		return sizes
	}
	for _, line := range strings.Split(out, "\n") {
		if name, size, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok && strings.HasPrefix(name, "ocbox-home-") {
			sizes[strings.TrimPrefix(name, "ocbox-home-")] = size
		}
	}
	return sizes
}

// projectExists: a WSL project (\\wsl.localhost\...) is only checked when
// its distribution runs; otherwise it counts as present.
func projectExists(p string) bool {
	if _, _, inWSL := ParseWSLPath(p); inWSL {
		if _, err := os.Stat(p); err != nil && !os.IsNotExist(err) {
			return true
		}
	}
	_, err := os.Stat(p)
	return err == nil
}

func checkWorkdir(dir, home string) (*Message, error) {
	return nil, CheckWorkdirWindows(dir, WindowsDirs{Home: home, System: WindowsSystemDirs(os.Getenv)})
}

// sandboxDocker: a folder inside a WSL distribution (\\wsl.localhost\...)
// cannot be mounted by Docker Desktop from Windows – it shows up empty in
// the container. The docker CLI inside that distribution (Docker Desktop's
// WSL integration) talks to the same engine and mounts Linux paths, so the
// session container is started through `wsl.exe -d <distro> --exec docker`
// with every host path translated to the distribution's view. Proxy,
// fetcher and the approval bridge keep using docker.exe.
func sandboxDocker(d *Docker, cwd string, o *RunOptions) (string, []string, error) {
	distro, _, ok := ParseWSLPath(cwd)
	if !ok {
		return d.Path, nil, nil
	}
	wsl, err := exec.LookPath("wsl.exe")
	if err != nil {
		return "", nil, errors.New("wsl.exe not found")
	}
	inDistro, err := exec.Command(wsl, "-d", distro, "--exec", "docker", "info", "--format", "{{.ID}}").Output()
	if err != nil {
		return "", nil, note("no docker in the WSL distribution %s", distro).do("enable it in Docker Desktop → Settings → Resources → WSL integration")
	}
	ours, err := d.Output(false, "info", "--format", "{{.ID}}")
	if err != nil || strings.TrimSpace(ours) != strings.TrimSpace(string(inDistro)) {
		return "", nil, note("docker in the WSL distribution %s is not Docker Desktop's engine", distro).do("use Docker Desktop's WSL integration there")
	}
	TranslateForWSL(o)
	return wsl, []string{"-d", distro, "--exec", "docker"}, nil
}

// UserArgs: there is no Windows UID to pass on. Docker Desktop shows Windows
// folders to the container as writable for every user, so the sandbox runs
// as an unprivileged user instead of root (override: OCBOX_DOCKER_ARGS="--user 0:0").
func UserArgs() []string { return []string{"--user", "1000:1000"} }

// execDocker: Windows has no exec(), docker runs as a child process.
func execDocker(dockerPath string, args []string) error {
	code, _, err := runDocker(dockerPath, args, func() {})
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

// sessionSignals are the signals ocbox catches while the docker call of a
// session runs (runDocker). Ctrl+C reaches every process of the console,
// docker forwards it into the container, and ocbox ignores it.
var sessionSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

// endsSession: the terminal window was closed, or the user logs off or shuts
// the computer down (Go makes SIGTERM of the three). Windows ends every
// process of the console a few seconds later.
func endsSession(s os.Signal) bool { return s == syscall.SIGTERM }

var (
	kernel32                  = syscall.NewLazyDLL("kernel32.dll")
	procGetConsoleProcessList = kernel32.NewProc("GetConsoleProcessList")
	procGetCurrentThreadId    = kernel32.NewProc("GetCurrentThreadId")
)

// ownConsole: ocbox was started by Explorer (double-click, context menu) and is
// the only process in its console, i.e. Windows opened the terminal window
// just for ocbox. Measured at start, before docker joins the console. The
// parent check matters: WSL interop (ocbox.exe from a WSL shell) also gives ocbox
// a console of its own.
var ownConsole = func() bool {
	if procGetConsoleProcessList.Find() != nil {
		return false
	}
	var pids [4]uint32
	n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	return n == 1 && strings.EqualFold(parentExeName(), "explorer.exe")
}()

// parentExeName returns the file name of the parent process ("" if unknown).
func parentExeName() string {
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return ""
	}
	defer syscall.CloseHandle(snap)
	self := uint32(os.Getpid())
	var e syscall.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	procs := map[uint32]syscall.ProcessEntry32{}
	for err = syscall.Process32First(snap, &e); err == nil; err = syscall.Process32Next(snap, &e) {
		procs[e.ProcessID] = e
	}
	me, ok := procs[self]
	if !ok {
		return ""
	}
	parent, ok := procs[me.ParentProcessID]
	if !ok {
		return ""
	}
	return syscall.UTF16ToString(parent.ExeFile[:])
}

func ownConsoleWindow() bool { return ownConsole }

// startedByDoubleClick: ocbox.exe without arguments in its own window.
func startedByDoubleClick() bool { return ownConsole }

var (
	procSetConsoleMode          = kernel32.NewProc("SetConsoleMode")
	procFlushConsoleInputBuffer = kernel32.NewProc("FlushConsoleInputBuffer")
)

// termWrite writes control sequences to the console f. The console only
// reads them as such with ENABLE_VIRTUAL_TERMINAL_PROCESSING; docker turns
// that on for the session and puts the old mode back at its end. A console
// that does not know the mode would print the sequences, so it gets none.
func termWrite(f *os.File, s string) {
	h := syscall.Handle(f.Fd())
	var mode uint32
	if syscall.GetConsoleMode(h, &mode) != nil {
		return
	}
	const virtualTerminal = 0x0004
	if mode&virtualTerminal == 0 {
		if r, _, _ := procSetConsoleMode.Call(uintptr(h), uintptr(mode|virtualTerminal)); r == 0 {
			return
		}
		defer procSetConsoleMode.Call(uintptr(h), uintptr(mode))
	}
	_, _ = f.WriteString(s)
}

// flushInput discards what was typed (or answered by the terminal) on the
// console f and not read yet.
func flushInput(f *os.File) {
	_, _, _ = procFlushConsoleInputBuffer.Call(f.Fd())
}

// readSecret reads a line from the console f without showing it.
func readSecret(f *os.File) string {
	h := syscall.Handle(f.Fd())
	var mode uint32
	if syscall.GetConsoleMode(h, &mode) == nil {
		const enableEchoInput = 0x0004
		if r, _, _ := procSetConsoleMode.Call(uintptr(h), uintptr(mode&^enableEchoInput)); r != 0 {
			defer procSetConsoleMode.Call(uintptr(h), uintptr(mode))
		}
	}
	line, _ := bufio.NewReader(f).ReadString('\n')
	return strings.TrimSpace(line)
}

// colorConsole turns on ENABLE_VIRTUAL_TERMINAL_PROCESSING for the console f
// while the colours are printed (see termWrite); restore puts the old mode
// back. A console without the mode gets no colours.
func colorConsole(f *os.File) (restore func(), ok bool) {
	h := syscall.Handle(f.Fd())
	var mode uint32
	if syscall.GetConsoleMode(h, &mode) != nil {
		return nil, false
	}
	const virtualTerminal = 0x0004
	if mode&virtualTerminal != 0 {
		return func() {}, true
	}
	if r, _, _ := procSetConsoleMode.Call(uintptr(h), uintptr(mode|virtualTerminal)); r == 0 {
		return nil, false
	}
	return func() { _, _, _ = procSetConsoleMode.Call(uintptr(h), uintptr(mode)) }, true
}
