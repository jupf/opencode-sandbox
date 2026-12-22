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

func TestSessionNetworkArgs(t *testing.T) {
	got := strings.Join(SessionNetworkArgs("ocbox-app-1"), " ")
	want := "network create --internal --ipv6=false -o com.docker.network.bridge.inhibit_ipv4=true --label ocbox-sandbox=1 --label ocbox-sandbox-session-net=ocbox-app-1 ocbox-app-1-net"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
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
