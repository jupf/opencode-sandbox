package oc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Tests of the docker-driving commands with the fake docker CLI
// (fakedocker_test.go).

func TestUpStartsProxyAndFetcher(t *testing.T) {
	f := newFakeDocker(t)
	f.on("network inspect ocbox-egress", 1, "")    // the egress network is missing
	f.on("network inspect ocbox-fetch-net", 1, "") // and the one between fetcher and its egress
	a, _ := f.app()
	os.WriteFile(filepath.Join(a.S.ConfigDir, "env"), []byte("OCBOX_LLM_API_KEY=llm\nOCBOX_SEARCH_API_KEY=search\n"), 0o600)
	if err := a.Up(); err != nil {
		t.Fatal(err)
	}
	c := f.calls("network create")
	if len(c) != 2 || !hasArgs(c[0].Args, "--label", "ocbox-sandbox=1", NetEgress) || hasArgs(c[0].Args, "--internal") {
		t.Fatalf("egress network: %v", c)
	}
	// the fetcher's network has no route out and no address on the host
	if !hasArgs(c[1].Args, "--internal") || !hasArgs(c[1].Args, "-o", "com.docker.network.bridge.inhibit_ipv4=true") ||
		!hasArgs(c[1].Args, "--ipv6=false") || c[1].Args[len(c[1].Args)-1] != NetFetch {
		t.Errorf("fetcher network: %v", c[1])
	}
	runs := f.calls("run -d")
	if len(runs) != 4 {
		t.Fatalf("want proxy, LLM gateway, fetcher egress and fetcher started, got %v", runs)
	}
	proxy, llm, egress, fetch := runs[0].Args, runs[1].Args, runs[2].Args, runs[3].Args
	// the fetcher: only the internal network, told where its egress is
	if !hasArgs(fetch, "--network", NetFetch) || hasArgs(fetch, "--network", NetEgress) ||
		!hasArgs(fetch, "-e", "OCBOX_FETCH_EGRESS="+FetchEgressAddr) || !hasArgs(fetch, "-e", "OCBOX_LLM_HOST=") {
		t.Errorf("fetcher must start on %s only: %v", NetFetch, fetch)
	}
	// the egress: the fetcher image with another program, no env file (no
	// search key), in the egress network and connected to the fetcher's
	if !hasArgs(egress, "--name", FetchEgressName) || !hasArgs(egress, "--network", NetEgress) ||
		!hasArgs(egress, "--cap-drop", "ALL") || !hasArgs(egress, "--read-only") || hasArgs(egress, "--env-file") ||
		!hasArgs(egress, fakeImageID(a.S.ImageFetch()), "python", "-I", "/app/egress.py") {
		t.Errorf("fetcher egress run: %v", egress)
	}
	if c := f.calls("network connect --alias " + FetchEgressName + " " + NetFetch + " " + FetchEgressName); len(c) != 1 {
		t.Errorf("fetcher egress must be connected to %s: %v", NetFetch, f.calls("network connect"))
	}
	for _, call := range f.calls("network connect") {
		if call.Args[len(call.Args)-1] == FetchEgressName && !hasArgs(call.Args, NetFetch) {
			t.Errorf("the fetcher egress belongs in no session network: %v", call)
		}
	}
	allowDir := filepath.Join(a.S.ConfigDir, "allowlist.d")
	for _, want := range [][]string{
		{"--name", ProxyName}, {"--network", NetEgress}, {"--cap-drop", "ALL"},
		{"-v", allowDir + ":/etc/squid/allowlist.user.d:ro"},
		{"-v", sessionDir(a.S.DataDir) + ":/etc/squid/sessions:ro"},
	} {
		if !hasArgs(proxy, want...) {
			t.Errorf("proxy run lacks %v: %v", want, proxy)
		}
	}
	if proxy[len(proxy)-1] != fakeImageID(a.S.ImageProxy()) {
		t.Errorf("proxy image: %v", proxy)
	}
	fetchEnv := filepath.Join(a.S.DataDir, "run", "fetch.env")
	for _, want := range [][]string{{"--name", FetchName}, {"--read-only"}, {"--env-file", fetchEnv}} {
		if !hasArgs(fetch, want...) {
			t.Errorf("fetcher run lacks %v: %v", want, fetch)
		}
	}
	llmEnv := filepath.Join(a.S.DataDir, "run", "llm.env")
	for _, want := range [][]string{{"--name", LLMName}, {"--network", NetEgress}, {"--cap-drop", "ALL"}, {"--read-only"}, {"--env-file", llmEnv}} {
		if !hasArgs(llm, want...) {
			t.Errorf("LLM gateway run lacks %v: %v", want, llm)
		}
	}
	if llm[len(llm)-1] != fakeImageID(a.S.ImageLLM()) {
		t.Errorf("LLM gateway image: %v", llm)
	}
	// the search key only reaches the fetcher, the LLM key only the LLM
	// gateway
	if data, _ := os.ReadFile(fetchEnv); string(data) != "OCBOX_SEARCH_API_KEY=search\n" {
		t.Errorf("fetch.env = %q", data)
	}
	if data, _ := os.ReadFile(llmEnv); string(data) != "OCBOX_LLM_API_KEY=llm\n" {
		t.Errorf("llm.env = %q", data)
	}
	// no token in the env file all sessions share: each gets its own
	if data, _ := os.ReadFile(filepath.Join(a.S.DataDir, "run", "sandbox.env")); string(data) != "" {
		t.Errorf("sandbox.env = %q", data)
	}
	if fi, err := os.Stat(llmEnv); err != nil || (fi.Mode().Perm()&0o077 != 0 && !pathsFoldCase) {
		t.Errorf("%s: %v, %v", llmEnv, fi, err)
	}
	// the gateway reads the tokens of the sessions, as the user who owns them
	if !hasArgs(llm, "-v", llmSessionDir(a.S.DataDir)+":"+LLMSessionsMount+":ro") || (len(UserArgs()) > 0 && !hasArgs(llm, UserArgs()...)) {
		t.Errorf("LLM gateway run: %v", llm)
	}
	// ... and keeps its counts where a new container finds them
	if fi, err := os.Stat(llmCountDir(a.S.DataDir)); !hasArgs(llm, "-v", llmCountDir(a.S.DataDir)+":"+LLMCountsMount) || err != nil || (fi.Mode().Perm()&0o077 != 0 && !pathsFoldCase) {
		t.Errorf("no directory for the counts: %v, %v", err, llm)
	}
	if fi, err := os.Stat(fetchEnv); err == nil && fi.Mode().Perm()&0o077 != 0 && !pathsFoldCase {
		t.Errorf("fetch.env mode %v", fi.Mode())
	}
}

