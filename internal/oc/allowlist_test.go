package oc

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestNormalizeHost(t *testing.T) {
	ok := map[string]string{
		"api.example.com":                    "api.example.com",
		"https://API.example.com:8443/v1/x":  "api.example.com:8443",
		"https://API.example.com/v1/x":       "api.example.com",
		"llm.example.internal:4000":          "llm.example.internal:4000",
		".example.com":                       ".example.com",
		"10.0.0.0/8":                         "10.0.0.0/8",
		"10.0.0.0/8:4000":                    "10.0.0.0/8:4000",
		"http://192.168.1.10:8000/v1/models": "192.168.1.10:8000",
		"mock-llm":                           "mock-llm",
	}
	for in, want := range ok {
		got, err := NormalizeHost(in)
		if err != nil || got != want {
			t.Errorf("NormalizeHost(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "*.example.com", "exa mple.com", "-bad.com", "a..b", "x;rm -rf /", "a.com:0", "a.com:65536", "a.com:04000", "a.com:x", "a.com:"} {
		if got, err := NormalizeHost(bad); err == nil {
			t.Errorf("NormalizeHost(%q) = %q, want error", bad, got)
		}
	}
}

func TestAddRemoveHosts(t *testing.T) {
	p := filepath.Join(t.TempDir(), "allowlist.d", "user.txt")
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	added, err := AddHosts(p, []string{"a.example.com", "b.example.com"}, now)
	if err != nil || len(added) != 2 {
		t.Fatalf("add: %v %v", added, err)
	}
	added, _ = AddHosts(p, []string{"a.example.com", "c.example.com"}, now)
	if !reflect.DeepEqual(added, []string{"c.example.com"}) {
		t.Errorf("second add = %v", added)
	}
	removed, err := RemoveHosts(p, []string{"a.example.com", "nope.example.com"})
	if err != nil || !reflect.DeepEqual(removed, []string{"a.example.com"}) {
		t.Errorf("remove = %v %v", removed, err)
	}
	data, _ := os.ReadFile(p)
	if string(data) != "b.example.com  # added 2026-12-09\nc.example.com  # added 2026-12-09\n" {
		t.Errorf("file content:\n%s", data)
	}
}

func TestParseBlocked(t *testing.T) {
	logs := `2026/12/09 20:17:19| WARNING: HTTP requires the use of Via
2026-12-09T20:17:20 172.19.0.4 TCP_DENIED/403 CONNECT example.com:443 -
2026-12-09T20:17:21 172.19.0.4 TCP_TUNNEL/200 CONNECT registry.npmjs.org:443 registry.npmjs.org
2026-12-09T20:17:22 172.19.0.4 TCP_DENIED/403 GET http://evil.example.org/x?data=1 -
2026-12-09T20:17:23 172.19.0.4 TCP_DENIED/403 CONNECT example.com:443 -
2026-12-09T20:17:24 172.19.0.4 TCP_DENIED/403 POST http://llm.example.internal:11434/v1/chat/completions -
`
	got := ParseBlocked(logs)
	want := []HostCount{{"example.com:443", 2, "2026-12-09T20:17:23"}, {"evil.example.org:80", 1, "2026-12-09T20:17:22"}, {"llm.example.internal:11434", 1, "2026-12-09T20:17:24"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParseBlocked = %v, want %v", got, want)
	}
}

// A list edited by hand may end without a line break.
func TestAddHostsAfterAnOpenLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "list.txt")
	writeFile(t, p, "one.example.org")
	if _, err := AddHosts(p, []string{"two.example.org", "three.example.org"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ReadAllowlist(p), " "); got != "one.example.org two.example.org three.example.org" {
		t.Errorf("list: %s", got)
	}
	if data, _ := os.ReadFile(p); strings.Contains(string(data), "\n\n") {
		t.Errorf("empty line in:\n%s", data)
	}
}
