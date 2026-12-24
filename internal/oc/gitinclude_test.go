package oc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// the tests do not read the git config of whoever runs them
func init() { gitGlobalConfigs = func() []string { return nil } }

func gitConfig(t *testing.T, repo string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", repo, "config"}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git config %v: %v %s", args, err, out)
	}
}

// A file that .git/config includes is a second config: without protection
// the sandbox writes core.fsmonitor into it and the next "git status" on
// the host runs it (reproduced with git 2.43). It is mounted read-only, the
// directories on the way to it become mount points, and so is what it
// includes in turn.
func TestGitProtectMountsIncludes(t *testing.T) {
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, repo)
	shared := filepath.Join(repo, ".gitconfig")
	nested := filepath.Join(repo, "tools", "git", "extra.conf")
	inGit := filepath.Join(repo, ".git", "local.conf")
	cond := filepath.Join(repo, "work.conf")
	writeFile(t, shared, "[include]\n\tpath = tools/git/extra.conf\n")
	writeFile(t, nested, "[core]\n\tautocrlf = false\n")
	writeFile(t, inGit, "")
	writeFile(t, cond, "")
	gitConfig(t, repo, "--local", "include.path", "../.gitconfig")
	gitConfig(t, repo, "--local", "--add", "include.path", "local.conf")
	gitConfig(t, repo, "--local", "includeIf.gitdir:/nowhere/.path", "../work.conf")

	got := gitMounts(t, repo, ExecGit)
	for _, want := range []string{
		roMount(shared), roMount(nested), roMount(inGit), roMount(cond),
		rwMount(filepath.Join(repo, "tools")), rwMount(filepath.Join(repo, "tools", "git")),
	} {
		if !slices.Contains(got, want) {
			t.Errorf("missing mount %q in %q", want, got)
		}
	}
	// git itself agrees on what it reads
	out, err := exec.Command("git", "-C", repo, "config", "--show-origin", "--get", "core.autocrlf").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "extra.conf") {
		t.Errorf("git does not read the nested include: %v %s", err, out)
	}
}

// An included file that is missing could be created by the sandbox; a
// symlink could be pointed elsewhere. Both stop the start.
func TestGitProtectMountsIncludeRefused(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		repo, _ := filepath.EvalSymlinks(t.TempDir())
		gitInit(t, repo)
		gitConfig(t, repo, "--local", "include.path", "../.gitconfig.local")
		_, err := GitProtectMounts(repo, ExecGit, true)
		if err == nil || !strings.Contains(err.Error(), ".gitconfig.local") || !strings.Contains(err.Error(), "does not exist") {
			t.Fatalf("want an error that names the missing file, got %v", err)
		}
		// created (empty), the session starts
		writeFile(t, filepath.Join(repo, ".gitconfig.local"), "")
		if got := gitMounts(t, repo, ExecGit); !slices.Contains(got, roMount(filepath.Join(repo, ".gitconfig.local"))) {
			t.Errorf("not read-only: %q", got)
		}
	})
	t.Run("symlink", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlinks need a privilege on Windows")
		}
		repo, _ := filepath.EvalSymlinks(t.TempDir())
		gitInit(t, repo)
		outside := filepath.Join(t.TempDir(), "real.conf")
		writeFile(t, outside, "")
		if err := os.Symlink(outside, filepath.Join(repo, ".gitconfig")); err != nil {
			t.Fatal(err)
		}
		gitConfig(t, repo, "--local", "include.path", "../.gitconfig")
		if _, err := GitProtectMounts(repo, ExecGit, true); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("want an error about the symlink, got %v", err)
		}
	})
	t.Run("directory on the way is a symlink", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlinks need a privilege on Windows")
		}
		repo, _ := filepath.EvalSymlinks(t.TempDir())
		gitInit(t, repo)
		writeFile(t, filepath.Join(repo, "real", "x.conf"), "")
		if err := os.Symlink("real", filepath.Join(repo, "conf")); err != nil {
			t.Fatal(err)
		}
		gitConfig(t, repo, "--local", "include.path", "../conf/x.conf")
		if _, err := GitProtectMounts(repo, ExecGit, true); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("want an error about the symlink, got %v", err)
		}
	})
	t.Run("no git to read the include lines", func(t *testing.T) {
		repo, _ := filepath.EvalSymlinks(t.TempDir())
		gitInit(t, repo)
		writeFile(t, filepath.Join(repo, ".gitconfig"), "")
		gitConfig(t, repo, "--local", "include.path", "../.gitconfig")
		noGit := func(string, ...string) (string, error) { return "", exec.ErrNotFound }
		if _, err := GitProtectMounts(repo, noGit, true); err == nil || !strings.Contains(err.Error(), "include") {
			t.Fatalf("want an error, got %v", err)
		}
	})
}

