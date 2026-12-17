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
		fmt.Fprintf(a.Stdout, "# host ports of project %s (%s)\n", visible(ProjectName(root)), visible(root))
		for _, p := range have {
			fmt.Fprintf(a.Stdout, "%d\n", p)
		}
		if len(have) == 0 {
			a.info("none – add one: ocbox forward <port>")
		}
		return nil
	}
	p := ForwardFile(a.S.ConfigDir, key)
	if !fileExists(p) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte("# project: "+visible(root)+"\n"), 0o644); err != nil {
			return err
		}
	}
	added, err := AddHosts(p, ports, time.Now())
	if err != nil {
		return err
	}
	if len(added) == 0 {
		a.info("already forwarded for project %s: %s", visible(ProjectName(root)), strings.Join(ports, ", "))
		return nil
	}
	a.info("forwarded for project %s: %s", visible(ProjectName(root)), strings.Join(added, ", "))
	a.info("from the next session on; the agent can use whatever is behind these ports")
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
	if len(removed) > 0 {
		a.info("no longer forwarded for project %s: %s (from the next session on)", visible(ProjectName(root)), strings.Join(removed, ", "))
	}
	var missing []string
	for _, port := range ports {
		if !slices.Contains(removed, port) && !slices.Contains(missing, port) {
			missing = append(missing, port)
		}
	}
	if len(missing) > 0 {
		a.info("was not forwarded: %s", strings.Join(missing, ", "))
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
// what went wrong and what went through the ports ("" = nothing), to be
// shown after the session – while it runs, OpenCode owns the terminal.
func (a *App) startForwards(ctx context.Context, d *Docker, session string, ports []int) (stop func() (problem, used string)) {
	if len(ports) == 0 {
		return func() (string, string) { return "", "" }
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan string, 1)
	go func() { done <- a.runForwards(ctx, d, session, ports) }()
	return func() (string, string) {
		cancel()
		problem := <-done
		used := forwardUsage(d, session)
		removeForwards(d, session)
		return problem, used
	}
}

// forwardUsage stops the outer forwarder, which then logs what went
// through each port (llm/ports.go: "total <port> <connections> <bytes
// sent> <bytes received>"), and returns it in words: the forwarded ports
// are the one way out of the sandbox that no other log shows. "" = no
// forwarder ran.
func forwardUsage(d *Docker, session string) string {
	if d.Quiet("stop", "-t", "2", forwardOut(session)) != nil {
		return ""
	}
	logs, _ := d.Output(true, "logs", forwardOut(session))
	var parts []string
	for _, line := range strings.Split(logs, "\n") {
		_, msg, ok := strings.Cut(line, " total ")
		if !ok {
			continue
		}
		var port, conns, sent, received int64
		if n, _ := fmt.Sscanf(msg, "%d %d %d %d", &port, &conns, &sent, &received); n != 4 {
			continue
		}
		switch {
		case conns == 0:
			parts = append(parts, fmt.Sprintf("%d (not used)", port))
		case conns == 1:
			parts = append(parts, fmt.Sprintf("%d (1 connection, %s sent, %s received)", port, byteWords(sent), byteWords(received)))
		default:
			parts = append(parts, fmt.Sprintf("%d (%d connections, %s sent, %s received)", port, conns, byteWords(sent), byteWords(received)))
		}
	}
	return strings.Join(parts, ", ")
}

// byteWords writes a number of bytes the short way: 812 B, 12 kB, 2.3 MB.
func byteWords(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d B", n)
	case n < 999_500:
		return fmt.Sprintf("%.0f kB", float64(n)/1e3)
	case n < 999_950_000:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	}
	return fmt.Sprintf("%.1f GB", float64(n)/1e9)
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
		return forwardProblemLine(out)
	}
	image := a.S.ImageLLM()
	if out, err := d.Output(true, ForwardOutArgs(session, image, ports, engineIsDesktop(d))...); err != nil {
		return forwardProblemLine(out)
	}
	if out, err := d.Output(true, ForwardInArgs(session, image, ports)...); err != nil {
		return forwardProblemLine(out)
	}
	// a forwarder that stops right away says why in its log: a port that
	// is taken in the sandbox, an image without the mode `ports`
	select {
	case <-ctx.Done():
		return ""
	case <-time.After(4 * forwardPoll):
	}
	if ctx.Err() != nil || !d.Running(session) {
		return ""
	}
	for _, name := range []string{forwardOut(session), forwardIn(session)} {
		if !d.Running(name) {
			logs, _ := d.Output(true, "logs", "--tail", "1", name)
			// without the timestamp of the log line
			if _, msg, ok := strings.Cut(strings.TrimSpace(logs), " listen "); ok {
				logs = msg
			}
			return strings.TrimSpace(logs)
		}
	}
	// the inner forwarder runs without the ports that are taken in the
	// sandbox and names each in a line of its log (llm/ports.go)
	logs, _ := d.Output(true, "logs", forwardIn(session))
	var skipped []string
	for _, line := range strings.Split(logs, "\n") {
		if _, msg, ok := strings.Cut(line, " skipped "); ok {
			skipped = append(skipped, visible(strings.TrimSpace(msg)))
		}
	}
	return strings.Join(skipped, "; ")
}

// forwardProblemLine is the one line of docker's answer that says what went
// wrong: `docker run -d` prints the id of the container first and a pointer
// to its help last.
func forwardProblemLine(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for _, l := range lines {
		if strings.Contains(l, "Error") || strings.Contains(l, "error") {
			return strings.TrimSpace(l)
		}
	}
	return strings.TrimSpace(lines[len(lines)-1])
}

// removeForwards removes the forwarders and the volume of a session.
func removeForwards(d *Docker, session string) {
	_ = d.Quiet("rm", "-f", forwardIn(session), forwardOut(session))
	_ = d.Quiet("volume", "rm", "-f", forwardVolume(session))
}

// pruneForwards removes the forwarders and volumes of sessions that are
// gone (ocbox killed, machine restarted). They are created only while their
// session container runs, so one without it is left over. The label alone
// names nothing to remove – an image can carry any label, and its container
// inherits it: only an object that has the name ocbox gave it for the
// session in its label goes.
func pruneForwards(d *Docker) {
	gone := map[string]bool{}
	left := func(kind string, suffixes ...string) (names []string) {
		args := []string{"ps", "-a"}
		if kind == "volume" {
			args = []string{"volume", "ls"}
		}
		name := "{{.Names}}"
		if kind == "volume" {
			name = "{{.Name}}"
		}
		out, err := d.Output(false, append(args, "--filter", "label="+ForwardLabel, "--format", name+` {{.Label "`+ForwardLabel+`"}}`)...)
		if err != nil {
			return nil
		}
		for _, line := range strings.Split(out, "\n") {
			f := strings.Fields(line)
			if len(f) != 2 || !strings.HasPrefix(f[1], "ocbox-") {
				continue
			}
			ours := false
			for _, suffix := range suffixes {
				ours = ours || f[0] == f[1]+suffix
			}
			if !ours {
				continue
			}
			isGone, asked := gone[f[1]]
			if !asked {
				isGone = !d.Exists("container", f[1])
				gone[f[1]] = isGone
			}
			if isGone {
				names = append(names, f[0])
			}
		}
		return names
	}
	if names := left("container", "-ports-in", "-ports-out"); len(names) > 0 {
		_ = d.Quiet(append([]string{"rm", "-f"}, names...)...)
	}
	if names := left("volume", "-ports"); len(names) > 0 {
		_ = d.Quiet(append([]string{"volume", "rm", "-f"}, names...)...)
	}
}
