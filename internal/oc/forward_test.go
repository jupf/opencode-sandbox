package oc

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestForwardCommands(t *testing.T) {
	f := newFakeDocker(t)
	a, out := f.app()
	proj := t.TempDir()
	t.Chdir(proj)
	key := HomeKey(ProjectRoot(proj, ExecGit))

	if err := a.Forward([]string{"3000", "8811", "3000"}); err != nil {
		t.Fatal(err)
	}
	if got := ForwardedPorts(a.S.ConfigDir, key); !slices.Equal(got, []int{3000, 8811}) {
		t.Errorf("ports = %v, want [3000 8811]", got)
	}
	if !strings.Contains(out.String(), "forwarded for project "+ProjectName(proj)+": 3000, 8811\n") || !strings.Contains(out.String(), "from the next session on; the agent can use whatever is behind these ports") {
		t.Errorf("forward does not say when it counts and what it opens:\n%s", out)
	}
	out.Reset()
	if err := a.Forward(nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "\n3000\n8811\n") {
		t.Errorf("list:\n%s", out)
	}
	out.Reset()
	if err := a.Unforward([]string{"3000", "9"}); err != nil {
		t.Fatal(err)
	}
	if got := ForwardedPorts(a.S.ConfigDir, key); !slices.Equal(got, []int{8811}) {
		t.Errorf("ports after unforward = %v, want [8811]", got)
	}
	if !strings.Contains(out.String(), "no longer forwarded for project "+ProjectName(proj)+": 3000 ") || !strings.Contains(out.String(), "was not forwarded: 9\n") {
		t.Errorf("unforward of a port that was not there says nothing:\n%s", out)
	}
	// another project has none
	t.Chdir(t.TempDir())
	if err := a.Forward(nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "\n8811\n") {
		t.Error("the port of one project shows up in another")
	}
	if len(f.calls("")) != 0 {
		t.Errorf("forward/unforward called docker: %v", f.calls(""))
	}
}

func TestForwardRefusesWhatIsNoPort(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	t.Chdir(t.TempDir())
	for _, bad := range []string{"0", "65536", "http", "localhost:3000", "3000-3010", "080", "+80", "-g", "30 00", "3000\n3001"} {
		if err := a.Forward([]string{"3000", bad}); err == nil {
			t.Errorf("forward %q was accepted", bad)
		}
		if err := a.Unforward([]string{bad}); err == nil {
			t.Errorf("unforward %q was accepted", bad)
		}
	}
	if err := a.Unforward(nil); err == nil {
		t.Error("unforward without a port must be a usage error")
	}
	if got := ForwardedPorts(a.S.ConfigDir, HomeKey(ProjectRoot(currentRoot(t), ExecGit))); len(got) != 0 {
		t.Errorf("a refused call stored %v", got)
	}
}

