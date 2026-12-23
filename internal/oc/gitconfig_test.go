package oc

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSafeGitConfig(t *testing.T) {
	in := "[user]\n\tname = Jane Doe\n\temail = \"jane@example.com\" \n\tsigningkey = ABC\n" +
		"[core]\n\tautocrlf = true\n\teditor = vim\n\tsshCommand = ssh -i ~/.ssh/work\n\tfsmonitor = \"rm -rf /\"\n" +
		"[url \"https://token123@github.com/\"]\n\tinsteadOf = https://github.com/\n" +
		"[http]\n\textraHeader = Authorization: Bearer secret\n[include]\n\tpath = ~/.gitconfig.work\n" +
		"[pull]\n\trebase = true ; comment\n[alias]\n\tname = !sh -c evil\n[init]\n\tdefaultBranch = main\n"
	got := SafeGitConfig(parseGitConfigFile(in))
	for _, want := range []string{"[user]\n\tname = \"Jane Doe\"\n\temail = \"jane@example.com\"\n",
		"[core]\n\tautocrlf = \"true\"\n", "[init]\n\tdefaultbranch = \"main\"\n", "[pull]\n\trebase = \"true\"\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	for _, secret := range []string{"token123", "secret", "signingkey", "include", "insteadOf", "editor", "ssh", "fsmonitor", "evil", "alias"} {
		if strings.Contains(got, secret) {
			t.Errorf("%q leaked into %q", secret, got)
		}
	}
	if got := SafeGitConfig(parseGitConfigFile("[core]\n\teditor = vim\n")); got != "" {
		t.Errorf("nothing safe in there, but %q", got)
	}
	// values that are no plain word, or could start a new section, are dropped
	if got := SafeGitConfig([]gitKV{{key: "user.name", value: "x\n[core]"}, {key: "core.autocrlf", value: "true\n[alias]"}, {key: "core.eol", value: "a b"}}); got != "" {
		t.Errorf("unsafe values kept: %q", got)
	}
	// git's own listing: system first, global wins, a repository's config does not count
	list := "system\x00core.autocrlf\ntrue\x00global\x00core.autocrlf\ninput\x00global\x00user.name\nJane\x00" +
		"local\x00user.name\nMallory\x00global\x00url.https://t0ken@host/.insteadof\nhttps://host/\x00"
	got = SafeGitConfig(parseGitConfigList(list))
	if !strings.Contains(got, "autocrlf = \"input\"") || !strings.Contains(got, "name = \"Jane\"") ||
		strings.Contains(got, "Mallory") || strings.Contains(got, "t0ken") {
		t.Errorf("from git's listing: %q", got)
	}
}

func TestSandboxGitConfig(t *testing.T) {
	home := t.TempDir()
	src := filepath.Join(home, ".gitconfig")
	os.WriteFile(src, []byte("[user]\n\tname = Jane\n[core]\n\tautocrlf = input\n[credential]\n\thelper = store --file ~/.secret\n"), 0o644)
	noGit := func(string, ...string) (string, error) { return "", exec.ErrNotFound }
	a := &App{S: &Settings{DataDir: t.TempDir(), GitConfig: "safe"}}
	own := gitConfigFile(a.S.DataDir, "ocbox-app-1")
	p, conf, err := a.sandboxGitConfig(home, noGit, "ocbox-app-1")
	if err != nil || p != own {
		t.Fatalf("safe: %q, %v, want the file of the session", p, err)
	}
	if !strings.Contains(conf, "Jane") || !strings.Contains(conf, "autocrlf") || strings.Contains(conf, "secret") {
		t.Errorf("safe file: %q", conf)
	}
	// with git: what git reports, not the file
	fromGit := func(string, ...string) (string, error) {
		return "system\x00core.autocrlf\ntrue\x00global\x00user.email\nj@example.com\x00global\x00http.extraheader\nAuthorization: t0ken\x00", nil
	}
	p, conf, _ = a.sandboxGitConfig(home, fromGit, "ocbox-app-1")
	if p != own || !strings.Contains(conf, "autocrlf = \"true\"") || !strings.Contains(conf, "j@example.com") ||
		strings.Contains(conf, "Jane") || strings.Contains(conf, "t0ken") {
		t.Errorf("from git: %q, %q", p, conf)
	}
	a.S.GitConfig = "full"
	if p, conf, _ := a.sandboxGitConfig(home, noGit, "ocbox-app-1"); p != src || conf != "" {
		t.Errorf("full without git: %q, %q, want the user's own file and nothing to write", p, conf)
	}
	// full with git: everything git reports (system too), not only the file
	p, conf, _ = a.sandboxGitConfig(home, fromGit, "ocbox-app-1")
	if p != own || !strings.Contains(conf, "autocrlf = \"true\"") || !strings.Contains(conf, "t0ken") {
		t.Errorf("full from git: %q, %q", p, conf)
	}
	// The session next to it has a file of its own: what this start is
	// given is not what that one reads. And the question alone writes
	// nothing, the session does (runSession).
	other, _, _ := a.sandboxGitConfig(home, fromGit, "ocbox-other-2")
	if other == own || filepath.Dir(other) != gitConfigDir(a.S.DataDir) {
		t.Errorf("the file of another session: %q, the own one: %q", other, own)
	}
	if files, _ := filepath.Glob(filepath.Join(a.S.DataDir, "run", "*", "*")); len(files) != 0 {
		t.Errorf("written before a session runs: %v", files)
	}
	a.S.GitConfig = "none"
	if p, conf, _ := a.sandboxGitConfig(home, noGit, "ocbox-app-1"); p != "" || conf != "" {
		t.Errorf("none: %q, %q", p, conf)
	}
	a.S.GitConfig = "everything"
	if _, _, err := a.sandboxGitConfig(home, noGit, "ocbox-app-1"); err == nil {
		t.Error("unknown value accepted")
	}
}

