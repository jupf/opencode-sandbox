package oc

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestProjectAllowlistFile(t *testing.T) {
	cfg := t.TempDir()
	added, err := addProjectHosts(cfg, "shop-abc", "/p/shop", []string{"docs.foo.dev", "api.baz:8443"}, time.Now())
	if err != nil || len(added) != 2 {
		t.Fatalf("added %v %v", added, err)
	}
	data, _ := os.ReadFile(ProjectAllowlist(cfg, "shop-abc"))
	if !strings.HasPrefix(string(data), "# project: /p/shop\n") {
		t.Errorf("file = %q", data)
	}
	if got := strings.Join(ReadAllowlist(ProjectAllowlist(cfg, "shop-abc")), ","); got != "docs.foo.dev,api.baz:8443" {
		t.Errorf("entries = %s", got)
	}
	// the project file is in a subdirectory: the proxy's global *.txt glob
	// must not pick it up
	if filepath.Dir(ProjectAllowlist(cfg, "k")) == filepath.Dir(UserAllowlist(cfg)) {
		t.Error("project lists must not sit next to the global ones")
	}
	if ReadAllowlist(filepath.Join(cfg, "missing.txt")) != nil {
		t.Error("missing file = no entries")
	}
}

func TestProjectRequest(t *testing.T) {
	root := t.TempDir()
	if h, _, raw, err := ProjectRequest(root); h != nil || raw != nil || err != nil {
		t.Fatal("no request file")
	}
	writeFile(t, filepath.Join(root, ProjectDir, "allowlist.txt"), "# comment\nhttps://Docs.Foo.dev/x\napi.baz:8443  # api\nnot a host\ndocs.foo.dev\n")
	hosts, invalid, raw, err := ProjectRequest(root)
	if got := strings.Join(hosts, ","); got != "docs.foo.dev,api.baz:8443" {
		t.Errorf("hosts = %s", got)
	}
	if len(invalid) != 1 || raw == nil || err != nil {
		t.Errorf("invalid = %v, %v", invalid, err)
	}
	if got := strings.Join(missingHosts(hosts, []string{"docs.foo.dev"}), ","); got != "api.baz:8443" {
		t.Errorf("missing = %s", got)
	}
}

func TestAskProjectRequestNeedsTerminal(t *testing.T) {
	if isTerminal(os.Stdin) {
		t.Skip("stdin is a terminal")
	}
	root, cfg, data := t.TempDir(), t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(root, ProjectDir, "allowlist.txt"), "evil.example\n")
	var out bytes.Buffer
	s := defaultSettings()
	s.ConfigDir, s.DataDir = cfg, data
	a := &App{S: s, Stdin: strings.NewReader("y\n"), Stdout: &out, Stderr: &out}
	if err := a.askProjectRequest(root, "k"); err != nil {
		t.Fatal(err)
	}
	if ReadAllowlist(ProjectAllowlist(cfg, "k")) != nil {
		t.Error("a request must never be allowed without a terminal")
	}
	if fileExists(requestStatePath(data, "k")) {
		t.Error("an unanswered request must be asked again")
	}
}

func TestAllowScope(t *testing.T) {
	s := defaultSettings()
	s.ConfigDir = t.TempDir()
	a := &App{S: s}
	path, key, _, hosts, err := a.allowScope([]string{"-g", "a.example"})
	if err != nil || key != "" || path != UserAllowlist(s.ConfigDir) || len(hosts) != 1 {
		t.Errorf("global: %s %s %v %v", path, key, hosts, err)
	}
	path, key, root, hosts, err := a.allowScope([]string{"a.example", "b.example"})
	if err != nil || key == "" || path != ProjectAllowlist(s.ConfigDir, key) || len(hosts) != 2 || key != HomeKey(root) {
		t.Errorf("project: %s %s %v %v", path, key, hosts, err)
	}
}

