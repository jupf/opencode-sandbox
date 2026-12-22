package oc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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

func TestAllowArg(t *testing.T) {
	for in, want := range map[string]string{"a.example:443": "a.example", "a.example:80": "a.example",
		"a.example:8443": "a.example:8443", "a.example": "a.example"} {
		if got := allowArg(in); got != want {
			t.Errorf("allowArg(%q) = %q", in, got)
		}
	}
}

func TestBlockedHints(t *testing.T) {
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n")
	a, out := f.app()
	if err := a.Blocked([]string{"2h"}); err != nil || !strings.Contains(out.String(), "in the last 2h") {
		t.Errorf("empty: %v %q", err, out.String())
	}
	out.Reset()
	f2 := newFakeDocker(t)
	f2.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").
		on("logs", 0, "2026-12-09T20:17:20 172.19.0.4 TCP_DENIED/403 CONNECT docs.example.com:443 -\n"+
			"2026-12-09T20:17:21 172.19.0.4 TCP_DENIED/403 CONNECT llm.example.internal:4000 -\n")
	a, out = f2.app()
	if err := a.Blocked([]string{"2h"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"  ocbox allow docs.example.com\n", "  ocbox allow llm.example.internal:4000\n", "no restart needed"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %q", want, out.String())
		}
	}
	f3 := newFakeDocker(t)
	f3.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "false\n")
	a, _ = f3.app()
	if err := a.Blocked([]string{"2h"}); err == nil || !strings.Contains(err.Error(), "ocbox up") {
		t.Errorf("proxy down: %v", err)
	}
}

// Commands that drive docker, with the fake docker CLI (fakedocker_test.go).

func TestAllowAndDisallowProject(t *testing.T) {
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").
		on("exec ocbox-proxy reload-allowlist", 0, "allowlist: 3 domains, 0 ip rules, 0 host:port rules, 1 project session(s)\n")
	a, out := f.app()
	proj, _ := filepath.EvalSymlinks(t.TempDir())
	t.Chdir(proj)
	wd, _ := os.Getwd()
	key := HomeKey(ProjectRoot(wd, ExecGit))

	if err := a.Allow([]string{"https://Docs.Foo.dev/guide", "api.foo.dev:8443"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, key)), " "); got != "docs.foo.dev api.foo.dev:8443" {
		t.Errorf("project list = %q", got)
	}
	if ReadAllowlist(UserAllowlist(a.S.ConfigDir)) != nil {
		t.Error("the global list must stay untouched")
	}
	if len(f.calls("exec ocbox-proxy reload-allowlist")) != 1 || !strings.Contains(out.String(), "allowlist: 3 domains") {
		t.Errorf("proxy not reloaded: %s", out)
	}

	// an invalid host: nothing is written
	if err := a.Allow([]string{"ok.example", "not a host"}); err == nil {
		t.Error("invalid host accepted")
	}
	if strings.Contains(strings.Join(ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, key)), " "), "ok.example") {
		t.Error("partially written")
	}

	out.Reset()
	if err := a.Disallow([]string{"docs.foo.dev", "never.added"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, key)), " "); got != "api.foo.dev:8443" {
		t.Errorf("after disallow = %q", got)
	}
	if !strings.Contains(out.String(), "ocbox: not on the allowlist of this project (1)\n  never.added\n  do: a global entry: ocbox disallow --global <host>\n") {
		t.Errorf("no hint about the missing host: %s", out)
	}
	a.Stdin = strings.NewReader("") // no terminal: no question about blocked hosts
	if err := a.Allow(nil); err != errNoHosts {
		t.Errorf("no hosts: %v", err)
	}
}

func TestAllowGlobal(t *testing.T) {
	f := newFakeDocker(t) // proxy not running: no reload
	a, _ := f.app()
	t.Chdir(t.TempDir())
	if err := a.Allow([]string{"-g", "llm.example.internal:4000"}); err != nil {
		t.Fatal(err)
	}
	if got := ReadAllowlist(UserAllowlist(a.S.ConfigDir)); len(got) != 1 || got[0] != "llm.example.internal:4000" {
		t.Errorf("global list = %v", got)
	}
	if len(f.calls("exec")) != 0 {
		t.Error("reload although the proxy is not running")
	}
	if err := a.Disallow([]string{"--global", "llm.example.internal:4000"}); err != nil {
		t.Fatal(err)
	}
	if got := ReadAllowlist(UserAllowlist(a.S.ConfigDir)); len(got) != 0 {
		t.Errorf("global list = %v", got)
	}
}

func TestDisallowWithoutList(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	t.Chdir(t.TempDir())
	if err := a.Disallow([]string{"x.example"}); err == nil || !strings.Contains(err.Error(), "no allowlist") {
		t.Errorf("error = %v", err)
	}
}
