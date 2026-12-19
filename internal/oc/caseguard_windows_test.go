//go:build windows

package oc

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// caseSensitiveTemp returns an empty folder with the NTFS flag. Windows sets
// it only on empty folders; what is created below inherits it.
func caseSensitiveTemp(t *testing.T) string {
	root := t.TempDir()
	if err := platformSetCaseSensitive(root); err != nil {
		if os.Getenv("CI") == "" {
			t.Skipf("no per-directory case sensitivity here: %v", err)
		}
		t.Fatalf("flag on an empty folder: %v", err)
	}
	if ok, err := platformCaseSensitive(root); err != nil || !ok {
		t.Fatalf("flag not readable after setting it: %v %v", ok, err)
	}
	return root
}

// The real thing on NTFS: a project created in a case-sensitive folder has
// no other spellings, down to a nested repository, and the guard is content.
func TestCaseSensitiveFolderOnNTFS(t *testing.T) {
	wd := caseSensitiveTemp(t)
	protected := caseTestProjectIn(t, wd)
	for _, d := range NewCaseGuard(wd, protected).Dirs {
		if ok, err := platformCaseSensitive(d); err != nil || !ok {
			t.Errorf("%s did not inherit the flag (case-sensitive=%v, err=%v)", d, ok, err)
		}
	}
	// a repository made by git itself
	if git, err := exec.LookPath("git"); err == nil {
		repo := filepath.Join(wd, "cloned")
		if out, err := exec.Command(git, "init", "-q", repo).CombinedOutput(); err != nil {
			t.Fatalf("git init: %v %s", err, out)
		}
		for _, d := range []string{repo, filepath.Join(repo, ".git"), filepath.Join(repo, ".git", "hooks")} {
			if ok, err := platformCaseSensitive(d); err != nil || !ok {
				t.Errorf("git init: %s did not inherit the flag (%v, %v)", d, ok, err)
			}
		}
		if _, err := os.Lstat(filepath.Join(repo, ".GIT", "config")); err == nil {
			t.Error("git init: .GIT/config names .git/config")
		}
	}
	a, errOut := caseTestApp(t)
	_, watch := a.guardCase(wd, protected)
	if errOut.Len() != 0 {
		t.Errorf("nothing to do, nothing to say:\n%s", errOut)
	}
	for _, p := range []string{
		filepath.Join(wd, ".GIT", "config"),
		filepath.Join(wd, ".git", "CONFIG"),
		filepath.Join(wd, ".git", "Hooks"),
		filepath.Join(wd, ".git", "COMMONDIR"),
		filepath.Join(wd, strings.ToUpper(ProjectDir)),
		filepath.Join(wd, "LongFolder", "inner", ".git", "config"),
		filepath.Join(wd, "longfolder", "INNER", ".git", "config"),
		filepath.Join(wd, "longfolder", "inner", ".GIT", "config"),
		filepath.Join(wd, "longfolder", "inner", ".git", "CONFIG"),
	} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%s names a protected path", p)
		}
	}
	if _, err := os.Lstat(filepath.Join(wd, ".git", "config")); err != nil {
		t.Errorf("the real name must work: %v", err)
	}
	if a.warnCaseLost(wd, watch) {
		t.Errorf("flags lost: %s", errOut)
	}
}

// An existing (non-empty) folder: Windows refuses the flag, ocbox warns.
func TestExistingFolderOnNTFS(t *testing.T) {
	wd, protected := caseTestProject(t)
	if _, err := os.Lstat(filepath.Join(wd, ".GIT", "CONFIG")); err != nil {
		t.Skipf("this drive is case-sensitive already: %v", err)
	}
	err := platformSetCaseSensitive(wd)
	t.Logf("flag on a folder with files: %v", err)
	a, errOut := caseTestApp(t)
	a.guardCase(wd, protected)
	if err != nil && !strings.Contains(errOut.String(), "warning") {
		t.Errorf("want a warning:\n%s", errOut)
	}
}

// A short name that Windows reports leads to the same entry.
func TestPlatformShortName(t *testing.T) {
	for _, dir := range []string{t.TempDir(), caseSensitiveTemp(t)} {
		p := filepath.Join(dir, ".git")
		if err := os.Mkdir(p, 0o755); err != nil {
			t.Fatal(err)
		}
		s := platformShortName(p)
		t.Logf("short name of .git in %s: %q", dir, s)
		if s == "" {
			continue // 8.3 names are off on this drive
		}
		if got := shortNames(p); len(got) == 0 || !strings.EqualFold(got[0], s) {
			t.Errorf("shortNames: %q, Windows says %q", got, s)
		}
	}
}
