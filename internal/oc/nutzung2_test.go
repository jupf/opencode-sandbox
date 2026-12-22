package oc

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Everything in front of -- belongs to ocbox: an unknown word or option never
// starts a session, whether it looks like a typo, an OpenCode command, an
// OpenCode option or a path.
func TestUnknownWordIsAnError(t *testing.T) {
	for word, want := range map[string]string{
		"run":           "command of OpenCode, not of ocbox: run\n  do: pass it on with: ocbox -- run x",
		"models":        "ocbox -- models",
		"frobnicate":    "'ocbox help' lists the commands",
		"../other/repo": "ocbox -- ../other/repo",
		"statsu":        "unknown command \"statsu\"\n  do: ocbox status (",
		"-c":            "options of OpenCode go behind --: ocbox -- -c x",
		"--model":       `unknown option "--model"`,
	} {
		f := newFakeDocker(t)
		a, _ := f.app()
		err := a.Main([]string{word, "x"})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", word, err, want)
		}
		if len(f.calls("")) != 0 {
			t.Errorf("%s: docker was called: %v", word, f.calls(""))
		}
	}
}

func TestCommandHelp(t *testing.T) {
	for _, c := range ocCommands {
		if commandHelp[c] == "" || !strings.HasPrefix(commandHelp[c], "ocbox "+c) {
			t.Errorf("no help text for %q", c)
		}
	}
	for c := range commandHelp {
		if !slices.Contains(ocCommands, c) {
			t.Errorf("help for %q, which is no command", c)
		}
	}
	// --help behind a command shows its help and does nothing else
	for _, args := range [][]string{{"allow", "--help"}, {"allow", "-g", "-h"}, {"shell", "--help"}, {"doctor", "--help"},
		{"pull", "--help"}, {"project", "init", "--help"}, {"help", "allow"}, {"uninstall", "--help"}} {
		f := newFakeDocker(t)
		a, out := f.app()
		if err := a.Main(args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
		cmd := args[0]
		if cmd == "help" {
			cmd = args[1]
		}
		if !strings.HasPrefix(out.String(), "ocbox "+cmd) {
			t.Errorf("%v: output %q", args, out.String())
		}
		if len(f.calls("")) != 0 {
			t.Errorf("%v: docker was called: %v", args, f.calls(""))
		}
	}
	// shell and open hand later arguments on: only the first one is theirs
	if wantsHelp("shell", []string{"-c", "ls --help"}) || wantsHelp("open", []string{"dir", "--help"}) {
		t.Error("--help further back belongs to bash / OpenCode")
	}
	a, _ := newFakeDocker(t).app()
	if err := a.Main([]string{"help", "alow"}); err == nil || !strings.Contains(err.Error(), "ocbox help allow") {
		t.Errorf("help alow: %v", err)
	}
}

func TestVariantOption(t *testing.T) {
	a, out := newFakeDocker(t).app()
	if err := a.Main([]string{"--variant", "node", "help", "up"}); err != nil || a.S.Variant != "node" || !strings.HasPrefix(out.String(), "ocbox up") {
		t.Errorf("--variant node: %v, variant %q, out %q", err, a.S.Variant, out.String())
	}
	a, _ = newFakeDocker(t).app()
	if err := a.Main([]string{"--variant=java", "help", "up"}); err != nil || a.S.Variant != "java" {
		t.Errorf("--variant=java: %v %q", err, a.S.Variant)
	}
	for _, args := range [][]string{{"--variant"}, {"--variant", "cobol"}, {"--variant=", "shell"}} {
		a, _ = newFakeDocker(t).app()
		if err := a.Main(args); err == nil || !strings.Contains(err.Error(), "base node java") {
			t.Errorf("%v: %v", args, err)
		}
	}
}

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

// in runs fn in dir.
func in(t *testing.T, dir string, fn func()) {
	t.Helper()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(old) }()
	fn()
}

