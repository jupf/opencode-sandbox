package oc

import (
	"net/netip"
	"strings"
	"testing"
)

func TestParseNetworkPool(t *testing.T) {
	for v, want := range map[string]string{
		"10.213.0.0/16":  "",
		"172.30.0.0/24":  "",
		"100.64.0.0/10":  "",
		"192.168.0.0/16": "",
		"10.213.0.0":     "not an IPv4 range",
		"fd00::/64":      "not an IPv4 range",
		"10.213.0.5/16":  "(10.213.0.0/16)",
		"10.213.0.0/25":  "too small",
		// public addresses, also as a part of the range
		"203.0.113.0/24": "not in 10.0.0.0/8",
		"172.0.0.0/8":    "not in 10.0.0.0/8",
		"0.0.0.0/0":      "not in 10.0.0.0/8",
		"127.0.0.0/8":    "not in 10.0.0.0/8",
	} {
		_, err := parseNetworkPool(v)
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", v, err, want)
		}
	}
}

func TestFreeSubnet(t *testing.T) {
	prefixes := func(s ...string) (out []netip.Prefix) {
		for _, x := range s {
			out = append(out, netip.MustParsePrefix(x))
		}
		return
	}
	for _, c := range []struct {
		pool string
		used []netip.Prefix
		want string
	}{
		{"10.213.0.0/16", nil, "10.213.0.0/28"},
		{"10.213.0.0/16", prefixes("172.18.0.0/16", "10.213.0.0/28", "10.213.0.32/28"), "10.213.0.16/28"},
		{"10.213.0.0/16", prefixes("10.213.0.0/24", "10.213.0.0/28", "10.213.1.4/30"), "10.213.1.16/28"},
		{"10.213.0.0/24", prefixes("10.0.0.0/8"), ""},
		{"10.213.0.0/24", prefixes("10.213.0.0/25", "10.213.0.128/25"), ""},
	} {
		got, ok := freeSubnet(netip.MustParsePrefix(c.pool), c.used)
		if ok != (c.want != "") || ok && got.String() != c.want {
			t.Errorf("%s without %v: %v %v, want %q", c.pool, c.used, got, ok, c.want)
		}
	}
	if afterPrefix(netip.MustParsePrefix("255.255.255.0/24")).IsValid() {
		t.Error("an address behind the last one")
	}
}

const poolEnv = "OCBOX_LLM_UPSTREAM=https://llm.example/v1\nOCBOX_NETWORK_POOL=10.213.0.0/16\n"

// The range of the image, the one of the settings before it, and "docker".
func TestNetworkPoolSource(t *testing.T) {
	for _, c := range []struct{ image, setting, want, from string }{
		{poolEnv, "", "10.213.0.0/16", "NETWORK_POOL of the build"},
		{poolEnv, "10.99.0.0/20", "10.99.0.0/20", "OCBOX_NETWORK_POOL"},
		{poolEnv, "docker", "", ""},
		{"OCBOX_NETWORK_POOL=\n", "", "", ""},
		{"", "", "", ""}, // an image from before the setting
	} {
		f := newFakeDocker(t).on("image inspect", 0, c.image)
		a, _ := f.app()
		a.S.NetworkPool = c.setting
		pool, from, err := a.networkPool(f.d)
		if err != nil || poolLabel(pool) != c.want || from != c.from {
			t.Errorf("%+v: %v %q %v", c, pool, from, err)
		}
	}
	f := newFakeDocker(t)
	a, _ := f.app()
	a.S.NetworkPool = "8.8.8.0/24"
	if err := a.Up(); err == nil || !strings.Contains(err.Error(), "set by OCBOX_NETWORK_POOL") {
		t.Errorf("want a refusal, got %v", err)
	}
	if c := f.calls("network create"); len(c) != 0 {
		t.Errorf("created: %v", c)
	}
	// images of a registry that are not here yet: the gateway image comes
	// before the first network
	f = newFakeDocker(t).on("image inspect", 1, "")
	a, _ = f.app()
	a.S.Registry = "registry.example.internal/ai"
	if _, _, err := a.networkPool(f.d); err != nil || len(f.calls("pull "+a.S.ImageLLM())) != 1 {
		t.Errorf("not pulled: %v %v", err, f.calls("pull"))
	}
}

