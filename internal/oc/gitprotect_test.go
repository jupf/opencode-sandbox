package oc

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func roMount(p string) string { return p + ":" + ContainerPath(p) + ":ro" }
func rwMount(p string) string { return p + ":" + ContainerPath(p) }

// .git/commondir makes git take config and hooks from another directory.
// ocbox writes one that names the git directory itself and mounts it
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

	// config.worktree is created and read-only, for the main worktree and
	// the linked one, with extensions.worktreeConfig and also without it:
	// a file planted while git ignores it would count once the host turns
	// the extension on
	wtConfigs := []string{filepath.Join(gd, "config.worktree"), filepath.Join(w, "config.worktree")}
	for _, on := range []bool{false, true} {
		if on {
			exec.Command("git", "-C", repo, "config", "extensions.worktreeConfig", "true").Run()
		}
		got = gitMounts(t, repo, ExecGit)
		for _, p := range wtConfigs {
			if !slices.Contains(got, roMount(p)) {
				t.Errorf("extension %v: missing read-only %s in %q", on, p, got)
			}
			if _, err := os.Stat(p); err != nil {
				t.Errorf("extension %v: %s not created: %v", on, p, err)
			}
		}
		if out, err := exec.Command("git", "-C", repo, "status").CombinedOutput(); err != nil {
			t.Errorf("extension %v: git status with config.worktree: %v %s", on, err, out)
		}
	}
}

// A config.worktree with content while the repository does not turn
// extensions.worktreeConfig on: git ignores it until the extension comes,
// so the start warns about it.
func TestUnusedWorktreeConfigs(t *testing.T) {
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, repo)
	gd := filepath.Join(repo, ".git")
	w := filepath.Join(gd, "worktrees", "feature")
	os.MkdirAll(w, 0o755)
	main, linked := filepath.Join(gd, "config.worktree"), filepath.Join(w, "config.worktree")
	os.WriteFile(main, []byte("\n"), 0o644)
	os.WriteFile(linked, []byte("[core]\n\tfsmonitor = ./x.sh\n"), 0o644)
	sources := []string{gd, filepath.Join(gd, "config"), main, linked}
	if got := unusedWorktreeConfigs(sources); !slices.Equal(got, []string{linked}) {
		t.Errorf("without the extension: got %q, want only %s", got, linked)
	}
	os.WriteFile(main, []byte("[core]\n\tsparseCheckout = true\n"), 0o644)
	if got := unusedWorktreeConfigs(sources); len(got) != 2 {
		t.Errorf("both with content: got %q", got)
	}
	exec.Command("git", "-C", repo, "config", "extensions.worktreeConfig", "true").Run()
	if got := unusedWorktreeConfigs(sources); len(got) != 0 {
		t.Errorf("with the extension git reads them anyway: got %q", got)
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
	dirs := sessionGitDirs(repo, true, FindGitDirs)
	if a.warnUnfinishedGit(repo, dirs) || errOut.Len() != 0 {
		t.Fatalf("no rebase, but: %s", errOut.String())
	}
	// "break" stops the rebase, the exec line after it is still to come
	editor := `sh -c 'printf "break\nexec touch /tmp/pwned-by-sandbox\n" >> "$1"' --`
	git([]string{"GIT_SEQUENCE_EDITOR=" + editor}, "rebase", "-q", "-i", "HEAD~1")
	if !a.warnUnfinishedGit(repo, dirs) {
		t.Fatal("no warning about the rebase")
	}
	out := errOut.String()
	for _, want := range []string{"rebase-merge", "exec touch /tmp/pwned-by-sandbox", "git rebase --abort"} {
		if !strings.Contains(out, want) {
			t.Errorf("warning lacks %q: %s", want, out)
		}
	}
}

// While a session runs in an overlapping folder, a git directory that no
// session start has seen stops the start (race between ocbox's symlink check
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
	a.startGitScan(wd, "key", FindGitDirs)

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

