package oc

import (
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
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
		!hasArgs(egress, a.S.ImageFetch(), "python", "-I", "/app/egress.py") {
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
	if proxy[len(proxy)-1] != a.S.ImageProxy() {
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
	if llm[len(llm)-1] != a.S.ImageLLM() {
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

func TestSessionNetwork(t *testing.T) {
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n") // fetcher not running
	net, err := createSessionNet(f.d, netip.Prefix{}, "ocbox-app-1")
	if err != nil || net != "ocbox-app-1-net" {
		t.Fatalf("net %q %v", net, err)
	}
	if c := f.calls("network create"); len(c) != 1 || !hasArgs(c[0].Args, "--internal") ||
		!hasArgs(c[0].Args, "-o", "com.docker.network.bridge.inhibit_ipv4=true") {
		t.Errorf("create: %v", c)
	}
	conn := f.calls("network connect")
	if len(conn) != 1 || conn[0].String() != "network connect --alias ocbox-proxy ocbox-app-1-net ocbox-proxy" {
		t.Errorf("connect: %v", conn)
	}
	f.reset()
	removeSessionNet(f.d, net)
	if c := f.calls(""); len(c) != 4 || c[3].String() != "network rm ocbox-app-1-net" {
		t.Errorf("remove: %v", c)
	}
}

func TestSessionNetworkConnectFails(t *testing.T) {
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}}", 0, "true\n").on("network connect", 1, "Error: endpoint exists\n")
	if _, err := createSessionNet(f.d, netip.Prefix{}, "ocbox-app-1"); err == nil || !strings.Contains(err.Error(), "endpoint exists") {
		t.Fatalf("error = %v", err)
	}
	if c := f.calls("network rm ocbox-app-1-net"); len(c) != 1 {
		t.Error("the half-made network must be removed")
	}
}

func TestPruneSessionNets(t *testing.T) {
	f := newFakeDocker(t)
	old := strconv.FormatInt(time.Now().Add(-time.Hour).Unix(), 10)
	young := strconv.FormatInt(time.Now().Unix(), 10)
	f.on("network ls", 0, "ocbox-gone-1-net ocbox-gone-1\nocbox-new-2-net ocbox-new-2\nocbox-live-3-net ocbox-live-3\n").
		on("container inspect ocbox-gone-1", 1, "").
		on("container inspect ocbox-new-2", 1, "").
		on("network inspect -f {{.Created.Unix}} ocbox-gone-1-net", 0, old+"\n").
		on("network inspect -f {{.Created.Unix}} ocbox-new-2-net", 0, young+"\n")
	pruneSessionNets(f.d)
	if c := f.calls("network rm"); len(c) != 1 || c[0].String() != "network rm ocbox-gone-1-net" {
		t.Errorf("removed %v (want only the old network of a gone session)", c)
	}
}

func TestPruneSessionFiles(t *testing.T) {
	f := newFakeDocker(t)
	f.on("container inspect ocbox-gone-1", 1, "").on("container inspect ocbox-new-2", 1, "")
	data := t.TempDir()
	dir := sessionDir(data)
	os.MkdirAll(dir, 0o755)
	for _, n := range []string{"ocbox-gone-1", "ocbox-new-2", "ocbox-live-3"} {
		os.WriteFile(filepath.Join(dir, n+".txt"), []byte(SessionEntry("172.30.0.0/16", "k", nil)), 0o644)
	}
	hourAgo := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(dir, "ocbox-gone-1.txt"), hourAgo, hourAgo)
	os.Chtimes(filepath.Join(dir, "ocbox-live-3.txt"), hourAgo, hourAgo)
	pruneSessionFiles(f.d, data)
	for n, want := range map[string]bool{"ocbox-gone-1": false, "ocbox-new-2": true, "ocbox-live-3": true} {
		if got := fileExists(filepath.Join(dir, n+".txt")); got != want {
			t.Errorf("%s kept = %v, want %v", n, got, want)
		}
	}
}

func TestRegisterSession(t *testing.T) {
	f := newFakeDocker(t)
	f.on("network inspect -f {{range .IPAM.Config}}", 0, "fd00::/64 172.31.0.0/16 \n")
	a, _ := f.app()
	file := filepath.Join(sessionDir(a.S.DataDir), "ocbox-app-1.txt")

	// nothing runs next to the session and the project has no list of its
	// own: nothing for the proxy to reload
	unregister, err := a.registerSession(f.d, "ocbox-app-1", "ocbox-app-1-net", "app-123")
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(file); string(data) != "172.31.0.0/16 app-123\n" {
		t.Errorf("session file = %q", data)
	}
	unregister()
	if fileExists(file) || len(f.calls("exec ocbox-proxy reload-allowlist")) != 0 {
		t.Error("no reload without a project list, file removed at the end")
	}

	// with a project list the proxy learns the session at start and end
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").
		on("network inspect -f {{range .Containers}}", 0, "ocbox-proxy 172.31.0.2/16\n")
	addProjectHosts(a.S.ConfigDir, "app-123", "/p/app", []string{"docs.app.dev"}, time.Now())
	unregister, err = a.registerSession(f.d, "ocbox-app-1", "ocbox-app-1-net", "app-123")
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(file); string(data) != "172.31.0.0/16 app-123 172.31.0.2\n" {
		t.Errorf("session file = %q", data)
	}
	unregister()
	if n := len(f.calls("exec ocbox-proxy reload-allowlist")); n != 2 {
		t.Errorf("reloads = %d, want 2", n)
	}
}

// The proxy is told which addresses in a session network are not the
// sandbox: those of proxy, fetcher and LLM gateway. One of them that runs
// and has no address there stops the session.
func TestSessionNamesInfraAddresses(t *testing.T) {
	f := newFakeDocker(t)
	f.on("network inspect -f {{range .IPAM.Config}}", 0, "172.31.0.0/16 \n").
		on("network inspect -f {{range .Containers}}", 0, "ocbox-llm 172.31.0.4/16\nocbox-app-1 172.31.0.5/16\nocbox-fetch 172.31.0.3/16\nocbox-proxy 172.31.0.2/16\nother bad\n").
		on("inspect -f {{.State.Running}}", 0, "true\n")
	a, _ := f.app()
	unregister, err := a.registerSession(f.d, "ocbox-app-1", "ocbox-app-1-net", "app-123")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sessionDir(a.S.DataDir), "ocbox-app-1.txt")
	// not the sandbox itself, and in the order proxy, fetcher, gateway
	if data, _ := os.ReadFile(file); string(data) != "172.31.0.0/16 app-123 172.31.0.2,172.31.0.3,172.31.0.4\n" {
		t.Errorf("session file = %q", data)
	}
	// the proxy loads them, also for a project without a list of its own
	if n := len(f.calls("exec ocbox-proxy reload-allowlist")); n != 1 {
		t.Errorf("reloads = %d, want 1", n)
	}
	unregister()

	f = newFakeDocker(t)
	f.on("network inspect -f {{range .IPAM.Config}}", 0, "172.31.0.0/16 \n").
		on("network inspect -f {{range .Containers}}", 0, "ocbox-proxy 172.31.0.2/16\n").
		on("inspect -f {{.State.Running}}", 0, "true\n")
	a, _ = f.app()
	if _, err := a.registerSession(f.d, "ocbox-app-1", "ocbox-app-1-net", "app-123"); err == nil || !strings.Contains(err.Error(), "container has no address in its network\n  ocbox-fetch in ") {
		t.Errorf("want a refusal, got %v", err)
	}
	if fileExists(filepath.Join(sessionDir(a.S.DataDir), "ocbox-app-1.txt")) {
		t.Error("a session file without the addresses was written")
	}
}

