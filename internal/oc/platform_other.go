//go:build !linux && !windows

package oc

import (
	"errors"
	"os"
	"path/filepath"
)

// Placeholder for platforms that are not supported yet (macOS, BSD). The
// package compiles everywhere; `oc` refuses to run sandboxes.

const PlatformSupported = false

var errUnsupported = errors.New("this platform is not supported yet – use oc on Linux, in WSL2 or on Windows")

func defaultConfigDir(func(string) (string, bool)) string {
	d, _ := os.UserConfigDir()
	return filepath.Join(d, "opencode-sandbox")
}

func defaultDataDir(func(string) (string, bool)) string {
	d, _ := os.UserCacheDir()
	return filepath.Join(d, "opencode-sandbox")
}

func ContainerPath(host string) string { return host }

// sandboxHome creates the persistent sandbox home (bind-mounted to /home/dev).
func sandboxHome(dataDir string) (string, error) {
	home := filepath.Join(dataDir, "home")
	for _, sub := range []string{".config/opencode", ".local/share", ".cache"} {
		if err := os.MkdirAll(filepath.Join(home, sub), 0o755); err != nil {
			return "", err
		}
	}
	return home, nil
}

func checkWorkdir(dir, home string) (string, error) { return CheckWorkdir(dir, home) }

// sandboxDocker: the session container is started with this docker CLI.
func sandboxDocker(d *Docker, _ string, _ *RunOptions) (string, []string, error) {
	return d.Path, nil, nil
}

const pathsFoldCase = false

const (
	dockerMissingHint = "docker not found"
	dockerDownHint    = "docker daemon not reachable"
)

func (a *App) Setup() error     { return a.createConfig() }
func (a *App) Uninstall() error { return errUnsupported }

func startedByDoubleClick() bool { return false }
func ownConsoleWindow() bool     { return false }

func UserArgs() []string { return nil }

func execDocker(string, []string) error { return errUnsupported }

func isTerminal(*os.File) bool { return false }

func DialogAsk(string) (AskFunc, string) { return nil, "not supported on this platform" }

func DialogInfo(string) string { return "none (not supported on this platform) – use 'oc approvals'" }

func runDocker(string, []string) (int, error) { return 1, errUnsupported }