// What lies outside the mounted directory is out of the sandbox's reach:
// no mount, no error, also when the file is missing. Its own includes are
// still followed.
func TestGitProtectMountsIncludeOutside(t *testing.T) {
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	other, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, repo)
	back := filepath.Join(repo, "back.conf")
	writeFile(t, back, "")
	writeFile(t, filepath.Join(other, "team.conf"), "[include]\n\tpath = "+filepath.ToSlash(back)+"\n")
	gitConfig(t, repo, "--local", "include.path", filepath.ToSlash(filepath.Join(other, "team.conf")))
	gitConfig(t, repo, "--local", "--add", "include.path", filepath.ToSlash(filepath.Join(other, "missing.conf")))
	gitConfig(t, repo, "--local", "--add", "include.path", "~/.gitconfig-does-not-exist")

	got := gitMounts(t, repo, ExecGit)
	if !slices.Contains(got, roMount(back)) {
		t.Errorf("the file included from outside is not read-only: %q", got)
	}
	for _, m := range got {
		if strings.Contains(m, other) {
			t.Errorf("mount outside the directory: %q", m)
		}
	}
}

// The user's own git config can include a file in the project
// (includeIf "gitdir:~/work/" with a path below it), and so can the config
// of a repository whose .git lies above the mounted directory.
func TestGitProtectMountsIncludeFromOutsideConfigs(t *testing.T) {
	t.Run("global", func(t *testing.T) {
		work, _ := filepath.EvalSymlinks(t.TempDir())
		home, _ := filepath.EvalSymlinks(t.TempDir())
		target := filepath.Join(work, ".gitconfig")
		writeFile(t, target, "")
		global := filepath.Join(home, ".gitconfig")
		writeFile(t, global, "[includeIf \"gitdir:"+filepath.ToSlash(work)+"/\"]\n\tpath = "+filepath.ToSlash(target)+"\n")
		old := gitGlobalConfigs
		gitGlobalConfigs = func() []string { return []string{global} }
		defer func() { gitGlobalConfigs = old }()
		// no repository in work at all
		if got := gitMounts(t, work, ExecGit); !slices.Contains(got, roMount(target)) {
			t.Errorf("not read-only: %q", got)
		}
	})
	t.Run("started in a subdirectory", func(t *testing.T) {
		repo, _ := filepath.EvalSymlinks(t.TempDir())
		gitInit(t, repo)
		sub := filepath.Join(repo, "web")
		target := filepath.Join(sub, "git.conf")
		writeFile(t, target, "")
		gitConfig(t, repo, "--local", "include.path", "../web/git.conf")
		got := gitMounts(t, sub, ExecGit)
		if !slices.Contains(got, roMount(target)) {
			t.Errorf("not read-only: %q", got)
		}
		for _, m := range got {
			if strings.Contains(m, filepath.Join(repo, ".git")) {
				t.Errorf("mount outside the directory: %q", m)
			}
		}
	})
}

func TestIncludeTarget(t *testing.T) {
	sep := string(filepath.Separator)
	from := filepath.Join(sep+"p", ".git", "config")
	home := filepath.Join(sep+"home", "u")
	for _, c := range []struct {
		value, want string
		ok          bool
	}{
		{"../.gitconfig", filepath.Join(sep+"p", ".gitconfig"), true},
		{"extra", filepath.Join(sep+"p", ".git", "extra"), true},
		{"~/x/y", filepath.Join(home, "x", "y"), true},
		{"~other/x", "", false},
		{"", "", false},
	} {
		got, ok := includeTarget(from, c.value, home)
		if ok {
			got = filepath.Clean(got)
		}
		if got != c.want || ok != c.ok {
			t.Errorf("includeTarget(%q) = %q, %v; want %q, %v", c.value, got, ok, c.want, c.ok)
		}
	}
}