// A .git file (checkout of a submodule or a linked worktree) names the git
// directory. It is mounted read-only, and the directories on the way to it
// become mount points, so that neither the file nor a directory above it
// can be replaced.
func TestGitProtectMountsGitFiles(t *testing.T) {
	noGit := func(string, ...string) (string, error) { return "", exec.ErrNotFound }
	wd, _ := filepath.EvalSymlinks(t.TempDir())
	j := func(parts ...string) string { return filepath.Join(append([]string{wd}, parts...)...) }
	bareRepo(t, j(".git"))
	bareRepo(t, j(".git", "modules", "lib"))
	os.MkdirAll(j("vendor", "lib"), 0o755)
	os.WriteFile(j("vendor", "lib", ".git"), []byte("gitdir: ../../.git/modules/lib\n"), 0o644)
	// a linked worktree of a repository outside the mount
	os.MkdirAll(j("wt"), 0o755)
	os.WriteFile(j("wt", ".git"), []byte("gitdir: "+filepath.Join(filepath.Dir(wd), "elsewhere", ".git", "worktrees", "wt")+"\n"), 0o644)

	got := gitMounts(t, wd, noGit)
	for _, w := range []string{
		roMount(j("vendor", "lib", ".git")), rwMount(j("vendor", "lib")), rwMount(j("vendor")),
		roMount(j("wt", ".git")), rwMount(j("wt")),
		rwMount(j(".git", "modules")), // on the way to the submodule's git directory
	} {
		if !slices.Contains(got, w) {
			t.Errorf("missing %q in %q", w, got)
		}
	}
	if slices.Contains(got, rwMount(wd)) {
		t.Errorf("the project directory itself is mounted a second time: %q", got)
	}

	// OCBOX_GIT_SCAN=0 leaves them alone
	only, err := GitProtectMounts(wd, noGit, false)
	if err != nil || slices.Contains(only, roMount(j("vendor", "lib", ".git"))) {
		t.Errorf("without the scan: %q, %v", only, err)
	}
}

// A .git file that names a directory inside the mount which ocbox does not
// protect stops the start: the sandbox can write that directory's config.
func TestGitProtectMountsRefusesGitFileToUnprotectedDir(t *testing.T) {
	noGit := func(string, ...string) (string, error) { return "", exec.ErrNotFound }
	for name, pointer := range map[string]string{
		"plain directory":   "gitdir: ../evil\n",
		"missing directory": "gitdir: ../later\n",
		"absolute":          "",
		"the project":       "gitdir: ..\n",
	} {
		wd, _ := filepath.EvalSymlinks(t.TempDir())
		bareRepo(t, filepath.Join(wd, ".git"))
		os.MkdirAll(filepath.Join(wd, "evil"), 0o755)
		os.WriteFile(filepath.Join(wd, "evil", "config"), []byte("[core]\n\tfsmonitor = x\n"), 0o644)
		os.MkdirAll(filepath.Join(wd, "sub"), 0o755)
		if pointer == "" {
			pointer = "gitdir: " + filepath.Join(wd, "evil") + "\n"
		}
		os.WriteFile(filepath.Join(wd, "sub", ".git"), []byte(pointer), 0o644)
		_, err := GitProtectMounts(wd, noGit, true)
		if err == nil || !strings.Contains(err.Error(), filepath.Join("sub", ".git")) {
			t.Errorf("%s: want a refusal that names sub/.git, got %v", name, err)
		}
	}
	// not a pointer at all: git ignores the file, ocbox still fixes it
	wd, _ := filepath.EvalSymlinks(t.TempDir())
	bareRepo(t, filepath.Join(wd, ".git"))
	os.MkdirAll(filepath.Join(wd, "sub"), 0o755)
	os.WriteFile(filepath.Join(wd, "sub", ".git"), []byte("notes\n"), 0o644)
	if got := gitMounts(t, wd, noGit); !slices.Contains(got, roMount(filepath.Join(wd, "sub", ".git"))) {
		t.Errorf("a .git file without gitdir is not mounted read-only: %q", got)
	}
}

// With real git: a submodule and a linked worktree inside the project start
// without complaint, and git on the host works afterwards.
func TestGitProtectMountsRealSubmoduleAndWorktree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	base, _ := filepath.EvalSymlinks(t.TempDir())
	lib, repo := filepath.Join(base, "lib"), filepath.Join(base, "repo")
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "protocol.file.allow=always"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	for _, d := range []string{lib, repo} {
		os.MkdirAll(d, 0o755)
		gitInit(t, d)
		run(d, "commit", "-q", "--allow-empty", "-m", "first")
	}
	run(repo, "submodule", "add", "-q", lib, "vendor/lib")
	run(repo, "commit", "-q", "-m", "submodule")
	run(repo, "worktree", "add", "-q", "wt")

	got := gitMounts(t, repo, ExecGit)
	for _, w := range []string{
		roMount(filepath.Join(repo, "vendor", "lib", ".git")),
		roMount(filepath.Join(repo, "wt", ".git")),
		rwMount(filepath.Join(repo, "vendor", "lib")),
	} {
		if !slices.Contains(got, w) {
			t.Errorf("missing %q in %q", w, got)
		}
	}
	run(repo, "status", "--porcelain")
	run(filepath.Join(repo, "vendor", "lib"), "status", "--porcelain")
	run(filepath.Join(repo, "wt"), "status", "--porcelain")
}

