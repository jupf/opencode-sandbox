package oc

import (
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Why the LLM gateway does not reach the LLM server, for `ocbox doctor`.
//
// The gateway tells the sandbox only that it could not reach the server; the
// error with the address it tried is in its log (llm/main.go, "upstream
// <host>: ..."). A common cause does not show there either: a docker network
// that covers the address of the server. The gateway then looks for it in
// that network, while the computer itself reaches it.

// llmNotReached is what the script of doctor prints in that case.
const llmNotReached = "NOT reachable from the LLM gateway"

// dialAddr is the address in a Go dial error: "dial tcp 172.18.5.20:4000: ..."
// or "dial tcp [fd12:3456::20]:4000: ...".
var dialAddr = regexp.MustCompile(`\bdial tcp \[?([0-9a-f.:]+)\]?:[0-9]+: `)

// llmFailure returns the last error of the gateway log for the server
// upstream (a URL), "" if there is none.
func llmFailure(logs, upstream string) string {
	u, err := url.Parse(upstream)
	if err != nil || u.Host == "" {
		return ""
	}
	last := ""
	for _, l := range strings.Split(logs, "\n") {
		if _, msg, ok := strings.Cut(l, " upstream "+u.Host+": "); ok {
			last = strings.TrimSpace(msg)
		}
	}
	return visible(last)
}

// llmCause explains a failure of the gateway in lines: the error, and what
// the docker networks say about the address in it.
func (a *App) llmCause(d *Docker, pool netip.Prefix) []string {
	upstream := a.llmUpstream(d)
	logs, _ := d.Output(true, "logs", "--tail", "500", LLMName)
	failure := llmFailure(logs, upstream)
	if failure == "" {
		return nil
	}
	lines := []string{failure}
	m := dialAddr.FindStringSubmatch(failure)
	if m == nil {
		return lines // name not resolved, certificate, ...: the error says it
	}
	ip, err := netip.ParseAddr(m[1])
	if err != nil || ip.IsLoopback() {
		return lines
	}
	host := upstreamHostName(upstream)
	nets := dockerNets(d)
	thisComputer := slices.ContainsFunc(hostDomains, func(s string) bool { return strings.HasSuffix("."+host, "."+strings.TrimPrefix(s, ".")) }) ||
		slices.ContainsFunc(nets, func(n dockerNet) bool { return n.isGateway(ip) })
	if thisComputer {
		return append(lines, "that address is this computer: the server must run and accept connections there (on Linux not only on 127.0.0.1)")
	}
	if ip.Is6() {
		if why := ipv6Cause(d, ip); why != nil {
			return append(lines, why...)
		}
	}
	covered := false
	for _, n := range nets {
		if !n.subnet.Contains(ip) {
			continue
		}
		covered = true
		lines = append(lines, ip.String()+" lies in the docker network "+visible(n.name)+" ("+n.subnet.String()+"): containers look for the server there, not in your network")
		switch {
		case n.ours && pool.IsValid() && !pool.Contains(ip):
			lines = append(lines, "do: end the running sessions, then ocbox restart (the network is from before "+pool.String()+" was set)")
		case n.ours:
			lines = append(lines, "do: set OCBOX_NETWORK_POOL in the settings file to a range that is free in your network, then ocbox restart")
		case n.name == "bridge":
			lines = append(lines, `do: set "bip" in the configuration of Docker to a range that is free in your network (Docker Desktop: Settings, Docker Engine)`)
		default:
			lines = append(lines, "do: remove that network (docker network rm), and set \"default-address-pools\" in the configuration of Docker so that it does not come back there")
		}
	}
	if !covered && (strings.Contains(failure, "no route to host") || strings.Contains(failure, "network is unreachable") || strings.Contains(failure, "i/o timeout")) {
		lines = append(lines, "no docker network covers "+ip.String()+". If this computer reaches the server, a VPN or a firewall may block what comes from Docker")
	}
	return lines
}