// Git opens an included path as the operating system resolves it: ".."
// after a symlink leaves the directory the symlink points to. The file
// that is protected must be that one, and a symlink in the project on the
// way is refused, because the sandbox could point it elsewhere.
func TestGitProtectMountsIncludeThroughSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need a privilege on Windows")
	}
	t.Run("a symlink in the project, then ..", func(t *testing.T) {
		repo, _ := filepath.EvalSymlinks(t.TempDir())
		gitInit(t, repo)
		writeFile(t, filepath.Join(repo, "a", "deep", "keep"), "")
		writeFile(t, filepath.Join(repo, "a", "x.conf"), "")
		writeFile(t, filepath.Join(repo, "x.conf"), "") // what a cleaned path would name
		if err := os.Symlink(filepath.Join("a", "deep"), filepath.Join(repo, "link")); err != nil {
			t.Fatal(err)
		}
		gitConfig(t, repo, "--local", "include.path", "../link/../x.conf")
		if _, err := GitProtectMounts(repo, ExecGit, true); err == nil || !strings.Contains(err.Error(), "symlink") || !strings.Contains(err.Error(), filepath.Join(repo, "link")) {
			t.Fatalf("want an error that names the symlink, got %v", err)
		}
	})
	t.Run("a symlink outside leads into the project", func(t *testing.T) {
		work, _ := filepath.EvalSymlinks(t.TempDir())
		home, _ := filepath.EvalSymlinks(t.TempDir())
		writeFile(t, filepath.Join(work, "sub", "in.conf"), "")
		writeFile(t, filepath.Join(work, "top.conf"), "")
		writeFile(t, filepath.Join(home, "top.conf"), "") // what a cleaned path would name
		if err := os.Symlink(filepath.Join(work, "sub"), filepath.Join(home, "plink")); err != nil {
			t.Fatal(err)
		}
		global := filepath.Join(home, ".gitconfig")
		writeFile(t, global, "[include]\n\tpath = plink/in.conf\n\tpath = plink/../top.conf\n")
		// what git itself reads from there
		writeFile(t, filepath.Join(work, "top.conf"), "[ocbox]\n\ttest = top\n")
		if out, err := exec.Command("git", "config", "--file", global, "--includes", "--get", "ocbox.test").Output(); err != nil || strings.TrimSpace(string(out)) != "top" {
			t.Fatalf("git does not read the file behind the symlink: %q %v", out, err)
		}
		old := gitGlobalConfigs
		gitGlobalConfigs = func() []string { return []string{global} }
		defer func() { gitGlobalConfigs = old }()
		got := gitMounts(t, work, ExecGit)
		for _, want := range []string{filepath.Join(work, "sub", "in.conf"), filepath.Join(work, "top.conf")} {
			if !slices.Contains(got, roMount(want)) {
				t.Errorf("%s is not read-only: %q", want, got)
			}
		}
	})
	t.Run("a loop outside", func(t *testing.T) {
		work, _ := filepath.EvalSymlinks(t.TempDir())
		home, _ := filepath.EvalSymlinks(t.TempDir())
		if err := os.Symlink("loop", filepath.Join(home, "loop")); err != nil {
			t.Fatal(err)
		}
		global := filepath.Join(home, ".gitconfig")
		writeFile(t, global, "[include]\n\tpath = loop/x.conf\n")
		old := gitGlobalConfigs
		gitGlobalConfigs = func() []string { return []string{global} }
		defer func() { gitGlobalConfigs = old }()
		if _, err := GitProtectMounts(work, ExecGit, true); err != nil {
			t.Fatalf("a broken include outside the project must not stop the start: %v", err)
		}
	})
}

// A config that is larger than ocbox reads, or from which git lists more
// than ocbox takes, stops the start: its include lines would stay unknown.
// A session can have left either in a repository that it created.
func TestGitProtectMountsConfigTooLarge(t *testing.T) {
	wd, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, wd)
	sub := filepath.Join(wd, "sub")
	gitInit(t, sub)
	config := filepath.Join(sub, ".git", "config")
	tooLargeFile(t, config, "[core]\n\tbare = false\n")
	_, err := GitProtectMounts(wd, ExecGit, true)
	if err == nil || !strings.Contains(err.Error(), "file too large for ocbox to check\n  "+config+"\n  it has more than 8 MiB\n") {
		t.Errorf("a config of more than the limit: want the refusal with the file, got %v", err)
	}
	// 104 KiB that git lists as 39 MiB
	writeFile(t, config, "[includeIf \""+strings.Repeat("a", 100<<10)+"\"]\n"+strings.Repeat("\tpath = x\n", 400))
	_, err = GitProtectMounts(wd, ExecGit, true)
	if err == nil || !strings.Contains(err.Error(), "file too large for ocbox to check\n  "+config+"\n  git lists more than 32 MiB of settings from it\n") {
		t.Errorf("a config that git lists without end: want the refusal with the file, got %.300v", err)
	}
}

// The user's own git config is often a symlink (a dotfiles manager): it is
// still read, and what it includes in the project is protected.
func TestGitIncludesFollowsTheUsersSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	work, _ := filepath.EvalSymlinks(t.TempDir())
	home, _ := filepath.EvalSymlinks(t.TempDir())
	target := filepath.Join(work, ".gitconfig")
	writeFile(t, target, "")
	writeFile(t, filepath.Join(home, "dotfiles", "gitconfig"), "[include]\n\tpath = "+filepath.ToSlash(target)+"\n")
	global := filepath.Join(home, ".gitconfig")
	if err := os.Symlink(filepath.Join("dotfiles", "gitconfig"), global); err != nil {
		t.Fatal(err)
	}
	old := gitGlobalConfigs
	gitGlobalConfigs = func() []string { return []string{global} }
	defer func() { gitGlobalConfigs = old }()
	if got := gitMounts(t, work, ExecGit); !slices.Contains(got, roMount(target)) {
		t.Errorf("not read-only: %q", got)
	}
}