func bareRepo(t *testing.T, dir string) {
	t.Helper()
	for _, d := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(dir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "config"), []byte("[core]\n\tbare = true\n"), 0o644)
}

// A .git/config written in the sandbox can name any directory as its work
// tree. ProjectRoot must not follow it out of the started directory: the
// session would get the other project's home and allowlist.
func TestProjectRootIgnoresForeignWorktree(t *testing.T) {
	other, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, other)
	plain, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, plain)
	if out, err := exec.Command("git", "-C", plain, "config", "core.worktree", other).CombinedOutput(); err != nil {
		t.Fatalf("git config: %v %s", err, out)
	}
	if top, _ := ExecGit(plain, "rev-parse", "--show-toplevel"); filepath.Clean(top) != other {
		t.Skipf("this git does not report the foreign work tree (%q)", top)
	}
	if got := ProjectRoot(plain, ExecGit); got != plain {
		t.Errorf("ProjectRoot = %q, want the started directory %q", got, plain)
	}
	// the normal cases still work
	sub := filepath.Join(other, "pkg")
	os.MkdirAll(sub, 0o755)
	if got := ProjectRoot(sub, ExecGit); got != other {
		t.Errorf("ProjectRoot(subdir) = %q, want %q", got, other)
	}
}

// Repositories in subdirectories and submodules get the same mounts as the
// project's own .git.
func TestGitProtectMountsNested(t *testing.T) {
	noGit := func(string, ...string) (string, error) { return "", exec.ErrNotFound }
	wd, _ := filepath.EvalSymlinks(t.TempDir())
	nested := filepath.Join(wd, "a", ".git")
	bareRepo(t, nested)
	mod := filepath.Join(wd, ".git", "modules", "m")
	bareRepo(t, filepath.Join(wd, ".git"))
	bareRepo(t, mod)

	got := gitMounts(t, wd, noGit)
	for _, gd := range []string{filepath.Join(wd, ".git"), nested, mod} {
		for _, w := range []string{gd + ":" + ContainerPath(gd),
			filepath.Join(gd, "hooks") + ":" + ContainerPath(filepath.Join(gd, "hooks")) + ":ro",
			filepath.Join(gd, "config") + ":" + ContainerPath(filepath.Join(gd, "config")) + ":ro"} {
			if !slices.Contains(got, w) {
				t.Errorf("missing %q in %q", w, got)
			}
		}
	}
	// OCBOX_GIT_SCAN=0: only the project's own .git
	only, err := GitProtectMounts(wd, noGit, false)
	if err != nil || len(only) != 10 {
		t.Errorf("without the scan: want 5 mounts, got %q, %v", only, err)
	}
	// a symlinked hooks directory in a nested repository stops the start
	os.RemoveAll(filepath.Join(nested, "hooks"))
	if err := os.Symlink(t.TempDir(), filepath.Join(nested, "hooks")); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	if _, err := GitProtectMounts(wd, noGit, true); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("want a symlink error, got %v", err)
	}
}

func gitInit(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
}

func gitMounts(t *testing.T, wd string, git GitRunner) []string {
	t.Helper()
	got, err := GitProtectMounts(wd, git, true)
	if err != nil {
		t.Fatalf("GitProtectMounts(%s): %v", wd, err)
	}
	return got
}

func TestGitProtectMounts(t *testing.T) {
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, repo)
	os.MkdirAll(filepath.Join(repo, ".husky", "_"), 0o755)
	exec.Command("git", "-C", repo, "config", "core.hooksPath", ".husky/_").Run()

	got := gitMounts(t, repo, ExecGit)
	mnt := func(opt string, parts ...string) string {
		p := filepath.Join(append([]string{repo}, parts...)...)
		return p + ":" + ContainerPath(p) + opt
	}
	// .git and .husky are mount points of their own (writable): a mount
	// point cannot be renamed and replaced
	want := []string{mnt("", ".git"), mnt(":ro", ".git", "hooks"), mnt(":ro", ".git", "config"),
		mnt(":ro", ".git", "commondir"), mnt(":ro", ".git", "config.worktree"), mnt("", ".husky"), mnt(":ro", ".husky", "_")}
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("missing %q in %q", w, got)
		}
	}
	if len(got) != 2*len(want) {
		t.Errorf("want %d mounts, got %q", len(want), got)
	}

	// core.hooksPath = .git/hooks: no second mount at the same path
	exec.Command("git", "-C", repo, "config", "core.hooksPath", ".git/hooks").Run()
	if got := gitMounts(t, repo, ExecGit); len(got) != 10 {
		t.Errorf("hooksPath .git/hooks: want 5 mounts, got %q", got)
	}
	exec.Command("git", "-C", repo, "config", "--unset", "core.hooksPath").Run()

	// started in a subdirectory: .git is outside the mount, nothing to protect
	sub := filepath.Join(repo, "pkg")
	os.MkdirAll(sub, 0o755)
	if got := gitMounts(t, sub, ExecGit); len(got) != 0 {
		t.Errorf("subdir: want no mounts, got %v", got)
	}

	// not a repo
	if got := gitMounts(t, t.TempDir(), ExecGit); len(got) != 0 {
		t.Errorf("non-repo: want no mounts, got %v", got)
	}
}

