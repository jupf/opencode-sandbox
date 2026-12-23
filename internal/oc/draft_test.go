package oc

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func readString(t *testing.T, p string) string {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestLoadDraft(t *testing.T) {
	root := t.TempDir()
	if files, err := LoadDraft(root); files != nil || err != nil {
		t.Fatalf("no draft: %v %v", files, err)
	}
	if err := ensureDraftDir(root); err != nil {
		t.Fatal(err)
	}
	dd := DraftDir(root)
	writeFile(t, filepath.Join(dd, "build.log"), "old log")
	if files, _ := LoadDraft(root); len(files) != 0 || draftWaiting(root) {
		t.Errorf(".gitignore and build.log are no draft: %v", files)
	}
	writeFile(t, filepath.Join(dd, "Dockerfile"), "RUN x\n")
	writeFile(t, filepath.Join(dd, "files", "a.sh"), "#!/bin/sh\n")
	files, err := LoadDraft(root)
	if err != nil || len(files) != 2 || files[0].Path != "Dockerfile" || files[1].Path != "files/a.sh" || !draftWaiting(root) {
		t.Errorf("draft = %v %v", files, err)
	}
	writeFile(t, filepath.Join(dd, "draft", "x"), "x")
	if _, err := LoadDraft(root); err == nil {
		t.Error("draft/draft/ accepted")
	}
}

func TestMergeDraft(t *testing.T) {
	cur := []ContextFile{{Path: "Dockerfile", Data: []byte("old")}, {Path: "config", Data: []byte("variant=java")}}
	got := mergeDraft(cur, []ContextFile{{Path: "Dockerfile", Data: []byte("new")}, {Path: "allowlist.txt", Data: []byte("x.org")}})
	var s []string
	for _, f := range got {
		s = append(s, f.Path+"="+string(f.Data))
	}
	if strings.Join(s, " ") != "Dockerfile=new allowlist.txt=x.org config=variant=java" {
		t.Errorf("merged = %v", s)
	}
}

// applyFixture: a project with an approved image and a draft that changes
// the Dockerfile and asks for a host.
func applyFixture(t *testing.T, answer string) (*fakeDocker, *App, *strings.Builder, string) {
	f := newFakeDocker(t)
	a, out := f.app()
	a.S.Registry, a.S.DefaultVariant = "", "full"
	f.setImageID(a, "opencode-sandbox:full", "sha256:base", true)
	f.on("image inspect -f {{.Id}} opencode-sandbox-project", 1, "").
		on("inspect -f {{.State.Running}}", 0, "false\n")
	a.tty, a.Stdin = true, strings.NewReader(answer)
	root := t.TempDir()
	sb := filepath.Join(root, ProjectDir)
	writeFile(t, filepath.Join(sb, "Dockerfile"), "ARG OCBOX_BASE\nFROM ${OCBOX_BASE}\nRUN apt-get install -y graphviz\n")
	pc, _ := LoadProjectContext(root)
	if err := saveApproval(a.S.DataDir, HomeKey(root), root, pc, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := ensureDraftDir(root); err != nil {
		t.Fatal(err)
	}
	dd := DraftDir(root)
	writeFile(t, filepath.Join(dd, "Dockerfile"), "ARG OCBOX_BASE\nFROM ${OCBOX_BASE}\nRUN apt-get install -y graphviz plantuml\n")
	writeFile(t, filepath.Join(dd, "allowlist.txt"), "repo.example.org\n")
	writeFile(t, filepath.Join(dd, "files", "setup.sh"), "#!/bin/sh\n")
	if runtime.GOOS != "windows" {
		os.Chmod(filepath.Join(dd, "files", "setup.sh"), 0o755)
	}
	return f, a, out, root
}

func TestProjectApply(t *testing.T) {
	f, a, out, root := applyFixture(t, "y\n")
	if err := a.ProjectApply(root); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	o := out.String()
	for _, want := range []string{"*** Dockerfile (changed)", "+ RUN apt-get install -y graphviz plantuml", "+++ allowlist.txt (new)",
		"+++ files/setup.sh (new)", "full network access", "allow repo.example.org for this project, build the image"} {
		if !strings.Contains(o, want) {
			t.Errorf("output lacks %q:\n%s", want, o)
		}
	}
	sb := filepath.Join(root, ProjectDir)
	if got := readString(t, filepath.Join(sb, "Dockerfile")); !strings.Contains(got, "plantuml") {
		t.Errorf("Dockerfile not applied: %q", got)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(filepath.Join(sb, "files", "setup.sh")); err != nil || fi.Mode()&0o111 == 0 {
			t.Errorf("setup.sh: %v %v (executable bit kept)", fi, err)
		}
	}
	// the draft is empty again, its .gitignore stays, the log is new
	if draftWaiting(root) || !fileExists(filepath.Join(DraftDir(root), ".gitignore")) || fileExists(filepath.Join(DraftDir(root), "files")) {
		t.Error("draft not cleared")
	}
	if log := readString(t, filepath.Join(DraftDir(root), "build.log")); !strings.Contains(log, "RESULT: built opencode-sandbox-project:") {
		t.Errorf("build.log = %q", log)
	}
	// the yes covered the hosts and the image: the next start asks nothing
	key := HomeKey(root)
	if got := ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, key)); strings.Join(got, " ") != "repo.example.org" {
		t.Errorf("project allowlist = %v", got)
	}
	pc, _ := LoadProjectContext(root)
	if ap := loadApproval(a.S.DataDir, key); ap == nil || ap.Hash != pc.Hash {
		t.Error("image approval not recorded")
	}
	if len(f.calls("build")) != 2 {
		t.Errorf("builds = %v", f.calls("build"))
	}
	a.tty = false // a prompt would now fail
	if err := a.askProjectRequest(root, key); err != nil {
		t.Error(err)
	}
}

