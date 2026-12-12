//go:build windows

package oc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The real thing on NTFS: before the guard .GIT names .git, afterwards it
// does not, for the whole chain down to a nested repository.
func TestCaseGuardOnNTFS(t *testing.T) {
	wd, protected := caseTestProject(t)
	config := filepath.Join(wd, ".git", "config")
	other := filepath.Join(wd, ".GIT", "CONFIG")
	if _, err := os.Lstat(other); err != nil {
		t.Skipf("this drive is case-sensitive already: %v", err)
	}
	if ok, err := platformCaseSensitive(wd); err != nil || ok {
		if err != nil && os.Getenv("CI") == "" {
			t.Skipf("no per-directory case sensitivity here: %v", err)
		}
		t.Fatalf("a new folder: case-sensitive=%v, err=%v", ok, err)
	}
	a, errOut := caseTestApp(t)
	_, watch := a.guardCase(wd, protected)
	if strings.Contains(errOut.String(), "warning") {
		if os.Getenv("CI") == "" {
			t.Skipf("the flag cannot be set here:\n%s", errOut)
		}
		t.Fatalf("guard failed:\n%s", errOut)
	}
	for _, p := range []string{
		other,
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
			t.Errorf("%s still names a protected path", p)
		}
	}
	if _, err := os.Lstat(config); err != nil {
		t.Errorf("the real name must still work: %v", err)
	}
	if ok, err := platformCaseSensitive(wd); err != nil || !ok {
		t.Errorf("flag not readable after setting it: %v %v", ok, err)
	}
	if p, alias := caseAlias(wd, protected); p != "" {
		t.Errorf("%s still reachable as %s", p, alias)
	}
	if a.warnCaseLost(watch) {
		t.Errorf("flags lost: %s", errOut)
	}
	// a folder created afterwards inherits the flag
	sub := filepath.Join(wd, "newdir")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if ok, err := platformCaseSensitive(sub); err != nil || !ok {
		t.Logf("a new subfolder does not inherit the flag here (case-sensitive=%v, err=%v)", ok, err)
	}
}

// A short name that Windows reports leads to the same entry.
func TestPlatformShortName(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, ".git")
	if err := os.Mkdir(p, 0o755); err != nil {
		t.Fatal(err)
	}
	s := platformShortName(p)
	t.Logf("short name of .git on this drive: %q", s)
	if s == "" {
		return // 8.3 names are off on this drive
	}
	if got := shortNames(p); len(got) == 0 || !strings.EqualFold(got[0], s) {
		t.Errorf("shortNames: %q, Windows says %q", got, s)
	}
}
