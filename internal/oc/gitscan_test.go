package oc

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFindGitDirs(t *testing.T) {
	wd, _ := filepath.EvalSymlinks(t.TempDir())
	j := func(parts ...string) string { return filepath.Join(append([]string{wd}, parts...)...) }
	bareRepo(t, j(".git"))
	bareRepo(t, j(".git", "modules", "lib"))                 // submodule
	bareRepo(t, j(".git", "modules", "lib", "modules", "x")) // submodule of a submodule
	bareRepo(t, j("vendor", "dep", ".git"))                  // nested repository
	bareRepo(t, j("docs", "notes"))                          // looks like a (bare) repository, whatever its name
	os.MkdirAll(j("lib"), 0o755)
	os.WriteFile(j("lib", ".git"), []byte("gitdir: ../.git/modules/lib\n"), 0o644)
	os.MkdirAll(j("src", "objects"), 0o755) // not a repository

	dirs, files := FindGitDirs(wd)
	wantDirs := []string{j(".git"), j(".git", "modules", "lib"), j(".git", "modules", "lib", "modules", "x"),
		j("docs", "notes"), j("vendor", "dep", ".git")}
	slices.Sort(wantDirs)
	if !slices.Equal(dirs, wantDirs) {
		t.Errorf("dirs = %q\nwant   %q", dirs, wantDirs)
	}
	if !slices.Equal(files, []string{j("lib", ".git")}) {
		t.Errorf("files = %q", files)
	}
}

// A repository that appears during a session (the sandbox created it) is
// reported when the session ends, and again at the next start.
func TestGitScanWarnsAboutNewRepositories(t *testing.T) {
	wd, _ := filepath.EvalSymlinks(t.TempDir())
	bareRepo(t, filepath.Join(wd, ".git"))
	var errOut bytes.Buffer
	a := &App{S: &Settings{DataDir: t.TempDir()}, Stdout: &bytes.Buffer{}, Stderr: &errOut}

	scan, warned := a.startGitScan(wd, "key", FindGitDirs)
	if warned || scan.end(a, FindGitDirs) || errOut.Len() != 0 {
		t.Fatalf("nothing changed, but: %s", errOut.String())
	}
	planted := filepath.Join(wd, "sub", ".git")
	bareRepo(t, planted)
	if !scan.end(a, FindGitDirs) {
		t.Error("end reported no warning")
	}
	if out := errOut.String(); !strings.Contains(out, "warning: new git repositories during this session (1)\n  "+filepath.Join("sub", ".git")+"\n") {
		t.Errorf("no warning at the end of the session: %q", out)
	}
	errOut.Reset()
	if _, warned := a.startGitScan(wd, "key", FindGitDirs); !warned {
		t.Error("start reported no warning")
	}
	if out := errOut.String(); !strings.Contains(out, "warning: new git repositories since the last session started (1)\n  "+filepath.Join("sub", ".git")+"\n") {
		t.Errorf("no warning at the next start: %q", out)
	}
	errOut.Reset()
	a.startGitScan(wd, "key", FindGitDirs) // known now
	if errOut.Len() != 0 {
		t.Errorf("warned twice: %s", errOut.String())
	}
	var nilScan *gitScan
	nilScan.end(a, FindGitDirs) // OCBOX_GIT_SCAN=0
}