const twoProjectsLog = "2026-12-13T10:10:00Z x 172.19.0.4 TCP_DENIED/403 CONNECT shop-cdn.example:443 -\n" +
	"2026-12-13T10:11:00Z x 172.20.0.4 TCP_DENIED/403 CONNECT blog-fonts.example:443 -\n" +
	"2026-12-13T10:12:00Z x 172.20.0.4 TCP_DENIED/403 CONNECT blog-fonts.example:443 -\n"

// twoProjects: an app with sessions of two projects on record; returns the
// directory of the first one ("shop").
func twoProjects(t *testing.T, f *fakeDocker) (*App, *strings.Builder, string) {
	t.Helper()
	a, out := f.app()
	shop, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	dir := sessionHistoryDir(a.S.DataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "s1.json"), `{"container":"s1","subnet":"172.19.0.0/16","key":"`+HomeKey(ProjectRoot(shop, ExecGit))+`","root":"/p/shop","start":"`+t0.Format(time.RFC3339)+`"}`)
	writeFile(t, filepath.Join(dir, "s2.json"), `{"container":"s2","subnet":"172.20.0.0/16","key":"blog-1","root":"/p/blog","start":"`+t0.Format(time.RFC3339)+`"}`)
	return a, out, shop
}

func TestBlockedShowsOnlyTheProject(t *testing.T) {
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").on("logs --timestamps", 0, twoProjectsLog)
	a, out, shop := twoProjects(t, f)
	in(t, shop, func() {
		if err := a.Blocked(nil); err != nil {
			t.Fatal(err)
		}
	})
	got := out.String()
	if !strings.Contains(got, "ocbox allow shop-cdn.example\n") || strings.Contains(got, "blog-fonts") ||
		!strings.Contains(got, "ocbox: more requests were blocked for other projects (2)\n  do: all of them: ocbox blocked -a\n") {
		t.Errorf("project view:\n%s", got)
	}
	out.Reset()
	if err := a.Blocked([]string{"-a", "1d"}); err != nil {
		t.Fatal(err)
	}
	got = out.String()
	if !strings.Contains(got, "# /p/shop\n") || !strings.Contains(got, "# /p/blog\n      2  blog-fonts.example:443") {
		t.Errorf("all projects:\n%s", got)
	}
	if c := f.calls("logs"); len(c) != 2 || !hasArgs(c[1].Args, "--since", "1d") {
		t.Errorf("logs calls: %v", c)
	}
	if err := a.Blocked([]string{"--frob"}); err == nil {
		t.Error("unknown option accepted")
	}
}

