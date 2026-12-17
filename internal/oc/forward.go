package oc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Host ports in the sandbox (`ocbox forward`).
//
// A project can name ports of this computer's localhost that its sandbox
// reaches under the same number on its own localhost: an app that runs on
// the host, a tunnel. The list is ConfigDir/forward/<key>.txt, written only
// by ocbox on the host – nothing in the project folder can add a port.
//
// For a session of such a project two small containers run from the image
// of the LLM gateway (its binary in the mode `ports`, llm/ports.go):
//
//   - <session>-ports-in shares the network namespace of the sandbox and
//     listens there on localhost:<port>,
//   - <session>-ports-out is where the host is reachable and connects to
//     <port> on its localhost.
//
// They meet in Unix sockets in a volume only they mount. The network of
// the session is not touched: it stays internal, without a route to the
// host, and no port but the named ones arrives anywhere.

const (
	// ForwardLabel marks the containers and the volume of a session's port
	// forwarding; its value is the session container.
	ForwardLabel = "ocbox-ports"
	// forwardMount is where both containers mount the volume.
	forwardMount = "/run/ocbox-ports"
	// forwardUser runs the forwarders (the user of the gateway image); the
	// volume belongs to it.
	forwardUser = "65534"
)

// ForwardFile is the host-side list of forwarded ports of a project.
func ForwardFile(configDir, key string) string {
	return filepath.Join(configDir, "forward", key+".txt")
}

// ForwardedPorts returns the ports of a project, sorted.
func ForwardedPorts(configDir, key string) []int {
	var ports []int
	for _, e := range ReadAllowlist(ForwardFile(configDir, key)) {
		if n, err := parsePort(e); err == nil && !slices.Contains(ports, n) {
			ports = append(ports, n)
		}
	}
	slices.Sort(ports)
	return ports
}

// parsePort reads a port number as the user writes it: digits only.
func parsePort(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != s {
		return 0, fmt.Errorf("%q is not a port (1-65535)", visible(s))
	}
	return n, nil
}

var errForwardUsage = errors.New("usage: ocbox forward [<port>...] | ocbox unforward <port>...")

// forwardArgs reads the ports of forward/unforward for the current project.
func (a *App) forwardArgs(args []string) (key, root string, ports []string, err error) {
	for _, x := range args {
		if strings.HasPrefix(x, "-") {
			return "", "", nil, fmt.Errorf("unknown option %q (%v)", x, errForwardUsage)
		}
		n, err := parsePort(x)
		if err != nil {
			return "", "", nil, err
		}
		ports = append(ports, strconv.Itoa(n))
	}
	_, key, root, _, err = a.allowScope(nil)
	return key, root, ports, err
}

// Forward adds ports of the host's localhost to the current project, or
// lists them when no port is given.
func (a *App) Forward(args []string) error {
	key, root, ports, err := a.forwardArgs(args)
	if err != nil {
		return err
	}
	if len(ports) == 0 {
		have := ForwardedPorts(a.S.ConfigDir, key)
		fmt.Fprintf(a.Stdout, "# host ports in the sandbox of project %s (%s)\n", ProjectName(root), root)
		for _, p := range have {
			fmt.Fprintf(a.Stdout, "%d\n", p)
		}
		if len(have) == 0 {
			a.info("no host ports for this project – add one with: ocbox forward <port>")
		}
		return nil
	}
	p := ForwardFile(a.S.ConfigDir, key)
	if !fileExists(p) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte("# project: "+root+"\n"), 0o644); err != nil {
			return err
		}
	}
	if _, err := AddHosts(p, ports, time.Now()); err != nil {
		return err
	}
	for _, port := range ports {
		a.info("project %s: localhost:%s of this computer is localhost:%s in the sandbox, from the next session on", ProjectName(root), port, port)
	}
	a.info("the agent can use everything the service behind such a port offers, and whatever that service reaches")
	return nil
}

// Unforward removes ports from the current project.
func (a *App) Unforward(args []string) error {
	key, root, ports, err := a.forwardArgs(args)
	if err != nil {
		return err
	}
	if len(ports) == 0 {
		return errForwardUsage
	}
	removed, err := RemoveHosts(ForwardFile(a.S.ConfigDir, key), ports)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, port := range removed {
		a.info("project %s: host port %s removed, from the next session on", ProjectName(root), port)
	}
	if len(removed) < len(ports) {
		a.info("some ports were not forwarded for this project (ocbox forward lists them)")
	}
	return nil
}

func forwardIn(session string) string     { return session + "-ports-in" }
func forwardOut(session string) string    { return session + "-ports-out" }
func forwardVolume(session string) string { return session + "-ports" }

// engineIsDesktop reports whether docker runs in a VM of its own (Docker
// Desktop): there the host's localhost is behind the name
// host.docker.internal, and "host" networking would be the VM.
func engineIsDesktop(d *Docker) bool {
	out, _ := d.Output(false, "info", "-f", "{{.OperatingSystem}}")
	return strings.Contains(out, "Docker Desktop")
}

