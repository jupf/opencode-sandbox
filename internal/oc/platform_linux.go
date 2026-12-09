//go:build linux

package oc

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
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

func xdgDir(lookup func(string) (string, bool), env, fallback string) string {
	if v, ok := lookup(env); ok && v != "" {
		return v
	}
	home, _ := lookup("HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, fallback)
}

// ContainerPath maps a host path to the path inside the container. On Linux
// the project is mounted at the same path, so OpenCode's per-directory
// sessions and git worktree paths stay meaningful.
func ContainerPath(host string) string { return host }

// UserArgs runs the container as the calling user, so files created in the
// project belong to that user.
func UserArgs() []string {
	return []string{"--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())}
}

// execDocker replaces the oc process with docker (signals, TTY and exit code
// then behave exactly as if docker had been started directly).
func execDocker(dockerPath string, args []string) error {
	return syscall.Exec(dockerPath, append([]string{"docker"}, args...), os.Environ())
}

// isTerminal reports whether f is a character device (a TTY).
func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