func TestAllowWithoutHostOffersBlocked(t *testing.T) {
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").on("logs --timestamps", 0,
		twoProjectsLog+"2026-12-13T10:13:00Z x 172.19.0.4 TCP_DENIED/403 CONNECT shop-api.example:8443 -\n")
	a, out, shop := twoProjects(t, f)
	a.tty = true
	key := HomeKey(ProjectRoot(shop, ExecGit))
	in(t, shop, func() {
		a.Stdin = strings.NewReader("\n")
		if err := a.Allow(nil); err != nil {
			t.Fatal(err)
		}
		if got := ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, key)); len(got) != 0 {
			t.Errorf("Enter allowed %v", got)
		}
		a.Stdin = strings.NewReader("7\n")
		if err := a.Allow(nil); err == nil {
			t.Error("a number outside the list was accepted")
		}
		a.Stdin = strings.NewReader("2\n")
		if err := a.Allow(nil); err != nil {
			t.Fatal(err)
		}
	})
	if strings.Contains(out.String(), "blog-fonts") {
		t.Errorf("hosts of another project offered:\n%s", out)
	}
	got := ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, key))
	// equal counts sort by name: 1 shop-api.example:8443, 2 shop-cdn.example
	if len(got) != 1 || got[0] != "shop-cdn.example" {
		t.Errorf("allowed %v\n%s", got, out)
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

// Proxy and fetcher restart by themselves when their image or settings
// changed, but not under a running session.
func TestInfraRestartsWhenConfigChanged(t *testing.T) {
	const label = `inspect -f {{index .Config.Labels "ocbox-config"}}`
	want := func(a *App, f *fakeDocker) string {
		f.reset()
		if err := a.startInfra(f.d, "ocbox-x", "img", "cfg", "--flag"); err != nil {
			t.Fatal(err)
		}
		c := f.calls("run -d")
		if len(c) != 1 {
			t.Fatalf("not started: %v", f.calls(""))
		}
		for i, arg := range c[0].Args {
			if arg == "--label" && strings.HasPrefix(c[0].Args[i+1], infraConfigLabel+"=") {
				return strings.TrimPrefix(c[0].Args[i+1], infraConfigLabel+"=")
			}
		}
		t.Fatal("no config label")
		return ""
	}
	f := newFakeDocker(t).on("image inspect -f {{.Id}} img", 0, "sha256:1\n")
	a, _ := f.app()
	hash := want(a, f)

	// same config: stays
	f = newFakeDocker(t).on("image inspect -f {{.Id}} img", 0, "sha256:1\n").
		on("inspect -f {{.State.Running}}", 0, "true\n").on(label, 0, hash+"\n")
	a, _ = f.app()
	if err := a.startInfra(f.d, "ocbox-x", "img", "cfg", "--flag"); err != nil || len(f.calls("rm")) != 0 {
		t.Errorf("unchanged container was replaced: %v %v", err, f.calls(""))
	}
	// other settings, no session: replaced
	a, out := f.app()
	if err := a.startInfra(f.d, "ocbox-x", "img", "other", "--flag"); err != nil || len(f.calls("run -d")) != 1 ||
		!strings.Contains(out.String(), "restarting ocbox-x") {
		t.Errorf("changed settings: %v %v %q", err, f.calls(""), out.String())
	}
	// a new image under a running session: stays, and Up would say so
	f = newFakeDocker(t).on("image inspect -f {{.Id}} img", 0, "sha256:2\n").
		on("inspect -f {{.State.Running}}", 0, "true\n").on(label, 0, hash+"\n").on("ps -q", 0, "abc\n")
	a, _ = f.app()
	if err := a.startInfra(f.d, "ocbox-x", "img", "cfg", "--flag"); err != nil || len(f.calls("rm")) != 0 || len(a.infraStale) != 1 {
		t.Errorf("restarted under a session: %v %v stale=%v", err, f.calls(""), a.infraStale)
	}
}

func TestSetupAsksForTheKey(t *testing.T) {
	a, out := newFakeDocker(t).app()
	env := filepath.Join(a.S.ConfigDir, "env")
	writeFile(t, env, "# keys\nOCBOX_LLM_API_KEY=changeme\nOCBOX_SEARCH_API_KEY=s\n")
	a.tty, a.Stdin = true, strings.NewReader("sk 1\n")
	a.askLLMKey()
	if a.llmKey() != "changeme" || !strings.Contains(out.String(), "not saved") {
		t.Errorf("a key with a space was saved: %q", out.String())
	}
	a.Stdin = strings.NewReader("\n")
	a.askLLMKey()
	if a.llmKey() != "changeme" {
		t.Error("Enter changed the key")
	}
	a.Stdin = strings.NewReader("sk-123\n")
	a.askLLMKey()
	data, _ := os.ReadFile(env)
	if string(data) != "# keys\nOCBOX_LLM_API_KEY=sk-123\nOCBOX_SEARCH_API_KEY=s\n" {
		t.Errorf("env = %q", data)
	}
	out.Reset()
	a.Stdin = strings.NewReader("other\n")
	a.askLLMKey() // a key is set: no question
	if out.Len() != 0 || a.llmKey() != "sk-123" {
		t.Errorf("asked again: %q", out.String())
	}
	a.tty = false
	writeFile(t, env, "OCBOX_LLM_API_KEY=changeme\n")
	a.askLLMKey() // no terminal (curl | bash without a tty): no question
	if out.Len() != 0 {
		t.Errorf("asked without a terminal: %q", out.String())
	}
}

func TestDoctorEndsWithAVerdict(t *testing.T) {
	f := newFakeDocker(t).on("run --rm", 0, "LLM server:   https://llm BLOCKED by the proxy (!) – allow it\n")
	a, out := f.app()
	writeFile(t, filepath.Join(a.S.ConfigDir, "env"), "OCBOX_LLM_API_KEY=sk-1\n")
	if err := a.Doctor(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "ocbox: problems found (") || strings.Contains(out.String(), "all good") {
		t.Errorf("doctor:\n%s", out)
	}
	const fetchNets = "inspect -f {{range $k, $v := .NetworkSettings.Networks}}{{println $k}}{{end}} " + FetchName
	f = newFakeDocker(t).on("exec "+FetchName+" sh", 0, "").
		on("inspect -f {{.State.Running}} "+FetchEgressName, 0, "true\n").
		on(fetchNets, 0, NetFetch+"\nocbox-app-1-net\n").on("network inspect -f {{.Internal}}", 0, "true\n")
	doctorTLSGood(f)
	a, out = f.app()
	a.S.DialogPosition = false
	writeFile(t, filepath.Join(a.S.ConfigDir, "env"), "OCBOX_LLM_API_KEY=sk-1\nOCBOX_SEARCH_API_KEY=k\n")
	if err := a.Doctor(); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out.String(), "ocbox: all good\n  do: cd <project> && ocbox\n") ||
		!strings.Contains(out.String(), "the fetcher has no route out") {
		t.Errorf("doctor:\n%s", out)
	}
	// a fetcher in a network with a route out reaches private addresses
	// without its egress: that is a problem, not a note
	f = newFakeDocker(t).on("exec "+FetchName+" sh", 0, "").
		on(fetchNets, 0, NetEgress+"\n"+NetFetch+"\n").
		on("network inspect -f {{.Internal}} "+NetEgress, 0, "false\n").on("network inspect -f {{.Internal}}", 0, "true\n")
	doctorTLSGood(f)
	a, out = f.app()
	a.S.DialogPosition = false
	writeFile(t, filepath.Join(a.S.ConfigDir, "env"), "OCBOX_LLM_API_KEY=sk-1\nOCBOX_SEARCH_API_KEY=k\n")
	if err := a.Doctor(); err == nil || !strings.Contains(err.Error(), "a check of the isolation failed") {
		t.Errorf("doctor must fail for a fetcher with a route out, got %v", err)
	}
	if !strings.Contains(out.String(), "the fetcher is in the network "+NetEgress+", which HAS A ROUTE OUT (bad!") ||
		strings.Contains(out.String(), "all good") {
		t.Errorf("doctor:\n%s", out)
	}
}

