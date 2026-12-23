package oc

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
)

// What applies to a session, shown when it starts.
//
// A start used to speak only when something stood out. What a session runs
// with was nowhere to be seen: which image, which hosts, and above all what
// changes the sandbox from outside. Extra arguments for docker
// (OCBOX_DOCKER_ARGS) can switch the sandbox off, a setting in the
// environment wins over the settings file without a word, and a variable
// can come from a file of the project (the terminal settings of an editor).
// So every start prints one line with what applies, and warns about what
// weakens the sandbox. The line stays in the terminal when the session is
// over.

// riskyDockerOptions are the options of `docker run` that take a part of
// the sandbox away: privileges, namespaces of the host, files and devices
// of the host, ways around the proxy, the labels and the name ocbox knows a
// session by, the end of the session that ocbox waits for.
var riskyDockerOptions = []string{
	"--privileged", "--cap-add", "--security-opt", "--user", "-u", "--group-add", "--userns",
	"--device", "--device-cgroup-rule", "--gpus", "--runtime", "--sysctl", "--cgroupns", "--cgroup-parent",
	"--pid", "--ipc", "--uts", "--network", "--net",
	"--volume", "-v", "--mount", "--volumes-from", "--read-only", "--use-api-socket",
	// over the managed config, or past the entrypoint of the image
	"--tmpfs", "--entrypoint",
	"--add-host", "--dns", "--publish", "-p", "--publish-all", "-P", "--link",
	"--label", "-l", "--label-file",
	// docker takes the last name: the session then runs under one that
	// ocbox does not look for, so that a closed terminal leaves it running
	// and the next start takes it for ended
	"--name",
	// docker returns at once: the end checks run while the session goes on
	"--detach", "-d",
}

// The short options of `docker run` that take no value: only after these
// another option can follow in the same word ("-itv /:/host").
const dockerShortFlags = "dijtPq"

// riskyDockerArgs names the options among extra docker arguments that take
// a part of the sandbox away, each once, in the long or short form they
// were written in. The value of an option is not looked at: "--network
// none" is named like "--network host".
func riskyDockerArgs(args []string) []string {
	var found []string
	add := func(name string) {
		if slices.Contains(riskyDockerOptions, name) && !slices.Contains(found, name) {
			found = append(found, name)
		}
	}
	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "--"):
			name, _, _ := strings.Cut(a, "=")
			add(name)
		case len(a) > 1 && a[0] == '-':
			// "-v/:/host", "-u0", "-itv": letter by letter, up to the first
			// one that takes a value (the rest of the word is that value)
			for _, c := range a[1:] {
				add("-" + string(c))
				if !strings.ContainsRune(dockerShortFlags, c) {
					break
				}
			}
		}
	}
	return found
}

// startedAsRoot: the sandbox runs with the user id of the caller (Linux), so
// with `sudo ocbox`, or in a WSL distribution whose default user is root,
// as root. A variable, so that tests do not depend on who runs them.
var startedAsRoot = func() bool { return runtime.GOOS == "linux" && os.Geteuid() == 0 }

// warnWeakened warns about what weakens the sandbox from outside, through
// warn: a start waits for Enter when the directory shows it for the first
// time.
func (a *App) warnWeakened() {
	if risky := riskyDockerArgs(a.S.DockerArgs); len(risky) > 0 {
		a.warn(note("extra docker arguments switch off parts of the sandbox").
			at("risky: "+strings.Join(risky, ", "), "OCBOX_DOCKER_ARGS="+visible(strings.Join(a.S.DockerArgs, " "))).
			do("remove them, unless you set them on purpose").why("warnings"))
	}
	if len(a.S.FromEnv) > 0 {
		a.warn(note("settings from the environment win over the settings file").at(visible(strings.Join(a.S.FromEnv, ", "))).
			do("not set by you? Look where they come from (shell profile, editor settings in the project)").why("warnings"))
	}
	if startedAsRoot() {
		a.warn(note("the sandbox runs as root: ocbox was started as root").do("start ocbox as your own user").why("warnings"))
	}
}

// sessionStatus is what the status line of a start shows.
type sessionStatus struct {
	Project   string   // name of the project directory
	Image     string   // variant, or the tag of the project image
	Hosts     int      // entries of the project's allowlist
	HostPorts []string // forwarded ports of this computer
	WebTools  string   // "dialog", "ocbox approvals", "off"
	Extra     []string // OCBOX_DOCKER_ARGS
	FromEnv   []string // Settings.FromEnv
	Root      bool
}

// line is the status line: fixed parts first, then what is only there when
// it applies. Every part starts with what it is about; a number comes last.
func (s sessionStatus) line() string {
	parts := []string{
		visible(s.Project),
		"image: " + visible(s.Image),
		fmt.Sprintf("project allowlist (%d)", s.Hosts),
	}
	if len(s.HostPorts) > 0 {
		parts = append(parts, "host ports: "+strings.Join(s.HostPorts, ", "))
	}
	parts = append(parts, "web tools: "+s.WebTools)
	if len(s.Extra) > 0 {
		parts = append(parts, "docker arguments: "+visible(strings.Join(s.Extra, " ")))
	}
	if len(s.FromEnv) > 0 {
		// the names only: the warning above the line has the values
		names := make([]string, len(s.FromEnv))
		for i, e := range s.FromEnv {
			names[i], _, _ = strings.Cut(e, "=")
		}
		parts = append(parts, "from the environment: "+visible(strings.Join(names, ", ")))
	}
	if s.Root {
		parts = append(parts, "runs as root")
	}
	return strings.Join(parts, " · ")
}

// countEntries counts the entries of an allowlist file (0 without the file).
func countEntries(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n := 0
	for _, l := range strings.Split(string(data), "\n") {
		if entryOf(l) != "" {
			n++
		}
	}
	return n
}
