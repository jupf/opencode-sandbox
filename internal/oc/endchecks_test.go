package oc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A start catches up on the checks of a session that ended without ocbox.
// It can only run those that need nothing but the record of that session:
// a late check that reads the scan of the start would fail on nil.
func TestLateEndChecksNeedOnlyTheRecord(t *testing.T) {
	var out strings.Builder
	a := &App{S: defaultSettings(), Stdout: &out, Stderr: &out}
	a.S.DataDir, a.S.ConfigDir = t.TempDir(), t.TempDir()
	dir := t.TempDir()
	e := &sessionEnd{rec: sessionRecord{Dir: dir, Root: dir}, find: FindGitDirs}
	late := 0
	seen := map[string]bool{}
	for _, c := range endChecks {
		if c.name == "" || seen[c.name] {
			t.Errorf("end check %q: needs a name of its own", c.name)
		}
		seen[c.name] = true
		if !c.late {
			continue
		}
		late++
		if c.run(a, e) {
			t.Errorf("%s: warned about an empty directory:\n%s", c.name, out.String())
		}
	}
	if late == 0 {
		t.Error("no end check runs late: catchUp checks nothing")
	}
}

// The end of a session and the catch-up run the checks from the one list,
// and nothing else in the package calls a check past it.
func TestEndChecksRunFromTheListOnly(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if name == "endchecks.go" || strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, call := range []string{"a.sessionSummary(", "scan.end(", "a.warnUnfinishedGit(", "a.warnCaseLost(", "a.warnEditorDirs("} {
			if strings.Contains(string(data), call) {
				t.Errorf("%s calls %s itself: a check after a session belongs in endChecks", name, strings.TrimSuffix(call, "("))
			}
		}
	}
}