func TestStatusNamesTheProjects(t *testing.T) {
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").
		on("ps --filter label=ocbox-sandbox-session=1", 0, "s1\t/p/shop\topencode-sandbox:node\t5 minutes ago\ns2\t/p/blog\topencode-sandbox:full\t2 hours ago\n").
		on("exec ocbox-fetch cat", 0, `{"172.19.0.4": 2}`).
		on("exec ocbox-llm /ocbox-llm usage", 0, `{"s1": 12, "s2": 480, "gone": 1}`+"\n")
	a, out, _ := twoProjects(t, f)
	// s2 runs with limits (a job), s1 without
	writeFile(t, filepath.Join(llmSessionDir(a.S.DataDir), "s2.txt"),
		"ocbox-x 172.20.0.0/16 requests=500 until="+time.Now().Add(2*time.Hour).UTC().Format(time.RFC3339)+"\n")
	if err := a.Status(); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"proxy    running", "fetcher  not running", "sessions (2):",
		"  /p/shop  (opencode-sandbox:node, started 5 minutes ago)  –  12 requests to the model  –  web tools waiting for your answer (2)\n",
		"  /p/blog  (opencode-sandbox:full, started 2 hours ago)  –  480 of 500 requests to the model, until "} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	a, out = newFakeDocker(t).app()
	if err := a.Status(); err != nil || !strings.Contains(out.String(), "no sessions running") {
		t.Errorf("no sessions: %v\n%s", err, out)
	}
}

