package oc

import (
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
// and LLM gateway (those that run) under their names.
func createSessionNet(d *Docker, container string) (string, error) {
	net := SessionNetwork(container)
	if out, err := d.Output(true, SessionNetworkArgs(container)...); err != nil {
		return "", wrapOut(err, out)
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