// TestReloadAllowlistProjects runs proxy/reload-allowlist.sh on sample lists
// (without Squid) and checks the generated ACLs.
func TestReloadAllowlistProjects(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	tmp := t.TempDir()
	dir := func(p string) string { p = filepath.Join(tmp, p); os.MkdirAll(p, 0o755); return p }
	g, u, out, sess := dir("g"), dir("u"), dir("out"), dir("sessions")
	proj := dir("u/projects")
	writeFile(t, filepath.Join(g, "00.txt"), "registry.npmjs.org\n.example.com\na.example.com\nllm.x:4000\n")
	writeFile(t, filepath.Join(u, "user.txt"), "user.org\n")
	writeFile(t, filepath.Join(proj, "shop-abc.txt"), "# project: /p/shop\nDocs.Foo.dev\n1.2.3.4\napi.baz:8443\n")
	writeFile(t, filepath.Join(proj, "empty-k.txt"), "# project: /p/empty\n")
	writeFile(t, filepath.Join(sess, "ocbox-shop-1.txt"), SessionEntry("172.20.0.0/16", "shop-abc", nil))
	writeFile(t, filepath.Join(sess, "ocbox-empty-2.txt"), SessionEntry("172.21.0.0/16", "empty-k", nil))
	writeFile(t, filepath.Join(sess, "ocbox-none-3.txt"), SessionEntry("172.22.0.0/16", "no-list", nil))
	writeFile(t, filepath.Join(sess, "bad.txt"), "172.23.0.0/16 ../../etc\n")
	writeFile(t, filepath.Join(sess, "bad2.txt"), "all shop-abc\n")
	reload := func() ([]byte, error) {
		cmd := exec.Command(sh, filepath.Join("..", "..", "proxy", "reload-allowlist.sh"))
		cmd.Env = append(os.Environ(), "ALLOWLIST_DIRS="+g+" "+u, "PROJECT_DIR="+proj, "SESSION_DIR="+sess, "ALLOWLIST_OUT="+out, "OWN_NETS=", "HOST_ADDRS=")
		return cmd.CombinedOutput()
	}
	msg, err := reload()
	if err != nil {
		t.Fatalf("%v: %s", err, msg)
	}
	if !strings.Contains(string(msg), "1 project session(s)") {
		t.Errorf("summary: %s", msg)
	}
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(out, name)); return string(b) }
	if got := read("allow-domains.txt"); got != ".example.com\nregistry.npmjs.org\nuser.org\n" {
		t.Errorf("global domains (project entries must not leak in):\n%s", got)
	}
	ports := read("project-ports.conf")
	for _, want := range []string{
		"acl p1_src src 172.20.0.0/16\n",
		"acl p1_hp1_port port 8443\nacl p1_hp1 dstdomain -n api.baz\nacl p1_hp1_name ssl::server_name --client-requested api.baz\n" +
			"http_access allow p1_src p1_hp1_port p1_hp1 !blocked_http mark_allowed\nssl_bump splice tls_step2 p1_src p1_hp1_port p1_hp1_name tls_named !blocked_dst\n",
	} {
		if !strings.Contains(ports, want) {
			t.Errorf("project-ports.conf lacks %q:\n%s", want, ports)
		}
	}
	if strings.Contains(ports, "172.21.") || strings.Contains(ports, "172.22.") || strings.Contains(ports, "172.23.") || strings.Contains(ports, "p2_") {
		t.Errorf("sessions without list / invalid entries must get no ACL:\n%s", ports)
	}
	projects := read("projects.conf")
	for _, want := range []string{
		`acl p1_dom dstdomain -n "` + filepath.Join(out, "p1-domains.txt") + `"` + "\n" +
			`acl p1_name ssl::server_name --client-requested "` + filepath.Join(out, "p1-domains.txt") + `"` + "\n" +
			"http_access allow p1_src Safe_ports p1_dom !blocked_http mark_allowed\nssl_bump splice tls_step2 p1_src Safe_ports p1_name tls_named !blocked_dst\n",
		`acl p1_ip dst "` + filepath.Join(out, "p1-ips.txt") + `"` + "\n" +
			"http_access allow p1_src Safe_ports ip_literal p1_ip !blocked_dst mark_allowed\nssl_bump splice tls_step2 p1_src Safe_ports ip_literal p1_ip\n",
	} {
		if !strings.Contains(projects, want) {
			t.Errorf("projects.conf lacks %q:\n%s", want, projects)
		}
	}
	if got := read("p1-domains.txt"); got != "docs.foo.dev\n" {
		t.Errorf("project domains = %q", got)
	}
	// a session that ended: its rules are gone after the next reload
	os.Remove(filepath.Join(sess, "ocbox-shop-1.txt"))
	if msg, err := reload(); err != nil {
		t.Fatalf("%v: %s", err, msg)
	}
	if read("project-ports.conf") != "" || read("projects.conf") != "" || fileExists(filepath.Join(out, "p1-domains.txt")) {
		t.Error("rules of an ended session must be removed")
	}
}

