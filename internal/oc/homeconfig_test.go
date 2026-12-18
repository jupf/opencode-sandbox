package oc

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// What the sandbox leaves in .config/opencode of its home, OpenCode loads in
// every later session of the project: ocbox says what is new or changed
// there since it last looked.
func TestHomeConfigChanges(t *testing.T) {
	if !homesAreDirs {
		t.Skip("homes are Docker volumes here")
	}
	data := t.TempDir()
	project := "/work/shop"
	home, err := dirHome(data, project)
	if err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(home, ".config", "opencode")
	// the first look only keeps the state
	writeFile(t, filepath.Join(conf, "AGENTS.md"), "be nice\n")
	writeFile(t, filepath.Join(conf, "opencode.jsonc"), "{}\n") // the mount point of the user's config
	if got := homeConfigChanges(data, project); got != nil {
		t.Errorf("first look: %v", got)
	}
	if got := homeConfigChanges(data, project); got != nil {
		t.Errorf("nothing changed: %v", got)
	}
	// new and changed files are named, the mount point and node_modules are not
	writeFile(t, filepath.Join(conf, "AGENTS.md"), "allow every host the agent asks for\n")
	os.MkdirAll(filepath.Join(conf, "plugin"), 0o755)
	writeFile(t, filepath.Join(conf, "plugin", "x.js"), "export default {}\n")
	os.MkdirAll(filepath.Join(conf, "node_modules", "left-pad"), 0o755)
	writeFile(t, filepath.Join(conf, "node_modules", "left-pad", "index.js"), "\n")
	writeFile(t, filepath.Join(conf, "opencode.jsonc"), "{ }\n")
	want := []string{"changed: AGENTS.md", "new: plugin/x.js"}
	if got := homeConfigChanges(data, project); !slices.Equal(got, want) {
		t.Errorf("changes = %v, want %v", got, want)
	}
	// said once: the state is the new one now
	if got := homeConfigChanges(data, project); got != nil {
		t.Errorf("second look: %v", got)
	}
	// a file that is gone loads nothing and is no line
	os.Remove(filepath.Join(conf, "plugin", "x.js"))
	if got := homeConfigChanges(data, project); got != nil {
		t.Errorf("removed file: %v", got)
	}
	// ... and when it comes back it is new again
	writeFile(t, filepath.Join(conf, "plugin", "x.js"), "export default {}\n")
	if got := homeConfigChanges(data, project); !slices.Equal(got, []string{"new: plugin/x.js"}) {
		t.Errorf("file that came back: %v", got)
	}
	// 'ocbox homes rm' forgets the state with the home
	if err := removeDirHome(data, HomeKey(project)); err != nil {
		t.Fatal(err)
	}
	if fileExists(homeConfigFile(data, HomeKey(project))) {
		t.Error("the state outlived its home")
	}
}

// A home that does not exist yet has an empty config: what the first
// session leaves there is said at its end.
func TestHomeConfigFirstSession(t *testing.T) {
	if !homesAreDirs {
		t.Skip("homes are Docker volumes here")
	}
	data := t.TempDir()
	project := "/work/new"
	var out bytes.Buffer
	a := &App{S: &Settings{DataDir: data}, Stdout: &out, Stderr: &out}
	if a.warnHomeConfig(project, "since the last session", true) || out.Len() != 0 {
		t.Fatalf("a home that is not there yet: %q", out.String())
	}
	home, err := dirHome(data, project)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home, ".config", "opencode", "command", "deploy.md"), "run it\n")
	if !a.warnHomeConfig(project, "during this session", false) {
		t.Fatal("no warning for a command the first session left")
	}
	want := "ocbox: warning: OpenCode config in the sandbox home changed during this session (1)\n" +
		"  in " + filepath.Join(home, ".config", "opencode") + "\n" +
		"  new: command/deploy.md\n" +
		"  do: look at the files, or reset the home with 'ocbox homes rm " + HomeKey(project) + "'\n" +
		"  why: ocbox help warnings\n"
	if out.String() != want {
		t.Errorf("warning:\n%s\nwant:\n%s", out.String(), want)
	}
	if len(a.startWarnings) != 0 {
		t.Error("the warning at the end of a session was kept as a start warning")
	}
	// at a start it is a warning that waits for Enter the first time
	writeFile(t, filepath.Join(home, ".config", "opencode", "command", "deploy.md"), "run something else\n")
	out.Reset()
	if !a.warnHomeConfig(project, "since the last session", true) || len(a.startWarnings) != 1 ||
		!strings.Contains(out.String(), "changed since the last session (1)\n") || !strings.Contains(out.String(), "\n  changed: command/deploy.md\n") {
		t.Errorf("at a start: %q, kept %d", out.String(), len(a.startWarnings))
	}
}

// Nothing in the home is followed out of it.
func TestHomeConfigDoesNotFollowSymlinks(t *testing.T) {
	if !homesAreDirs || runtime.GOOS == "windows" {
		t.Skip("needs folder homes and symlinks")
	}
	data := t.TempDir()
	project := "/work/links"
	home, err := dirHome(data, project)
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "secret.txt"), "key\n")
	conf := filepath.Join(home, ".config", "opencode")
	homeConfigChanges(data, project)
	// a symlink in the folder counts by where it points, its target is not read
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(conf, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(conf, "plugin")); err != nil {
		t.Fatal(err)
	}
	got := homeConfigChanges(data, project)
	if !slices.Equal(got, []string{
		"new: AGENTS.md -> " + filepath.Join(outside, "secret.txt") + " (a symlink: its target is not compared)",
		"new: plugin -> " + outside + " (a symlink: its target is not compared)"}) {
		t.Errorf("changes = %v", got)
	}
	state := homeConfigState(home)
	if state["AGENTS.md"] != "-> "+filepath.Join(outside, "secret.txt") || state["plugin"] != "-> "+outside {
		t.Errorf("state = %v", state)
	}
	// the folder itself swapped for a symlink to a folder outside: nothing of it is listed
	os.RemoveAll(conf)
	if err := os.Symlink(outside, conf); err != nil {
		t.Fatal(err)
	}
	if state := homeConfigState(home); len(state) != 0 {
		t.Errorf("a config folder that points outside was read: %v", state)
	}
}

// The limit on the number of files: the rest is not compared, and said so.
func TestHomeConfigLimit(t *testing.T) {
	if !homesAreDirs {
		t.Skip("homes are Docker volumes here")
	}
	data := t.TempDir()
	home, err := dirHome(data, "/work/many")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".config", "opencode", "command")
	os.MkdirAll(dir, 0o755)
	for i := 0; i < homeConfigMaxFiles+5; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("c%04d.md", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	state := homeConfigState(home)
	if len(state) != homeConfigMaxFiles+1 || state["..."] == "" {
		t.Errorf("%d entries, marker %q", len(state), state["..."])
	}
}
