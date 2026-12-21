package oc

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	hostRe = regexp.MustCompile(`^\.?[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$`)
	// digits and dots, optionally "/n": meant as an IPv4 address or network
	numericRe = regexp.MustCompile(`^[0-9.]+(/[0-9]+)?$`)
	// CIDR, optionally with port: the "/" is no URL path there
	cidrPortRe = regexp.MustCompile(`^[0-9.]+/[0-9]{1,2}(:[0-9]+)?$`)
)

// NormalizeHost turns user input into an allowlist entry:
// "https://API.example.com/v1" -> "api.example.com" (ports 80 and 443,
// Safe_ports in proxy/squid.conf), "http://llm.example.com:4000/v1" or
// "llm.example.com:4000" -> "llm.example.com:4000" (that port only).
// ".example.com" means the domain plus all subdomains; IPv4 addresses and
// CIDRs are accepted too.
//
// What is made of digits and dots has to be an IPv4 address or network:
// the proxy hands such an entry to Squid as an address, and Squid ends
// itself over one it cannot read ("999.1.1.1", "10.0.0.0/99").
func NormalizeHost(in string) (string, error) {
	h := strings.TrimSpace(in)
	h = strings.TrimPrefix(h, "http://")
	h = strings.TrimPrefix(h, "https://")
	if i := strings.IndexByte(h, '/'); i >= 0 && !cidrPortRe.MatchString(h) {
		h = h[:i]
	}
	port := ""
	if i := strings.IndexByte(h, ':'); i >= 0 {
		h, port = h[:i], h[i+1:]
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
			return "", fmt.Errorf("not a port: %s", in)
		}
	}
	h = strings.ToLower(h)
	if numericRe.MatchString(h) {
		if _, ok := entryPrefix(h); !ok {
			return "", fmt.Errorf("not an IP address or network: %s", in)
		}
	} else if !hostRe.MatchString(h) {
		return "", fmt.Errorf("not a host name / IP: %s", in)
	}
	if port != "" {
		h += ":" + port
	}
	return h, nil
}

// entryPrefix reads the host part of an entry as an IPv4 address ("/32")
// or network.
func entryPrefix(h string) (netip.Prefix, bool) {
	if !strings.Contains(h, "/") {
		h += "/32"
	}
	p, err := netip.ParsePrefix(h)
	return p, err == nil && p.Addr().Is4()
}

// Entries that are more than "this one host on the internet" ---------------------

// Where the proxy never connects to, whatever the lists say (blocked_dst
// in proxy/squid.conf; its own networks are only known there).
var neverNets = []struct {
	net  netip.Prefix
	what string
}{
	{netip.MustParsePrefix("127.0.0.0/8"), "a loopback address"},
	{netip.MustParsePrefix("0.0.0.0/8"), "an address of \"this host\""},
	{netip.MustParsePrefix("169.254.0.0/16"), "a link-local address"},
}

// The computer docker runs on has names of its own in a container:
// host.docker.internal and its relatives, each under a domain that the
// container software keeps for itself. With a virtual machine in between
// (Docker Desktop) what connects to that name arrives at localhost of the
// computer. A port of the computer comes into a sandbox with `ocbox
// forward` and never through the proxy, which refuses these domains
// (this_computer in proxy/squid.conf, the same list).
var hostDomains = []string{"docker.internal", "containers.internal", "lima.internal", "rancher-desktop.internal"}

// meansHost: the entry is a name of the computer itself, or a wildcard
// for a whole domain of such names (".docker.internal").
func meansHost(h string) bool {
	name := strings.TrimPrefix(h, ".")
	for _, d := range hostDomains {
		if name == d || strings.HasSuffix(name, "."+d) {
			return true
		}
	}
	return false
}

// EntryRisk looks at an allowlist entry (a NormalizeHost result) for what
// makes it more than one host on the internet.
//
// never: the proxy does not connect there at all, so the entry would
// promise something that does not work (loopback, link-local, a container
// of ocbox itself, the computer itself by one of its names in a container).
//
// broad: the entry opens much more than it looks like, or something local:
// every host of a top-level domain, a large network, a name without a dot
// (a host of the local network or a container next to the proxy). Such an
// entry is never taken from a file of the project, and `ocbox allow` asks
// before it adds one.
func EntryRisk(entry string) (never, broad string) {
	h := entry
	if i := strings.LastIndexByte(h, ':'); i >= 0 {
		h = h[:i]
	}
	if numericRe.MatchString(h) {
		p, ok := entryPrefix(h)
		if !ok {
			return "", ""
		}
		for _, n := range neverNets {
			if n.net.Contains(p.Addr()) && p.Bits() >= n.net.Bits() {
				return n.what, ""
			}
		}
		switch {
		case p.Bits() == 0:
			return "", "opens every IPv4 address"
		case p.Bits() < 16:
			return "", fmt.Sprintf("opens a network of %d addresses", uint64(1)<<(32-p.Bits()))
		}
		return "", ""
	}
	name := strings.TrimPrefix(h, ".")
	switch {
	case name == "localhost" || strings.HasSuffix(name, ".localhost"):
		return "its own loopback", ""
	case slices.Contains(allInfra, name):
		return "a container of ocbox itself", ""
	case meansHost(h):
		return "this computer itself", ""
	case !strings.Contains(name, ".") && strings.HasPrefix(h, "."):
		return "", "opens every host under " + h
	case !strings.Contains(name, "."):
		return "", "has no dot: a host of the local network or a container"
	}
	return "", ""
}