// A proxy that did not load the session's file knows neither its project
// nor the addresses it must not serve in the session's network: the session
// does not start, and its file is gone again.
func TestSessionStopsWhenProxyReloadFails(t *testing.T) {
	f := newFakeDocker(t)
	f.on("network inspect -f {{range .IPAM.Config}}", 0, "172.31.0.0/16 \n").
		on("network inspect -f {{range .Containers}}", 0, "ocbox-llm 172.31.0.4/16\nocbox-fetch 172.31.0.3/16\nocbox-proxy 172.31.0.2/16\n").
		on("inspect -f {{.State.Running}}", 0, "true\n").
		on("exec ocbox-proxy reload-allowlist", 1, "squid: ERROR: no running copy\n")
	a, _ := f.app()
	_, err := a.registerSession(f.d, "ocbox-app-1", "ocbox-app-1-net", "app-123")
	if err == nil || !strings.HasPrefix(err.Error(), "proxy did not load the allowlists\n") || !strings.Contains(err.Error(), "\n  squid: ERROR: no running copy\n") ||
		!strings.HasSuffix(err.Error(), "\n  do: 'ocbox restart' starts the proxy again") {
		t.Fatalf("want the reload error, got %v", err)
	}
	if fileExists(filepath.Join(sessionDir(a.S.DataDir), "ocbox-app-1.txt")) {
		t.Error("the session file stayed")
	}
}

// reload-allowlist splits the allowlists into Squid ACL files; host:port
// entries become their own ACL pair limited to that port.
func TestReloadAllowlistScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh, awk, sed")
	}
	base, user, out := t.TempDir(), t.TempDir(), t.TempDir()
	// what is made of digits and dots but is no address must not reach
	// Squid: it ends itself over such a line (seen with Squid 6.14)
	os.WriteFile(filepath.Join(base, "00.txt"), []byte(".example.com\na.example.com\n10.0.0.0/8\n999.1.1.1\n10.0.0.0/99\n1.2.3\n"), 0o644)
	os.WriteFile(filepath.Join(user, "user.txt"), []byte("# me\nLLM.example.internal:4000  # litellm\n192.168.1.5:30000\nplain.org\nbad_host:80\nx.org:99999\n.wild.org:8443\n300.1.1.1:80\n1.2.3.4/40:81\n"), 0o644)
	cmd := exec.Command("sh", filepath.Join("..", "..", "proxy", "reload-allowlist.sh"))
	cmd.Env = append(os.Environ(), "ALLOWLIST_DIRS="+base+" "+user, "ALLOWLIST_OUT="+out, "OWN_NETS=172.20.0.0/16 172.31.0.0/16", "HOST_ADDRS=192.168.65.254 fdc4:f303:9324::254")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	read := func(n string) string { b, _ := os.ReadFile(filepath.Join(out, n)); return string(b) }
	if got := read("allow-domains.txt"); got != ".example.com\nplain.org\n" {
		t.Errorf("domains: %q", got)
	}
	if got := read("allow-ips.txt"); got != "10.0.0.0/8\n" {
		t.Errorf("ips: %q", got)
	}
	// every rule as a pair: http_access for the request, ssl_bump for the
	// name in the TLS handshake of a CONNECT (squid.conf)
	want := "acl allow_hp1_port port 8443\nacl allow_hp1 dstdomain -n .wild.org\nacl allow_hp1_name ssl::server_name --client-requested .wild.org\n" +
		"http_access allow allow_hp1_port allow_hp1 !blocked_http mark_allowed\nssl_bump splice tls_step2 allow_hp1_port allow_hp1_name tls_named !blocked_dst\n" +
		"acl allow_hp2_port port 30000\nacl allow_hp2 dst 192.168.1.5\n" +
		"http_access allow allow_hp2_port ip_literal allow_hp2 !blocked_dst mark_allowed\nssl_bump splice tls_step2 allow_hp2_port ip_literal allow_hp2\n" +
		"acl allow_hp3_port port 4000\nacl allow_hp3 dstdomain -n llm.example.internal\nacl allow_hp3_name ssl::server_name --client-requested llm.example.internal\n" +
		"http_access allow allow_hp3_port allow_hp3 !blocked_http mark_allowed\nssl_bump splice tls_step2 allow_hp3_port allow_hp3_name tls_named !blocked_dst\n"
	if got := read("allow-ports.conf"); got != want {
		t.Errorf("ports conf:\n%s\nwant:\n%s", got, want)
	}
	// where the proxy never connects to: loopback, link-local, the metadata
	// endpoints of clouds over IPv6 and the networks it is attached to (here
	// named by the test, else its routes)
	if got := read("blocked-dst.txt"); got != "0.0.0.0/8\n127.0.0.0/8\n169.254.0.0/16\n172.20.0.0/16\n172.31.0.0/16\n192.168.65.254\n::/128\n::1/128\nfd00:c1::a9fe:a9fe\nfd00:ec2::254\nfd20:ce::254\nfdc4:f303:9324::254\nfe80::/10\n" {
		t.Errorf("blocked destinations: %q", got)
	}
}

