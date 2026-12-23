package oc

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "protocol.file.allow=always"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func wantMounts(t *testing.T, got []string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("missing %q in %q", w, got)
		}
	}
}

// core.hooksPath of a repository below the project: git on the host runs
// those hooks as well.
func TestHooksPathOfNestedRepository(t *testing.T) {
	wd, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, wd)
	sub := filepath.Join(wd, "apps", "web")
	gitInit(t, sub)
	hooks := filepath.Join(sub, "tools", "hooks")
	writeFile(t, filepath.Join(hooks, "pre-commit"), "#!/bin/sh\n")
	gitConfig(t, sub, "core.hooksPath", "tools/hooks")
	got := gitMounts(t, wd, ExecGit)
	wantMounts(t, got, roMount(hooks), rwMount(filepath.Join(sub, "tools")), rwMount(sub), rwMount(filepath.Join(wd, "apps")))
	// the outer repository names none: nothing for it
	if slices.Contains(got, roMount(filepath.Join(wd, "tools", "hooks"))) || fileExists(filepath.Join(wd, "tools")) {
		t.Errorf("a hooks folder for the outer repository: %q", got)
	}
	// without the scan only the project's own repository counts
	only, err := GitProtectMounts(wd, ExecGit, false)
	if err != nil || slices.Contains(only, roMount(hooks)) {
		t.Errorf("without the scan: %q, %v", only, err)
	}
}

// Linked worktrees and submodules: the config is that of another git
// directory, a relative core.hooksPath starts at the checkout.
func TestHooksPathOfWorktreeAndSubmodule(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	lib, repo, outside := filepath.Join(base, "lib"), filepath.Join(base, "repo"), filepath.Join(base, "feature")
	for _, d := range []string{lib, repo} {
		gitInit(t, d)
		writeFile(t, filepath.Join(d, ".githooks", "pre-commit"), "#!/bin/sh\n")
		runGit(t, d, "add", "-A")
		runGit(t, d, "commit", "-q", "-m", "first")
	}
	runGit(t, repo, "submodule", "add", "-q", lib, "vendor/lib")
	runGit(t, repo, "commit", "-q", "-m", "submodule")
	runGit(t, repo, "worktree", "add", "-q", "wt")
	runGit(t, repo, "worktree", "add", "-q", outside)
	gitConfig(t, repo, "core.hooksPath", ".githooks")
	gitConfig(t, filepath.Join(repo, "vendor", "lib"), "core.hooksPath", ".githooks")

	got := gitMounts(t, repo, ExecGit)
	wantMounts(t, got, roMount(filepath.Join(repo, ".githooks")), roMount(filepath.Join(repo, "wt", ".githooks")),
		roMount(filepath.Join(repo, "vendor", "lib", ".githooks")))
	if fileExists(filepath.Join(repo, ".git", "modules", "vendor", "lib", ".githooks")) {
		t.Error("a hooks folder made in the git directory of the submodule")
	}

	// started in the linked worktree: its git directory is not in the mount
	for _, nested := range []bool{true, false} {
		got, err := GitProtectMounts(outside, ExecGit, nested)
		if err != nil {
			t.Fatal(err)
		}
		wantMounts(t, got, roMount(filepath.Join(outside, ".git")), roMount(filepath.Join(outside, ".githooks")))
	}
	// and in a folder of it
	gitConfig(t, repo, "core.hooksPath", "tools/hooks")
	writeFile(t, filepath.Join(outside, "tools", "hooks", "pre-commit"), "#!/bin/sh\n")
	wantMounts(t, gitMounts(t, filepath.Join(outside, "tools"), ExecGit), roMount(filepath.Join(outside, "tools", "hooks")))
}

// A bare repository runs its hooks in the git directory.
func TestHooksPathOfBareRepository(t *testing.T) {
	wd, _ := filepath.EvalSymlinks(t.TempDir())
	bare := filepath.Join(wd, "mirror.git")
	gitInit(t, wd)
	runGit(t, wd, "init", "-q", "--bare", bare)
	runGit(t, wd, "--git-dir="+bare, "config", "core.hooksPath", "own")
	wantMounts(t, gitMounts(t, wd, ExecGit), roMount(filepath.Join(bare, "own")))
}

// "~/" in core.hooksPath is the home directory: a hooks folder there that
// lies in the project is protected too.
func TestHooksPathInHome(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	repo := filepath.Join(home, "dotfiles")
	gitInit(t, repo)
	writeFile(t, filepath.Join(repo, "hooks", "pre-commit"), "#!/bin/sh\n")
	gitConfig(t, repo, "core.hooksPath", "~/dotfiles/hooks")
	wantMounts(t, gitMounts(t, repo, ExecGit), roMount(filepath.Join(repo, "hooks")))
}

