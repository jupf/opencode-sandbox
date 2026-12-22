package oc

import (
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Session networks.
//
// Every session gets an internal network of its own; proxy, fetcher and LLM
// gateway are connected to each of them. Sessions therefore cannot reach
// each other (a dev server, debugger or database in one project is invisible
// to all others), only those three.
//
// inhibit_ipv4: the bridge gets no IPv4 address on the host. Otherwise the
// gateway address (e.g. 172.18.0.1) is the host itself, and every service
// listening on 0.0.0.0 there would be reachable from an --internal network.

//
// --ipv6=false: inhibit_ipv4 only covers IPv4. A daemon that gives new
// networks IPv6 by default (default-network-opts) would otherwise give the
// bridge an IPv6 address on the host, reachable from the session.

// SessionNetwork is the name of the internal network of a session container.
func SessionNetwork(container string) string { return container + "-net" }

// SessionNetworkArgs are the `docker network create` arguments for it.
func SessionNetworkArgs(container string) []string {
	return []string{"network", "create", "--internal", "--ipv6=false",
		"-o", "com.docker.network.bridge.inhibit_ipv4=true",
		"--label", "ocbox-sandbox=1", "--label", SessionNetLabel + "=" + container,
		SessionNetwork(container)}
}

// infraNames are the containers that every session network gets.
var infraNames = []string{ProxyName, FetchName, LLMName}

// allInfra are all containers ocbox keeps running: those of the session
// networks and the fetcher's egress, which no session reaches.
var allInfra = append(append([]string{}, infraNames...), FetchEgressName)

// FetchNetworkArgs are the `docker network create` arguments for the
// network between the fetcher and its egress: internal and without an
// address on the host, like a session network.
func FetchNetworkArgs() []string {
	return []string{"network", "create", "--internal", "--ipv6=false",
		"-o", "com.docker.network.bridge.inhibit_ipv4=true",
		"--label", "ocbox-sandbox=1", NetFetch}
}

// createSessionNet creates the session network and connects proxy, fetcher
// and LLM gateway (those that run) under their names. pool: see netpool.go.
func createSessionNet(d *Docker, pool netip.Prefix, container string) (string, error) {
	net := SessionNetwork(container)
	if err := createNetwork(d, pool, SessionNetworkArgs(container)); err != nil {
		return "", err
	}
	for _, infra := range infraNames {
		if !d.Running(infra) {
			continue
		}
		if out, err := d.Output(true, "network", "connect", "--alias", infra, net, infra); err != nil {
			removeSessionNet(d, net)
			return "", wrapOut(err, out)
		}
	}
	return net, nil
}

// infraAddrs are the addresses of proxy, fetcher and LLM gateway in a
// session network. Every one of them that runs must have one: an address
// that is missing here is one the proxy would serve.
func infraAddrs(d *Docker, net string) ([]string, error) {
	out, err := d.Output(false, "network", "inspect", "-f", "{{range .Containers}}{{.Name}} {{.IPv4Address}}{{println}}{{end}}", net)
	if err != nil {
		return nil, wrapOut(err, out)
	}
	found := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) == 2 {
			addr, _, _ := strings.Cut(f[1], "/")
			if a, err := netip.ParseAddr(addr); err == nil && a.Is4() {
				found[f[0]] = addr
			}
		}
	}
	var addrs []string
	for _, infra := range infraNames {
		switch addr, ok := found[infra]; {
		case ok:
			addrs = append(addrs, addr)
		case d.Running(infra):
			return nil, note("container has no address in its network").at(infra + " in " + net)
		}
	}
	return addrs, nil
}

// refreshSessionInfra writes the addresses of proxy, fetcher and LLM
// gateway into the entries of the running sessions again: a container that
// was started again has new ones (connectInfra).
func (a *App) refreshSessionInfra(d *Docker) {
	changed := false
	for net, container := range sessionNets(d) {
		p := filepath.Join(sessionDir(a.S.DataDir), container+".txt")
		data, err := os.ReadFile(p)
		f := strings.Fields(string(data))
		if err != nil || len(f) < 2 {
			continue
		}
		infra, err := infraAddrs(d, net)
		if err != nil {
			a.caution(messageOf(err).do("ocbox restart"))
			continue
		}
		if entry := SessionEntry(f[0], f[1], infra); entry != string(data) {
			changed = os.WriteFile(p, []byte(entry), 0o644) == nil || changed
		}
	}
	if changed {
		a.reloadProxyQuiet()
	}
}

// removeSessionNet disconnects the infra containers and removes the network.
func removeSessionNet(d *Docker, net string) {
	for _, infra := range infraNames {
		_ = d.Quiet("network", "disconnect", "-f", net, infra)
	}
	_ = d.Quiet("network", "rm", net)
}

// sessionNets lists the session networks: network name -> session container.
func sessionNets(d *Docker) map[string]string {
	out, err := d.Output(false, "network", "ls", "--filter", "label="+SessionNetLabel,
		"--format", `{{.Name}} {{.Label "`+SessionNetLabel+`"}}`)
	nets := map[string]string{}
	if err != nil {
		return nets
	}
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) == 2 {
			nets[f[0]] = f[1]
		}
	}
	return nets
}

// connectInfra connects a (re)started infra container to every session
// network, so running sessions keep working after `ocbox restart`.
func connectInfra(d *Docker, infra string) {
	for net := range sessionNets(d) {
		_ = d.Quiet("network", "connect", "--alias", infra, net, infra)
	}
}

// pruneSessionNets removes networks of sessions that are gone (ocbox killed,
// machine restarted). Networks younger than a minute are kept: their
// session may be starting right now.
func pruneSessionNets(d *Docker) {
	for net, container := range sessionNets(d) {
		if d.Exists("container", container) {
			continue
		}
		created, err := d.Output(false, "network", "inspect", "-f", "{{.Created.Unix}}", net)
		if err == nil {
			if sec, err := strconv.ParseInt(strings.TrimSpace(created), 10, 64); err == nil && time.Since(time.Unix(sec, 0)) < time.Minute {
				continue
			}
		}
		removeSessionNet(d, net)
	}
}

func wrapOut(err error, out string) error {
	if out = strings.TrimSpace(out); out != "" {
		return &outErr{err, lastLine(out)}
	}
	return err
}

type outErr struct {
	err error
	msg string
}

func (e *outErr) Error() string { return e.err.Error() + ": " + e.msg }
func (e *outErr) Unwrap() error { return e.err }
