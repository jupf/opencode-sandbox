package oc

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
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
	if problem, _ := stop(); problem != "" {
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
	if problem, _ := a.startForwards(context.Background(), f.d, "ocbox-p-1", nil)(); problem != "" {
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
	if problem, _ := stop(); !strings.Contains(problem, "unknown command ports") {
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
	if problem, _ := stop(); problem != "" {
		t.Errorf("problem = %q, want none for a session that ended", problem)
	}
	if c := f.calls("run -d"); len(c) != 0 {
		t.Errorf("forwarders started without a session container: %v", c)
	}
}

func TestPruneForwards(t *testing.T) {
	f := newFakeDocker(t)
	f.on("ps -a --filter label="+ForwardLabel, 0, "ocbox-gone-1-ports-in ocbox-gone-1\nocbox-gone-1-ports-out ocbox-gone-1\nocbox-live-2-ports-in ocbox-live-2\n").
		on("volume ls --filter label="+ForwardLabel, 0, "ocbox-gone-1-ports ocbox-gone-1\nocbox-vol-3-ports ocbox-vol-3\nocbox-live-2-ports ocbox-live-2\n").
		on("container inspect ocbox-gone-1", 1, "").
		on("container inspect ocbox-vol-3", 1, "")
	pruneForwards(f.d)
	if rm := f.calls("rm -f"); len(rm) != 1 || rm[0].String() != "rm -f ocbox-gone-1-ports-in ocbox-gone-1-ports-out" {
		t.Errorf("containers removed: %v", rm)
	}
	if v := f.calls("volume rm -f"); len(v) != 1 || v[0].String() != "volume rm -f ocbox-gone-1-ports ocbox-vol-3-ports" {
		t.Errorf("volumes removed: %v", v)
	}
}

// The label can come from anywhere (an image carries it into its
// container): only what has the name of a session's forwarder goes.
func TestPruneForwardsLeavesWhatOnlyCarriesTheLabel(t *testing.T) {
	f := newFakeDocker(t)
	// a session of a project image with the label, a foreign container and
	// volume with names the label would build, a value that is no session
	f.on("ps -a --filter label="+ForwardLabel, 0, "ocbox-p-7 myapp\nmyapp-ports-in myapp\nocbox-p-8 ocbox-db\n-ports-in -f\n").
		on("volume ls --filter label="+ForwardLabel, 0, "myapp-ports myapp\nother ocbox-db\n").
		on("container inspect myapp", 1, "").
		on("container inspect ocbox-db", 1, "")
	pruneForwards(f.d)
	if rm := append(f.calls("rm -f"), f.calls("volume rm")...); len(rm) != 0 {
		t.Errorf("removed on the word of a label: %v", rm)
	}
}

// A line break in the project path must not become a line of the list.
func TestForwardPathWithLineBreak(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no line breaks in Windows paths")
	}
	f := newFakeDocker(t)
	a, _ := f.app()
	dir := filepath.Join(t.TempDir(), "demo\n2375\n")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if err := a.Forward([]string{"3000"}); err != nil {
		t.Fatal(err)
	}
	cwd, _ := os.Getwd()
	if got := ForwardedPorts(a.S.ConfigDir, HomeKey(ProjectRoot(cwd, ExecGit))); !slices.Equal(got, []int{3000}) {
		t.Errorf("ports = %v, want only 3000", got)
	}
}

// A port that is taken in the sandbox: the forwarder runs with the others
// and the session says which one is missing.
func TestStartForwardsReportsSkippedPorts(t *testing.T) {
	fastForwardWait(t)
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}}", 0, "true\n").
		on("logs ocbox-p-1-ports-in", 0, "2026/01/01 10:00:00 ports in: skipped 3000: in use in the sandbox\n2026/01/01 10:00:00 ports in: localhost [3000 8811]\n")
	a, _ := f.app()
	stop := a.startForwards(context.Background(), f.d, "ocbox-p-1", []int{3000, 8811})
	deadline := time.Now().Add(5 * time.Second)
	for len(f.calls("logs")) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if problem, _ := stop(); problem != "3000: in use in the sandbox" {
		t.Errorf("problem = %q", problem)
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

// At the end of the session the outer forwarder is stopped and says what
// went through each port.
func TestForwardUsage(t *testing.T) {
	f := newFakeDocker(t)
	f.on("logs ocbox-p-1-ports-out", 0, "2026/01/01 10:00:00 ports out: [3000 8811 9000] on 127.0.0.1,::1\n"+
		"2026/01/01 10:05:00 ports out: total 3000 41 2300000 812\n"+
		"2026/01/01 10:05:00 ports out: total 8811 0 0 0\n"+
		"2026/01/01 10:05:00 ports out: total 9000 1 12345 1500000000\n"+
		"2026/01/01 10:05:00 ports out: total x\n")
	got := forwardUsage(f.d, "ocbox-p-1")
	want := "3000 (41 connections, 2.3 MB sent, 812 B received), 8811 (not used), 9000 (1 connection, 12 kB sent, 1.5 GB received)"
	if got != want {
		t.Errorf("usage = %q\nwant    %q", got, want)
	}
	if stop := f.calls("stop -t 2 ocbox-p-1-ports-out"); len(stop) != 1 {
		t.Errorf("the outer forwarder was not stopped before its log was read: %v", f.calls(""))
	}
	// no forwarder: nothing to say, and no log is read
	f2 := newFakeDocker(t)
	f2.on("stop", 1, "No such container")
	if got := forwardUsage(f2.d, "ocbox-p-1"); got != "" || len(f2.calls("logs")) != 0 {
		t.Errorf("usage without a forwarder = %q, logs read: %v", got, f2.calls("logs"))
	}
}