// A hooks folder that is missing is created: the sandbox could do it
// otherwise. git status stays clean.
func TestHooksPathMissing(t *testing.T) {
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, repo)
	gitConfig(t, repo, "core.hooksPath", ".husky/_")
	got := gitMounts(t, repo, ExecGit)
	wantMounts(t, got, roMount(filepath.Join(repo, ".husky", "_")), rwMount(filepath.Join(repo, ".husky")))
	if out := runGit(t, repo, "status", "--porcelain"); out != "" {
		t.Errorf("git status: %s", out)
	}
	// outside the project nothing is created
	away := filepath.Join(filepath.Dir(repo), "away-hooks")
	gitConfig(t, repo, "core.hooksPath", away)
	gitMounts(t, repo, ExecGit)
	if fileExists(away) {
		t.Error("created a hooks folder outside the project")
	}
}

func TestHooksPathRefused(t *testing.T) {
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, repo)
	refused := func(value, want string) {
		t.Helper()
		gitConfig(t, repo, "core.hooksPath", value)
		if _, err := GitProtectMounts(repo, ExecGit, true); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("core.hooksPath=%s: want %q, got %v", value, want, err)
		}
	}
	refused(".", "core.hooksPath is this folder")
	writeFile(t, filepath.Join(repo, "notes"), "")
	refused("notes", "wrong kind")
	if runtime.GOOS == "windows" {
		return
	}
	// a symlink outside the project that leads into it is followed, one in
	// the project is refused
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Skip(err)
	}
	gitConfig(t, repo, "core.hooksPath", filepath.Join(link, "hooks"))
	wantMounts(t, gitMounts(t, repo, ExecGit), roMount(filepath.Join(repo, "hooks")))
	os.Symlink("hooks", filepath.Join(repo, "alias"))
	refused("alias", "symlink")
	// a space at the end is part of the name
	gitConfig(t, repo, "core.hooksPath", "hooks ")
	wantMounts(t, gitMounts(t, repo, ExecGit), roMount(filepath.Join(repo, "hooks ")))
}

// A folder that is on the way to one protected path and a hooks folder
// itself is mounted read-only, not writable.
func TestHooksPathOnTheWayToAnInclude(t *testing.T) {
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, repo)
	writeFile(t, filepath.Join(repo, "tools", "git", "shared.conf"), "")
	gitConfig(t, repo, "--local", "include.path", "../tools/git/shared.conf")
	gitConfig(t, repo, "core.hooksPath", "tools")
	got := gitMounts(t, repo, ExecGit)
	wantMounts(t, got, roMount(filepath.Join(repo, "tools")), roMount(filepath.Join(repo, "tools", "git", "shared.conf")))
	for _, p := range []string{filepath.Join(repo, "tools"), filepath.Join(repo, "tools", "git")} {
		if slices.Contains(got, rwMount(p)) {
			t.Errorf("%s is writable: %q", p, got)
		}
	}
}

// git works without a config file, so the sandbox could write one.
func TestGitDirWithoutConfig(t *testing.T) {
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, repo)
	config := filepath.Join(repo, ".git", "config")
	os.Remove(config)
	wantMounts(t, gitMounts(t, repo, ExecGit), roMount(config))
	runGit(t, repo, "status")
}

// git takes everything up to the line break as the path: "evil " is another
// folder than "evil".
func TestGitFileTargetReadsLikeGit(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, ".git")
	for content, want := range map[string]string{
		"gitdir: ../a\n":      "../a",
		"gitdir: ../a \r\n\n": "../a ",
		"gitdir:  ../a":       " ../a",
		"gitdir: ../a\x00b\n": "../a",
		"gitdir:../a\n":       "",
		"gitdir: \n":          "",
	} {
		writeFile(t, f, content)
		got, ok, _ := gitFileTarget(f)
		if want != "" {
			want = dir + string(filepath.Separator) + filepath.FromSlash(want)
		}
		if ok != (want != "") || got != want {
			t.Errorf("%q: %q, %v; want %q", content, got, ok, want)
		}
	}
}

// A .git file whose path only leads into the project through a symlink
// outside it, or names a folder that is merely on the way to a repository.
func TestGitFileToUnprotectedDirByAnotherWay(t *testing.T) {
	noGit := func(string, ...string) (string, error) { return "", exec.ErrNotFound }
	wd, _ := filepath.EvalSymlinks(t.TempDir())
	bareRepo(t, filepath.Join(wd, "vendor", "lib", ".git"))
	os.MkdirAll(filepath.Join(wd, "sub"), 0o755)
	refused := func(target string) {
		t.Helper()
		writeFile(t, filepath.Join(wd, "sub", ".git"), "gitdir: "+target+"\n")
		if _, err := GitProtectMounts(wd, noGit, true); err == nil || !strings.Contains(err.Error(), "does not protect") {
			t.Errorf("%s: want a refusal, got %v", target, err)
		}
	}
	refused("../vendor")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(wd, link); err != nil {
		t.Skip(err)
	}
	refused(filepath.Join(link, "sub"))
	writeFile(t, filepath.Join(wd, "sub", ".git"), "gitdir: "+filepath.Join(link, "vendor", "lib", ".git")+"\n")
	if _, err := GitProtectMounts(wd, noGit, true); err != nil {
		t.Errorf("a protected repository by a symlink outside: %v", err)
	}
}