// After a restart the containers have new addresses in the networks of the
// sessions that kept running.
func TestRefreshSessionInfra(t *testing.T) {
	f := newFakeDocker(t)
	f.on("network ls", 0, "ocbox-app-1-net ocbox-app-1\nocbox-gone-2-net ocbox-gone-2\n").
		on("network inspect -f {{range .Containers}}", 0, "ocbox-proxy 172.31.0.7/16\n")
	a, _ := f.app()
	file := filepath.Join(sessionDir(a.S.DataDir), "ocbox-app-1.txt")
	writeFile(t, file, "172.31.0.0/16 app-123 172.31.0.2,172.31.0.3\n")
	a.refreshSessionInfra(f.d)
	if data, _ := os.ReadFile(file); string(data) != "172.31.0.0/16 app-123 172.31.0.7\n" {
		t.Errorf("session file = %q", data)
	}
	a.refreshSessionInfra(f.d) // nothing changed: nothing written, nothing loaded
	if fileExists(filepath.Join(sessionDir(a.S.DataDir), "ocbox-gone-2.txt")) {
		t.Error("an entry was made up for a session without one")
	}
}

// Every session gets a token of its own for the LLM gateway, bound to its
// network, and it is gone when the session ends.
func TestLLMSession(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	tokenFile, done, err := a.llmSession("ocbox-app-1", "172.31.0.0/16", LLMLimits{})
	if err != nil {
		t.Fatal(err)
	}
	env, _ := os.ReadFile(tokenFile)
	token, ok := strings.CutPrefix(strings.TrimSpace(string(env)), "OCBOX_LLM_API_KEY=")
	if !ok || !strings.HasPrefix(token, "ocbox-") || len(token) != 70 {
		t.Fatalf("token file %q", env)
	}
	session := filepath.Join(llmSessionDir(a.S.DataDir), "ocbox-app-1.txt")
	if data, _ := os.ReadFile(session); string(data) != token+" 172.31.0.0/16\n" {
		t.Errorf("session file of the gateway = %q", data)
	}
	for _, p := range []string{tokenFile, session} {
		if fi, err := os.Stat(p); err != nil || (fi.Mode().Perm()&0o077 != 0 && !pathsFoldCase) {
			t.Errorf("%s: %v, %v", p, fi, err)
		}
	}
	_, done2, err := a.llmSession("ocbox-app-2", "172.32.0.0/16", LLMLimits{})
	if err != nil {
		t.Fatal(err)
	}
	other, _ := os.ReadFile(filepath.Join(llmSessionDir(a.S.DataDir), "ocbox-app-2.txt"))
	if strings.HasPrefix(string(other), token) {
		t.Error("two sessions share a token")
	}
	count := filepath.Join(llmCountDir(a.S.DataDir), "ocbox-app-1.txt") // written by the gateway
	writeFile(t, count, "0123456789abcdef 7\n")
	done()
	done2()
	if fileExists(tokenFile) || fileExists(session) || fileExists(count) {
		t.Error("the token outlived the session")
	}
	// no network to bind it to: no token
	if _, _, err := a.llmSession("ocbox-app-3", "", LLMLimits{}); err == nil {
		t.Error("a token without a network")
	}

	// tokens of sessions that are gone are removed, young ones stay
	f.on("container inspect ocbox-gone-1", 1, "").on("container inspect ocbox-new-2", 1, "")
	for _, n := range []string{"ocbox-gone-1", "ocbox-new-2", "ocbox-live-3"} {
		if _, _, err := a.llmSession(n, "172.33.0.0/16", LLMLimits{}); err != nil {
			t.Fatal(err)
		}
	}
	hourAgo := time.Now().Add(-time.Hour)
	for _, n := range []string{"ocbox-gone-1", "ocbox-live-3"} {
		os.Chtimes(filepath.Join(llmSessionDir(a.S.DataDir), n+".txt"), hourAgo, hourAgo)
		os.Chtimes(filepath.Join(llmTokenDir(a.S.DataDir), n+".env"), hourAgo, hourAgo)
		writeFile(t, filepath.Join(llmCountDir(a.S.DataDir), n+".txt"), "0123456789abcdef 7\n")
		os.Chtimes(filepath.Join(llmCountDir(a.S.DataDir), n+".txt"), hourAgo, hourAgo)
	}
	pruneLLMSessions(f.d, a.S.DataDir)
	for n, want := range map[string]bool{"ocbox-gone-1": false, "ocbox-new-2": true, "ocbox-live-3": true} {
		if got := fileExists(filepath.Join(llmSessionDir(a.S.DataDir), n+".txt")); got != want {
			t.Errorf("%s kept = %v, want %v", n, got, want)
		}
		if got := fileExists(filepath.Join(llmTokenDir(a.S.DataDir), n+".env")); got != want {
			t.Errorf("token of %s kept = %v, want %v", n, got, want)
		}
		if got := fileExists(filepath.Join(llmCountDir(a.S.DataDir), n+".txt")); n != "ocbox-new-2" && got != want {
			t.Errorf("count of %s kept = %v, want %v", n, got, want)
		}
	}
}

