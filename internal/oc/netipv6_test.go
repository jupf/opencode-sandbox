package oc

import (
	"net/netip"
	"strings"
	"testing"
)

const infraNetInspect = "network inspect -f " + infraNetFormat + " " + NetEgress

// Only the network of the way out gets IPv6, and only with Docker Desktop:
// elsewhere docker would change the network of the computer itself.
func TestEgressNetworkGetsIPv6(t *testing.T) {
	for _, c := range []struct {
		desktop bool
		pool    string
		want    string // the call for NetEgress
	}{
		{true, "", "network create --ipv6 --label ocbox-network-ipv6=asked --label ocbox-sandbox=1 ocbox-egress"},
		{false, "", "network create --label ocbox-sandbox=1 ocbox-egress"},
		{true, "10.213.0.0/16", "network create --subnet 10.213.0.0/28 --label ocbox-network-pool=10.213.0.0/16 --ipv6 --label ocbox-network-ipv6=asked --label ocbox-sandbox=1 ocbox-egress"},
	} {
		f := newFakeDocker(t).on("network inspect ocbox-", 1, "") // both missing
		f.d.Desktop = c.desktop
		a, out := f.app()
		a.S.NetworkPool = c.pool
		if err := a.ensureNetworks(f.d); err != nil {
			t.Fatal(err)
		}
		calls := f.calls("network create")
		if len(calls) != 2 || calls[0].String() != c.want {
			t.Errorf("%+v: %v", c, calls)
		}
		if fetch := calls[len(calls)-1]; !hasArgs(fetch.Args, "--ipv6=false") || hasArgs(fetch.Args, "--ipv6") {
			t.Errorf("%+v: the fetcher's network: %v", c, fetch)
		}
		if out.Len() != 0 {
			t.Errorf("%+v: said %q", c, out)
		}
	}
}

// Docker has no IPv6 to give: the network comes without it, and the IPv4
// subnet is not to blame.
func TestEgressNetworkWithoutIPv6(t *testing.T) {
	const refusal = "Error response from daemon: could not find an available, non-overlapping IPv6 address pool among the defaults to assign to the network\n"
	for _, pool := range []string{"", "10.213.0.0/16"} {
		f := newFakeDocker(t).on("network inspect ocbox-", 1, "").
			on("network create --ipv6", 1, refusal).
			on("network create --subnet 10.213.0.0/28 --label ocbox-network-pool=10.213.0.0/16 --ipv6", 1, refusal)
		f.d.Desktop = true
		a, _ := f.app()
		a.S.NetworkPool, a.S.Fetch = pool, false
		if err := a.ensureNetworks(f.d); err != nil {
			t.Fatal(err)
		}
		c := f.calls("network create")
		if len(c) != 2 || hasArgs(c[1].Args, "--ipv6") || !hasArgs(c[1].Args, "--label", networkIPv6Label+"=asked") {
			t.Errorf("pool %q: %v", pool, c)
		}
	}
	// what has nothing to do with IPv6 is still an error
	f := newFakeDocker(t).on("network inspect ocbox-", 1, "").on("network create", 1, "permission denied\n")
	f.d.Desktop = true
	a, _ := f.app()
	if err := a.ensureNetworks(f.d); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("want the error of docker, got %v", err)
	}
}

