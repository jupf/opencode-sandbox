package oc

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// The sandbox writes its home. A .config that it turned into a symlink
// must not make ocbox create directories where it points.
func TestDirHomeRefusesSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows homes are docker volumes")
	}
	data := t.TempDir()
	home, err := dirHome(data, "/work/app")
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	os.RemoveAll(filepath.Join(home, ".config"))
	if err := os.Symlink(outside, filepath.Join(home, ".config")); err != nil {
		t.Skip(err)
	}
	if _, err := dirHome(data, "/work/app"); err == nil {
		t.Error("a symlinked .config was accepted")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("ocbox created %v outside the home", entries)
	}
}

func TestHomesSizeAndGone(t *testing.T) {
	if pathsFoldCase {
		t.Skip("Windows homes are docker volumes")
	}
	f := newFakeDocker(t)
	a, out := f.app()
	here, gone := t.TempDir(), filepath.Join(t.TempDir(), "gone")
	for _, p := range []string{here, gone} {
		home, err := dirHome(a.S.DataDir, p)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(home, ".cache", "blob"), strings.Repeat("x", 2048))
	}
	if err := a.Homes(nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "2.0 KB") || !strings.Contains(out.String(), "ocbox homes rm --gone") {
		t.Errorf("list = %q", out.String())
	}
	if err := a.Homes([]string{"rm", "--gone"}); err != nil {
		t.Fatal(err)
	}
	homes, _ := a.listHomes(f.d)
	if len(homes) != 1 || homes[0].Project != here {
		t.Errorf("left: %v", homes)
	}
}

func TestHomeKey(t *testing.T) {
	a, b := HomeKey("/home/u/projects/app"), HomeKey("/home/u/other/app")
	if a == b || !strings.HasPrefix(a, "app-") || len(a) != len("app-")+12 {
		t.Errorf("keys %q %q", a, b)
	}
	if HomeKey("/home/u/projects/app/") != a {
		t.Error("trailing slash changes the key")
	}
	if k := HomeKey("/x/" + strings.Repeat("ä", 40)); len(k) > 30+13 || strings.ContainsAny(k, "ä/ ") {
		t.Errorf("unsafe key %q", k)
	}
	// the key is part of the project image tag: docker tags must start
	// with [A-Za-z0-9_] and are at most 128 characters
	tagRe := regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	for _, p := range []string{"/home/u/.dotfiles", "/home/u/-x", "/home/u/...", "/", "/home/u/" + strings.Repeat("a", 200), "/home/u/äöü"} {
		k := HomeKey(p)
		_, tag, _ := strings.Cut(ProjectImageTag(k, "ctx", "sha256:base"), ":")
		if !tagRe.MatchString(tag) || !tagRe.MatchString(tag+"-stage") {
			t.Errorf("HomeKey(%q) = %q gives the invalid image tag %q", p, k, tag)
		}
	}
	if HomeKey("/a/.dotfiles") == HomeKey("/a/dotfiles") {
		t.Error("different directories share a key")
	}
}

func TestDirHomes(t *testing.T) {
	data := t.TempDir()
	proj := t.TempDir()
	home, err := dirHome(data, proj)
	if err != nil || !fileExists(filepath.Join(home, ".config", "opencode")) {
		t.Fatalf("dirHome: %v", err)
	}
	other, _ := dirHome(data, filepath.Join(data, "gone"))
	if other == home {
		t.Fatal("two projects share a home")
	}
	homes, err := listDirHomes(data)
	if err != nil || len(homes) != 2 {
		t.Fatalf("list: %v %v", homes, err)
	}
	for _, h := range homes {
		if (h.Project == proj) == h.Missing {
			t.Errorf("missing flag wrong: %+v", h)
		}
	}
	if err := removeDirHome(data, HomeKey(proj)); err != nil || fileExists(home) {
		t.Errorf("remove: %v", err)
	}
}

func TestHomesListAndRemove(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows homes are docker volumes")
	}
	f := newFakeDocker(t)
	a, out := f.app()
	proj, _ := filepath.EvalSymlinks(t.TempDir())
	other := filepath.Join(t.TempDir(), "gone")
	home, _ := a.sandboxHome(f.d, ProjectRoot(proj, ExecGit))
	a.sandboxHome(f.d, other)
	if err := a.Homes(nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), proj) || !strings.Contains(out.String(), other+"  (project directory gone)") {
		t.Errorf("list:\n%s", out)
	}
	// by name
	if err := a.Homes([]string{"rm", HomeKey(other)}); err != nil {
		t.Fatal(err)
	}
	// by directory, also as "." from inside the project
	t.Chdir(proj)
	if err := a.Homes([]string{"rm", "."}); err != nil {
		t.Fatal(err)
	}
	if fileExists(home) {
		t.Error("home of . not removed")
	}
	if homes, _ := a.listHomes(f.d); len(homes) != 0 {
		t.Errorf("left: %v", homes)
	}
	if err := a.Homes([]string{"rm", "nope-123"}); err == nil {
		t.Error("unknown home")
	}
	if err := a.Homes([]string{"rm"}); err == nil {
		t.Error("rm without names")
	}
}

func TestHomesRemoveFromSubdirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows homes are docker volumes")
	}
	f := newFakeDocker(t)
	a, _ := f.app()
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, repo)
	sub := filepath.Join(repo, "src", "pkg")
	os.MkdirAll(sub, 0o755)
	home, _ := a.sandboxHome(f.d, ProjectRoot(sub, ExecGit)) // what ocbox does when started in sub
	t.Chdir(sub)
	if err := a.Homes([]string{"rm", "."}); err != nil {
		t.Fatal(err)
	}
	if fileExists(home) {
		t.Error("the home of the git project was not removed")
	}
}