func TestPruneSessionFiles(t *testing.T) {
	f := newFakeDocker(t)
	f.on("container inspect ocbox-gone-1", 1, "").on("container inspect ocbox-new-2", 1, "")
	data := t.TempDir()
	dir := sessionDir(data)
	os.MkdirAll(dir, 0o755)
	for _, n := range []string{"ocbox-gone-1", "ocbox-new-2", "ocbox-live-3"} {
		os.WriteFile(filepath.Join(dir, n+".txt"), []byte(SessionEntry("172.30.0.0/16", "k", nil)), 0o644)
	}
	hourAgo := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(dir, "ocbox-gone-1.txt"), hourAgo, hourAgo)
	os.Chtimes(filepath.Join(dir, "ocbox-live-3.txt"), hourAgo, hourAgo)
	pruneSessionFiles(f.d, data)
	for n, want := range map[string]bool{"ocbox-gone-1": false, "ocbox-new-2": true, "ocbox-live-3": true} {
		if got := fileExists(filepath.Join(dir, n+".txt")); got != want {
			t.Errorf("%s kept = %v, want %v", n, got, want)
		}
	}
}

func TestRegisterSession(t *testing.T) {
	f := newFakeDocker(t)
	f.on("network inspect -f {{range .IPAM.Config}}", 0, "fd00::/64 172.31.0.0/16 \n")
	a, _ := f.app()
	file := filepath.Join(sessionDir(a.S.DataDir), "ocbox-app-1.txt")

	// nothing runs next to the session and the project has no list of its
	// own: nothing for the proxy to reload
	unregister, err := a.registerSession(f.d, "ocbox-app-1", "ocbox-app-1-net", "app-123")
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(file); string(data) != "172.31.0.0/16 app-123\n" {
		t.Errorf("session file = %q", data)
	}
	unregister()
	if fileExists(file) || len(f.calls("exec ocbox-proxy reload-allowlist")) != 0 {
		t.Error("no reload without a project list, file removed at the end")
	}

	// with a project list the proxy learns the session at start and end
	f.on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n").
		on("network inspect -f {{range .Containers}}", 0, "ocbox-proxy 172.31.0.2/16\n")
	addProjectHosts(a.S.ConfigDir, "app-123", "/p/app", []string{"docs.app.dev"}, time.Now())
	unregister, err = a.registerSession(f.d, "ocbox-app-1", "ocbox-app-1-net", "app-123")
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(file); string(data) != "172.31.0.0/16 app-123 172.31.0.2\n" {
		t.Errorf("session file = %q", data)
	}
	unregister()
	if n := len(f.calls("exec ocbox-proxy reload-allowlist")); n != 2 {
		t.Errorf("reloads = %d, want 2", n)
	}
}