// Docker follows a symlink in the source of a mount: a .git/hooks,
// .git/config or hooks path that the sandbox turned into a symlink must
// stop the next start instead of mounting what it points to.
func TestGitProtectMountsRefusesSymlinks(t *testing.T) {
	secret := t.TempDir()
	os.WriteFile(filepath.Join(secret, "id_ed25519"), []byte("key"), 0o600)
	link := func(t *testing.T, target, name string) {
		t.Helper()
		if err := os.Symlink(target, name); err != nil {
			t.Skipf("no symlinks here: %v", err)
		}
	}
	noGit := func(string, ...string) (string, error) { return "", exec.ErrNotFound }
	newRepo := func(t *testing.T) string {
		repo, _ := filepath.EvalSymlinks(t.TempDir())
		gitInit(t, repo)
		return repo
	}
	refused := func(t *testing.T, wd string, git GitRunner) {
		t.Helper()
		got, err := GitProtectMounts(wd, git, true)
		if err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Errorf("want a symlink error, got %q, %v", got, err)
		}
	}
	t.Run("hooks", func(t *testing.T) {
		repo := newRepo(t)
		os.RemoveAll(filepath.Join(repo, ".git", "hooks"))
		link(t, secret, filepath.Join(repo, ".git", "hooks"))
		refused(t, repo, ExecGit)
		refused(t, repo, noGit)
	})
	t.Run("config", func(t *testing.T) {
		repo := newRepo(t)
		cfg := filepath.Join(repo, ".git", "config")
		data, _ := os.ReadFile(cfg)
		os.WriteFile(filepath.Join(secret, "config"), data, 0o644)
		os.Remove(cfg)
		link(t, filepath.Join(secret, "config"), cfg)
		refused(t, repo, ExecGit)
		refused(t, repo, noGit)
	})
	t.Run("git dir", func(t *testing.T) {
		repo := newRepo(t)
		moved := filepath.Join(t.TempDir(), "moved")
		os.Rename(filepath.Join(repo, ".git"), moved)
		link(t, moved, filepath.Join(repo, ".git"))
		refused(t, repo, noGit)
	})
	t.Run("hooksPath", func(t *testing.T) {
		repo := newRepo(t)
		exec.Command("git", "-C", repo, "config", "core.hooksPath", ".husky/_").Run()
		os.MkdirAll(filepath.Join(repo, ".husky"), 0o755)
		link(t, secret, filepath.Join(repo, ".husky", "_"))
		refused(t, repo, ExecGit)
		// a symlink further up the path
		os.RemoveAll(filepath.Join(repo, ".husky"))
		os.MkdirAll(filepath.Join(secret, "_"), 0o755)
		link(t, secret, filepath.Join(repo, ".husky"))
		refused(t, repo, ExecGit)
	})
}

func TestGitProtectMountsWithoutGit(t *testing.T) {
	noGit := func(string, ...string) (string, error) { return "", exec.ErrNotFound }
	dir := t.TempDir()
	if got := gitMounts(t, dir, noGit); len(got) != 0 {
		t.Errorf("no .git: want no mounts, got %v", got)
	}
	os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
	os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[core]\n"), 0o644)
	got := gitMounts(t, dir, noGit)
	gd := filepath.Join(dir, ".git")
	if !slices.Contains(got, gd+":"+ContainerPath(gd)) {
		t.Errorf("missing the .git mount in %q", got)
	}
	for _, sub := range []string{"hooks", "config"} {
		p := filepath.Join(gd, sub)
		if !slices.Contains(got, p+":"+ContainerPath(p)+":ro") {
			t.Errorf("missing read-only %s in %q", sub, got)
		}
	}
}