func TestUpKeepsRunningInfra(t *testing.T) {
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}}", 0, "true\n")
	a, _ := f.app()
	a.S.Fetch = false
	f.infraRuns(a)
	if err := a.Up(); err != nil {
		t.Fatal(err)
	}
	if c := f.calls("run"); len(c) != 0 {
		t.Errorf("started although running: %v", c)
	}
	if c := f.calls("network create"); len(c) != 0 {
		t.Errorf("network created although it exists: %v", c)
	}
}

// A container that Docker started again on its own (after a crash) can have
// another address in the network of a running session. Every start writes
// the addresses of the running sessions again, also when ocbox itself
// started nothing, and the proxy loads them.
func TestUpRefreshesSessionAddresses(t *testing.T) {
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}}", 0, "true\n").
		on("network ls --filter label="+SessionNetLabel, 0, "ocbox-app-1-net ocbox-app-1\n").
		on("network inspect -f {{range .Containers}}", 0, "ocbox-proxy 172.31.0.7/16\nocbox-fetch 172.31.0.3/16\nocbox-llm 172.31.0.4/16\n")
	a, out := f.app()
	file := filepath.Join(sessionDir(a.S.DataDir), "ocbox-app-1.txt")
	f.infraRuns(a)
	writeFile(t, file, "172.31.0.0/16 app-123 172.31.0.2,172.31.0.3,172.31.0.4\n")
	if err := a.Up(); err != nil {
		t.Fatal(err)
	}
	if c := f.calls("run"); len(c) != 0 {
		t.Fatalf("a container was started: %v", c)
	}
	if data, _ := os.ReadFile(file); !strings.Contains(string(data), "172.31.0.7") || strings.Contains(string(data), "172.31.0.2") ||
		!strings.HasPrefix(string(data), "172.31.0.0/16 app-123 ") {
		t.Errorf("session file = %q\n%s", data, out)
	}
	if c := f.calls("exec ocbox-proxy reload-allowlist"); len(c) != 1 {
		t.Errorf("the proxy did not load the new address: %v", c)
	}
	// nothing changed at the next start: nothing loaded again
	f.reset()
	if err := a.Up(); err != nil {
		t.Fatal(err)
	}
	if c := f.calls("exec ocbox-proxy reload-allowlist"); len(c) != 0 {
		t.Errorf("proxy reloaded although nothing changed: %v", c)
	}
}

