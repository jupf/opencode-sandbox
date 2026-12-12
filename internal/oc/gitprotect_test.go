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
)

func roMount(p string) string { return p + ":" + ContainerPath(p) + ":ro" }
func rwMount(p string) string { return p + ":" + ContainerPath(p) }

// .git/commondir makes git take config and hooks from another directory.
// oc writes one that names the git directory itself and mounts it
// read-only; git on the host keeps working with it.
func TestGitProtectMountsCommondir(t *testing.T) {
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, repo)
	gd := filepath.Join(repo, ".git")
	got := gitMounts(t, repo, ExecGit)
	if !slices.Contains(got, roMount(filepath.Join(gd, "commondir"))) {
		t.Errorf("commondir not read-only in %q", got)
	}
	if data, err := os.ReadFile(filepath.Join(gd, "commondir")); err != nil || string(data) != ".\n" {
		t.Fatalf("commondir: %q, %v", data, err)
	}
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("commit", "-q", "--allow-empty", "-m", "x")
	git("status")
	cd := filepath.Clean(git("rev-parse", "--git-common-dir"))
	if !filepath.IsAbs(cd) {
		cd = filepath.Join(repo, cd)
	}
	if !samePath(cd, gd) {
		t.Errorf("git-common-dir %q, want %q", cd, gd)
	}
	// a second start keeps the file
	if got := gitMounts(t, repo, ExecGit); !slices.Contains(got, roMount(filepath.Join(gd, "commondir"))) {
		t.Errorf("second start: %q", got)
	}

	// one that points elsewhere (written by a session before this check)
	// stops the start
	fake := filepath.Join(gd, "x")
	os.MkdirAll(fake, 0o755)
	os.WriteFile(filepath.Join(gd, "commondir"), []byte("x\n"), 0o644)
	if _, err := GitProtectMounts(repo, ExecGit, true); err == nil || !strings.Contains(err.Error(), "commondir") {
		t.Errorf("planted commondir: want an error, got %v", err)
	}
	noGit := func(string, ...string) (string, error) { return "", exec.ErrNotFound }
	if _, err := GitProtectMounts(repo, noGit, true); err == nil || !strings.Contains(err.Error(), "commondir") {
		t.Errorf("planted commondir without git: want an error, got %v", err)
	}
	// also as an absolute path
	os.WriteFile(filepath.Join(gd, "commondir"), []byte(fake+"\n"), 0o644)
	if _, err := GitProtectMounts(repo, noGit, true); err == nil {
		t.Error("absolute commondir: want an error")
	}
	// the git directory itself, absolute, is fine
	os.WriteFile(filepath.Join(gd, "commondir"), []byte(gd+"\n"), 0o644)
	if _, err := GitProtectMounts(repo, noGit, true); err != nil {
		t.Errorf("commondir = the git dir: %v", err)
	}
	// a symlink is refused
	os.Remove(filepath.Join(gd, "commondir"))
	if err := os.Symlink(filepath.Join(fake, "c"), filepath.Join(gd, "commondir")); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	if _, err := GitProtectMounts(repo, noGit, true); err == nil {
		t.Error("symlinked commondir: want an error")
	}
}

// Nested repositories (and bare ones) get the same protection.
func TestGitProtectMountsCommondirNested(t *testing.T) {
	noGit := func(string, ...string) (string, error) { return "", exec.ErrNotFound }
	wd, _ := filepath.EvalSymlinks(t.TempDir())
	nested := filepath.Join(wd, "a", ".git")
	bareRepo(t, nested)
	got := gitMounts(t, wd, noGit)
	if !slices.Contains(got, roMount(filepath.Join(nested, "commondir"))) {
		t.Errorf("nested commondir not protected: %q", got)
	}
	os.WriteFile(filepath.Join(nested, "commondir"), []byte("../../elsewhere\n"), 0o644)
	if _, err := GitProtectMounts(wd, noGit, true); err == nil {
		t.Error("planted commondir in a nested repository: want an error")
	}
}

// Linked worktrees: their git directories live in .git/worktrees/<name>,
// with a commondir of their own that git in the worktree follows.
func TestGitProtectMountsWorktrees(t *testing.T) {
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, repo)
	if out, err := exec.Command("git", "-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "x").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	wtDir := filepath.Join(t.TempDir(), "feature")
	if out, err := exec.Command("git", "-C", repo, "worktree", "add", "-q", wtDir).CombinedOutput(); err != nil {
		t.Fatalf("worktree add: %v %s", err, out)
	}
	gd := filepath.Join(repo, ".git")
	w := filepath.Join(gd, "worktrees", "feature")
	got := gitMounts(t, repo, ExecGit)
	for _, want := range []string{rwMount(filepath.Join(gd, "worktrees")), rwMount(w), roMount(filepath.Join(w, "commondir"))} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if out, err := exec.Command("git", "-C", wtDir, "status").CombinedOutput(); err != nil {
		t.Errorf("git in the worktree: %v %s", err, out)
	}
	// a worktree's commondir that leads elsewhere stops the start
	os.WriteFile(filepath.Join(w, "commondir"), []byte("../../x\n"), 0o644)
	if _, err := GitProtectMounts(repo, ExecGit, true); err == nil || !strings.Contains(err.Error(), "commondir") {
		t.Errorf("planted worktree commondir: want an error, got %v", err)
	}
	os.WriteFile(filepath.Join(w, "commondir"), []byte("../..\n"), 0o644)

	// extensions.worktreeConfig: config.worktree is created and read-only,
	// for the main worktree and the linked one
	exec.Command("git", "-C", repo, "config", "extensions.worktreeConfig", "true").Run()
	got = gitMounts(t, repo, ExecGit)
	for _, p := range []string{filepath.Join(gd, "config.worktree"), filepath.Join(w, "config.worktree")} {
		if !slices.Contains(got, roMount(p)) {
			t.Errorf("missing read-only %s in %q", p, got)
		}
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s not created: %v", p, err)
		}
	}
	if out, err := exec.Command("git", "-C", repo, "status").CombinedOutput(); err != nil {
		t.Errorf("git status with config.worktree: %v %s", err, out)
	}
}

