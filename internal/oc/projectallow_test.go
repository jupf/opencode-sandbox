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
	if h, _, raw := ProjectRequest(root); h != nil || raw != nil {
		t.Fatal("no request file")
	}
	writeFile(t, filepath.Join(root, ProjectDir, "allowlist.txt"), "# comment\nhttps://Docs.Foo.dev/x\napi.baz:8443  # api\nnot a host\ndocs.foo.dev\n")
	hosts, invalid, raw := ProjectRequest(root)
	if got := strings.Join(hosts, ","); got != "docs.foo.dev,api.baz:8443" {
		t.Errorf("hosts = %s", got)
	}
	if len(invalid) != 1 || raw == nil {
		t.Errorf("invalid = %v", invalid)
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
