package oc

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// Mounts past the length of a command line.
//
// Every protected repository adds about six mounts to the docker call of a
// session, and Windows does not start a program whose command line is longer
// than 32,767 characters: a few dozen repositories reach that. The docker CLI
// reads mounts from nowhere else. A container takes over the mounts of
// others, though (--volumes-from), read-only ones as read-only. So when the
// call would be too long, the mounts that protect the project go to helper
// containers, as many to each as fit. The helpers are only created, never
// started, and are removed as soon as the session runs: its container has
// the mounts itself then.
//
// A short call stays as it is: helpers cost a docker call each, and they are
// containers the user did not ask for in their list.

// MountsLabel marks the helper containers; its value is the session container.
const MountsLabel = "ocbox-mounts"

// commandLineLimit is the platform's limit, a variable for the tests (0: none
// that a session could reach).
var commandLineLimit = platformCommandLineLimit

// commandLineLen is an upper bound for the length of a Windows command line,
// which counts UTF-16 units: a space and two quotes for each argument, and a
// backslash before every quote and every backslash that could need one.
func commandLineLen(args []string) int {
	n := 0
	for _, a := range args {
		n += len(utf16.Encode([]rune(a))) + 3 + strings.Count(a, `"`)
		if strings.Contains(a, `"`) || strings.HasSuffix(a, `\`) {
			n += strings.Count(a, `\`)
		}
	}
	return n
}

func commandTooLong(args []string) bool {
	return commandLineLimit > 0 && commandLineLen(args) > commandLineLimit
}

func mountHelper(session string, n int) string { return session + "-mounts-" + strconv.Itoa(n) }

// mountHelperArgs are the docker calls that create the helpers of a session:
// protect ("-v", mount, ...) spread over as many as needed. prefix is what
// stands before the docker arguments on the command line.
func mountHelperArgs(prefix []string, session, image string, protect []string) [][]string {
	var calls [][]string
	var call []string
	for i := 0; i+1 < len(protect); i += 2 {
		mount := protect[i : i+2]
		if call == nil || commandLineLen(prefix)+commandLineLen(call)+commandLineLen(mount)+commandLineLen([]string{image}) > commandLineLimit {
			if call != nil {
				calls = append(calls, append(call, image))
			}
			// uninstall finds it by the first label; no network, although
			// nothing ever runs in it
			call = []string{"create", "--name", mountHelper(session, len(calls)+1), "--label", "ocbox-sandbox=mounts",
				"--label", MountsLabel + "=" + session, "--network", "none"}
		}
		call = append(call, mount...)
	}
	if call != nil {
		calls = append(calls, append(call, image))
	}
	return calls
}

// shortenRun returns the docker arguments of the session, with its protection
// mounts in helper containers when the call would be too long otherwise.
// remove deletes them, nil: there are none. opts is l.opts with the network and the token.
//
// A mount in OCBOX_DOCKER_ARGS at one of the protected paths wins over a
// helper's, where docker otherwise refuses the two: these arguments are the
// user's own and can switch off any part of the sandbox (status.go).
func shortenRun(d *Docker, l *sessionLaunch, opts RunOptions) (args []string, remove func(), err error) {
	call := func(o RunOptions) []string { return append(append([]string{}, l.prefix...), BuildRunArgs(o)...) }
	// the path of docker itself is on the command line too
	tooLong := func(args []string) bool { return commandTooLong(append([]string{l.dockerPath}, args...)) }
	args = call(opts)
	if !tooLong(args) {
		return args, nil, nil
	}
	calls := mountHelperArgs(append([]string{l.dockerPath}, l.prefix...), opts.Name, opts.Image, opts.Protect)
	opts.Protect = nil
	var names []string
	for i := range calls {
		names = append(names, mountHelper(opts.Name, i+1))
		opts.Protect = append(opts.Protect, "--volumes-from", names[i])
	}
	args = call(opts)
	if tooLong(args) {
		return nil, nil, note("docker call too long for Windows (%d characters)", commandLineLen(args)).
			do("shorten what follows '--' (put a long prompt into a file) or OCBOX_DOCKER_ARGS")
	}
	// -v: an image with a VOLUME gives every helper an anonymous one
	remove = func() { _ = d.Quiet(append([]string{"rm", "-f", "-v"}, names...)...) }
	// the docker that starts the session: in a WSL distribution the paths of
	// the mounts are those of the distribution (sandboxDocker)
	creator := &Docker{Path: l.dockerPath}
	for _, c := range calls {
		if out, err := creator.Output(true, append(append([]string{}, l.prefix...), c...)...); err != nil {
			remove()
			return nil, nil, fmt.Errorf("mounts of the session: %w", wrapOut(err, out))
		}
	}
	return args, remove, nil
}

// removeOnceRunning calls remove as soon as the session container runs, in the
// background. stop waits for that, or calls it when the session never ran.
func removeOnceRunning(ctx context.Context, d *Docker, session string, remove func()) (stop func()) {
	if remove == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer remove()
		for !d.Running(session) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(forwardPoll):
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

// pruneMountHelpers removes the helpers of sessions that are gone (ocbox
// killed, machine restarted). They are created before their session
// container but after its network, so one of a session that is just starting
// has at least that. As with the forwarders, the label alone names nothing to
// remove (pruneForwards).
func pruneMountHelpers(d *Docker) {
	out, err := d.Output(false, "ps", "-a", "--filter", "label="+MountsLabel,
		"--format", `{{.Names}} {{.Label "`+MountsLabel+`"}}`)
	if err != nil {
		return
	}
	gone := map[string]bool{}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) != 2 || !strings.HasPrefix(f[1], "ocbox-") {
			continue
		}
		n, ok := strings.CutPrefix(f[0], f[1]+"-mounts-")
		if _, err := strconv.Atoi(n); !ok || err != nil {
			continue
		}
		isGone, asked := gone[f[1]]
		if !asked {
			isGone = !d.Exists("container", f[1]) && !d.Exists("network", SessionNetwork(f[1]))
			gone[f[1]] = isGone
		}
		if isGone {
			names = append(names, f[0])
		}
	}
	if len(names) > 0 {
		_ = d.Quiet(append([]string{"rm", "-f", "-v"}, names...)...)
	}
}
