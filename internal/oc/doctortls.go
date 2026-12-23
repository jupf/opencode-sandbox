package oc

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// `ocbox doctor` checks that the proxy compares the name in the TLS handshake
// of a CONNECT with the allowlist (proxy/squid.conf, "TLS name"). Without
// that check a tunnel to an allowlisted host can ask the server behind it
// for any other site it hosts. The check depends on how the proxy image was
// built (a Squid with OpenSSL, the certificate of the ssl-bump port), and a
// proxy without it still answers every other check of doctor correctly.
//
// The check: the doctor session gets a project allowlist of its own with one
// host name that does not exist (doctorTLSEntry). In the sandbox, curl asks
// the proxy for a tunnel to that host and sends another name in the
// handshake (doctorScript). A proxy that checks answers the CONNECT, reads
// the handshake and ends the connection without ever looking for the host,
// and its log says so: "... CONNECT <allowed>:443 - terminate <other>"
// (tlsNameVerdict). scripts/test-proxy.sh makes the same request against a
// real Squid.

// doctorTLSDomain ends the names of the check: .invalid never resolves
// (RFC 2606).
const doctorTLSDomain = ".ocbox-doctor.invalid"

const (
	tlsNameGood = iota
	tlsNameBad
	tlsNameUntested
)

// doctorTLSEntry allows the host of the check for the doctor session (key:
// the name of its container) and returns the two names. done removes the
// entry again. With err the check cannot run; the names are empty then.
func (a *App) doctorTLSEntry(d *Docker, container, network string) (allowed, other string, done func(), err error) {
	done = func() {}
	list := ProjectAllowlist(a.S.ConfigDir, container)
	if err = os.MkdirAll(filepath.Dir(list), 0o755); err != nil {
		return "", "", done, err
	}
	allowed = fmt.Sprintf("allowed-%d%s", os.Getpid(), doctorTLSDomain)
	other = fmt.Sprintf("other-%d%s", os.Getpid(), doctorTLSDomain)
	content := "# written by 'ocbox doctor' for its check of the TLS name; removed when it ends\n" + allowed + "\n"
	if err = os.WriteFile(list, []byte(content), 0o644); err != nil {
		return "", "", done, err
	}
	unregister, err := a.registerSession(d, container, network, container)
	if err != nil {
		_ = os.Remove(list)
		return "", "", done, err
	}
	return allowed, other, func() {
		_ = os.Remove(list)
		unregister()
	}, nil
}

// tlsNameVerdict reads in the proxy log what became of the request of the
// check: the lines of a CONNECT to allowed.
func tlsNameVerdict(logs, allowed, other string) (verdict string, state int) {
	cut, refused := false, false
	for _, l := range strings.Split(logs, "\n") {
		f := strings.Fields(l)
		// time, client, result/status, method, target, server, what happened
		// to the handshake, its name (logformat in squid.conf)
		if len(f) < 5 || f[3] != "CONNECT" || f[4] != allowed+":443" {
			continue
		}
		switch {
		case len(f) >= 8 && f[6] == "terminate" && f[7] == other:
			cut = true
		case strings.HasSuffix(f[2], "/403"):
			refused = true // before the proxy had loaded the entry
		case len(f) >= 8 && f[6] == "splice" && f[7] == other:
			return "NOT ACTIVE (bad! the proxy passed on a TLS handshake that asked for another name than the allowlisted host of the tunnel)", tlsNameBad
		default:
			return "NOT ACTIVE (bad! the proxy does not read the name in the TLS handshake of a tunnel)", tlsNameBad
		}
	}
	switch {
	case cut:
		return "active (good: a handshake for another name than the allowlisted host was cut off)", tlsNameGood
	case refused:
		return "not tested (!) (the proxy did not load the allowlist entry of this check – ocbox restart, then again)", tlsNameUntested
	}
	return "not tested (!) (the request of this check is not in the proxy log: docker logs " + ProxyName + ")", tlsNameUntested
}

// doctorTLSName waits for the request of the check in the proxy log and
// returns the verdict.
func (a *App) doctorTLSName(d *Docker, allowed, other string, setupErr error) (verdict string, state int) {
	if setupErr != nil {
		return "not tested (!) (" + setupErr.Error() + ")", tlsNameUntested
	}
	for i := 0; ; i++ {
		logs, _ := d.Output(true, "logs", "--since", "10m", ProxyName)
		verdict, state = tlsNameVerdict(logs, allowed, other)
		if state == tlsNameBad {
			verdict += " – the proxy image is too old or was not built from this version: " + a.imageAdvice("") + ", then ocbox restart"
		}
		if state != tlsNameUntested || i >= 5 {
			return verdict, state
		}
		time.Sleep(doctorLogWait) // the proxy writes the line when the connection has ended
	}
}

var doctorLogWait = 500 * time.Millisecond

// withoutDoctorHosts drops the names of the TLS check from a list of
// blocked hosts: the proxy refused them on purpose.
func withoutDoctorHosts(hosts []HostCount) []HostCount {
	var out []HostCount
	for _, h := range hosts {
		name, _, _ := strings.Cut(h.Host, ":")
		if !strings.HasSuffix(name, doctorTLSDomain) {
			out = append(out, h)
		}
	}
	return out
}