func TestProjectApplyDeclined(t *testing.T) {
	f, a, out, root := applyFixture(t, "n\n")
	before := readString(t, filepath.Join(root, ProjectDir, "Dockerfile"))
	if err := a.ProjectApply(root); err != nil {
		t.Fatal(err)
	}
	if readString(t, filepath.Join(root, ProjectDir, "Dockerfile")) != before || !draftWaiting(root) ||
		len(f.calls("build")) != 0 || fileExists(filepath.Join(root, ProjectDir, "allowlist.txt")) {
		t.Errorf("declined but changed something:\n%s", out)
	}
}

// A draft whose Dockerfile names the image that reads it: the question says
// so, like the one at a start. The line is at the top of the file, where
// the diff of a change further down does not show it.
func TestProjectApplyNamesTheFrontend(t *testing.T) {
	_, a, out, root := applyFixture(t, "n\n")
	top := "# syntax=example.org/frontend:1\nARG OCBOX_BASE\nFROM ${OCBOX_BASE}\n" + strings.Repeat("RUN true\n", 8)
	writeFile(t, filepath.Join(root, ProjectDir, "Dockerfile"), top+"RUN apt-get install -y graphviz\n")
	writeFile(t, filepath.Join(DraftDir(root), "Dockerfile"), top+"RUN apt-get install -y graphviz plantuml\n")
	if err := a.ProjectApply(root); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	note, question := strings.Index(got, "the Dockerfile names the image that reads it\n  # syntax=example.org/frontend:1\n"), strings.Index(got, "Apply these changes")
	if note < 0 || question < note {
		t.Errorf("note at %d, question at %d in:\n%s", note, question, got)
	}
	if strings.Contains(got[:note], "syntax=") {
		t.Errorf("the diff shows the line, so this test does not show what it should:\n%s", got)
	}
	// a draft without a Dockerfile builds nothing
	out.Reset()
	a.Stdin = strings.NewReader("n\n")
	os.Remove(filepath.Join(DraftDir(root), "Dockerfile"))
	if err := a.ProjectApply(root); err != nil || strings.Contains(out.String(), "names the image") {
		t.Errorf("draft without a Dockerfile: %v\n%s", err, out)
	}
}