func TestUpReportsDockerOutput(t *testing.T) {
	f := newFakeDocker(t)
	f.on("run -d", 125, "docker: Error response from daemon: Conflict.\n")
	a, _ := f.app()
	err := a.Up()
	if err == nil || !strings.Contains(err.Error(), "Conflict") {
		t.Errorf("error = %v", err)
	}
}

func TestDown(t *testing.T) {
	f := newFakeDocker(t)
	a, out := f.app()
	if err := a.Down(); err != nil {
		t.Fatal(err)
	}
	if c := f.calls("rm -f"); len(c) != 1 || c[0].String() != "rm -f ocbox-proxy ocbox-fetch ocbox-llm ocbox-fetch-egress" {
		t.Errorf("calls %v", c)
	}
	if !strings.Contains(out.String(), "stopped") {
		t.Errorf("out %q", out)
	}
}

// Proxy and fetcher restart by themselves when their image or settings
// changed, but not under a running session.
func TestInfraRestartsWhenConfigChanged(t *testing.T) {
	want := func(a *App, f *fakeDocker) string {
		f.reset()
		if err := a.startInfra(f.d, "ocbox-x", "img", "cfg", "--flag"); err != nil {
			t.Fatal(err)
		}
		c := f.calls("run -d")
		if len(c) != 1 {
			t.Fatalf("not started: %v", f.calls(""))
		}
		for i, arg := range c[0].Args {
			if arg == "--label" && strings.HasPrefix(c[0].Args[i+1], infraConfigLabel+"=") {
				return strings.TrimPrefix(c[0].Args[i+1], infraConfigLabel+"=")
			}
		}
		t.Fatal("no config label")
		return ""
	}
	f := newFakeDocker(t)
	a, _ := f.app()
	f.setImageID(a, "img", "sha256:1", true)
	hash := want(a, f)

	// same config: stays
	f = newFakeDocker(t).on("inspect -f {{.State.Running}}", 0, "true\n").on(infraInspect, 0, hash+" sha256:1\n")
	a, _ = f.app()
	f.setImageID(a, "img", "sha256:1", true)
	if err := a.startInfra(f.d, "ocbox-x", "img", "cfg", "--flag"); err != nil || len(f.calls("rm")) != 0 {
		t.Errorf("unchanged container was replaced: %v %v", err, f.calls(""))
	}
	// other settings, no session: replaced
	a, out := f.app()
	a.recordImage("img", "sha256:1", fromBuild)
	if err := a.startInfra(f.d, "ocbox-x", "img", "other", "--flag"); err != nil || len(f.calls("run -d")) != 1 ||
		!strings.Contains(out.String(), "restarting ocbox-x") {
		t.Errorf("changed settings: %v %v %q", err, f.calls(""), out.String())
	}
	// a new image under a running session: stays, and Up would say so
	f = newFakeDocker(t).on("inspect -f {{.State.Running}}", 0, "true\n").on(infraInspect, 0, hash+" sha256:1\n").on("ps -q", 0, "abc\n")
	a, _ = f.app()
	a.recordImage("img", "sha256:1", fromBuild)
	f.setImageID(a, "img", "sha256:2", true)
	if err := a.startInfra(f.d, "ocbox-x", "img", "cfg", "--flag"); err != nil || len(f.calls("rm")) != 0 || len(a.infraStale) != 1 {
		t.Errorf("restarted under a session: %v %v stale=%v", err, f.calls(""), a.infraStale)
	}
}

