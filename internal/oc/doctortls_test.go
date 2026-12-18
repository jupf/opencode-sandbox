package oc

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// no waiting for the proxy log in tests
func init() { doctorLogWait = 0 }

// doctorTLSGood lets the fake docker answer like a proxy that cut the
// request of the TLS name check off.
func doctorTLSGood(f *fakeDocker) *fakeDocker {
	allowed := fmt.Sprintf("allowed-%d%s", os.Getpid(), doctorTLSDomain)
	other := fmt.Sprintf("other-%d%s", os.Getpid(), doctorTLSDomain)
	return f.on("network inspect -f {{range .IPAM.Config}}{{.Subnet}} {{end}}", 0, "172.30.0.0/16 \n").
		on("network inspect -f {{range .Containers}}", 0, "ocbox-proxy 172.30.0.2/16\nocbox-fetch 172.30.0.3/16\nocbox-llm 172.30.0.4/16\nocbox-app-1 172.30.0.5/16\n").
		on("logs --since 10m "+ProxyName, 0,
			"2026-12-14T22:38:51 172.30.0.2 NONE_NONE/200 CONNECT "+allowed+":443 - terminate "+other+"\n")
}

// The lines are those of a real Squid with proxy/squid.conf
// (scripts/test-proxy.sh makes the same request).
func TestTLSNameVerdict(t *testing.T) {
	const allowed, other = "allowed-7.ocbox-doctor.invalid", "other-7.ocbox-doctor.invalid"
	unrelated := "2026-12-14T22:38:51 172.30.0.2 TCP_TUNNEL/403 CONNECT example.com:443 - splice -\n" +
		"2026-12-14T22:38:51 172.31.0.2 NONE_NONE/200 CONNECT allowed-8.ocbox-doctor.invalid:443 - terminate other-8.ocbox-doctor.invalid\n"
	cases := []struct {
		name, logs string
		state      int
		want       string
	}{
		{"cut off", "2026-12-14T22:38:51 172.30.0.2 NONE_NONE/200 CONNECT " + allowed + ":443 - terminate " + other + "\n",
			tlsNameGood, "active (good"},
		{"entry loaded late", "2026-12-14T22:38:50 172.30.0.2 TCP_TUNNEL/403 CONNECT " + allowed + ":443 - splice -\n" +
			"2026-12-14T22:38:51 172.30.0.2 NONE_NONE/200 CONNECT " + allowed + ":443 - terminate " + other + "\n",
			tlsNameGood, "active (good"},
		{"name passed on", "2026-12-14T22:38:51 172.30.0.2 NONE_NONE/200 CONNECT " + allowed + ":443 - splice " + other + "\n" +
			"2026-12-14T22:38:51 172.30.0.2 TCP_TUNNEL/503 CONNECT " + allowed + ":443 - splice " + other + "\n",
			tlsNameBad, "passed on a TLS handshake"},
		{"plain tunnel", "2026-12-14T22:38:51 172.30.0.2 TCP_TUNNEL/503 CONNECT " + allowed + ":443 - - -\n",
			tlsNameBad, "does not read the name"},
		{"log format of an old image", "2026-12-14T22:38:51 172.30.0.2 TCP_TUNNEL/503 CONNECT " + allowed + ":443 -\n",
			tlsNameBad, "does not read the name"},
		{"another name was cut off", "2026-12-14T22:38:51 172.30.0.2 NONE_NONE/200 CONNECT " + allowed + ":443 - terminate -\n",
			tlsNameBad, "does not read the name"},
		{"entry never loaded", "2026-12-14T22:38:51 172.30.0.2 TCP_TUNNEL/403 CONNECT " + allowed + ":443 - splice -\n",
			tlsNameUntested, "did not load the allowlist entry"},
		{"nothing", "", tlsNameUntested, "not in the proxy log"},
	}
	for _, c := range cases {
		verdict, state := tlsNameVerdict(unrelated+c.logs, allowed, other)
		if state != c.state || !strings.Contains(verdict, c.want) {
			t.Errorf("%s: state %d, %q – want state %d with %q", c.name, state, verdict, c.state, c.want)
		}
		if (state == tlsNameUntested) != strings.Contains(verdict, "(!)") || (state == tlsNameBad) != strings.Contains(verdict, "(bad!") {
			t.Errorf("%s: marks do not fit the state: %q", c.name, verdict)
		}
	}
}

