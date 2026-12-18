package oc

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// fakeNTFS makes the test's file system behave like an NTFS drive: lookups
// ignore letter case in every directory that is not flagged case-sensitive,
// and the names in short have 8.3 short names. Restored when the test ends.
type fakeNTFS struct {
	sensitive map[string]bool
	short     map[string]string // short name -> long name
	setErr    error
}

func newFakeNTFS(t *testing.T) *fakeNTFS {
	f := &fakeNTFS{sensitive: map[string]bool{}, short: map[string]string{
		"GIT~1": ".git", "SANDBO~1": ProjectDir, "COMMON~1": "commondir", "LONGFO~1": "longfolder",
	}}
	ol, ocbox, os_, oe := lstat, dirCaseSensitive, setDirCaseSensitive, exactShortName
	t.Cleanup(func() { lstat, dirCaseSensitive, setDirCaseSensitive, exactShortName = ol, ocbox, os_, oe })
	lstat = func(p string) (os.FileInfo, error) {
		dir, base := filepath.Dir(p), filepath.Base(p)
		if long, ok := f.short[base]; ok {
			base = long
		} else {
			// the exact name, or with another letter case where the
			// directory allows it (the real file system may fold too)
			entries, _ := os.ReadDir(dir)
			found := ""
			for _, e := range entries {
				if e.Name() == base || (found == "" && !f.sensitive[dir] && strings.EqualFold(e.Name(), base)) {
					found = e.Name()
				}
			}
			if found == "" {
				return nil, os.ErrNotExist
			}
			base = found
		}
		return os.Lstat(filepath.Join(dir, base))
	}
	dirCaseSensitive = func(d string) (bool, error) { return f.sensitive[d], nil }
	setDirCaseSensitive = func(d string) error {
		if f.setErr != nil {
			return f.setErr
		}
		f.sensitive[d] = true
		return nil
	}
	exactShortName = func(string) string { return "" }
	return f
}

func caseTestApp(t *testing.T) (*App, *bytes.Buffer) {
	var errOut bytes.Buffer
	return &App{S: &Settings{DataDir: t.TempDir(), GitScan: true, CaseSensitive: true}, Stdout: &bytes.Buffer{}, Stderr: &errOut}, &errOut
}

// The protected paths of a project with a nested repository, as the session
// start collects them.
func caseTestProject(t *testing.T) (wd string, protected []string) {
	wd, _ = filepath.EvalSymlinks(t.TempDir())
	return wd, caseTestProjectIn(t, wd)
}

func caseTestProjectIn(t *testing.T, wd string) (protected []string) {
	bareRepo(t, filepath.Join(wd, ".git"))
	bareRepo(t, filepath.Join(wd, "longfolder", "inner", ".git"))
	noGit := func(string, ...string) (string, error) { return "", exec.ErrNotFound }
	gitMounts, err := GitProtectMounts(wd, noGit, true)
	if err != nil {
		t.Fatal(err)
	}
	projectMounts, err := ProjectMounts(wd, wd)
	if err != nil {
		t.Fatal(err)
	}
	return mountSources(append(gitMounts, projectMounts...))
}

func TestMountSources(t *testing.T) {
	wd, protected := caseTestProject(t)
	for _, want := range []string{
		filepath.Join(wd, ".git"), filepath.Join(wd, ".git", "config"), filepath.Join(wd, ".git", "hooks"),
		filepath.Join(wd, ".git", "commondir"), filepath.Join(wd, "longfolder", "inner", ".git", "config"),
		filepath.Join(wd, ProjectDir), DraftDir(wd),
	} {
		if !slices.Contains(protected, want) {
			t.Errorf("missing %s in %q", want, protected)
		}
	}
	if got := mountSources([]string{"-e", "A=b", "-v", "volume:/home/dev", "--rm"}); len(got) != 0 {
		t.Errorf("not a protected path: %q", got)
	}
}

