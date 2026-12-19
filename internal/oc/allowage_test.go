package oc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// `ocbox allowlist` shows since when an entry of the user's own lists is
// there: the day `ocbox allow` wrote behind it. The list built into the
// proxy image and a line written by hand have none.
func TestAllowlistShowsSinceWhen(t *testing.T) {
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").
		on("exec ocbox-proxy sh -c cat /run/squid/allow-domains.txt", 0, ".builtin.example\nmine.example\nbyhand.example\n10.1.0.0/16\nnexus.example:8443\n")
	a, out := f.app()
	day := time.Date(2026, 12, 10, 12, 0, 0, 0, time.Local)
	if _, err := AddHosts(UserAllowlist(a.S.ConfigDir), []string{"mine.example", "nexus.example:8443"}, day); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(UserAllowlist(a.S.ConfigDir), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("byhand.example # for the build\n"); err != nil {
		t.Fatal(err)
	}
	file.Close()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key := HomeKey(ProjectRoot(dir, ExecGit))
	if _, err := addProjectHosts(a.S.ConfigDir, key, dir, []string{"api.example"}, day.AddDate(0, 0, 2)); err != nil {
		t.Fatal(err)
	}
	in(t, dir, func() {
		if err := a.Allowlist(); err != nil {
			t.Fatal(err)
		}
	})
	want := "# global (all projects)\n.builtin.example\nmine.example  # added 2026-12-10\nbyhand.example\n10.1.0.0/16\nnexus.example:8443  # added 2026-12-10\n\n" +
		"# project " + ProjectName(dir) + " (" + dir + ")\napi.example  # added 2026-12-12\n"
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}

	// without the proxy: the user's own entries, with their day
	f = newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 1, "")
	a, out = f.app()
	if _, err := AddHosts(UserAllowlist(a.S.ConfigDir), []string{"mine.example"}, day); err != nil {
		t.Fatal(err)
	}
	in(t, dir, func() {
		if err := a.Allowlist(); err != nil {
			t.Fatal(err)
		}
	})
	if got := out.String(); !strings.Contains(got, "ocbox up)\nmine.example  # added 2026-12-10\n\n# project ") {
		t.Errorf("without the proxy:\n%s", got)
	}
}

// `ocbox allow <host>` says below each entry how often the proxy denied what
// the entry opens in the last two hours: whether the sandbox asked for the
// name at all is what ocbox knows about a name the agent gave.
func TestAllowSaysWhatWasBlocked(t *testing.T) {
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").on("logs --timestamps", 0,
		twoProjectsLog+"2026-12-13T10:13:00Z x 172.19.0.4 TCP_DENIED/403 CONNECT shop-api.example:8443 -\n"+
			"2026-12-13T10:14:00Z x 172.19.0.4 TCP_DENIED/403 GET http://img.shop-cdn.example/a.png -\n")
	a, out, shop := twoProjects(t, f)
	in(t, shop, func() {
		if err := a.Allow([]string{".shop-cdn.example", "shop-api.example", "shop-api.example:8443", "blog-fonts.example"}); err != nil {
			t.Fatal(err)
		}
	})
	name := ProjectName(ProjectRoot(shop, ExecGit))
	for _, want := range []string{
		"ocbox: allowed for project " + name + ": .shop-cdn.example\n  blocked in the last 2h (2)\n",
		// the entry without a port does not open 8443
		"ocbox: allowed for project " + name + ": shop-api.example\n  not blocked in the last 2h: no session asked for it\n",
		"ocbox: allowed for project " + name + ": shop-api.example:8443\n  blocked in the last 2h (1)\n",
		// what another project asked for does not count here
		"ocbox: allowed for project " + name + ": blog-fonts.example\n  not blocked in the last 2h: no session asked for it\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}

	// for all projects the requests of all projects count
	out.Reset()
	if err := a.Allow([]string{"-g", "blog-fonts.example"}); err != nil {
		t.Fatal(err)
	}
	if want := "ocbox: allowed globally: blog-fonts.example\n  blocked in the last 2h (2)\n"; !strings.Contains(out.String(), want) {
		t.Errorf("missing %q in:\n%s", want, out)
	}
}

// Without a running proxy ocbox knows nothing about the name and says
// nothing; a host picked from the list of blocked ones needs no such line.
func TestAllowWithoutProxySaysNoCount(t *testing.T) {
	f := newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 1, "")
	a, out := f.app()
	if err := a.Allow([]string{"-g", "docs.example"}); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, "ocbox: allowed globally: docs.example\n") || strings.Contains(got, "blocked") {
		t.Errorf("got:\n%s", got)
	}

	f = newFakeDocker(t)
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").on("logs --timestamps", 0,
		"2026-12-13T10:13:00Z x 172.19.0.4 TCP_DENIED/403 CONNECT docs.example:443 -\n")
	a, out = f.app()
	a.tty = true
	a.Stdin = strings.NewReader("1\n")
	if err := a.Allow([]string{"-g"}); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, "ocbox: allowed globally: docs.example\n") || strings.Contains(got, "blocked in the last 2h (") {
		t.Errorf("picked from the list:\n%s", got)
	}
}
