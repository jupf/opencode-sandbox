package oc

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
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
//	2026-12-09T20:17:20 172.19.0.4 TCP_DENIED/403 CONNECT example.com:443 -
func ParseBlocked(logs string) []HostCount {
	byHost := map[string]*HostCount{}
	sc := bufio.NewScanner(strings.NewReader(logs))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 || !strings.Contains(f[2], "DENIED") {
			continue
		}
		h, port := f[4], ""
		if i := strings.Index(h, "://"); i >= 0 {
			port = map[string]string{"http": "80", "https": "443"}[h[:i]]
			h = h[i+3:]
		}
		if i := strings.IndexByte(h, '/'); i >= 0 {
			h = h[:i]
		}
		if i := strings.LastIndexByte(h, ':'); i >= 0 {
			h, port = h[:i], h[i+1:]
		}
		if h == "" {
			continue
		}
		if port != "" {
			h += ":" + port
		}
		hc := byHost[h]
		if hc == nil {
			hc = &HostCount{Host: h}
			byHost[h] = hc
		}
		hc.Count++
		hc.Last = f[0]
	}
	res := make([]HostCount, 0, len(byHost))
	for _, hc := range byHost {
		res = append(res, *hc)
	}
	sort.Slice(res, func(i, j int) bool {
		if res[i].Count != res[j].Count {
			return res[i].Count > res[j].Count
		}
		return res[i].Host < res[j].Host
	})
	return res
}
