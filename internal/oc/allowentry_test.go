package oc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What is made of digits and dots goes to Squid as an address, and Squid
// ends itself over one it cannot read (seen with Squid 6.14: "FATAL:
// Bungled … acl allow_ips dst" for 10.0.0.0/99). Such an entry is no entry.
func TestNormalizeHostAddresses(t *testing.T) {
	for _, bad := range []string{"999.1.1.1", "10.0.0.0/99", "1.2.3", "1.2.3.4.5", "1.2.3.4/33", "10.0.0.0/99:80", "256.0.0.1:8080", "1..2.3"} {
		if got, err := NormalizeHost(bad); err == nil {
			t.Errorf("NormalizeHost(%q) = %q, want error", bad, got)
		}
	}
	for in, want := range map[string]string{
		"10.0.0.5/8":       "10.0.0.5/8", // as written: `ocbox disallow` finds it again
		"192.168.1.10":     "192.168.1.10",
		"0.0.0.0/0":        "0.0.0.0/0",
		"10.1.2.3:4000":    "10.1.2.3:4000",
		"10.20.0.0/16:443": "10.20.0.0/16:443",
		"1.example.com":    "1.example.com",
	} {
		if got, err := NormalizeHost(in); err != nil || got != want {
			t.Errorf("NormalizeHost(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestEntryRisk(t *testing.T) {
	for entry, want := range map[string][2]string{
		// one host or a small network: nothing to say
		"registry.npmjs.org":         {"", ""},
		".example.com":               {"", ""},
		"repo.example.internal:8081": {"", ""},
		"10.20.0.0/16":               {"", ""},
		"192.168.1.10:8000":          {"", ""},
		"8.8.8.8":                    {"", ""},
		// the proxy never connects there
		"127.0.0.1":          {"loopback", ""},
		"127.0.0.0/8":        {"loopback", ""},
		"127.8.9.1:3000":     {"loopback", ""},
		"0.0.0.0":            {"this host", ""},
		"169.254.169.254":    {"link-local", ""},
		"169.254.0.0/16:80":  {"link-local", ""},
		"localhost":          {"loopback", ""},
		"localhost:3000":     {"loopback", ""},
		"app.localhost":      {"loopback", ""},
		".localhost":         {"loopback", ""},
		"ocbox-fetch:8000":   {"container of ocbox", ""},
		"ocbox-llm:8080":     {"container of ocbox", ""},
		"ocbox-proxy":        {"container of ocbox", ""},
		"ocbox-fetch-egress": {"container of ocbox", ""},
		// opens more than a host on the internet
		".com":            {"", "every host under .com"},
		".internal:8443":  {"", "every host under .internal"},
		"0.0.0.0/0":       {"", "every IPv4 address"},
		"10.0.0.0/8":      {"", "16777216 addresses"},
		"128.0.0.0/1:443": {"", "2147483648 addresses"},
		"nexus:8081":      {"", "has no dot"},
		"com":             {"", "has no dot"},
		"ocbox-app-1":     {"", "has no dot"},
		// the computer itself, by the names it has in a container: only
		// `ocbox forward` leads there
		"host.docker.internal":         {"this computer itself", ""},
		"host.docker.internal:3000":    {"this computer itself", ""},
		"gateway.docker.internal":      {"this computer itself", ""},
		"host.containers.internal:443": {"this computer itself", ""},
		"host.lima.internal":           {"this computer itself", ""},
		".docker.internal":             {"this computer itself", ""},
		"x.host.docker.internal:80":    {"this computer itself", ""},
		// not such a name
		"docker.internal.example.com": {"", ""},
		"mydocker.internal":           {"", ""},
	} {
		never, broad := EntryRisk(entry)
		if (want[0] == "") != (never == "") || !strings.Contains(never, want[0]) {
			t.Errorf("EntryRisk(%q): never = %q, want %q", entry, never, want[0])
		}
		if (want[1] == "") != (broad == "") || !strings.Contains(broad, want[1]) {
			t.Errorf("EntryRisk(%q): broad = %q, want %q", entry, broad, want[1])
		}
	}
}

// `ocbox allow` often runs because the agent asked for it. An entry the
// proxy never connects to is refused (it would look allowed and not work),
// and one that opens more than a host is added only after a yes that names
// what it opens.
func TestAllowLooksAtTheEntry(t *testing.T) {
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").
		on("exec ocbox-proxy reload-allowlist", 0, "allowlist: 1 domains\n")
	a, out := f.app()
	proj, _ := filepath.EvalSymlinks(t.TempDir())
	t.Chdir(proj)
	list := ProjectAllowlist(a.S.ConfigDir, HomeKey(ProjectRoot(proj, ExecGit)))
	have := func() string { return strings.Join(ReadAllowlist(list), " ") }

	for entry, want := range map[string]string{
		"localhost:3000":            "ocbox forward 3000",
		"127.0.0.1":                 "ocbox forward <port>",
		"http://169.254.169.254/":   "link-local",
		"ocbox-fetch:8000":          "container of ocbox",
		"https://app.localhost:443": "ocbox forward 443",
		// the computer itself by its names in a container: only `ocbox
		// forward` leads there
		"host.docker.internal:3000":      "ocbox forward 3000",
		"http://gateway.docker.internal": "this computer itself",
		".docker.internal":               "ocbox forward <port>",
	} {
		err := a.Allow([]string{"ok.example", entry})
		if err == nil || !strings.Contains(err.Error(), "not added") || !strings.Contains(err.Error(), want) {
			t.Errorf("allow %s: %v, want a refusal with %q", entry, err, want)
		}
	}
	if have() != "" {
		t.Errorf("written although one entry was refused: %q", have())
	}

	// without a terminal a broad entry is not added
	a.Stdin = strings.NewReader("y\n")
	if err := a.Allow([]string{".com"}); err == nil || !strings.Contains(err.Error(), "without a terminal") || !strings.Contains(err.Error(), "every host under .com") {
		t.Errorf("no terminal: %v", err)
	}
	// with one: the question names what the entry opens; Enter is a no
	a.tty = true
	for _, answer := range []string{"\n", "n\n", ""} {
		out.Reset()
		a.Stdin = strings.NewReader(answer)
		if err := a.Allow([]string{"ok.example", ".com"}); err == nil || !strings.Contains(err.Error(), "nothing allowed") {
			t.Errorf("answer %q: %v", answer, err)
		}
		if !strings.Contains(out.String(), "ocbox: this entry opens every host under .com\n  .com\n") || !strings.Contains(out.String(), "[y/N]") {
			t.Errorf("answer %q: the question does not say what the entry opens:\n%s", answer, out)
		}
	}
	if have() != "" {
		t.Errorf("written without a yes: %q", have())
	}
	// two such entries: two questions, each answered on its own line
	out.Reset()
	a.Stdin = strings.NewReader("y\ny\n")
	if err := a.Allow([]string{"nexus:8081", ".dev", "ok.example"}); err != nil {
		t.Fatal(err)
	}
	if have() != "nexus:8081 .dev ok.example" {
		t.Errorf("after two yes: %q", have())
	}
	if n := strings.Count(out.String(), "[y/N]"); n != 2 {
		t.Errorf("%d questions, want 2:\n%s", n, out)
	}
	// a yes to the first, a no to the second: nothing of this call is added
	a.Stdin = strings.NewReader("y\nn\n")
	if err := a.Allow([]string{".org", "10.0.0.0/8"}); err == nil {
		t.Error("added although the second answer was no")
	}
	if strings.Contains(have(), ".org") {
		t.Errorf("partially written: %q", have())
	}
	// whatever is in a list can be removed again, also what allow refuses now
	writeFile(t, list, "localhost:3000\n10.0.0.0/99\nok.example\n")
	if err := a.Disallow([]string{"localhost:3000", "10.0.0.0/99"}); err != nil {
		t.Fatal(err)
	}
	if have() != "ok.example" {
		t.Errorf("after disallow: %q", have())
	}
}

// A file of the project (the agent can write it) never brings an entry that
// opens more than a host: between ten registries it would be one line in a
// yes/no question.
func TestProjectRequestTakesOnlyHosts(t *testing.T) {
	raw := "registry.npmjs.org\n.com\nlocalhost:3000\n0.0.0.0/0\nhost.docker.internal:3000\nnexus:8081\n" +
		"10.20.0.0/16\nrepo.example.internal:8081\nnot a host\n999.1.1.1\n169.254.169.254\nocbox-fetch:8000\n.npmjs.org\n"
	hosts, skipped := parseRequest([]byte(raw))
	if got := strings.Join(hosts, " "); got != "registry.npmjs.org 10.20.0.0/16 repo.example.internal:8081 .npmjs.org" {
		t.Errorf("hosts = %q", got)
	}
	why := map[string]string{}
	for _, s := range skipped {
		why[s.Entry] = s.Why
	}
	for entry, want := range map[string]string{
		".com":                      "ocbox allow .com",
		"0.0.0.0/0":                 "every IPv4 address",
		"host.docker.internal:3000": "never connects",
		"nexus:8081":                "ocbox allow nexus:8081",
		"localhost:3000":            "never connects",
		"169.254.169.254":           "never connects",
		"ocbox-fetch:8000":          "container of ocbox",
		"not a host":                "not a host",
		"999.1.1.1":                 "not a host",
	} {
		if !strings.Contains(why[entry], want) {
			t.Errorf("%s: %q, want %q", entry, why[entry], want)
		}
	}
	if len(skipped) != 9 {
		t.Errorf("%d lines not taken, want 9: %v", len(skipped), skipped)
	}
	// what `ocbox allow` refuses gets no pointer to it
	for _, e := range []string{"localhost:3000", "host.docker.internal:3000"} {
		if strings.Contains(why[e], "ocbox allow") {
			t.Errorf("pointer to a command that refuses: %q", why[e])
		}
	}

	// at the start of a session: the question lists only the hosts, the
	// rest is named above it
	f := newFakeDocker(t)
	a, out := f.app()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	writeFile(t, filepath.Join(root, ProjectDir, projectRequestName), raw)
	key := HomeKey(root)
	a.tty, a.Stdin = true, strings.NewReader("y\n")
	if err := a.askProjectRequest(root, key); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, key)), " "); got != "registry.npmjs.org 10.20.0.0/16 repo.example.internal:8081 .npmjs.org" {
		t.Errorf("allowed after the yes: %q", got)
	}
	question := out.String()[strings.Index(out.String(), "asks for network access"):]
	for _, no := range []string{".com\n", "localhost", "0.0.0.0/0", "host.docker.internal", "nexus"} {
		if strings.Contains(question, no) {
			t.Errorf("the question lists %q:\n%s", no, question)
		}
	}
	if !strings.Contains(out.String(), "not taken (9)\n") || !strings.Contains(out.String(), "\n  .com: opens every host under .com (") {
		t.Errorf("nothing said about the entries that were not taken:\n%s", out)
	}
}