// The git configs of sessions that are gone are removed, young ones and
// those of sessions that still run stay.
func TestPruneGitConfigs(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	f.on("container inspect ocbox-gone-1", 1, "").on("container inspect ocbox-new-2", 1, "")
	hourAgo := time.Now().Add(-time.Hour)
	for _, n := range []string{"ocbox-gone-1", "ocbox-new-2", "ocbox-live-3"} {
		if err := writePrivate(gitConfigFile(a.S.DataDir, n), "[user]\n\tname = \"Jane\"\n"); err != nil {
			t.Fatal(err)
		}
		if n != "ocbox-new-2" {
			os.Chtimes(gitConfigFile(a.S.DataDir, n), hourAgo, hourAgo)
		}
	}
	pruneGitConfigs(f.d, a.S.DataDir)
	for n, want := range map[string]bool{"ocbox-gone-1": false, "ocbox-new-2": true, "ocbox-live-3": true} {
		if got := fileExists(gitConfigFile(a.S.DataDir, n)); got != want {
			t.Errorf("%s kept = %v, want %v", n, got, want)
		}
	}
}

// FullGitConfig must give git the same settings back: subsections with
// dots and capitals, lists, quotes, backslashes, keys without a value.
func TestFullGitConfigRoundTrip(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	list := "system\x00core.autocrlf\ntrue\x00" +
		"global\x00user.name\nJane \"JD\" Doe\x00" +
		"global\x00url.https://Git.Example.com/a.b/.insteadof\ngit@example.com:\x00" +
		"global\x00alias.lg\nlog --graph ; echo #x\x00" +
		"global\x00core.sshcommand\nC:\\Program Files\\ssh.exe -i \"k\"\x00" +
		"global\x00remote.origin.fetch\n+refs/a\x00global\x00remote.origin.fetch\n+refs/b\x00" +
		"global\x00core.bare\x00" +
		"global\x00alias.multi\n!f() {\n\techo hi\n}; f\x00" +
		"global\x00include.path\n~/.gitconfig.work\x00" +
		"local\x00user.name\nMallory\x00"
	conf := FullGitConfig(parseGitConfigList(list))
	if strings.Contains(conf, "Mallory") || strings.Contains(conf, "gitconfig.work") {
		t.Errorf("local or include kept: %q", conf)
	}
	f := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(f, []byte(conf), 0o644)
	out, err := exec.Command("git", "config", "--file", f, "--list", "-z").Output()
	if err != nil {
		t.Fatalf("git cannot read it: %v\n%s", err, conf)
	}
	want := "core.autocrlf\ntrue\x00" +
		"user.name\nJane \"JD\" Doe\x00" +
		"url.https://Git.Example.com/a.b/.insteadof\ngit@example.com:\x00" +
		"alias.lg\nlog --graph ; echo #x\x00" +
		"core.sshcommand\nC:\\Program Files\\ssh.exe -i \"k\"\x00" +
		"remote.origin.fetch\n+refs/a\x00remote.origin.fetch\n+refs/b\x00" +
		"core.bare\x00" +
		"alias.multi\n!f() {\n\techo hi\n}; f\x00"
	if string(out) != want {
		t.Errorf("round trip:\n got %q\nwant %q", out, want)
	}
}