// Finding 4 of the second review: on a drive that ignores letter case,
// .GIT/config and GIT~1/config reach .git/config past the read-only mount.
// The guard makes every directory on the way case-sensitive and mounts the
// short names read-only.
func TestCaseGuardClosesOtherSpellings(t *testing.T) {
	wd, protected := caseTestProject(t)
	f := newFakeNTFS(t)
	a, errOut := caseTestApp(t)

	if p, alias := caseAlias(wd, protected); p == "" || !strings.EqualFold(p, alias) || p == alias {
		t.Fatalf("before the guard another spelling must be found, got %q %q", p, alias)
	}
	mounts, watch := a.guardCase(wd, protected)

	// every directory that holds a protected name, and those on the way
	for _, d := range []string{
		wd, filepath.Join(wd, ".git"), filepath.Join(wd, "longfolder"),
		filepath.Join(wd, "longfolder", "inner"), filepath.Join(wd, "longfolder", "inner", ".git"),
		filepath.Join(wd, ProjectDir),
	} {
		if !f.sensitive[d] {
			t.Errorf("%s is not case-sensitive", d)
		}
		if !slices.Contains(watch, d) {
			t.Errorf("%s is not checked at the end", d)
		}
	}
	// nothing outside the mounted directory is touched
	for d := range f.sensitive {
		if d != wd && !hasPathPrefix(d, wd) {
			t.Errorf("flag set outside the project: %s", d)
		}
	}
	if p, alias := caseAlias(wd, protected); p != "" {
		t.Errorf("after the guard %s is still reachable as %s", p, alias)
	}
	if !strings.Contains(errOut.String(), "ocbox: folders made case-sensitive (") || strings.Contains(errOut.String(), "warning:") {
		t.Errorf("want a note about the change and no warning:\n%s", errOut)
	}
	// the short names: the same file or directory, read-only
	for _, want := range []string{
		filepath.Join(wd, ".git") + ":" + ContainerPath(filepath.Join(wd, "GIT~1")) + ":ro",
		filepath.Join(wd, ProjectDir) + ":" + ContainerPath(filepath.Join(wd, "SANDBO~1")) + ":ro",
		filepath.Join(wd, ".git", "commondir") + ":" + ContainerPath(filepath.Join(wd, ".git", "COMMON~1")) + ":ro",
		filepath.Join(wd, "longfolder") + ":" + ContainerPath(filepath.Join(wd, "LONGFO~1")) + ":ro",
		filepath.Join(wd, "longfolder", "inner", ".git") + ":" + ContainerPath(filepath.Join(wd, "longfolder", "inner", "GIT~1")) + ":ro",
	} {
		if !slices.Contains(mounts, want) {
			t.Errorf("missing mount %s in\n%s", want, strings.Join(mounts, "\n"))
		}
	}
	for i := 1; i < len(mounts); i += 2 {
		if !strings.HasSuffix(mounts[i], ":ro") {
			t.Errorf("a short name mounted writable: %s", mounts[i])
		}
	}
	// no mount twice at one path (docker refuses that)
	seen := map[string]bool{}
	for i := 1; i < len(mounts); i += 2 {
		target := strings.TrimSuffix(mounts[i], ":ro")
		target = target[strings.LastIndex(target, ":")+1:]
		if seen[target] {
			t.Errorf("two mounts at %s", target)
		}
		seen[target] = true
	}

	// a second start changes nothing and says nothing
	errOut.Reset()
	a.guardCase(wd, protected)
	if errOut.Len() != 0 {
		t.Errorf("second start: %s", errOut)
	}
	// the flags are still there at the end of the session
	if a.warnCaseLost(wd, watch) {
		t.Errorf("warned without a change: %s", errOut)
	}
	// ... and if the sandbox took one away, ocbox says so
	delete(f.sensitive, filepath.Join(wd, ".git"))
	if !a.warnCaseLost(wd, watch) || !strings.Contains(errOut.String(), "warning: folders no longer case-sensitive (1)\n  .git\n") {
		t.Errorf("no warning about the lost flag: %s", errOut)
	}
}

// Where the flag cannot be set (no NTFS, feature missing) or is switched
// off, ocbox warns as before and starts.
func TestCaseGuardWarnsWhenItCannotHelp(t *testing.T) {
	wd, protected := caseTestProject(t)
	f := newFakeNTFS(t)
	f.setErr = errors.New("the request is not supported")
	a, errOut := caseTestApp(t)
	_, watch := a.guardCase(wd, protected)
	if out := errOut.String(); !strings.Contains(out, "warning") || !strings.Contains(out, "not supported") {
		t.Errorf("want a warning with the reason:\n%s", out)
	}
	if len(watch) != 0 {
		t.Errorf("nothing was set, nothing to check: %q", watch)
	}

	f.setErr = nil
	a.S.CaseSensitive = false
	errOut.Reset()
	mounts, _ := a.guardCase(wd, protected)
	if out := errOut.String(); !strings.Contains(out, "warning") || !strings.Contains(out, "OCBOX_CASE_SENSITIVE=0") {
		t.Errorf("want a warning that names the setting:\n%s", out)
	}
	if len(f.sensitive) != 0 {
		t.Errorf("OCBOX_CASE_SENSITIVE=0 must not change folders: %v", f.sensitive)
	}
	if len(mounts) == 0 {
		t.Error("the short names are mounted read-only in any case")
	}
}

