package oc

import (
	"errors"
	"net/netip"
	"strings"
)

// The address range of ocbox's networks.
//
// Docker takes the subnet of a new network from ranges of its own (172.18.0.0/16
// and up). Proxy, LLM gateway and fetcher egress are attached to these
// networks: a server whose address lies in one of them is then "in the same
// network" for them and never reached ("no route to host"). Where the
// network of a company uses such addresses, the range is set to one that is
// free there: NETWORK_POOL of the build (in the image of the LLM gateway, so
// everyone who pulls the images has it), or OCBOX_NETWORK_POOL in the
// settings of one computer. ocbox then names the subnet of every network it
// creates, a /28 of that range.

const (
	// networkPoolLabel is on every network ocbox created in a range: the range.
	networkPoolLabel = "ocbox-network-pool"
	// networkPoolDocker as OCBOX_NETWORK_POOL: Docker picks the subnets, also
	// when the images name a range.
	networkPoolDocker = "docker"
	// networkBits is the size of one network: 14 addresses. A session network
	// has the most containers, four: the session, proxy, fetcher and gateway.
	networkBits = 28
	// networkPoolMaxBits is the smallest range: 16 networks, two of them for
	// ocbox itself, one for each session.
	networkPoolMaxBits = 24
)

// networkPoolRanges are the ranges a pool can lie in. Only addresses that are
// not public: the fetcher connects to every public address, and a session
// network must never be among them.
var networkPoolRanges = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"),
}

// parseNetworkPool reads a range such as 10.213.0.0/16.
func parseNetworkPool(v string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(v)
	if err != nil || !p.Addr().Is4() {
		return netip.Prefix{}, errors.New("not an IPv4 range such as 10.213.0.0/16")
	}
	if p != p.Masked() {
		return netip.Prefix{}, errors.New("not the first address of the range (" + p.Masked().String() + ")")
	}
	if p.Bits() > networkPoolMaxBits {
		return netip.Prefix{}, errors.New("too small, at least a /24")
	}
	for _, r := range networkPoolRanges {
		if r.Bits() <= p.Bits() && r.Contains(p.Addr()) {
			return p, nil
		}
	}
	return netip.Prefix{}, errors.New("not in 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 or 100.64.0.0/10")
}

// networkPool is the range ocbox creates its networks in and where it is
// set. The zero Prefix: none, Docker picks the subnets.
func (a *App) networkPool(d *Docker) (pool netip.Prefix, from string, err error) {
	v, from := a.S.NetworkPool, "OCBOX_NETWORK_POOL"
	if v == "" {
		env, ok := a.llmImageEnv(d)
		if !ok && a.S.Registry != "" {
			// 'docker run' would pull it a moment later, but then the
			// networks exist already, in a range Docker picked
			if err := a.pullImage(d, a.S.ImageLLM()); err != nil {
				return netip.Prefix{}, "", err
			}
			env, _ = a.llmImageEnv(d)
		}
		v, from = env["OCBOX_NETWORK_POOL"], "NETWORK_POOL of the build"
	}
	if v == "" || v == networkPoolDocker {
		return netip.Prefix{}, "", nil
	}
	pool, err = parseNetworkPool(v)
	if err != nil {
		return netip.Prefix{}, "", note("address range for the networks not usable: %s", visible(v)).
			at(err.Error(), "set by "+from).do("set OCBOX_NETWORK_POOL in the settings file")
	}
	return pool, from, nil
}

// poolLabel is what networkPoolLabel says for a pool ("" = none).
func poolLabel(pool netip.Prefix) string {
	if !pool.IsValid() {
		return ""
	}
	return pool.String()
}

// createNetwork runs args ("network create ..."), with a free subnet of pool
// if there is one.
func createNetwork(d *Docker, pool netip.Prefix, args []string) error {
	if !pool.IsValid() {
		out, err := d.Output(true, args...)
		return wrapErr(err, out)
	}
	used := usedSubnets(d)
	for {
		subnet, ok := freeSubnet(pool, used)
		if !ok {
			return note("no free network left in the address range: %s", pool).
				at("each running session takes one").do("end a session, or set a larger range (OCBOX_NETWORK_POOL)")
		}
		withSubnet := append([]string{"network", "create", "--subnet", subnet.String(), "--label", networkPoolLabel + "=" + pool.String()}, args[2:]...)
		out, err := d.Output(true, withSubnet...)
		// "non-overlapping" is from an older Docker that has no IPv6 subnet
		// to give (--ipv6): that does not change with the IPv4 subnet
		if err != nil && strings.Contains(out, "overlap") && !strings.Contains(out, "non-overlapping") {
			// another session took it since usedSubnets, or a network
			// outside of Docker's list has it: the next one
			used = append(used, subnet)
			continue
		}
		return wrapErr(err, out)
	}
}

func wrapErr(err error, out string) error {
	if err == nil {
		return nil
	}
	return wrapOut(err, out)
}

// dockerNet is one IPv4 subnet of a docker network.
type dockerNet struct {
	name    string
	subnet  netip.Prefix
	gateway netip.Addr // invalid if docker names none
	ours    bool       // created by ocbox
}

