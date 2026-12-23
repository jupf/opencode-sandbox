package oc

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRecordImage(t *testing.T) {
	a, out := newFakeDocker(t).app()
	os.Remove(imagesFile(a.S.DataDir))
	if known := loadKnownImages(a.S.DataDir); len(known) != 0 {
		t.Fatalf("no file, but known: %v", known)
	}
	for i := range 8 {
		a.recordImage("x:1", fmt.Sprintf("sha256:%d", i), fromPull)
	}
	k := loadKnownImages(a.S.DataDir)["x:1"]
	if k.ID != "sha256:7" || k.From != fromPull || k.Since.IsZero() ||
		strings.Join(k.Before, " ") != "sha256:6 sha256:5 sha256:4 sha256:3 sha256:2" {
		t.Errorf("recorded %+v", k)
	}
	// the same image again is no earlier one of itself
	a.recordImage("x:1", "sha256:5", fromBuild)
	if k := loadKnownImages(a.S.DataDir)["x:1"]; strings.Join(k.Before, " ") != "sha256:7 sha256:6 sha256:4 sha256:3 sha256:2" {
		t.Errorf("earlier IDs %v", k.Before)
	}
	// of a project only the newest image stays, others are not touched
	for _, n := range []string{"app-12ab-aaa", "app-12ab-bbb", "app-ffff-aaa"} {
		a.recordImage(ProjectImageRepo+":"+n, "sha256:1", fromBuild)
	}
	known := loadKnownImages(a.S.DataDir)
	if len(known) != 3 || known[ProjectImageRepo+":app-12ab-aaa"].ID != "" || known["x:1"].ID == "" {
		t.Errorf("known: %v", known)
	}
	if fi, err := os.Stat(imagesFile(a.S.DataDir)); err != nil || (fi.Mode().Perm()&0o077 != 0 && !pathsFoldCase) {
		t.Errorf("%v %v", fi, err)
	}
	// a broken file makes every image unknown, it does not stop ocbox
	for _, broken := range []string{"{", "null", "[]"} {
		writeFile(t, imagesFile(a.S.DataDir), broken)
		if known := loadKnownImages(a.S.DataDir); known == nil || len(known) != 0 {
			t.Errorf("%q: %v", broken, known)
		}
	}
	if out.Len() != 0 {
		t.Errorf("said %q", out)
	}
}