// On a case-sensitive file system the guard does nothing at all.
func TestCaseGuardLeavesLinuxAlone(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs a case-sensitive file system")
	}
	wd, protected := caseTestProject(t)
	a, errOut := caseTestApp(t)
	mounts, _ := a.guardCase(wd, protected)
	if len(mounts) != 0 || errOut.Len() != 0 {
		t.Errorf("mounts %q, output %q", mounts, errOut)
	}
}

func TestShortNameGuesses(t *testing.T) {
	for name, want := range map[string]string{
		".git": "GIT~1", ".sandbox": "SANDBO~1", "commondir": "COMMON~1",
		"config.worktree": "CONFIG~1.WOR", "my project": "MYPROJ~1", ".husky": "HUSKY~1", "a.b.cdef": "AB~1.CDE",
	} {
		if got := shortNameGuesses(name); len(got) != 4 || got[0] != want {
			t.Errorf("%s: got %q, want first %s", name, got, want)
		}
	}
	if got := shortNameGuesses("..."); got != nil {
		t.Errorf("no name left: %q", got)
	}
}

// ocbox casedir: an empty folder gets the flag, a folder with files is refused
// (Windows would refuse it too).
func TestCaseDir(t *testing.T) {
	f := newFakeNTFS(t)
	a, errOut := caseTestApp(t)
	dir := filepath.Join(t.TempDir(), "new", "project")
	if err := a.CaseDir([]string{dir}); err != nil {
		t.Fatal(err)
	}
	if !f.sensitive[dir] || !strings.Contains(errOut.String(), "case-sensitive now") {
		t.Errorf("flag %v, output %q", f.sensitive[dir], errOut)
	}
	// again: nothing to do
	if err := a.CaseDir([]string{dir}); err != nil {
		t.Error(err)
	}
	full := t.TempDir()
	os.WriteFile(filepath.Join(full, "file"), nil, 0o644)
	if err := a.CaseDir([]string{full}); err == nil || !strings.Contains(err.Error(), "not empty") || f.sensitive[full] {
		t.Errorf("a folder with files: %v", err)
	}
	if err := a.CaseDir(nil); err == nil {
		t.Error("usage error expected")
	}
}

// A warning before the session waits for Enter the first time a directory
// shows it, not at every start; a changed one waits again, and so does one
// that had gone away in between.
func TestUnseenWarnings(t *testing.T) {
	a, _ := caseTestApp(t)
	if unseen, _ := a.unseenWarnings("key"); unseen {
		t.Error("no warning, nothing to confirm")
	}
	a.warn(note("this drive ignores letter case: %s", "x"))
	unseen, confirmed := a.unseenWarnings("key")
	if !unseen {
		t.Fatal("a new warning must be confirmed")
	}
	// not confirmed (no terminal, Ctrl-C): asks again
	if unseen, _ := a.unseenWarnings("key"); !unseen {
		t.Error("unconfirmed warning counted as seen")
	}
	confirmed()
	if unseen, _ := a.unseenWarnings("key"); unseen {
		t.Error("the same warning asks a second time")
	}
	if unseen, _ := a.unseenWarnings("other"); !unseen {
		t.Error("another directory has not seen it")
	}
	a.warn(note("another warning"))
	unseen, confirmed = a.unseenWarnings("key")
	if !unseen {
		t.Error("a changed set of warnings must be confirmed")
	}
	confirmed()
	// gone, then back: asks again
	a.startWarnings = nil
	a.unseenWarnings("key")
	a.warn(note("another warning"))
	if unseen, _ := a.unseenWarnings("key"); !unseen {
		t.Error("a warning that comes back must be confirmed")
	}
}