// forwardHint points to `ocbox forward` where an entry was meant to reach
// a port of the computer itself.
func forwardHint(entry string) string {
	h, port, ok := strings.Cut(entry, ":")
	h = strings.TrimPrefix(h, ".")
	local := h == "localhost" || strings.HasSuffix(h, ".localhost") || meansHost(h)
	if p, isIP := entryPrefix(h); !local && numericRe.MatchString(h) && isIP {
		local = neverNets[0].net.Contains(p.Addr())
	}
	if !local {
		return ""
	}
	if !ok {
		port = "<port>"
	}
	return "for a port of this computer: ocbox forward " + port
}

// UserAllowlist is the personal allowlist file (mounted read-only into the proxy).
func UserAllowlist(configDir string) string {
	return filepath.Join(configDir, "allowlist.d", "user.txt")
}

func entryOf(line string) string {
	line, _, _ = strings.Cut(line, "#")
	return strings.TrimSpace(line)
}

// AddHosts appends hosts that are not yet in the file. Returns the added ones.
func AddHosts(path string, hosts []string, now time.Time) ([]string, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	existing := map[string]bool{}
	// a list edited by hand may end without a line break: the first new
	// entry would become a part of the last one
	sep := ""
	if data, err := os.ReadFile(path); err == nil {
		if len(data) > 0 && data[len(data)-1] != '\n' {
			sep = "\n"
		}
		for _, l := range strings.Split(string(data), "\n") {
			if e := entryOf(l); e != "" {
				existing[e] = true
			}
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var added []string
	for _, h := range hosts {
		if existing[h] {
			continue
		}
		if _, err := fmt.Fprintf(f, "%s%s  # added %s\n", sep, h, now.Format("2006-01-02")); err != nil {
			return added, err
		}
		sep = ""
		existing[h] = true
		added = append(added, h)
	}
	return added, nil
}

// addedRe is the note AddHosts leaves behind an entry.
var addedRe = regexp.MustCompile(`#.*\badded ([0-9]{4}-[0-9]{2}-[0-9]{2})\b`)

// addedDates reads from an allowlist file since when its entries are on
// the list: the day AddHosts wrote behind each of them. A line somebody
// wrote by hand has none.
func addedDates(path string) map[string]string {
	dates := map[string]string{}
	data, err := os.ReadFile(path)
	if err != nil {
		return dates
	}
	for _, l := range strings.Split(string(data), "\n") {
		if m := addedRe.FindStringSubmatch(l); m != nil && entryOf(l) != "" {
			dates[entryOf(l)] = m[1]
		}
	}
	return dates
}

// blockedBefore says for an entry `ocbox allow` adds how often the proxy
// denied what it opens (hits: the denied requests of the last two hours).
// The name often comes from the agent ("please run ocbox allow …"): this
// is the one thing ocbox knows about it, whether the sandbox asked for it.
func blockedBefore(hits []blockedHit, entry string) string {
	n := 0
	for _, hit := range hits {
		// an entry without a port opens 80 and 443, one with a port only that
		for _, asked := range []string{hit.Host, allowArg(hit.Host)} {
			if host, err := NormalizeHost(asked); err == nil && coversHost(entry, host) {
				n++
				break
			}
		}
	}
	if n == 0 {
		return "not blocked in the last 2h: no session asked for it"
	}
	return fmt.Sprintf("blocked in the last 2h (%d)", n)
}

// RemoveHosts drops the given entries from the file. Returns the removed ones.
func RemoveHosts(path string, hosts []string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	drop := map[string]bool{}
	for _, h := range hosts {
		drop[h] = true
	}
	var kept []string
	var removed []string
	for _, l := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		if e := entryOf(l); e != "" && drop[e] {
			removed = append(removed, e)
			continue
		}
		kept = append(kept, l)
	}
	out := strings.Join(kept, "\n")
	if out != "" {
		out += "\n"
	}
	return removed, os.WriteFile(path, []byte(out), 0o644)
}

// HostCount is one line of `ocbox blocked`: host:port, count, last time.
type HostCount struct {
	Host  string
	Count int
	Last  string
}

// ParseBlocked extracts denied host:port pairs from the proxy access log.
// The port matters: the proxy also refuses allowlisted hosts on ports
// outside Safe_ports (squid.conf). Line format (logformat "sandbox"):
//
//	2026-12-09T20:17:20 172.19.0.4 TCP_DENIED/403 GET http://example.com/ - - -
//	2026-12-09T20:17:20 172.19.0.4 TCP_TUNNEL/403 CONNECT example.com:443 - splice -
//	2026-12-09T20:17:20 172.19.0.4 NONE_NONE/200 CONNECT cdn.example:443 - terminate example.com
//
// The last line is a TLS handshake that asked for a name that is not on the
// list, inside a CONNECT to a host that is: it counts for that name.
func ParseBlocked(logs string) []HostCount { return countHits(parseBlockedHits(logs)) }