func TestRegisterSessionWithoutIPv4(t *testing.T) {
	f := newFakeDocker(t)
	f.on("network inspect", 0, "fd00::/64 \n")
	a, _ := f.app()
	if _, err := a.registerSession(f.d, "ocbox-app-1", "ocbox-app-1-net", "k"); err == nil {
		t.Error("a network without IPv4 subnet cannot be registered")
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

func TestProjectForIP(t *testing.T) {
	f := newFakeDocker(t)
	f.on("network ls", 0, "ocbox-a-1-net ocbox-a-1\nocbox-b-2-net ocbox-b-2\n").
		on("network inspect ocbox-a-1-net", 0, "ocbox-a-1 172.20.0.2/16 \nocbox-proxy 172.20.0.3/16 \n").
		on("network inspect ocbox-b-2-net", 0, "ocbox-b-2 172.21.0.2/16 fd00::2/64\nocbox-fetch 172.21.0.4/16 \n").
		on(`inspect -f {{index .Config.Labels "ocbox-sandbox-project"}} ocbox-a-1`, 0, "/home/u/shop\n").
		on("inspect -f", 0, "<no value>\n")
	for ip, want := range map[string]string{
		"172.20.0.2": "/home/u/shop",
		"fd00::2":    "ocbox-b-2", // no label: the container name
		"172.21.0.4": "unknown (172.21.0.4)",
		"10.9.9.9":   "unknown (10.9.9.9)",
		"":           "unknown",
	} {
		if got := ProjectForIP(f.d, ip); got != want {
			t.Errorf("ProjectForIP(%q) = %q, want %q", ip, got, want)
		}
	}
}

// A network with the name of the fetcher's network that is not internal
// would give the fetcher a route out of its own: nothing starts on it.
func TestFetchNetworkMustBeInternal(t *testing.T) {
	f := newFakeDocker(t).on("network inspect -f {{.Internal}} "+NetFetch, 0, "false\n")
	a, _ := f.app()
	a.S.Fetch = true
	if err := a.ensureNetworks(f.d); err == nil || !strings.Contains(err.Error(), "not internal") {
		t.Errorf("want a refusal, got %v", err)
	}
	f = newFakeDocker(t).on("network inspect -f {{.Internal}} "+NetFetch, 0, "true\n")
	a, _ = f.app()
	a.S.Fetch = true
	if err := a.ensureNetworks(f.d); err != nil {
		t.Error(err)
	}
	// without the fetcher the network does not matter
	f = newFakeDocker(t).on("network inspect -f {{.Internal}} "+NetFetch, 0, "false\n")
	a, _ = f.app()
	a.S.Fetch = false
	if err := a.ensureNetworks(f.d); err != nil {
		t.Error(err)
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