// A container with the right name and label, but from an image that is not
// one of ocbox, gets no new session: replaced, or refused under a session.
func TestForeignInfraContainer(t *testing.T) {
	for _, session := range []string{"", "abc\n"} {
		f := newFakeDocker(t).on("inspect -f {{.State.Running}}", 0, "true\n").on("ps -q", 0, session)
		a, out := f.app()
		a.S.Fetch = false
		f.infraRuns(a)
		// the label ocbox expects, another image
		f.rules[0].Out = strings.Fields(f.rules[0].Out)[0] + " sha256:foreign\n"
		f.save()
		err := a.Up()
		if session == "" {
			if err != nil || len(f.calls("run -d --name ocbox-proxy")) != 1 || len(f.calls("run -d")) != 1 || !strings.Contains(out.String(), "restarting ocbox-proxy") {
				t.Errorf("not replaced: %v %v\n%s", err, f.calls("run"), out)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "container runs an image that ocbox does not know: ocbox-proxy") || len(f.calls("run")) != 0 {
			t.Errorf("used under a session: %v %v", err, f.calls("run"))
		}
	}
}

func TestRestartStaleInfra(t *testing.T) {
	// the proxy runs an older image: restarted when no session runs
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").
		on("inspect -f {{.Image}} ocbox-proxy", 0, "sha256:old\n")
	a, out := f.app()
	a.restartStaleInfra(f.d)
	if len(f.calls("rm -f ocbox-proxy ocbox-fetch ocbox-llm ocbox-fetch-egress")) != 1 || !strings.Contains(out.String(), "restarted with the new images") {
		t.Errorf("calls %v, out %q", f.calls("rm"), out.String())
	}
	// with a session running it only says so
	f = newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").
		on("inspect -f {{.Image}} ocbox-proxy", 0, "sha256:old\n").
		on("ps -q --filter label=ocbox-sandbox-session=1", 0, "abc123\n")
	a, out = f.app()
	a.restartStaleInfra(f.d)
	if len(f.calls("rm -f")) != 0 || !strings.Contains(out.String(), "sessions are running") {
		t.Errorf("calls %v, out %q", f.calls("rm"), out.String())
	}
}

// OCBOX_FETCH_SEARCH_RESULTS=0 reaches the fetcher as APPROVE_SEARCH_RESULTS=0;
// by default the fetcher keeps its own default.
func TestFetchSearchResultsSwitch(t *testing.T) {
	for _, off := range []bool{false, true} {
		f := newFakeDocker(t)
		a, _ := f.app()
		a.S.FetchSearchResults = !off
		if err := a.Up(); err != nil {
			t.Fatal(err)
		}
		var run string
		for _, c := range f.calls("run -d --name " + FetchName) {
			run = c.String()
		}
		if run == "" {
			t.Fatal("fetcher not started")
		}
		if got := strings.Contains(run, "-e APPROVE_SEARCH_RESULTS=0"); got != off {
			t.Errorf("off=%v: %s", off, run)
		}
	}
	s := defaultSettings()
	if !s.FetchSearchResults {
		t.Error("default must be on")
	}
	settingKeys["OCBOX_FETCH_SEARCH_RESULTS"](s, "0")
	if s.FetchSearchResults {
		t.Error("0 does not switch it off")
	}
}