// forwardRunArgs are the arguments both forwarders share.
func forwardRunArgs(session, name, network string) []string {
	return []string{"run", "-d", "--name", name, "--label", ForwardLabel + "=" + session,
		"--network", network,
		"--cap-drop", "ALL", "--read-only", "--security-opt", "no-new-privileges",
		"--memory", "64m", "--pids-limit", "64",
		"--log-driver", "local", "--log-opt", "max-size=1m", "--log-opt", "max-file=2",
		"-v", forwardVolume(session) + ":" + forwardMount}
}

// ForwardOutArgs is the docker call for the forwarder on the host's side.
// On Docker Desktop it sits on docker's default network and reaches the
// host under host.docker.internal; with docker on the host itself it uses
// the host's network, where localhost is the host's own (also for a port
// that listens on 127.0.0.1 only).
func ForwardOutArgs(session, image string, ports []int, desktop bool) []string {
	var args []string
	hosts := "127.0.0.1,::1"
	if desktop {
		args = append(forwardRunArgs(session, forwardOut(session), "bridge"), "--add-host", "host.docker.internal:host-gateway")
		hosts = "host.docker.internal"
	} else {
		args = forwardRunArgs(session, forwardOut(session), "host")
	}
	return append(append(args, image, "ports", "out", forwardMount, hosts), portWords(ports)...)
}

// ForwardInArgs is the docker call for the forwarder inside the network
// namespace of the sandbox.
func ForwardInArgs(session, image string, ports []int) []string {
	args := forwardRunArgs(session, forwardIn(session), "container:"+session)
	return append(append(args, image, "ports", "in", forwardMount), portWords(ports)...)
}

func portWords(ports []int) []string {
	w := make([]string, len(ports))
	for i, p := range ports {
		w[i] = strconv.Itoa(p)
	}
	return w
}

// forwardWait is how long the sandbox container may take to appear, and
// how often startForwards looks.
var forwardWait, forwardPoll = 2 * time.Minute, 250 * time.Millisecond

// startForwards brings the ports into the session once its container runs
// (the forwarder shares that container's network namespace, so it cannot
// start earlier). It returns at once; stop removes everything and returns
// what went wrong ("" = nothing), to be shown after the session – while it
// runs, OpenCode owns the terminal.
func (a *App) startForwards(ctx context.Context, d *Docker, session string, ports []int) (stop func() string) {
	if len(ports) == 0 {
		return func() string { return "" }
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan string, 1)
	go func() { done <- a.runForwards(ctx, d, session, ports) }()
	return func() string {
		cancel()
		problem := <-done
		removeForwards(d, session)
		return problem
	}
}

func (a *App) runForwards(ctx context.Context, d *Docker, session string, ports []int) string {
	deadline := time.Now().Add(forwardWait)
	for !d.Running(session) {
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(forwardPoll):
		}
		if time.Now().After(deadline) {
			return "the session container did not start in time"
		}
	}
	// a tmpfs: the sockets are gone with the session, and it belongs to the
	// user of the forwarders from the start
	if out, err := d.Output(true, "volume", "create", "--label", ForwardLabel+"="+session,
		"--driver", "local", "--opt", "type=tmpfs", "--opt", "device=tmpfs",
		"--opt", "o=uid="+forwardUser+",gid="+forwardUser+",mode=0700,size=1m", forwardVolume(session)); err != nil {
		return strings.TrimSpace(out)
	}
	image := a.S.ImageLLM()
	if out, err := d.Output(true, ForwardOutArgs(session, image, ports, engineIsDesktop(d))...); err != nil {
		return strings.TrimSpace(out)
	}
	if out, err := d.Output(true, ForwardInArgs(session, image, ports)...); err != nil {
		return strings.TrimSpace(out)
	}
	// a forwarder that stops right away says why in its log: a port that
	// is taken in the sandbox, an image without the mode `ports`
	select {
	case <-ctx.Done():
		return ""
	case <-time.After(4 * forwardPoll):
	}
	for _, name := range []string{forwardOut(session), forwardIn(session)} {
		if ctx.Err() == nil && d.Running(session) && !d.Running(name) {
			logs, _ := d.Output(true, "logs", "--tail", "3", name)
			return strings.TrimSpace(name + " stopped: " + strings.TrimSpace(logs))
		}
	}
	return ""
}

// removeForwards removes the forwarders and the volume of a session.
func removeForwards(d *Docker, session string) {
	_ = d.Quiet("rm", "-f", forwardIn(session), forwardOut(session))
	_ = d.Quiet("volume", "rm", "-f", forwardVolume(session))
}

// pruneForwards removes the forwarders and volumes of sessions that are
// gone (ocbox killed, machine restarted). They are created only while their
// session container runs, so one without it is left over.
func pruneForwards(d *Docker) {
	sessions := map[string]bool{}
	for _, list := range [][]string{
		{"ps", "-a", "--filter", "label=" + ForwardLabel, "--format", `{{.Label "` + ForwardLabel + `"}}`},
		{"volume", "ls", "--filter", "label=" + ForwardLabel, "--format", `{{.Label "` + ForwardLabel + `"}}`},
	} {
		out, err := d.Output(false, list...)
		if err != nil {
			continue
		}
		for _, s := range strings.Fields(out) {
			sessions[s] = true
		}
	}
	for s := range sessions {
		if !d.Exists("container", s) {
			removeForwards(d, s)
		}
	}
}