func TestUninstallAllAsksFirst(t *testing.T) {
	f := newFakeDocker(t).on("image ls", 0, "reg.example/x/opencode-sandbox:full\t2GB\nopencode-sandbox-proxy:latest\t40MB\nnode:24\t1GB\n")
	a, out := f.app()
	a.Stdin = strings.NewReader("n\n")
	if ok, err := a.removeEverything(); ok || err == nil {
		t.Errorf("removed without a terminal: %v %v", ok, err)
	}
	a.tty = true
	writeFile(t, filepath.Join(a.S.ConfigDir, "env"), "OCBOX_LLM_API_KEY=sk-1\n")
	if ok, err := a.removeEverything(); ok || err != nil {
		t.Errorf("n: %v %v", ok, err)
	}
	if !fileExists(filepath.Join(a.S.ConfigDir, "env")) || len(f.calls("rmi")) != 0 {
		t.Error("removed after a no")
	}
	if !strings.Contains(out.String(), "reg.example/x/opencode-sandbox:full  (2GB)") || strings.Contains(out.String(), "node:24") {
		t.Errorf("list:\n%s", out)
	}
	a.Stdin = strings.NewReader("y\n")
	if ok, err := a.removeEverything(); !ok || err != nil {
		t.Fatalf("y: %v %v", ok, err)
	}
	c := f.calls("rmi")
	if fileExists(a.S.ConfigDir) || fileExists(a.S.DataDir) || len(c) != 1 ||
		!hasArgs(c[0].Args, "reg.example/x/opencode-sandbox:full", "opencode-sandbox-proxy:latest") {
		t.Errorf("after yes: %v", c)
	}
	// not under a running session
	f = newFakeDocker(t).on("ps -q --filter label=ocbox-sandbox-session=1", 0, "abc\n")
	a, _ = f.app()
	a.tty, a.Stdin = true, strings.NewReader("y\n")
	if ok, err := a.removeEverything(); ok || err == nil || !strings.Contains(err.Error(), "sessions are still running") {
		t.Errorf("under a session: %v %v", ok, err)
	}
}

// OCBOX_CONFIG_DIR and OCBOX_DATA_DIR can name a folder with other things in
// it: they stay, and the question says so.
func TestUninstallAllLeavesOtherFiles(t *testing.T) {
	a, out := newFakeDocker(t).app()
	shared := t.TempDir()
	a.S.ConfigDir, a.S.DataDir = shared, filepath.Join(shared, "data")
	for _, p := range []string{"env", "settings", "allowlist.d/user.txt", "forward/k.txt", "data/run/llm.env", "data/update-check", "data/homes/k.project"} {
		writeFile(t, filepath.Join(shared, p), "x\n")
	}
	photos, notes := filepath.Join(shared, "photos", "a.jpg"), filepath.Join(shared, "data", "notes.txt")
	writeFile(t, photos, "x")
	writeFile(t, notes, "x")
	a.tty, a.Stdin = true, strings.NewReader("y\n")
	if ok, err := a.removeEverything(); !ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	if !fileExists(photos) || !fileExists(notes) {
		t.Error("removed files that are not from ocbox")
	}
	want := "Not from ocbox, stays (2):\n      " + notes + "\n      " + filepath.Dir(photos) + "\n"
	if !strings.Contains(out.String(), want) {
		t.Errorf("not named:\n%s", out)
	}
	for _, dir := range []string{shared, filepath.Join(shared, "data")} {
		if entries, _ := os.ReadDir(dir); len(entries) > 2 || fileExists(filepath.Join(dir, "env")) || fileExists(filepath.Join(dir, "run")) {
			t.Errorf("left in %s: %v", dir, entries)
		}
	}
}