// A host of .sandbox/allowlist.txt that the user declined at a start is not
// in the question about a draft without an allowlist.txt, so the yes does
// not allow it.
func TestProjectApplyKeepsDeclinedHosts(t *testing.T) {
	_, a, out, root := applyFixture(t, "n\n")
	key := HomeKey(root)
	writeFile(t, filepath.Join(root, ProjectDir, projectRequestName), "declined.example.org\n")
	if err := os.Remove(filepath.Join(DraftDir(root), projectRequestName)); err != nil {
		t.Fatal(err)
	}
	if err := a.askProjectRequest(root, key); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	a.Stdin = strings.NewReader("y\n")
	if err := a.ProjectApply(root); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, key)); len(got) != 0 || strings.Contains(out.String(), "declined.example.org") {
		t.Errorf("allowed without a question: %v\n%s", got, out)
	}
	a.tty = false // the answer at the start still stands: a prompt would fail
	if err := a.askProjectRequest(root, key); err != nil {
		t.Error(err)
	}
}

// changeOnRead answers a question and changes a file while it is open.
type changeOnRead struct {
	answer *strings.Reader
	change func()
}

func (c *changeOnRead) Read(p []byte) (int, error) {
	if c.change != nil {
		c.change()
		c.change = nil
	}
	return c.answer.Read(p)
}

// The yes approves the files that the question showed: when a file of
// .sandbox changes while the question is open, the changed state is not
// built without a new question.
func TestProjectApplyApprovesWhatWasShown(t *testing.T) {
	f, a, out, root := applyFixture(t, "")
	a.Stdin = &changeOnRead{strings.NewReader("y\n"), func() {
		writeFile(t, filepath.Join(root, ProjectDir, "late.sh"), "echo late\n")
	}}
	err := a.ProjectApply(root)
	pc, _ := LoadProjectContext(root)
	if ap := loadApproval(a.S.DataDir, HomeKey(root)); ap == nil || ap.Hash == pc.Hash {
		t.Errorf("approval = %v, on disk %s", ap, pc.Hash)
	}
	if len(f.calls("build")) != 0 {
		t.Errorf("built without a question: %v (%v)\n%s", f.calls("build"), err, out)
	}
	if !strings.Contains(out.String(), "late.sh") {
		t.Errorf("the late file was not shown:\n%s", out)
	}
}

func TestProjectApplyBuildFails(t *testing.T) {
	f, a, out, root := applyFixture(t, "y\n")
	f.on("build", 1, "E: Unable to locate package plantuml\n")
	if err := a.ProjectApply(root); err == nil {
		t.Fatal("build failure not reported")
	}
	log := readString(t, filepath.Join(DraftDir(root), "build.log"))
	if !strings.Contains(log, "Unable to locate package plantuml") || !strings.Contains(log, "RESULT: build failed") {
		t.Errorf("build.log = %q\n%s", log, out)
	}
}

func TestProjectApplyNothing(t *testing.T) {
	f := newFakeDocker(t)
	a, out := f.app()
	root := t.TempDir()
	if err := a.ProjectApply(root); err != nil || !strings.Contains(out.String(), "nothing to apply") {
		t.Errorf("%v %s", err, out)
	}
	// a draft equal to .sandbox is just removed
	writeFile(t, filepath.Join(root, ProjectDir, "config"), "variant=java\n")
	writeFile(t, filepath.Join(DraftDir(root), "config"), "variant=java\n")
	if err := a.ProjectApply(root); err != nil || draftWaiting(root) {
		t.Errorf("equal draft: %v %s", err, out)
	}
	// without a terminal nothing is applied
	writeFile(t, filepath.Join(DraftDir(root), "config"), "variant=node\n")
	if isTerminal(os.Stdin) {
		t.Skip("stdin is a terminal")
	}
	if err := a.ProjectApply(root); err == nil || readString(t, ProjectConfigPath(root)) != "variant=java\n" {
		t.Errorf("applied without a terminal: %v", err)
	}
}