// An interactive rebase left behind with an exec line runs that line on the
// host at "git rebase --continue": the end of the session warns about it.
func TestWarnUnfinishedRebase(t *testing.T) {
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, repo)
	git := func(env []string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		cmd.Env = append(os.Environ(), env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git(nil, "commit", "-q", "--allow-empty", "-m", "1")
	git(nil, "commit", "-q", "--allow-empty", "-m", "2")
	var errOut bytes.Buffer
	a := &App{S: &Settings{DataDir: t.TempDir()}, Stdout: &bytes.Buffer{}, Stderr: &errOut}
	dirs := sessionGitDirs(repo, true)
	if a.warnUnfinishedGit(dirs) || errOut.Len() != 0 {
		t.Fatalf("no rebase, but: %s", errOut.String())
	}
	// "break" stops the rebase, the exec line after it is still to come
	editor := `sh -c 'printf "break\nexec touch /tmp/pwned-by-sandbox\n" >> "$1"' --`
	git([]string{"GIT_SEQUENCE_EDITOR=" + editor}, "rebase", "-q", "-i", "HEAD~1")
	if !a.warnUnfinishedGit(dirs) {
		t.Fatal("no warning about the rebase")
	}
	out := errOut.String()
	for _, want := range []string{"rebase-merge", "exec touch /tmp/pwned-by-sandbox", "git rebase --abort"} {
		if !strings.Contains(out, want) {
			t.Errorf("warning lacks %q: %s", want, out)
		}
	}
}

// On a file system that ignores letter case, .GIT reaches .git past the
// mounts. Simulated with an lstat that folds case; on the Windows runner
// (NTFS) the real file system answers.
func TestProtectedAliases(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, ".git"), 0o755)
	os.Mkdir(filepath.Join(dir, ProjectDir), 0o755)
	got := ProtectedAliases(dir)
	if runtime.GOOS == "windows" {
		if !slices.Contains(got, ".GIT") || !slices.Contains(got, ".SANDBOX") {
			t.Errorf("NTFS: want .GIT and .SANDBOX, got %q", got)
		}
	} else if runtime.GOOS == "linux" && len(got) != 0 {
		t.Errorf("case-sensitive: want none, got %q", got)
	}

	defer func(f func(string) (os.FileInfo, error)) { lstat = f }(lstat)
	lstat = func(p string) (os.FileInfo, error) {
		base := filepath.Base(p)
		switch base {
		case "GIT~1":
			base = ".git"
		case "SANDBO~1":
			base = ProjectDir
		default:
			base = strings.ToLower(base)
		}
		return os.Lstat(filepath.Join(filepath.Dir(p), base))
	}
	got = ProtectedAliases(dir)
	for _, want := range []string{".GIT", "GIT~1", ".SANDBOX", "SANDBO~1"} {
		if !slices.Contains(got, want) {
			t.Errorf("folding lstat: missing %q in %q", want, got)
		}
	}
	// nothing to protect, nothing to report
	if got := ProtectedAliases(t.TempDir()); len(got) != 0 {
		t.Errorf("empty dir: %q", got)
	}
}

// While a session runs in an overlapping folder, a git directory that no
// session start has seen stops the start (race between oc's symlink check
// and docker's mount).
func TestConcurrentGitCheck(t *testing.T) {
	wd, _ := filepath.EvalSymlinks(t.TempDir())
	bareRepo(t, filepath.Join(wd, ".git"))
	known := filepath.Join(wd, "known", ".git")
	bareRepo(t, known)
	f := newFakeDocker(t)
	a := &App{S: &Settings{DataDir: t.TempDir(), GitScan: true}, Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	noGit := func(string, ...string) (string, error) { return "", exec.ErrNotFound }

	// no other session: no check
	if a.concurrentGitCheck(f.d, wd) != nil {
		t.Fatal("check without a running session")
	}
	// the first session's start records the repositories (also wd's own)
	a.startGitScan(wd, "key")

	f.on("ps", 0, "/some/other/project\n"+wd+"\n")
	check := a.concurrentGitCheck(f.d, wd)
	if check == nil {
		t.Fatal("no check with a session in the same folder")
	}
	if _, err := GitProtectMountsChecked(wd, noGit, true, check); err != nil {
		t.Errorf("known repositories: %v", err)
	}
	// a repository that the running session created
	planted := filepath.Join(wd, "planted", ".git")
	bareRepo(t, planted)
	if _, err := GitProtectMountsChecked(wd, noGit, true, check); err == nil || !strings.Contains(err.Error(), planted) {
		t.Errorf("new repository during another session: want an error, got %v", err)
	}
	// a session in a subfolder overlaps too; one elsewhere does not
	g := newFakeDocker(t)
	g.on("ps", 0, filepath.Join(wd, "known")+"\n")
	if a.concurrentGitCheck(g.d, wd) == nil {
		t.Error("session in a subfolder: no check")
	}
	h := newFakeDocker(t)
	h.on("ps", 0, wd+"-other\n")
	if a.concurrentGitCheck(h.d, wd) != nil {
		t.Error("session in a sibling folder: check")
	}
	// without the scan there are no lists: no check
	a.S.GitScan = false
	if a.concurrentGitCheck(f.d, wd) != nil {
		t.Error("check without the scan")
	}
}