// Every name the code puts into one of the two folders is on the list of
// what uninstall --all removes.
func TestOwnEntriesAreComplete(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	re := regexp.MustCompile(`(?i)(config|data)Dir, "([a-z.-]+)"`)
	found := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(data), -1) {
			own := map[string][]string{"config": configEntries, "data": dataEntries}[strings.ToLower(m[1])]
			found[m[2]] = true
			if !slices.Contains(own, m[2]) {
				t.Errorf("%s: %s is not on the list", f, m[0])
			}
		}
	}
	for _, name := range slices.Concat(configEntries, dataEntries) {
		if !found[name] {
			t.Errorf("%s: not found in the code", name)
		}
	}
}

// Without --all the containers with the keys go too, unless a session runs.
func TestUninstallEndsTheInfrastructure(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	key := filepath.Join(a.S.DataDir, "run", "llm.env")
	home := filepath.Join(a.S.DataDir, "homes", "k.project")
	writeFile(t, key, "OCBOX_LLM_API_KEY=sk-1\n")
	writeFile(t, home, "/p\n")
	a.removeInfra()
	if c := f.calls("rm"); len(c) != 1 || !hasArgs(c[0].Args, append([]string{"-f"}, allInfra...)...) {
		t.Errorf("containers: %v", c)
	}
	if fileExists(key) || !fileExists(home) {
		t.Errorf("copy of the key kept = %v, home kept = %v", fileExists(key), fileExists(home))
	}
	f = newFakeDocker(t).on("ps --filter label=ocbox-sandbox-session=1", 0, "ocbox-app-1\n")
	a, out := f.app()
	key = filepath.Join(a.S.DataDir, "run", "llm.env")
	writeFile(t, key, "OCBOX_LLM_API_KEY=sk-1\n")
	a.removeInfra()
	if len(f.calls("rm")) != 0 || !fileExists(key) || !strings.Contains(out.String(), "a session is running") {
		t.Errorf("under a session: %v\n%s", f.calls("rm"), out)
	}
}

// lockedBuf: the bell rings from a timer goroutine.
type lockedBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestBell(t *testing.T) {
	var w lockedBuf
	slow := withBell(func(ctx context.Context, _ ApprovalRequest) Answer {
		time.Sleep(80 * time.Millisecond)
		return Allow
	}, 10*time.Millisecond, &w)
	if slow(context.Background(), ApprovalRequest{}) != Allow || w.String() != "\a" {
		t.Errorf("slow answer: %q", w.String())
	}
	var w2 lockedBuf
	fast := withBell(func(context.Context, ApprovalRequest) Answer { return Deny }, time.Hour, &w2)
	if fast(context.Background(), ApprovalRequest{}) != Deny || w2.String() != "" {
		t.Errorf("fast answer rang: %q", w2.String())
	}
}

// The doctor container has a read-only root file system, and OpenCode
// creates its data directory even for --version: it needs a writable home.
func TestDoctorScriptGivesOpenCodeAWritableHome(t *testing.T) {
	if !strings.Contains(doctorScript, "HOME=/tmp/home") || !strings.Contains(doctorScript, "XDG_DATA_HOME=/tmp/home/data") {
		t.Error("opencode --version in the doctor script needs a home under /tmp")
	}
}