// Whatever changes an image name in Docker, the start notices before it
// creates anything, and asks once for all of them.
func TestSwappedImages(t *testing.T) {
	setup := func() (*fakeDocker, *App, *strings.Builder) {
		f := newFakeDocker(t)
		a, out := f.app()
		a.S.Fetch = false
		f.setImageID(a, a.S.ImageLLM(), "sha256:0123456789abcdef", false)
		f.setImageID(a, a.S.ImageProxy(), "sha256:fedcba9876543210", false)
		known := loadKnownImages(a.S.DataDir)
		delete(known, a.S.ImageProxy())
		writeKnown(t, a, known)
		return f, a, out
	}
	started := func(f *fakeDocker) bool {
		return len(f.calls("run"))+len(f.calls("network create"))+len(f.calls("rm")) > 0
	}

	// nobody to ask: nothing starts
	f, a, _ := setup()
	a.Stdin = strings.NewReader("y\n") // without a terminal this is no answer
	err := a.Up()
	if err == nil || started(f) {
		t.Fatalf("started: %v %v", err, f.calls(""))
	}
	was := shortID(fakeImageID(a.S.ImageLLM()))
	for _, want := range []string{"images not built or pulled by ocbox (2)", "docker load",
		"opencode-sandbox-llm:latest  (sha256:0123456789ab, was " + was + ")", "opencode-sandbox-proxy:latest  (sha256:fedcba987654, first seen)"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("lacks %q:\n%v", want, err)
		}
	}

	for _, answer := range []string{"n\n", "\n", ""} {
		f, a, out := setup()
		a.tty, a.Stdin = true, strings.NewReader(answer)
		before := readString(t, imagesFile(a.S.DataDir))
		if err := a.Up(); err == nil || !strings.Contains(err.Error(), "images not confirmed") || started(f) {
			t.Errorf("%q: %v %v", answer, err, f.calls(""))
		}
		if strings.Count(out.String(), "[y/N]") != 1 || readString(t, imagesFile(a.S.DataDir)) != before {
			t.Errorf("%q: %s", answer, out)
		}
		// restart does not stop what runs either
		a.Stdin = strings.NewReader(answer)
		if err := a.Restart(); err == nil || started(f) {
			t.Errorf("%q, restart: %v %v", answer, err, f.calls(""))
		}
	}

	f, a, out := setup()
	a.tty, a.Stdin = true, strings.NewReader("y\n")
	if err := a.Up(); err != nil || strings.Count(out.String(), "[y/N]") != 1 {
		t.Fatalf("%v\n%s", err, out)
	}
	runs := f.calls("run -d")
	if len(runs) != 2 || !slices.Contains(runs[1].Args, "sha256:0123456789abcdef") || slices.Contains(runs[1].Args, a.S.ImageLLM()) {
		t.Errorf("the confirmed ID has to run: %v", runs)
	}
	if k := loadKnownImages(a.S.DataDir)[a.S.ImageLLM()]; k.ID != "sha256:0123456789abcdef" || k.From != fromUser {
		t.Errorf("recorded %+v", k)
	}
	// the next start asks nothing, doctor still names them
	a.tty, a.imageIDs = false, nil
	if err := a.Up(); err != nil {
		t.Error(err)
	}
	if got := a.imagesOrigin(a.infraImages()); !strings.Contains(got, "confirmed by you: opencode-sandbox-proxy:latest, opencode-sandbox-llm:latest") {
		t.Errorf("doctor: %q", got)
	}
}

func writeKnown(t *testing.T, a *App, known map[string]knownImage) {
	t.Helper()
	os.Remove(imagesFile(a.S.DataDir))
	a.imageIDs = nil
	for name, k := range known {
		a.recordImage(name, k.ID, k.From)
	}
	a.imageIDs = nil
}

// What was checked is what runs: a name that moves after the check changes
// nothing, docker is not asked again.
func TestImageIDIsAskedOnce(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	name := a.S.ImageMain("full")
	for range 2 {
		if id, err := a.imageID(f.d, name); err != nil || id != fakeImageID(name) {
			t.Fatalf("%q %v", id, err)
		}
		f.on("image inspect", 0, "sha256:other\n")
	}
	if c := f.calls("image inspect"); len(c) != 1 {
		t.Errorf("calls: %v", c)
	}
}

func TestPullRecordsTheID(t *testing.T) {
	f := newFakeDocker(t).on("image inspect -f {{.Id}}", 1, "")
	a, _ := f.app()
	a.S.Registry = "registry.example.internal/ai"
	if err := a.Pull("java"); err != nil {
		t.Fatal(err)
	}
	for _, name := range append(a.infraImages(), a.S.ImageMain("java")) {
		if k := loadKnownImages(a.S.DataDir)[name]; k.ID != fakeImageID(name) || k.From != fromPull {
			t.Errorf("%s recorded as %+v", name, k)
		}
	}
	// a start pulls what is missing, without a question
	f = newFakeDocker(t).on("image inspect -f {{.Id}}", 1, "")
	a, _ = f.app()
	a.S.Registry = "registry.example.internal/ai"
	if err := a.Up(); err != nil || len(f.calls("pull")) != 3 {
		t.Errorf("%v %v", err, f.calls("pull"))
	}
}