func TestNetworksInPool(t *testing.T) {
	pool := netip.MustParsePrefix("10.213.0.0/16")
	f := newFakeDocker(t).
		on("network ls -q", 0, "n1\nn2\n").
		on("network inspect -f "+dockerNetsFormat+" n1 n2", 0, "other|172.18.0.0/16|172.18.0.1|\nocbox-egress|10.213.0.0/28||1\n").
		on("network create --subnet 10.213.0.16/28", 1, "Error response from daemon: invalid pool request: Pool overlaps with other one on this address space\n")
	if _, err := createSessionNet(f.d, pool, "ocbox-app-1"); err != nil {
		t.Fatal(err)
	}
	c := f.calls("network create")
	if len(c) != 2 || !hasArgs(c[1].Args, "--subnet", "10.213.0.32/28") || !hasArgs(c[1].Args, "--label", networkPoolLabel+"=10.213.0.0/16") ||
		!hasArgs(c[1].Args, "--internal", "--ipv6=false", "-o", "com.docker.network.bridge.inhibit_ipv4=true") || c[1].Args[len(c[1].Args)-1] != "ocbox-app-1-net" {
		t.Errorf("calls: %v", c)
	}
	// another error is not tried again
	f = newFakeDocker(t).on("network create", 1, "permission denied\n")
	if _, err := createSessionNet(f.d, pool, "ocbox-app-1"); err == nil || !strings.Contains(err.Error(), "permission denied") || len(f.calls("network create")) != 1 {
		t.Errorf("%v, calls %v", err, f.calls("network create"))
	}
	// full
	f = newFakeDocker(t).on("network ls -q", 0, "n1\n").on("network inspect -f "+dockerNetsFormat, 0, "big|10.0.0.0/8|10.0.0.1|\n")
	if _, err := createSessionNet(f.d, pool, "ocbox-app-1"); err == nil || !strings.Contains(err.Error(), "no free network left") {
		t.Errorf("want a refusal, got %v", err)
	}
}

// Networks from another range are created again, not under a running session.
func TestNetworksFollowPool(t *testing.T) {
	const label = `network inspect -f {{index .Labels "` + networkPoolLabel + `"}} `
	setup := func() *fakeDocker { return newFakeDocker(t).on("image inspect", 0, poolEnv) }

	f := setup()
	a, _ := f.app()
	if err := a.ensureNetworks(f.d); err != nil {
		t.Fatal(err)
	}
	for _, net := range []string{NetEgress, NetFetch} {
		if len(f.calls("network rm "+net)) != 1 {
			t.Errorf("%s not removed: %v", net, f.calls("network"))
		}
	}
	if c := f.calls("network create --subnet"); len(c) != 2 || len(f.calls("rm -f "+ProxyName)) == 0 {
		t.Errorf("created %v", c)
	}

	// the same range: nothing to do
	f = setup().on(label, 0, "10.213.0.0/16\n")
	a, _ = f.app()
	if err := a.ensureNetworks(f.d); err != nil || len(f.calls("network rm"))+len(f.calls("network create"))+len(f.calls("rm")) != 0 {
		t.Errorf("%v: %v", err, f.calls(""))
	}

	// the range is gone: back to Docker's choice
	f = newFakeDocker(t).on(label, 0, "10.213.0.0/16\n")
	a, _ = f.app()
	if err := a.ensureNetworks(f.d); err != nil || len(f.calls("network create")) != 2 || len(f.calls("network create --subnet")) != 0 {
		t.Errorf("%v: %v", err, f.calls("network create"))
	}

	// a session runs: said, not done; after 'ocbox restart' removed the
	// containers it is done
	f = setup().on("ps -q", 0, "abc\n").on("inspect -f {{.State.Running}} "+ProxyName, 0, "true\n")
	a, out := f.app()
	if err := a.ensureNetworks(f.d); err != nil || len(f.calls("network rm"))+len(f.calls("rm")) != 0 ||
		!strings.Contains(out.String(), "networks still in the old address range (2 networks)\n  ocbox-egress, ocbox-fetch-net") {
		t.Errorf("%v: %v\n%s", err, f.calls(""), out)
	}
	f = setup().on("ps -q", 0, "abc\n")
	a, _ = f.app()
	if err := a.ensureNetworks(f.d); err != nil || len(f.calls("network create --subnet")) != 2 {
		t.Errorf("%v: %v", err, f.calls("network"))
	}
}

func TestBuildNetworkPool(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	a.S.Repo = buildRepo(t, "LLM_BASE_URL=http://llm.example.internal:4000/v1\nNETWORK_POOL=10.213.0.0/16\n")
	if err := a.Build([]string{"node"}); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, b := range f.calls("build") {
		if hasArgs(b.Args, "--build-arg", "NETWORK_POOL=10.213.0.0/16") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("in %d images: %v", n, f.calls("build"))
	}
	a.S.Repo = buildRepo(t, "NETWORK_POOL=8.8.8.0/24\n")
	if err := a.Build([]string{"node"}); err == nil || !strings.Contains(err.Error(), "NETWORK_POOL") {
		t.Errorf("want a refusal, got %v", err)
	}
}
