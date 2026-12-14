package oc

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	hostRe = regexp.MustCompile(`^\.?[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$`)
	ipRe   = regexp.MustCompile(`^[0-9]{1,3}(\.[0-9]{1,3}){3}(/[0-9]{1,2})?$`)
	// CIDR, optionally with port: the "/" is no URL path there
	cidrPortRe = regexp.MustCompile(`^[0-9.]+/[0-9]{1,2}(:[0-9]+)?$`)
)

// NormalizeHost turns user input into an allowlist entry:
// "https://API.example.com/v1" -> "api.example.com" (ports 80 and 443,
// Safe_ports in proxy/squid.conf), "http://llm.example.com:4000/v1" or
// "llm.example.com:4000" -> "llm.example.com:4000" (that port only).
// ".example.com" means the domain plus all subdomains; IPv4 addresses and
// CIDRs are accepted too.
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
	if !hostRe.MatchString(h) && !ipRe.MatchString(h) {
		return "", fmt.Errorf("not a host name / IP: %s", in)
	}
	if port != "" {
		h += ":" + port
	}
	return h, nil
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
	if data, err := os.ReadFile(path); err == nil {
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
		if _, err := fmt.Fprintf(f, "%s  # added %s\n", h, now.Format("2006-01-02")); err != nil {
			return added, err
		}
		existing[h] = true
		added = append(added, h)
	}
	return added, nil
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