// The base image of the variant the draft picks is missing: apply refuses
// before the question, so .sandbox stays as it was and the draft stays.
func TestProjectApplyBaseImageMissing(t *testing.T) {
	f, a, out, root := applyFixture(t, "y\n")
	f.on("image inspect opencode-sandbox:browser", 1, "")
	a.S.Repo = "/src/opencode-sandbox"
	writeFile(t, filepath.Join(DraftDir(root), "config"), "variant=browser\n")
	before := readString(t, filepath.Join(root, ProjectDir, "Dockerfile"))
	err := a.ProjectApply(root)
	if err == nil || !strings.Contains(err.Error(), "base image for the draft is missing") ||
		!strings.Contains(err.Error(), "ocbox build browser, then ocbox project apply again") {
		t.Fatalf("err = %v\n%s", err, out)
	}
	if strings.Contains(out.String(), "Apply these changes") {
		t.Errorf("asked although nothing can be built:\n%s", out)
	}
	if readString(t, filepath.Join(root, ProjectDir, "Dockerfile")) != before || !draftWaiting(root) ||
		fileExists(filepath.Join(root, ProjectDir, "config")) || len(f.calls("build")) != 0 {
		t.Errorf("refused but changed something:\n%s", out)
	}
	// with a registry the base image is pulled first
	a.S.Registry = "registry.example.org/ocbox"
	f.on("image inspect registry.example.org/ocbox/opencode-sandbox:browser", 1, "").
		on("pull", 1, "pull access denied\n")
	if err := a.ProjectApply(root); err == nil || !draftWaiting(root) || len(f.calls("pull")) != 1 {
		t.Errorf("failed pull: %v %v\n%s", err, f.calls("pull"), out)
	}
}

func TestDescribeChangesSummaryAndColors(t *testing.T) {
	old := []ContextFile{{Path: "Dockerfile", Data: []byte("FROM x\n# tools\nRUN a\n")}}
	cur := []ContextFile{
		{Path: "Dockerfile", Data: []byte("FROM x\n# tools\nRUN a b\n")},
		{Path: "allowlist.txt", Data: []byte("# docs\nrepo.example.org\n")},
	}
	got := DescribeChanges(old, cur)
	if !strings.HasPrefix(got, "Files (2):\n  changed  Dockerfile\n  new      allowlist.txt\n\n*** Dockerfile (changed)\n") ||
		!strings.Contains(got, "\n\n+++ allowlist.txt (new)\n") {
		t.Errorf("layout:\n%s", got)
	}
	// one file: no list above
	if one := DescribeChanges(old, cur[:1]); strings.HasPrefix(one, "Files") {
		t.Errorf("list for one file:\n%s", one)
	}
	c := colorizeChanges(got)
	for _, want := range []string{
		ansiHeader + ansiYellow + " *** Dockerfile (changed) " + ansiReset,
		ansiGreen + "+ " + ansiBold + ansiCyan + "RUN" + ansiReset + ansiGreen + " a b" + ansiReset,
		ansiRed + "- " + ansiBold + ansiCyan + "RUN" + ansiReset + ansiRed + " a" + ansiReset,
		"  " + ansiDim + "# tools" + ansiReset,
		ansiHeader + ansiGreen + " +++ allowlist.txt (new) " + ansiReset,
		ansiGreen + "+ repo.example.org" + ansiReset,
	} {
		if !strings.Contains(c, want) {
			t.Errorf("missing %q in:\n%q", want, c)
		}
	}
	// a line of a file can not pose as a header: it always has its prefix
	fake := colorizeChanges(DescribeChanges(nil, []ContextFile{{Path: "x.txt", Data: []byte("*** Dockerfile (changed)\n")}}))
	if strings.Count(fake, ansiHeader) != 1 {
		t.Errorf("content shown as header:\n%q", fake)
	}
}