func TestEgressNetworkCreatedAgainForIPv6(t *testing.T) {
	for name, c := range map[string]struct {
		have           string // infraNetFormat
		other          bool   // not Docker Desktop
		proxy, session bool   // running
		rmFails        bool
		removed        bool // want: docker network rm
		created        bool // want: docker network create
	}{
		"from before":                {have: "|false||ocbox-proxy ocbox-llm ocbox-fetch-egress ", proxy: true, removed: true, created: true},
		"has it":                     {have: "|true|asked|ocbox-proxy ", proxy: true},
		"has it, created by hand":    {have: "|true||ocbox-proxy ", proxy: true},
		"docker refused":             {have: "|false|asked|ocbox-proxy ", proxy: true},
		"docker refused, restart":    {have: "|false|asked|", removed: true, created: true},
		"a session runs":             {have: "|false||ocbox-proxy ", proxy: true, session: true},
		"a session runs, restart":    {have: "|false||", session: true, removed: true, created: true},
		"somebody else's container":  {have: "|false||ocbox-proxy my-server ", proxy: true},
		"docker does not remove it":  {have: "|false||", rmFails: true, removed: true},
		"docker on the computer":     {have: "|false||ocbox-proxy ", proxy: true, other: true},
		"docker there, default IPv6": {have: "|true||ocbox-proxy ", proxy: true, other: true},
	} {
		f := newFakeDocker(t).on(infraNetInspect, 0, c.have+"\n")
		f.d.Desktop = !c.other
		if c.proxy {
			f.on("inspect -f {{.State.Running}} "+ProxyName, 0, "true\n")
		}
		if c.session {
			f.on("ps -q", 0, "abc\n")
		}
		if c.rmFails {
			f.on("network rm", 1, "Error response from daemon: network ocbox-egress has active endpoints\n")
		}
		a, out := f.app()
		if err := a.ensureNetworks(f.d); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		removed, created := f.calls("network rm "), f.calls("network create ")
		if (len(removed) == 1) != c.removed || (len(created) == 1) != c.created || (len(f.calls("rm -f "+ProxyName)) == 1) != c.removed {
			t.Errorf("%s: %v", name, f.calls(""))
		}
		if c.created && !hasArgs(created[0].Args, "--ipv6") {
			t.Errorf("%s: %v", name, created)
		}
		want := ""
		if c.removed {
			want = "ocbox: creating the network ocbox-egress again: it gets IPv6 too\n"
		}
		if out.String() != want {
			t.Errorf("%s: said %q", name, out)
		}
	}
}

func TestLLMCauseIPv6(t *testing.T) {
	const unreachable = "dial tcp [fd12:3456::20]:4000: connect: network is unreachable"
	const only4 = "fd12:3456::20 is an IPv6 address, and the docker network ocbox-egress has only IPv4"
	for name, c := range map[string]struct {
		host, failure, have string
		desktop             bool
		want                []string // one per line behind the error
	}{
		"from before":       {"llm.example", unreachable, "|false||", true, []string{only4, "do: ocbox restart"}},
		"docker refused":    {"llm.example", unreachable, "|false|asked|", true, []string{only4, "do: update Docker Desktop or allow IPv6 in it"}},
		"other docker":      {"llm.example", unreachable, "|false||", false, []string{only4, "(default-network-opts)"}},
		"no IPv6 at all":    {"llm.example", "dial tcp [fd12:3456::20]:4000: connect: cannot assign requested address", "|false||", false, []string{only4, "do:"}},
		"has it":            {"llm.example", unreachable, "|true|asked|", true, []string{"no docker network covers fd12:3456::20."}},
		"has it, refused":   {"llm.example", "dial tcp [fd12:3456::20]:4000: connect: connection refused", "|true|asked|", true, nil},
		"the computer":      {"host.docker.internal", "dial tcp [fdc4:f303:9324::254]:4000: connect: connection refused", "|true|asked|", true, []string{"that address is this computer"}},
		"the computer, ::1": {"localhost", "dial tcp [::1]:4000: connect: connection refused", "|false||", true, nil},
	} {
		f := newFakeDocker(t).
			on("image inspect", 0, "OCBOX_LLM_UPSTREAM=http://"+c.host+":4000/v1\n").
			on("logs --tail 500 "+LLMName, 0, "2026/12/22 12:00:03 upstream "+c.host+":4000: "+c.failure+"\n").
			on(infraNetInspect, 0, c.have+"\n")
		f.d.Desktop = c.desktop
		a, _ := f.app()
		got := a.llmCause(f.d, netip.Prefix{})
		if len(got) != len(c.want)+1 || got[0] != c.failure {
			t.Errorf("%s: %q", name, got)
			continue
		}
		for i, w := range c.want {
			if !strings.Contains(got[i+1], w) {
				t.Errorf("%s: %q lacks %q", name, got[i+1], w)
			}
		}
	}
}
