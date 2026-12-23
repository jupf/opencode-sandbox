package oc

import (
	"net/netip"
	"slices"
)

// IPv6 for the way out (NetEgress).
//
// Docker gives a new network only IPv4. LLM gateway and proxy then reach no
// server that this computer reaches only over IPv6: in a network without
// IPv4, or behind a remote access that carries nothing else (DirectAccess).
// So with Docker Desktop ocbox asks for IPv6 too. The network keeps its
// IPv4 subnet.
//
// Only with Docker Desktop: with the first IPv6 network docker turns on IPv6
// forwarding in the kernel. A Linux computer then ignores router
// advertisements by default and can lose the IPv6 route it has from them.
// The virtual machine of Docker Desktop is there for docker alone. Elsewhere
// the daemon decides (default-network-opts).
//
// Only this network: the sandbox has no IPv6 (SessionNetworkArgs), and the
// web tools connect over IPv4 (fetch/egress.py).

// networkIPv6Label is on a network that ocbox asked docker to give IPv6.
// Without IPv6 it is then one docker refused it for, not one from before
// ocbox asked.
const networkIPv6Label = "ocbox-network-ipv6"

// createInfraNet creates a network of proxy, gateway and fetcher, with IPv6
// if it is to have it and docker can give it.
func createInfraNet(d *Docker, pool netip.Prefix, n infraNet) error {
	if !n.ipv6 {
		return createNetwork(d, pool, n.args)
	}
	args := slices.Insert(slices.Clone(n.args), 2, "--label", networkIPv6Label+"=asked")
	if createNetwork(d, pool, slices.Insert(slices.Clone(args), 2, "--ipv6")) == nil {
		return nil
	}
	// An older Docker picks no IPv6 subnet by itself, and IPv6 can be
	// switched off. Only a server without an IPv4 address needs it, and
	// `ocbox doctor` says so if the LLM server is one (ipv6Cause).
	return createNetwork(d, pool, args)
}

// lacksIPv6: the network is to have IPv6, has not, and can be created again
// for it.
func (n infraNet) lacksIPv6(d *Docker, have infraNetState) bool {
	if !n.ipv6 || have.ipv6 {
		return false
	}
	if have.ipv6Asked && d.Running(ProxyName) {
		// docker refused. ocbox asks again when nothing has to stop for it
		// (after `ocbox restart` or `ocbox down`), not at every start
		return false
	}
	// docker does not remove a network with somebody else's container in it
	return !slices.ContainsFunc(have.containers, func(c string) bool { return !slices.Contains(allInfra, c) })
}

// ipv6Cause explains for `ocbox doctor` why the LLM gateway does not reach a
// server at the IPv6 address ip, nil if its network has IPv6.
func ipv6Cause(d *Docker, ip netip.Addr) []string {
	have, err := inspectInfraNet(d, NetEgress)
	if err != nil || have.ipv6 {
		return nil
	}
	what := ip.String() + " is an IPv6 address, and the docker network " + NetEgress + " has only IPv4"
	switch {
	case d.Desktop && !have.ipv6Asked:
		return []string{what, "do: ocbox restart (creates the network again, with IPv6)"}
	case d.Desktop:
		return []string{what, "do: update Docker Desktop or allow IPv6 in it (Settings, Resources, Network: Dual IPv4/IPv6), then ocbox restart"}
	}
	return []string{what, "do: turn on IPv6 for new networks in the configuration of Docker (default-network-opts), then: ocbox down, docker network rm " + NetEgress + ", ocbox up"}
}
