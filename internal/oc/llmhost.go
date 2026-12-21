package oc

import (
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// The LLM server does not belong on the allowlist of the proxy. The sandbox
// talks to the LLM gateway, which lets through a few paths and little else
// (llm/main.go). With the server on the allowlist a process in the sandbox
// reaches every path of it through the proxy: without the key, but a server
// that needs none, or an endpoint that needs none, is then open. So ocbox
// allow refuses the host, a project cannot ask for it, and an entry that is
// already there is named at every start and by ocbox doctor.

// upstreamHost is the server of an LLM URL the way the allowlist names
// hosts: "host", or "host:port" for a port other than the default of the
// scheme. "" for a URL without a host.
func upstreamHost(u string) string {
	p, err := url.Parse(strings.TrimSpace(u))
	if err != nil || p.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(p.Hostname())
	if port := p.Port(); port != "" && !(p.Scheme == "https" && port == "443") && !(p.Scheme == "http" && port == "80") {
		host += ":" + port
	}
	return host
}

// upstreamHostName is the host of an LLM URL without port, lower case and
// without a trailing dot: for the fetcher, which refuses it on every port.
// "" for a URL without a host.
func upstreamHostName(u string) string {
	p, err := url.Parse(strings.TrimSpace(u))
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(p.Hostname()), ".")
}

// coversHost reports whether an allowlist entry lets host (an upstreamHost)
// through: the name, a ".domain" above it, or a network that holds its
// address, each with the same port (none = 80 and 443).
func coversHost(entry, host string) bool {
	if allowlistCovers(entry, host) {
		return true
	}
	split := func(s string) (string, string) {
		if i := strings.LastIndexByte(s, ':'); i >= 0 {
			return s[:i], s[i+1:]
		}
		return s, ""
	}
	eAddr, ePort := split(entry)
	hAddr, hPort := split(host)
	ip := net.ParseIP(hAddr)
	if ip == nil || ePort != hPort {
		return false
	}
	if _, network, err := net.ParseCIDR(eAddr); err == nil {
		return network.Contains(ip)
	}
	return false
}

// llmHost is the LLM server of the gateway image as upstreamHost, "" when
// docker or the image is missing.
func (a *App) llmHost() string {
	if a.llmHostKnown {
		return a.llmHostValue
	}
	if d, err := a.dockerCLI(); err == nil {
		a.llmHostValue = upstreamHost(a.llmUpstream(d))
	}
	a.llmHostKnown = true
	return a.llmHostValue
}

// coveringEntries are the entries of an allowlist file that let host through.
func coveringEntries(path, host string) []string {
	var found []string
	for _, e := range ReadAllowlist(path) {
		if n, err := NormalizeHost(e); err == nil && coversHost(n, host) {
			found = append(found, n)
		}
	}
	return found
}

// dropLLMHost takes the LLM server out of the hosts a project asks for
// (where: the file that asks) and says so.
func (a *App) dropLLMHost(hosts []string, where string) []string {
	llm := a.llmHost()
	if llm == "" {
		return hosts
	}
	var keep []string
	for _, h := range hosts {
		if coversHost(h, llm) {
			a.caution(note("entry ignored: it names the LLM server").at(where + ": " + h).why("warnings"))
			continue
		}
		keep = append(keep, h)
	}
	return keep
}

// llmHostAllowed lists how to remove the allowlist entries that let the LLM
// server through: those for all projects and those of the project key
// ("" = none).
func (a *App) llmHostAllowed(key string) (host string, remove []string) {
	host = a.llmHost()
	if host == "" {
		return "", nil
	}
	for _, e := range coveringEntries(UserAllowlist(a.S.ConfigDir), host) {
		remove = append(remove, "ocbox disallow -g "+e)
	}
	if key != "" {
		for _, e := range coveringEntries(ProjectAllowlist(a.S.ConfigDir, key), host) {
			remove = append(remove, "ocbox disallow "+e)
		}
	}
	return host, remove
}

// teamAllowlistCovers are the entries of the proxy image's own allowlist
// (<repo>/proxy/allowlist.d) that let the server of llmURL through.
func teamAllowlistCovers(repo, llmURL string) []string {
	host := upstreamHost(llmURL)
	if host == "" {
		return nil
	}
	files, _ := filepath.Glob(filepath.Join(repo, "proxy", "allowlist.d", "*.txt"))
	var found []string
	for _, f := range files {
		if _, err := os.Stat(f); err != nil {
			continue
		}
		for _, e := range coveringEntries(f, host) {
			found = append(found, filepath.Base(f)+": "+e)
		}
	}
	return found
}