func TestBuiltID(t *testing.T) {
	a, _ := newFakeDocker(t).app()
	file := ""
	id, err := a.builtID(func(args ...string) error {
		file = args[1]
		return os.WriteFile(file, []byte("sha256:abc"), 0o600)
	})
	if err != nil || id != "sha256:abc" || fileExists(file) {
		t.Errorf("%q %v, file left: %v", id, err, fileExists(file))
	}
	if _, err := a.builtID(func(...string) error { return nil }); err == nil {
		t.Error("no ID, but no error")
	}
	failed := errors.New("build failed")
	if _, err := a.builtID(func(args ...string) error { file = args[1]; return failed }); !errors.Is(err, failed) || fileExists(file) {
		t.Errorf("%v, file left: %v", err, fileExists(file))
	}
}

// A project image that is not the one ocbox built is built again. There is
// no question: the user has approved what it is built from.
func TestSwappedProjectImage(t *testing.T) {
	if isTerminal(os.Stdin) {
		t.Skip("stdin is a terminal")
	}
	f, a, root, pc := projectImageFixture(t)
	tag := ProjectImageTag(HomeKey(root), pc.Hash, "sha256:base")
	if err := saveApproval(a.S.DataDir, HomeKey(root), root, pc, time.Now()); err != nil {
		t.Fatal(err)
	}
	a.recordImage(tag, "sha256:mine", fromBuild)
	if got, err := a.projectImage(f.d, root, "base:full", false); err != nil || got != tag || len(f.calls("build")) != 2 {
		t.Errorf("%q %v, builds %v", got, err, f.calls("build"))
	}
	if k := loadKnownImages(a.S.DataDir)[tag]; k.ID != fakeImageID(tag) || a.imageIDs[tag] != k.ID {
		t.Errorf("recorded %+v, starts %q", k, a.imageIDs[tag])
	}
	// the name of the base is checked before anything is built on it
	f.setImageID(a, "base:full", "sha256:swapped", false)
	f.reset()
	if _, err := a.projectImage(f.d, root, "base:full", false); err == nil || !strings.Contains(err.Error(), "images not built or pulled by ocbox") || len(f.calls("build")) != 0 {
		t.Errorf("%v %v", err, f.calls("build"))
	}
}

// A Dockerfile names its base, so the name could be moved while it builds.
func TestBaseImageSwappedDuringTheBuild(t *testing.T) {
	f, a, root, pc := projectImageFixture(t)
	tag := ProjectImageTag(HomeKey(root), pc.Hash, "sha256:base")
	if err := saveApproval(a.S.DataDir, HomeKey(root), root, pc, time.Now()); err != nil {
		t.Fatal(err)
	}
	f.on("image inspect -f {{.Id}} "+tag+"-stage", 0, "sha256:other\n").on("image inspect -f {{.Id}} "+tag, 1, "")
	_, err := a.projectImage(f.d, root, "base:full", false)
	if err == nil || !strings.Contains(err.Error(), "base image changed during the build") {
		t.Errorf("err = %v", err)
	}
	if k, ok := loadKnownImages(a.S.DataDir)[tag]; ok || a.imageIDs[tag] != "" {
		t.Errorf("recorded all the same: %+v", k)
	}
	if left, _ := filepath.Glob(filepath.Join(a.S.DataDir, "run", "image-id-*")); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
}

// The images are checked before a session gets a network or a home.
func TestSessionWithSwappedImage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the temp dir is below %LOCALAPPDATA%, which ocbox refuses to mount")
	}
	f := newFakeDocker(t)
	a, _ := f.app()
	proj, _ := filepath.EvalSymlinks(t.TempDir())
	t.Chdir(proj)
	f.setImageID(a, a.S.ImageMain("full"), "sha256:swapped", false)
	a.Stdin = strings.NewReader("y\n")
	_, err := a.planSession(f.d, proj)
	if err == nil || !strings.Contains(err.Error(), "images not built or pulled by ocbox (1)") || len(f.calls("run"))+len(f.calls("network create")) != 0 {
		t.Errorf("%v %v", err, f.calls(""))
	}
}