// Setup checks the installation only when it has just pulled the images.
// Images that are merely there may be older than this ocbox.
func TestSetupRunsDoctorOnlyAfterAPull(t *testing.T) {
	for _, pull := range []bool{true, false} {
		f := newFakeDocker(t)
		a, out := f.app()
		a.S.Registry = "reg.example/x"
		t.Setenv("OCBOX_INSTALL_DIR", t.TempDir())
		t.Setenv("HOME", t.TempDir())
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("XDG_DATA_HOME", t.TempDir())
		var args []string
		if !pull {
			args = []string{"--no-pull"}
		}
		if err := a.Setup(args); err != nil {
			t.Skipf("setup not possible here: %v", err)
		}
		if got := strings.Contains(out.String(), "Checking the installation"); got != pull {
			t.Errorf("pull=%v: doctor ran = %v\n%s", pull, got, out.String())
		}
		if !pull && !strings.Contains(out.String(), "check:             ocbox doctor") {
			t.Errorf("no doctor step:\n%s", out.String())
		}
	}
}

// From a checkout, setup names the build.conf step while it holds no URL of
// the LLM server. The server needs no allowlist entry: only the LLM gateway
// talks to it.
func TestSetupChecksTheLLMHost(t *testing.T) {
	a, _ := newFakeDocker(t).app()
	repo := t.TempDir()
	if s := a.llmHostSteps(repo); len(s) != 1 || !strings.Contains(s[0], "build.conf") {
		t.Errorf("no build.conf: %q", s)
	}
	writeFile(t, filepath.Join(repo, "build.conf"), "LLM_BASE_URL=http://llm.example.internal:4000/v1\n")
	if s := a.llmHostSteps(repo); s != nil {
		t.Errorf("URL in build.conf: %q", s)
	}
	for _, c := range []struct {
		entry, host string
		want        bool
	}{{".example.com", "example.com", true}, {".example.com", "badexample.com", false}, {".example.com", "a.example.com:4000", false}, {"a.example.com", "b.a.example.com", false}} {
		if got := allowlistCovers(c.entry, c.host); got != c.want {
			t.Errorf("allowlistCovers(%q, %q) = %v", c.entry, c.host, got)
		}
	}
}

// `ocbox open <dir>` passes on only what follows --, like ocbox itself.
func TestOpenPassesOnOnlyBehindDashes(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	if err := a.Open([]string{t.TempDir(), "-c"}); err == nil || !strings.Contains(err.Error(), "[-- <opencode args>]") {
		t.Errorf("err = %v", err)
	}
	if len(f.calls("")) != 0 {
		t.Errorf("docker was called: %v", f.calls(""))
	}
}

