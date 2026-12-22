package oc

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDoctor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the temp dir is below %LOCALAPPDATA%")
	}
	run := func(code int) (*fakeDocker, error) {
		f := newFakeDocker(t)
		f.on("network inspect -f {{range .IPAM.Config}}", 0, "172.30.0.0/16 172.30.0.1 \n").
			on("inspect -f {{.State.Running}}", 0, "true\n").
			on("run --rm", code, "")
		a, _ := f.app()
		a.S.Fetch = false
		t.Chdir(t.TempDir())
		return f, a.Doctor()
	}
	f, err := run(0)
	if err != nil {
		t.Fatalf("doctor: %v", err)
	}
	runs := f.calls("run --rm")
	if len(runs) != 1 {
		t.Fatalf("runs = %v", f.calls(""))
	}
	// the doctor container has the limits of a session and gets the
	// addresses at which the host could answer
	for _, want := range [][]string{{"--cap-drop", "ALL"}, {"--security-opt", "no-new-privileges"}, {"--read-only"},
		{"-e", "OCBOX_PROBE_ADDRS=172.30.0.1"}} {
		if !hasArgs(runs[0].Args, want...) {
			t.Errorf("docker run lacks %v:\n%v", want, runs[0].Args)
		}
	}
	// a check in the container failed (exit code of the script): doctor fails
	if _, err := run(1); err == nil {
		t.Error("doctor reported success although a check failed")
	}
}

func TestDoctorEndsWithAVerdict(t *testing.T) {
	f := newFakeDocker(t).on("run --rm", 0, "LLM server:   https://llm BLOCKED by the proxy (!) – allow it\n")
	a, out := f.app()
	writeFile(t, filepath.Join(a.S.ConfigDir, "env"), "OCBOX_LLM_API_KEY=sk-1\n")
	if err := a.Doctor(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "ocbox: problems found (") || strings.Contains(out.String(), "all good") {
		t.Errorf("doctor:\n%s", out)
	}
	const fetchNets = "inspect -f {{range $k, $v := .NetworkSettings.Networks}}{{println $k}}{{end}} " + FetchName
	f = newFakeDocker(t).on("exec "+FetchName+" sh", 0, "").
		on("inspect -f {{.State.Running}} "+FetchEgressName, 0, "true\n").
		on(fetchNets, 0, NetFetch+"\nocbox-app-1-net\n").on("network inspect -f {{.Internal}}", 0, "true\n")
	doctorTLSGood(f)
	a, out = f.app()
	a.S.DialogPosition = false
	writeFile(t, filepath.Join(a.S.ConfigDir, "env"), "OCBOX_LLM_API_KEY=sk-1\nOCBOX_SEARCH_API_KEY=k\n")
	if err := a.Doctor(); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out.String(), "ocbox: all good\n  do: cd <project> && ocbox\n") ||
		!strings.Contains(out.String(), "the fetcher has no route out") {
		t.Errorf("doctor:\n%s", out)
	}
	// a fetcher in a network with a route out reaches private addresses
	// without its egress: that is a problem, not a note
	f = newFakeDocker(t).on("exec "+FetchName+" sh", 0, "").
		on(fetchNets, 0, NetEgress+"\n"+NetFetch+"\n").
		on("network inspect -f {{.Internal}} "+NetEgress, 0, "false\n").on("network inspect -f {{.Internal}}", 0, "true\n")
	doctorTLSGood(f)
	a, out = f.app()
	a.S.DialogPosition = false
	writeFile(t, filepath.Join(a.S.ConfigDir, "env"), "OCBOX_LLM_API_KEY=sk-1\nOCBOX_SEARCH_API_KEY=k\n")
	if err := a.Doctor(); err == nil || !strings.Contains(err.Error(), "a check of the isolation failed") {
		t.Errorf("doctor must fail for a fetcher with a route out, got %v", err)
	}
	if !strings.Contains(out.String(), "the fetcher is in the network "+NetEgress+", which HAS A ROUTE OUT (bad!") ||
		strings.Contains(out.String(), "all good") {
		t.Errorf("doctor:\n%s", out)
	}
}

// The doctor container has a read-only root file system, and OpenCode
// creates its data directory even for --version: it needs a writable home.
func TestDoctorScriptGivesOpenCodeAWritableHome(t *testing.T) {
	if !strings.Contains(doctorScript, "HOME=/tmp/home") || !strings.Contains(doctorScript, "XDG_DATA_HOME=/tmp/home/data") {
		t.Error("opencode --version in the doctor script needs a home under /tmp")
	}
}

func TestFetchEgressState(t *testing.T) {
	const nets = "inspect -f {{range $k, $v := .NetworkSettings.Networks}}{{println $k}}{{end}} " + FetchName
	for _, c := range []struct {
		nets, egressInternal string
		running              string
		want                 string
		routeOut             bool
	}{
		{NetFetch + "\n", "true\n", "true\n", "ok (", false},
		{NetFetch + "\n" + NetEgress + "\n", "false\n", "true\n", "HAS A ROUTE OUT", true},
		{NetFetch + "\n", "true\n", "false\n", "not running or not connected (!)", false},
		{"", "true\n", "true\n", "not checked (!)", false},
	} {
		f := newFakeDocker(t).on(nets, 0, c.nets).
			on("network inspect -f {{.Internal}} "+NetEgress, 0, c.egressInternal).
			on("network inspect -f {{.Internal}}", 0, "true\n").
			on("inspect -f {{.State.Running}} "+FetchEgressName, 0, c.running)
		state, routeOut := fetchEgressState(f.d)
		if !strings.Contains(state, c.want) || routeOut != c.routeOut {
			t.Errorf("%q: %q, route out %v", c.nets, state, routeOut)
		}
	}
}
