//go:build !linux

package oc

import (
	"errors"
	"os"
	"path/filepath"
)

// Placeholder for platforms that are not supported yet (native Windows,
// macOS). The package compiles everywhere; `oc` refuses to run sandboxes.
// A Windows implementation needs: %APPDATA% paths, C:\ → /c/... path
// mapping, no --user, and docker started as a child process.

const PlatformSupported = false

var errUnsupported = errors.New("this platform is not supported yet – use oc inside WSL2 or Linux")

func defaultConfigDir(func(string) (string, bool)) string {
	d, _ := os.UserConfigDir()
	return filepath.Join(d, "opencode-sandbox")
}

func defaultDataDir(func(string) (string, bool)) string {
	d, _ := os.UserCacheDir()
	return filepath.Join(d, "opencode-sandbox")
}

func ContainerPath(host string) string { return host }

func UserArgs() []string { return nil }

func execDocker(string, []string) error { return errUnsupported }

func isTerminal(*os.File) bool { return false }

func DialogAsk(string) (AskFunc, string) { return nil, "not supported on this platform" }

func runDocker(string, []string) (int, error) { return 1, errUnsupported }