// isGateway: ip is the address of this computer in the network. Docker does
// not always name it; it is then the first one of the subnet.
func (n dockerNet) isGateway(ip netip.Addr) bool {
	return ip == n.gateway || !n.gateway.IsValid() && ip == n.subnet.Addr().Next()
}

const dockerNetsFormat = `{{$n := .}}{{range .IPAM.Config}}{{$n.Name}}|{{.Subnet}}|{{.Gateway}}|{{index $n.Labels "ocbox-sandbox"}}{{println}}{{end}}`

// dockerNets are the IPv4 subnets of all docker networks.
func dockerNets(d *Docker) []dockerNet {
	ids, _ := d.Output(false, "network", "ls", "-q")
	if strings.TrimSpace(ids) == "" {
		return nil
	}
	// the exit code does not matter: a network that is gone by now makes it
	// an error, the others are printed
	out, _ := d.Output(false, append([]string{"network", "inspect", "-f", dockerNetsFormat}, strings.Fields(ids)...)...)
	var nets []dockerNet
	for _, l := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimSpace(l), "|")
		if len(f) != 4 {
			continue
		}
		p, err := netip.ParsePrefix(f[1])
		if err != nil || !p.Addr().Is4() {
			continue
		}
		gateway, _ := netip.ParseAddr(f[2])
		nets = append(nets, dockerNet{f[0], p.Masked(), gateway, f[3] == "1"})
	}
	return nets
}

// usedSubnets are the subnets no new network can have.
func usedSubnets(d *Docker) []netip.Prefix {
	var used []netip.Prefix
	for _, n := range dockerNets(d) {
		used = append(used, n.subnet)
	}
	return used
}

// freeSubnet is the first network in pool that overlaps none of used.
func freeSubnet(pool netip.Prefix, used []netip.Prefix) (netip.Prefix, bool) {
	for addr := pool.Addr(); pool.Contains(addr); {
		candidate := netip.PrefixFrom(addr, networkBits)
		next := candidate
		free := true
		for _, u := range used {
			if u.Overlaps(candidate) {
				free = false
				if u.Bits() < next.Bits() {
					next = u // continue behind the largest one in the way
				}
			}
		}
		if free {
			return candidate, true
		}
		if addr = afterPrefix(next); !addr.IsValid() {
			break
		}
	}
	return netip.Prefix{}, false
}

// afterPrefix is the first address behind an IPv4 prefix, invalid behind the
// last one.
func afterPrefix(p netip.Prefix) netip.Addr {
	a := p.Masked().Addr().As4()
	n := uint64(a[0])<<24 | uint64(a[1])<<16 | uint64(a[2])<<8 | uint64(a[3])
	n += 1 << (32 - p.Bits())
	if n > 0xffffffff {
		return netip.Addr{}
	}
	return netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
}

// infraNet is a network of proxy, gateway and fetcher.
type infraNet struct {
	name string
	args []string // network create ...
	ipv6 bool     // is to have IPv6 too (netipv6.go)
}

// infraNetState is what docker says about such a network.
type infraNetState struct {
	pool            string // networkPoolLabel
	ipv6, ipv6Asked bool   // has it, ocbox asked for it (networkIPv6Label)
	containers      []string
}

const infraNetFormat = `{{index .Labels "` + networkPoolLabel + `"}}|{{.EnableIPv6}}|{{index .Labels "` + networkIPv6Label + `"}}|{{range .Containers}}{{.Name}} {{end}}`

func inspectInfraNet(d *Docker, name string) (infraNetState, error) {
	out, err := d.Output(false, "network", "inspect", "-f", infraNetFormat, name)
	f := append(strings.Split(strings.TrimSpace(out), "|"), "", "", "")
	return infraNetState{f[0], f[1] == "true", f[2] != "", strings.Fields(f[3])}, err
}

// ensureInfraNet creates a network of proxy, gateway and fetcher if it is
// missing, and again if it is from another range than pool or lacks IPv6.
// With a session running it stays, like a container with old settings
// (startInfra): 'ocbox restart' has removed the containers when it gets
// here. stale: it stays in the old range.
func (a *App) ensureInfraNet(d *Docker, pool netip.Prefix, n infraNet) (stale bool, err error) {
	if d.Exists("network", n.name) {
		have, err := inspectInfraNet(d, n.name)
		moved, why := have.pool != poolLabel(pool), "its address range changed"
		if !moved {
			why = "it gets IPv6 too"
		}
		if err != nil || !moved && !n.lacksIPv6(d, have) {
			return false, nil
		}
		if out, _ := d.Output(false, "ps", "-q", "--filter", "label=ocbox-sandbox-session=1"); strings.TrimSpace(out) != "" && d.Running(ProxyName) {
			return moved, nil
		}
		a.info("creating the network %s again: %s", n.name, why)
		_ = d.Quiet(append([]string{"rm", "-f"}, allInfra...)...)
		if out, err := d.Output(true, "network", "rm", n.name); err != nil {
			if !moved {
				return false, nil // it works without IPv6 as before
			}
			return false, wrapOut(err, out)
		}
	}
	return false, createInfraNet(d, pool, n)
}
