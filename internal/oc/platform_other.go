//go:build !linux && !windows

package oc

import (
	"os"
	"path/filepath"
)

// Placeholder for platforms that are not supported yet (macOS, BSD). The
// package compiles everywhere; `ocbox` refuses to run sandboxes.

const PlatformSupported = false

var errUnsupported = note("this platform is not supported yet").do("use ocbox on Linux, in WSL2 or on Windows")

func defaultConfigDir(func(string) (string, bool)) string {
	d, _ := os.UserConfigDir()
	return filepath.Join(d, "opencode-sandbox")
}

func defaultDataDir(func(string) (string, bool)) string {
	d, _ := os.UserCacheDir()
	return filepath.Join(d, "opencode-sandbox")
}

// Nothing is known here about the user account besides the environment.
const homeVar = "HOME"

var configDirVars, dataDirVars []string

var accountEnv = func(lookup func(string) (string, bool)) func(string) (string, bool) { return lookup }

func ContainerPath(host string) string { return host }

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

const pathsFoldCase = false

const ()

var (
	dockerMissing = note("docker not found")
	dockerDown    = note("docker daemon not reachable")
)

// homesAreDirs: the home of a project is a folder in the data directory
// (dirHome), not a Docker volume.
const homesAreDirs = true

// platformCommandLineLimit: see platform_windows.go.
const platformCommandLineLimit = 0

const exeName = "ocbox"

func installDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "bin")
}

func (a *App) setupPlatform(string, string) error { return nil }
func (a *App) uninstallPlatform() error           { return nil }
func dialogHints() []*Message                     { return nil }

func startedByDoubleClick() bool { return false }
func ownConsoleWindow() bool     { return false }

func UserArgs() []string { return nil }

func execDocker(string, []string) error { return errUnsupported }

func isTerminal(*os.File) bool { return false }

func termWrite(*os.File, string) {}

func flushInput(*os.File) {}

func DialogAsk(string) (AskFunc, string) { return nil, "not supported on this platform" }

func DialogInfo(string) string {
	return "none (not supported on this platform) – use 'ocbox approvals'"
}

// No session runs here. The list is not empty: signal.Notify takes an empty
// one as every signal.
var sessionSignals = []os.Signal{os.Interrupt}

func endsSession(os.Signal) bool { return false }

func readSecret(*os.File) string { return "" }

// completionHint: nothing is left to do, setup writes the completion files
// for bash and fish (zsh: ocbox help completion).
func completionHint() string { return "" }

func colorConsole(*os.File) (func(), bool) { return nil, false }