// `ocbox project init <variant>` asks for no registry: allowlist.txt lists
// them all as comments and says which ones the variant has no tools for; the
// proxy image allows none.
func TestProjectInitListsTheRegistriesAsComments(t *testing.T) {
	for variant, foreign := range map[string]string{
		"java": "# Node (npm, pnpm, yarn) – not in the variant java",
		"":     "# Java (Maven, Gradle) – not in the variant base", // the default variant of the test settings: base
	} {
		a, _ := newFakeDocker(t).app()
		a.S.DefaultVariant = "base"
		root := t.TempDir()
		if err := a.projectInit(root, variant); err != nil {
			t.Fatal(err)
		}
		hosts, invalid, raw := ProjectRequest(root)
		if len(hosts) != 0 || len(invalid) != 0 {
			t.Errorf("%q: hosts %v, invalid %v", variant, hosts, invalid)
		}
		if strings.Contains(string(raw), "__") || !strings.Contains(string(raw), foreign) || strings.Contains(string(raw), "# Python (pip, uv) –") {
			t.Errorf("%q: template:\n%s", variant, raw)
		}
		for _, h := range RegistryHosts("full") {
			if !strings.Contains(string(raw), "\n# "+h+"\n") {
				t.Errorf("%q: %s is not in the template as a comment", variant, h)
			}
		}
	}
	if got := strings.Join(RegistryHosts("full"), " "); !strings.Contains(got, "api.nuget.org") || !strings.Contains(got, "registry.npmjs.org") {
		t.Errorf("full: %s", got)
	}
	base, err := os.ReadFile(filepath.Join("..", "..", "proxy", "allowlist.d", "00-base.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if entries := ReadAllowlist(filepath.Join("..", "..", "proxy", "allowlist.d", "00-base.txt")); len(entries) != 0 {
		t.Errorf("the proxy image allows hosts of its own: %v\n%s", entries, base)
	}
}

// From a checkout, setup names models.jsonc as a step while it is missing.
func TestSetupNamesTheModelsFile(t *testing.T) {
	repo := t.TempDir()
	if s := modelsSteps(repo); len(s) != 1 || !strings.Contains(s[0], "copy models.example.jsonc to models.jsonc in "+filepath.Join(repo, "image", "opencode")) {
		t.Errorf("missing file: %q", s)
	}
	writeFile(t, filepath.Join(repo, "image", "opencode", "models.jsonc"), "{}")
	if s := modelsSteps(repo); s != nil {
		t.Errorf("file is there: %q", s)
	}
}

// From a checkout, setup names the folder for a company CA while it holds none.
func TestSetupNamesTheCertsFolder(t *testing.T) {
	repo := t.TempDir()
	if s := certSteps(repo); len(s) != 1 || !strings.Contains(s[0], filepath.Join(repo, "image", "certs")) {
		t.Errorf("no certificate: %q", s)
	}
	writeFile(t, filepath.Join(repo, "image", "certs", "company-ca.crt"), "x")
	if s := certSteps(repo); s != nil {
		t.Errorf("a certificate is there: %q", s)
	}
}

func TestSetupOffersTheSearch(t *testing.T) {
	a, out := newFakeDocker(t).app()
	env := filepath.Join(a.S.ConfigDir, "env")
	writeFile(t, env, "OCBOX_LLM_API_KEY=changeme\nOCBOX_SEARCH_PROVIDER=tavily\nOCBOX_SEARCH_API_KEY=\n")
	a.tty = true
	// both questions from one reader: the first must not eat the second line
	a.Stdin = strings.NewReader("sk-1\n2\nbr-1\n")
	a.askLLMKey()
	a.askSearch()
	data, _ := os.ReadFile(env)
	if string(data) != "OCBOX_LLM_API_KEY=sk-1\nOCBOX_SEARCH_PROVIDER=brave\nOCBOX_SEARCH_API_KEY=br-1\n" {
		t.Errorf("env = %q", data)
	}
	out.Reset()
	a.Stdin = strings.NewReader("exa\nx\n")
	a.askSearch() // provider and key are set: no question
	if out.Len() != 0 {
		t.Errorf("asked again: %q", out.String())
	}

	writeFile(t, env, "OCBOX_LLM_API_KEY=k\n") // an env file without the search lines
	a.Stdin = strings.NewReader("Kagi\nkg-1\n")
	a.askSearch()
	data, _ = os.ReadFile(env)
	if string(data) != "OCBOX_LLM_API_KEY=k\nOCBOX_SEARCH_API_KEY=kg-1\nOCBOX_SEARCH_PROVIDER=kagi\n" {
		t.Errorf("env = %q", data)
	}

	for _, in := range []string{"\n", "tavily\n\n", "bing\n", "exa\nk 1\n"} {
		writeFile(t, env, "OCBOX_SEARCH_API_KEY=\n")
		out.Reset()
		a.Stdin = strings.NewReader(in)
		a.askSearch()
		if envValue(env, "OCBOX_SEARCH_API_KEY") != "" {
			t.Errorf("%q saved a key", in)
		}
		if in == "bing\n" && !strings.Contains(out.String(), "unknown search provider") {
			t.Errorf("no word on the unknown provider: %q", out.String())
		}
	}

	a.tty = false
	out.Reset()
	a.askSearch() // no terminal: no question
	if out.Len() != 0 {
		t.Errorf("asked without a terminal: %q", out.String())
	}
}