// OCBOX_GIT_SCAN=0 protects the project's own .git, also when it is a file,
// here one that names a repository in the project.
func TestOwnGitFileWithoutScan(t *testing.T) {
	noGit := func(string, ...string) (string, error) { return "", exec.ErrNotFound }
	wd, _ := filepath.EvalSymlinks(t.TempDir())
	bare := filepath.Join(wd, ".bare")
	bareRepo(t, bare)
	writeFile(t, filepath.Join(wd, ".git"), "gitdir: ./.bare\n")
	for _, nested := range []bool{true, false} {
		got, err := GitProtectMounts(wd, noGit, nested)
		if err != nil {
			t.Fatal(err)
		}
		wantMounts(t, got, roMount(filepath.Join(wd, ".git")), rwMount(bare), roMount(filepath.Join(bare, "config")))
	}
}

// A linked worktree that the running session made: its git directory in the
// known .git is new, and stops the start of a second session.
func TestConcurrentGitCheckWorktree(t *testing.T) {
	wd, _ := filepath.EvalSymlinks(t.TempDir())
	gd := filepath.Join(wd, ".git")
	bareRepo(t, gd)
	os.MkdirAll(filepath.Join(gd, "worktrees", "known"), 0o755)
	f := newFakeDocker(t)
	f.on("ps", 0, wd+"\n")
	a := &App{S: &Settings{DataDir: t.TempDir(), GitScan: true}, Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	noGit := func(string, ...string) (string, error) { return "", exec.ErrNotFound }
	a.startGitScan(wd, "key", FindGitDirs)
	check := a.concurrentGitCheck(f.d, wd)
	if _, err := GitProtectMountsChecked(wd, noGit, true, check); err != nil {
		t.Errorf("known worktree: %v", err)
	}
	planted := filepath.Join(gd, "worktrees", "planted")
	os.MkdirAll(planted, 0o755)
	if _, err := GitProtectMountsChecked(wd, noGit, true, check); err == nil || !strings.Contains(err.Error(), planted) {
		t.Errorf("new worktree during another session: %v", err)
	}
	if fileExists(filepath.Join(planted, "commondir")) {
		t.Error("wrote into the new worktree before the check")
	}
}

// Right before docker mounts them, the git paths are looked at once more.
func TestGitMountsUnchanged(t *testing.T) {
	wd, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, wd)
	w := filepath.Join(wd, ".git", "worktrees", "x")
	os.MkdirAll(w, 0o755)
	project, err := ProjectMounts(wd, wd)
	if err != nil {
		t.Fatal(err)
	}
	git := gitMounts(t, wd, ExecGit)
	again := func() error { return mountsUnchanged(wd, wd, project, nil, false, git) }
	if err := again(); err != nil {
		t.Fatalf("nothing changed: %v", err)
	}
	os.Rename(w, w+"-old")
	if err := again(); err == nil || !strings.Contains(err.Error(), "changed while it was starting") {
		t.Errorf("worktree gone: %v", err)
	}
	if err := os.Symlink(t.TempDir(), w); err != nil {
		t.Skip(err)
	}
	if err := again(); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("worktree is a symlink now: %v", err)
	}
	// the project folder itself, moved by a session in the folder above
	other := t.TempDir()
	os.Rename(wd, wd+"-old")
	defer os.Rename(wd+"-old", wd)
	if err := os.Symlink(other, wd); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(wd)
	if err := again(); err == nil || !strings.Contains(err.Error(), "changed while it was starting") {
		t.Errorf("project folder is a symlink now: %v", err)
	}
}

// A rebase left behind in a linked worktree lies in .git/worktrees/<name>.
func TestUnfinishedRebaseInWorktree(t *testing.T) {
	wd, _ := filepath.EvalSymlinks(t.TempDir())
	gd := filepath.Join(wd, ".git")
	bareRepo(t, gd)
	state := filepath.Join(gd, "worktrees", "feature", "rebase-merge")
	writeFile(t, filepath.Join(state, "git-rebase-todo"), "pick 1\nexec touch /tmp/x\n")
	for _, scan := range []bool{true, false} {
		found, execs := unfinishedGit(sessionGitDirs(wd, scan, FindGitDirs))
		if !slices.Equal(found, []string{state}) || !slices.Equal(execs, []string{"exec touch /tmp/x"}) {
			t.Errorf("scan %v: found %q, execs %q", scan, found, execs)
		}
	}
}

// The sandbox can put anything in the place of the todo list; ocbox must
// not wait for it at the end of the session.
func TestUnfinishedRebaseTodoIsNoFile(t *testing.T) {
	mkfifo, err := exec.LookPath("mkfifo")
	if err != nil {
		t.Skip(err)
	}
	gd := t.TempDir()
	state := filepath.Join(gd, "rebase-merge")
	os.MkdirAll(state, 0o755)
	if err := exec.Command(mkfifo, filepath.Join(state, "git-rebase-todo")).Run(); err != nil {
		t.Skip(err)
	}
	done := make(chan []string, 1)
	go func() {
		found, _ := unfinishedGit([]string{gd})
		done <- found
	}()
	select {
	case found := <-done:
		if len(found) != 1 {
			t.Errorf("found = %q", found)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("blocked on the FIFO")
	}
}
