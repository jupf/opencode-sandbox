package oc

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseBlockedHitsWithDockerTimestamps(t *testing.T) {
	hits := parseBlockedHits("2026-12-13T20:17:20.123456789Z 2026-12-13T20:17:20 172.19.0.4 TCP_DENIED/403 CONNECT docs.example.com:443 -\n" +
		"2026-12-13T20:17:21 172.20.0.4 TCP_DENIED/403 GET http://a.example/x -\n" +
		"2026-12-13T20:17:22.5Z 2026-12-13T20:17:22 172.19.0.4 TCP_TUNNEL/200 CONNECT pypi.org:443 -\n")
	if len(hits) != 2 || hits[0].Host != "docs.example.com:443" || hits[0].IP != "172.19.0.4" ||
		!hits[0].Time.Equal(time.Date(2026, 12, 13, 20, 17, 20, 123456789, time.UTC)) ||
		hits[1].Host != "a.example:80" || !hits[1].Time.IsZero() || hits[1].When != "2026-12-13T20:17:21" {
		t.Errorf("hits = %+v", hits)
	}
}

// The log lines of a proxy that checks the TLS name (proxy/squid.conf): a
// refused CONNECT, a refused name in the handshake of an allowed CONNECT, and
// what must not count.
func TestParseBlockedHitsTLS(t *testing.T) {
	hits := parseBlockedHits("2026-12-14T20:33:36 172.19.0.4 TCP_TUNNEL/403 CONNECT evil.example:443 - splice -\n" +
		"2026-12-14T20:33:37 172.19.0.4 TCP_DENIED/403 GET http://plain.example/ - - -\n" +
		"2026-12-14T20:33:38 172.19.0.4 NONE_NONE/200 CONNECT pypi.org:443 - terminate front.example\n" +
		"2026-12-14T20:33:39 172.19.0.4 NONE_NONE/200 CONNECT repo.example:8443 - terminate Other.Example\n" +
		// allowed, or nothing a host could be read from
		"2026-12-14T20:33:40 172.19.0.4 NONE_NONE/200 CONNECT pypi.org:443 - splice pypi.org\n" +
		"2026-12-14T20:33:40 172.19.0.4 TCP_TUNNEL/200 CONNECT pypi.org:443 151.101.0.223 splice pypi.org\n" +
		"2026-12-14T20:33:41 172.19.0.4 NONE_NONE/200 CONNECT pypi.org:443 - peek -\n" +
		"2026-12-14T20:33:42 172.19.0.4 NONE_NONE/200 CONNECT pypi.org:443 - terminate -\n" +
		"2026-12-14T20:33:43 172.19.0.4 NONE_NONE/200 CONNECT pypi.org:443 - terminate a%20b%0Ac\n" +
		"2026-12-14T20:33:44 172.19.0.4 TCP_TUNNEL/503 CONNECT down.example:443 - splice down.example\n")
	var got []string
	for _, h := range hits {
		got = append(got, h.Host)
	}
	want := []string{"evil.example:443", "plain.example:80", "front.example:443", "other.example:8443"}
	if !slices.Equal(got, want) {
		t.Errorf("hosts = %q, want %q", got, want)
	}
}

func TestRecordFor(t *testing.T) {
	t0 := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	recs := []sessionRecord{
		{Container: "a", Subnet: "172.19.0.0/16", Key: "shop", Start: t0, End: t0.Add(time.Hour)},
		{Container: "b", Subnet: "172.20.0.0/16", Key: "blog", Start: t0},
		{Container: "c", Subnet: "172.19.0.0/16", Key: "blog", Start: t0.Add(2 * time.Hour)}, // docker handed the subnet out again
	}
	for _, c := range []struct {
		ip   string
		at   time.Duration
		want string
	}{
		{"172.19.0.4", 10 * time.Minute, "shop"},
		{"172.19.0.4", 90 * time.Minute, ""}, // between the two sessions
		{"172.19.0.4", 3 * time.Hour, "blog"},
		{"172.20.0.9", 5 * time.Hour, "blog"}, // still running
		{"172.21.0.4", time.Minute, ""},
		{"172.19.0.4", -time.Hour, ""},
	} {
		got := ""
		if r := recordFor(recs, c.ip, t0.Add(c.at)); r != nil {
			got = r.Key
		}
		if got != c.want {
			t.Errorf("%s at +%v: %q, want %q", c.ip, c.at, got, c.want)
		}
	}
	if r := recordFor(recs, "172.19.0.4", time.Time{}); r == nil || r.Container != "c" {
		t.Errorf("without a time: %+v", r)
	}
}

func TestWebOutcomes(t *testing.T) {
	logs := "2026-12-13 10:00:00 INFO asking the host: https://a.example/ (from 172.19.0.4)\n" +
		"2026-12-13 10:00:01 INFO denied: https://a.example/ (from 172.19.0.4)\n" +
		"2026-12-13 10:00:02 INFO approved: https://b.example/ (from 172.19.0.4)\n" +
		"2026-12-13 10:00:03 INFO no answer: search len=3 (from 172.19.0.4)\n" +
		"2026-12-13 10:00:04 INFO denied: https://c.example/ (from 172.20.0.4)\n" +
		"2026-12-13 10:00:05 INFO denied: https://old.example/\n"
	if d, n := webOutcomes(logs, "172.19.0.0/16"); d != 1 || n != 1 {
		t.Errorf("denied %d, no answer %d", d, n)
	}
}

func TestSessionSummary(t *testing.T) {
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}}", 0, "true\n").
		on("logs --timestamps", 0, twoProjectsLog).
		on("logs --since", 0, "t INFO denied: https://a.example/ (from 172.19.0.4)\n")
	a, out := f.app()
	root := t.TempDir()
	writeFile(t, filepath.Join(DraftDir(root), "Dockerfile"), "FROM x\n")
	start := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	if !a.sessionSummary(f.d, root, "172.19.0.0/16", start) {
		t.Fatal("nothing said")
	}
	got := out.String()
	for _, want := range []string{"the proxy blocked these hosts in this session", "ocbox allow shop-cdn.example\n",
		"ocbox: web tools were refused in this session: 1 denied\n  do: details: ocbox fetchlog\n", "ocbox project apply"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "blog-fonts") {
		t.Errorf("hosts of another session:\n%s", got)
	}
	if c := f.calls("logs --timestamps"); len(c) != 1 || !hasArgs(c[0].Args, "--since", "2026-12-13T10:00:00Z") {
		t.Errorf("logs: %v", c)
	}
	// a quiet session says nothing
	f2 := newFakeDocker(t)
	f2.on("inspect -f {{.State.Running}}", 0, "true\n")
	a, out = f2.app()
	if a.sessionSummary(f2.d, t.TempDir(), "172.19.0.0/16", start) || out.Len() != 0 {
		t.Errorf("quiet session: %q", out.String())
	}
}