// doctor allows one host for its own session only, passes the two names to
// the check in the container, and removes the entry again
func TestDoctorChecksTheTLSName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the temp dir is below %LOCALAPPDATA%")
	}
	pid := os.Getpid()
	allowed := fmt.Sprintf("allowed-%d%s", pid, doctorTLSDomain)
	other := fmt.Sprintf("other-%d%s", pid, doctorTLSDomain)
	name := fmt.Sprintf("ocbox-doctor-%d", pid)
	run := func(logs string) (*fakeDocker, *App, string, error) {
		f := newFakeDocker(t).on("inspect -f {{.State.Running}}", 0, "true\n").
			on("network inspect -f {{range .Containers}}", 0, "ocbox-proxy 172.30.0.2/16\nocbox-fetch 172.30.0.3/16\nocbox-llm 172.30.0.4/16\n").
			on("network inspect -f {{range .IPAM.Config}}{{.Subnet}} {{end}}", 0, "172.30.0.0/16 \n").
			on("logs --since 10m "+ProxyName, 0, logs).
			on("logs --timestamps --since 10m "+ProxyName, 0,
				"2026-12-14T22:38:51.1Z 2026-12-14T22:38:51 172.30.0.2 NONE_NONE/200 CONNECT "+allowed+":443 - terminate "+other+"\n"+
					"2026-12-14T22:38:51.1Z 2026-12-14T22:38:51 172.30.0.2 TCP_TUNNEL/403 CONNECT "+allowed+":443 - splice -\n")
		a, out := f.app()
		a.S.Fetch = false
		writeFile(t, filepath.Join(a.S.ConfigDir, "env"), "OCBOX_LLM_API_KEY=sk-1\n")
		t.Chdir(t.TempDir())
		err := a.Doctor()
		return f, a, out.String(), err
	}
	f, a, out, err := run("2026-12-14T22:38:51 172.30.0.2 NONE_NONE/200 CONNECT " + allowed + ":443 - terminate " + other + "\n")
	if err != nil || !strings.Contains(out, "TLS name check of the proxy:            active (good") {
		t.Fatalf("doctor: %v\n%s", err, out)
	}
	if !strings.HasSuffix(out, "ocbox: all good\n  do: cd <project> && ocbox\n") {
		t.Errorf("no verdict:\n%s", out)
	}
	// the names of the check are not listed as blocked hosts
	if strings.Contains(out, "blocked by the proxy") {
		t.Errorf("the check's own names are listed as blocked:\n%s", out)
	}
	runs := f.calls("run --rm")
	if len(runs) != 1 || !hasArgs(runs[0].Args, "-e", "OCBOX_TLS_ALLOWED="+allowed) || !hasArgs(runs[0].Args, "-e", "OCBOX_TLS_OTHER="+other) {
		t.Errorf("docker run lacks the names of the check: %v", runs)
	}
	// the proxy was told to load the entry and, at the end, to drop it
	if n := len(f.calls("exec " + ProxyName + " reload-allowlist")); n != 2 {
		t.Errorf("proxy reloads = %d, want 2", n)
	}
	for _, p := range []string{ProjectAllowlist(a.S.ConfigDir, name), filepath.Join(sessionDir(a.S.DataDir), name+".txt")} {
		if fileExists(p) {
			t.Errorf("left behind: %s", p)
		}
	}
	// a proxy that lets the other name through: doctor fails
	_, _, out, err = run("2026-12-14T22:38:51 172.30.0.2 NONE_NONE/200 CONNECT " + allowed + ":443 - splice " + other + "\n")
	if err == nil || !strings.Contains(out, "NOT ACTIVE (bad!") {
		t.Errorf("doctor passed a proxy without the check: %v\n%s", err, out)
	}
	// no line in the log: a problem, not a failure
	_, _, out, err = run("")
	if err != nil || !strings.Contains(out, "not tested (!)") || !strings.Contains(out, "ocbox: problems found (1)\n") {
		t.Errorf("doctor: %v\n%s", err, out)
	}
}

func TestDoctorScriptAsksForAnotherTLSName(t *testing.T) {
	if !strings.Contains(doctorScript, `--connect-to "$OCBOX_TLS_OTHER:443:$OCBOX_TLS_ALLOWED:443" "https://$OCBOX_TLS_OTHER/"`) {
		t.Error("the doctor script does not make the request of the TLS name check")
	}
}
