package oc

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
	p, err := a.sandboxGitConfig(home, noGit)
	if err != nil || p == "" || p == src {
		t.Fatalf("safe: %q, %v", p, err)
	}
	if data, _ := os.ReadFile(p); !strings.Contains(string(data), "Jane") || !strings.Contains(string(data), "autocrlf") ||
		strings.Contains(string(data), "secret") {
		t.Errorf("safe file: %q", data)
	}
	// with git: what git reports, not the file
	fromGit := func(string, ...string) (string, error) {
		return "system\x00core.autocrlf\ntrue\x00global\x00user.email\nj@example.com\x00", nil
	}
	p, _ = a.sandboxGitConfig(home, fromGit)
	if data, _ := os.ReadFile(p); !strings.Contains(string(data), "autocrlf = \"true\"") || !strings.Contains(string(data), "j@example.com") ||
		strings.Contains(string(data), "Jane") {
		t.Errorf("from git: %q", data)
	}
	a.S.GitConfig = "full"
	if p, _ := a.sandboxGitConfig(home, noGit); p != src {
		t.Errorf("full: %q", p)
	}
	// full with git: everything git reports (system too), not only the file
	p, _ = a.sandboxGitConfig(home, fromGit)
	if data, _ := os.ReadFile(p); p == src || !strings.Contains(string(data), "autocrlf = \"true\"") {
		t.Errorf("full from git: %q, %q", p, data)
	}
	a.S.GitConfig = "none"
	if p, _ := a.sandboxGitConfig(home, noGit); p != "" {
		t.Errorf("none: %q", p)
	}
	a.S.GitConfig = "everything"
	if _, err := a.sandboxGitConfig(home, noGit); err == nil {
		t.Error("unknown value accepted")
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