// `ocbox allow` without a host offers what the proxy refused. A name the
// sandbox asked for is no reason to skip the look at the entry: the list
// does not offer what allow refuses, and a broad one still asks.
func TestAllowFromBlockedLooksAtTheEntry(t *testing.T) {
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").on("logs --timestamps", 0,
		"2026-12-13T10:13:00Z x 172.19.0.4 TCP_DENIED/403 CONNECT localhost:443 -\n"+
			"2026-12-13T10:13:01Z x 172.19.0.4 TCP_DENIED/403 CONNECT nexus:443 -\n"+
			"2026-12-13T10:13:02Z x 172.19.0.4 TCP_DENIED/403 CONNECT ocbox-fetch:8000 -\n")
	a, out := f.app()
	a.tty = true
	a.Stdin = strings.NewReader("a\nn\n")
	err := a.Allow([]string{"-g"})
	if strings.Contains(out.String(), "localhost") || strings.Contains(out.String(), "ocbox-fetch") {
		t.Errorf("offered what allow refuses:\n%s", out)
	}
	if err == nil || !strings.Contains(out.String(), "this entry has no dot: a host of the local network or a container\n  nexus\n") {
		t.Errorf("no question for the name without a dot: %v\n%s", err, out)
	}
	if got := ReadAllowlist(UserAllowlist(a.S.ConfigDir)); len(got) != 0 {
		t.Errorf("allowed %v", got)
	}
}

// `ocbox allow` and the proxy refuse the same names of the computer itself:
// the list is written down twice (hostDomains, this_computer in squid.conf).
func TestHostDomainsMatchTheProxy(t *testing.T) {
	conf, err := os.ReadFile(filepath.Join("..", "..", "proxy", "squid.conf"))
	if err != nil {
		t.Fatal(err)
	}
	want := "acl this_computer dstdomain -n ." + strings.Join(hostDomains, " .")
	if !strings.Contains(string(conf), "\n"+want+"\n") {
		t.Errorf("proxy/squid.conf lacks the line %q", want)
	}
	for _, rule := range []string{"http_access deny !CONNECT this_computer", "http_access allow CONNECT this_computer"} {
		if !strings.Contains(string(conf), "\n"+rule+"\n") {
			t.Errorf("proxy/squid.conf lacks the rule %q", rule)
		}
	}
	// before every allow rule
	if strings.Index(string(conf), "http_access deny !CONNECT this_computer") > strings.Index(string(conf), "include /run/squid/allow-ports.conf") {
		t.Error("the rule for the computer itself comes after an allow rule")
	}
}
