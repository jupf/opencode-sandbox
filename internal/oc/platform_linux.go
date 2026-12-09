//go:build linux

package oc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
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

// DialogAsk returns an AskFunc that shows a zenity dialog for research_fetch
// approvals (under WSL via WSLg), or nil and the reason why there is none.
// No Windows processes are started.
func DialogAsk() (AskFunc, string) {
	zenity, err := exec.LookPath("zenity")
	if err != nil {
		return nil, "zenity not installed (sudo apt install zenity)"
	}
	if os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DISPLAY") == "" {
		return nil, "no graphical display (WSLg off? WAYLAND_DISPLAY and DISPLAY are empty)"
	}
	return func(ctx context.Context, req ApprovalRequest) bool {
		cmd := exec.CommandContext(ctx, zenity, ZenityArgs(req, ApproveTimeout)...)
		// stdin/stdout/stderr stay unconnected: the TUI owns the terminal
		return cmd.Run() == nil // exit 0 = "Allow"; Deny, closed window, timeout = error
	}, ""
}

// runDocker starts docker as a child process (instead of replacing oc) so
// that oc can keep serving approvals while the session runs. It returns the
// exit code of docker.
func runDocker(dockerPath string, args []string) (int, error) {
	cmd := exec.Command(dockerPath, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	// Ctrl-C without a TTY reaches docker directly (same process group),
	// docker forwards it into the container. oc must not die first, so it
	// catches the signals (caught, not ignored: ignoring would be inherited
	// by docker) and forwards those that only reach oc.
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	if err := cmd.Start(); err != nil {
		return 1, err
	}
	go func() {
		for s := range sigs {
			if s == syscall.SIGTERM || s == syscall.SIGHUP {
				_ = cmd.Process.Signal(s)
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