func currentRoot(t *testing.T) string {
	t.Helper()
	_, _, root, _, err := (&App{S: defaultSettings()}).allowScope(nil)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestForwardContainerArgs(t *testing.T) {
	in := ForwardInArgs("ocbox-p-1", "img", []int{3000, 8811})
	if !hasArgs(in, "--network", "container:ocbox-p-1") || !hasArgs(in, "img", "ports", "in", forwardMount, "3000", "8811") {
		t.Errorf("in: %v", in)
	}
	host := ForwardOutArgs("ocbox-p-1", "img", []int{3000}, false)
	if !hasArgs(host, "--network", "host") || !hasArgs(host, "img", "ports", "out", forwardMount, "127.0.0.1,::1", "3000") || slices.Contains(host, "--add-host") {
		t.Errorf("out with docker on the host: %v", host)
	}
	desktop := ForwardOutArgs("ocbox-p-1", "img", []int{3000}, true)
	if !hasArgs(desktop, "--network", "bridge") || !hasArgs(desktop, "--add-host", "host.docker.internal:host-gateway") ||
		!hasArgs(desktop, "img", "ports", "out", forwardMount, "host.docker.internal", "3000") {
		t.Errorf("out with Docker Desktop: %v", desktop)
	}
	for name, args := range map[string][]string{"in": in, "out": host, "out (desktop)": desktop} {
		for _, want := range [][]string{{"--cap-drop", "ALL"}, {"--read-only"}, {"--security-opt", "no-new-privileges"},
			{"--label", ForwardLabel + "=ocbox-p-1"}, {"-v", "ocbox-p-1-ports:" + forwardMount}} {
			if !hasArgs(args, want...) {
				t.Errorf("%s: missing %v in %v", name, want, args)
			}
		}
		// neither the gateway's key nor a session network
		for _, never := range []string{"--env-file", "-e", "--privileged", "--cap-add", "-p"} {
			if slices.Contains(args, never) {
				t.Errorf("%s: has %s: %v", name, never, args)
			}
		}
	}
}

func fastForwardWait(t *testing.T) {
	oldWait, oldPoll := forwardWait, forwardPoll
	forwardWait, forwardPoll = 2*time.Second, 5*time.Millisecond
	t.Cleanup(func() { forwardWait, forwardPoll = oldWait, oldPoll })
}

func TestStartForwards(t *testing.T) {
	fastForwardWait(t)
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-p-1", 0, "true\n").on("info", 0, "Docker Desktop\n")
	a, _ := f.app()
	stop := a.startForwards(context.Background(), f.d, "ocbox-p-1", []int{3000})
	deadline := time.Now().Add(5 * time.Second)
	for len(f.calls("run -d --name ocbox-p-1-ports-in")) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if problem := stop(); problem != "" {
		t.Errorf("problem = %q", problem)
	}
	vol := f.calls("volume create")
	if len(vol) != 1 || !hasArgs(vol[0].Args, "--opt", "type=tmpfs") || !hasArgs(vol[0].Args, "--label", ForwardLabel+"=ocbox-p-1") || vol[0].Args[len(vol[0].Args)-1] != "ocbox-p-1-ports" {
		t.Errorf("volume: %v", vol)
	}
	out := f.calls("run -d --name ocbox-p-1-ports-out")
	if len(out) != 1 || !hasArgs(out[0].Args, "ports", "out", forwardMount, "host.docker.internal", "3000") {
		t.Errorf("out: %v", out)
	}
	if in := f.calls("run -d --name ocbox-p-1-ports-in"); len(in) != 1 || !hasArgs(in[0].Args, "--network", "container:ocbox-p-1") {
		t.Errorf("in: %v", in)
	}
	if rm := f.calls("rm -f ocbox-p-1-ports-in ocbox-p-1-ports-out"); len(rm) != 1 {
		t.Errorf("the forwarders were not removed at the end: %v", f.calls("rm"))
	}
	if rm := f.calls("volume rm -f ocbox-p-1-ports"); len(rm) != 1 {
		t.Errorf("the volume was not removed at the end: %v", f.calls("volume rm"))
	}
}

func TestStartForwardsNoPortsNoDocker(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	if problem := a.startForwards(context.Background(), f.d, "ocbox-p-1", nil)(); problem != "" {
		t.Errorf("problem = %q", problem)
	}
	if len(f.calls("")) != 0 {
		t.Errorf("a project without host ports called docker: %v", f.calls(""))
	}
}

func TestStartForwardsReportsWhatFailed(t *testing.T) {
	fastForwardWait(t)
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-p-1", 0, "true\n").
		on("run -d --name ocbox-p-1-ports-out", 125, "docker: unknown command ports\n")
	a, _ := f.app()
	stop := a.startForwards(context.Background(), f.d, "ocbox-p-1", []int{3000})
	deadline := time.Now().Add(5 * time.Second)
	for len(f.calls("run -d")) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if problem := stop(); !strings.Contains(problem, "unknown command ports") {
		t.Errorf("problem = %q, want docker's message", problem)
	}
	if in := f.calls("run -d --name ocbox-p-1-ports-in"); len(in) != 0 {
		t.Errorf("the inner forwarder started without the outer one: %v", in)
	}
}

func TestStartForwardsSessionEndsBeforeItRuns(t *testing.T) {
	fastForwardWait(t)
	f := newFakeDocker(t) // the container never runs
	a, _ := f.app()
	stop := a.startForwards(context.Background(), f.d, "ocbox-p-1", []int{3000})
	time.Sleep(30 * time.Millisecond)
	if problem := stop(); problem != "" {
		t.Errorf("problem = %q, want none for a session that ended", problem)
	}
	if c := f.calls("run -d"); len(c) != 0 {
		t.Errorf("forwarders started without a session container: %v", c)
	}
}

func TestPruneForwards(t *testing.T) {
	f := newFakeDocker(t)
	f.on("ps -a --filter label="+ForwardLabel, 0, "ocbox-gone-1\nocbox-gone-1\nocbox-live-2\n").
		on("volume ls --filter label="+ForwardLabel, 0, "ocbox-gone-1\nocbox-vol-3\n").
		on("container inspect ocbox-gone-1", 1, "").
		on("container inspect ocbox-vol-3", 1, "")
	pruneForwards(f.d)
	var removed []string
	for _, c := range f.calls("rm -f") {
		removed = append(removed, c.String())
	}
	slices.Sort(removed)
	want := []string{"rm -f ocbox-gone-1-ports-in ocbox-gone-1-ports-out", "rm -f ocbox-vol-3-ports-in ocbox-vol-3-ports-out"}
	if !slices.Equal(removed, want) {
		t.Errorf("removed %v, want %v", removed, want)
	}
	if v := f.calls("volume rm -f"); len(v) != 2 {
		t.Errorf("volumes removed: %v", v)
	}
}

// The line about host ports asks for Enter once: when the list is new for
// the directory or has changed, not at every start.
func TestHostPortsLineWaitsOnce(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	a.startWarnings = []string{"host ports: 3000"}
	unseen, confirmed := a.unseenWarnings("k")
	if !unseen {
		t.Fatal("a new list of host ports does not wait for Enter")
	}
	confirmed()
	if unseen, _ := a.unseenWarnings("k"); unseen {
		t.Error("the same list waits again")
	}
	a.startWarnings = []string{"host ports: 3000, 8811"}
	if unseen, _ := a.unseenWarnings("k"); !unseen {
		t.Error("a changed list does not wait")
	}
}