// The proxy is told which addresses in a session network are not the
// sandbox: those of proxy, fetcher and LLM gateway. One of them that runs
// and has no address there stops the session.
func TestSessionNamesInfraAddresses(t *testing.T) {
	f := newFakeDocker(t)
	f.on("network inspect -f {{range .IPAM.Config}}", 0, "172.31.0.0/16 \n").
		on("network inspect -f {{range .Containers}}", 0, "ocbox-llm 172.31.0.4/16\nocbox-app-1 172.31.0.5/16\nocbox-fetch 172.31.0.3/16\nocbox-proxy 172.31.0.2/16\nother bad\n").
		on("inspect -f {{.State.Running}}", 0, "true\n")
	a, _ := f.app()
	unregister, err := a.registerSession(f.d, "ocbox-app-1", "ocbox-app-1-net", "app-123")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sessionDir(a.S.DataDir), "ocbox-app-1.txt")
	// not the sandbox itself, and in the order proxy, fetcher, gateway
	if data, _ := os.ReadFile(file); string(data) != "172.31.0.0/16 app-123 172.31.0.2,172.31.0.3,172.31.0.4\n" {
		t.Errorf("session file = %q", data)
	}
	// the proxy loads them, also for a project without a list of its own
	if n := len(f.calls("exec ocbox-proxy reload-allowlist")); n != 1 {
		t.Errorf("reloads = %d, want 1", n)
	}
	unregister()

	f = newFakeDocker(t)
	f.on("network inspect -f {{range .IPAM.Config}}", 0, "172.31.0.0/16 \n").
		on("network inspect -f {{range .Containers}}", 0, "ocbox-proxy 172.31.0.2/16\n").
		on("inspect -f {{.State.Running}}", 0, "true\n")
	a, _ = f.app()
	if _, err := a.registerSession(f.d, "ocbox-app-1", "ocbox-app-1-net", "app-123"); err == nil || !strings.Contains(err.Error(), "container has no address in its network\n  ocbox-fetch in ") {
		t.Errorf("want a refusal, got %v", err)
	}
	if fileExists(filepath.Join(sessionDir(a.S.DataDir), "ocbox-app-1.txt")) {
		t.Error("a session file without the addresses was written")
	}
}

func TestRegisterSessionWithoutIPv4(t *testing.T) {
	f := newFakeDocker(t)
	f.on("network inspect", 0, "fd00::/64 \n")
	a, _ := f.app()
	if _, err := a.registerSession(f.d, "ocbox-app-1", "ocbox-app-1-net", "k"); err == nil {
		t.Error("a network without IPv4 subnet cannot be registered")
	}
}

// .sandbox/allowlist.txt as a symlink (a repository from elsewhere can bring
// one): ocbox reads no file outside the project through it, shows none of
// its lines and asks nothing. A file above the limit is refused as well.
func TestProjectRequestOnlyFromARegularFile(t *testing.T) {
	a, out := newFakeDocker(t).app()
	root := t.TempDir()
	file := filepath.Join(root, ProjectDir, projectRequestName)
	writeFile(t, file, "docs.foo.dev\n")
	if err := os.Truncate(file, maxProjectSetting+1); err != nil {
		t.Fatal(err)
	}
	err := a.askProjectRequest(root, "k")
	if err == nil || !strings.Contains(err.Error(), "file too large for ocbox to check\n  "+file+"\n") || out.Len() != 0 {
		t.Errorf("a file above the limit: want the refusal and no other word, got %v\n%s", err, out)
	}
	if runtime.GOOS == "windows" {
		return // symlinks need privileges there
	}
	os.Remove(file)
	secret := filepath.Join(t.TempDir(), "hosts")
	writeFile(t, secret, "internal.example.internal\nnot a host: a line of a file elsewhere\n")
	if err := os.Symlink(secret, file); err != nil {
		t.Fatal(err)
	}
	err = a.askProjectRequest(root, "k")
	if err == nil || !strings.Contains(err.Error(), "only regular files are allowed here (no symlinks)\n  "+file) {
		t.Errorf("a symlink: want the refusal with the path, got %v", err)
	}
	if strings.Contains(out.String(), "example.internal") || strings.Contains(out.String(), "elsewhere") {
		t.Errorf("lines of the file behind the symlink were shown:\n%s", out)
	}
	if _, _, raw, err := ProjectRequest(root); raw != nil || err == nil {
		t.Errorf("ProjectRequest read through the symlink: %q, %v", raw, err)
	}
}
