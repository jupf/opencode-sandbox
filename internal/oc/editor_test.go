package oc

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEditorMounts(t *testing.T) {
	wd := t.TempDir()
	args, missing, err := EditorMounts(wd)
	if err != nil || len(args) != 0 || len(missing) != 2 {
		t.Fatalf("empty project: %v %v %v", args, missing, err)
	}
	vscode := filepath.Join(wd, ".vscode")
	if err := os.Mkdir(vscode, 0o755); err != nil {
		t.Fatal(err)
	}
	args, missing, err = EditorMounts(wd)
	want := []string{"-v", vscode + ":" + ContainerPath(vscode) + ":ro"}
	if err != nil || strings.Join(args, " ") != strings.Join(want, " ") {
		t.Errorf("args = %v (%v), want %v", args, err, want)
	}
	if len(missing) != 1 || missing[0] != filepath.Join(wd, ".idea") {
		t.Errorf("missing = %v", missing)
	}
	// the case guard finds the folder among the protected paths
	if src := mountSources(args); len(src) != 1 || src[0] != vscode {
		t.Errorf("mountSources = %v", src)
	}
	// nothing in the project was created
	if entries, _ := os.ReadDir(wd); len(entries) != 1 {
		t.Errorf("entries = %v", entries)
	}
}

// docker follows a symlink in the source of a mount: .vscode -> ~/.ssh
// would bring that folder into the session
func TestEditorMountsRefuseSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need a privilege on Windows")
	}
	wd := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(wd, ".idea")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := EditorMounts(wd); err == nil || !strings.Contains(err.Error(), "symlink where ocbox mounts a protected path") {
		t.Errorf("err = %v", err)
	}
}

// The folders are looked at once more right before Docker mounts them: a
// session that already runs in the project could have swapped one for a
// symlink while this start asked its questions and started the proxy.
func TestMountsUnchanged(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need a privilege on Windows")
	}
	wd, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, wd)
	if err := os.Mkdir(filepath.Join(wd, ".vscode"), 0o755); err != nil {
		t.Fatal(err)
	}
	project, err := ProjectMounts(wd, wd)
	if err != nil || len(project) != 4 {
		t.Fatalf("project mounts: %v, %v", project, err)
	}
	editor, _, err := EditorMounts(wd)
	if err != nil || len(editor) != 2 {
		t.Fatalf("editor mounts: %v, %v", editor, err)
	}
	if err := mountsUnchanged(wd, wd, project, editor, true, nil); err != nil {
		t.Errorf("nothing changed: %v", err)
	}
	// without the setting the editor folders are not mounted and not looked at
	if err := mountsUnchanged(wd, wd, project, nil, false, nil); err != nil {
		t.Errorf("editor folders off: %v", err)
	}
	// a folder that was not there at the first look
	if err := os.Mkdir(filepath.Join(wd, ".idea"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := mountsUnchanged(wd, wd, project, editor, true, nil); err == nil || !strings.Contains(err.Error(), "changed while it was starting") {
		t.Errorf("new editor folder: %v", err)
	}
	os.Remove(filepath.Join(wd, ".idea"))
	// .vscode swapped for a symlink to a folder outside
	os.Remove(filepath.Join(wd, ".vscode"))
	if err := os.Symlink(t.TempDir(), filepath.Join(wd, ".vscode")); err != nil {
		t.Fatal(err)
	}
	if err := mountsUnchanged(wd, wd, project, editor, true, nil); err == nil || !strings.Contains(err.Error(), "symlink where ocbox mounts a protected path") {
		t.Errorf(".vscode is a symlink now: %v", err)
	}
	os.Remove(filepath.Join(wd, ".vscode"))
	os.Mkdir(filepath.Join(wd, ".vscode"), 0o755)
	// .sandbox/draft swapped for a symlink
	draft := DraftDir(wd)
	os.RemoveAll(draft)
	if err := os.Symlink(t.TempDir(), draft); err != nil {
		t.Fatal(err)
	}
	if err := mountsUnchanged(wd, wd, project, editor, true, nil); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf(".sandbox/draft is a symlink now: %v", err)
	}
}

func TestWarnEditorDirs(t *testing.T) {
	wd := t.TempDir()
	_, missing, err := EditorMounts(wd)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	a := &App{S: &Settings{}, Stdout: &out, Stderr: &out}
	if a.warnEditorDirs(wd, missing) || out.Len() != 0 {
		t.Errorf("warned without a new folder: %q", out.String())
	}
	if err := os.Mkdir(filepath.Join(wd, ".vscode"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !a.warnEditorDirs(wd, missing) || !strings.Contains(out.String(), "warning: editor settings created by the session\n  .vscode\n") || strings.Contains(out.String(), ".idea") {
		t.Errorf("warning: %q", out.String())
	}
}

func TestEditorReadOnlySetting(t *testing.T) {
	s := defaultSettings()
	if s.EditorReadOnly {
		t.Error("on by default")
	}
	settingKeys["OCBOX_EDITOR_READONLY"](s, "1")
	if !s.EditorReadOnly {
		t.Error("OCBOX_EDITOR_READONLY=1 not taken")
	}
	settingKeys["OCBOX_EDITOR_READONLY"](s, "0")
	if s.EditorReadOnly {
		t.Error("OCBOX_EDITOR_READONLY=0 not taken")
	}
}

// a session with the switch: the editor folder that exists is mounted
// read-only, without the switch nothing changes
func TestRunMountsEditorDirsReadOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the temp dir is below %LOCALAPPDATA%, which ocbox refuses to mount")
	}
	for _, on := range []bool{false, true} {
		f := newFakeDocker(t)
		f.on("network inspect -f {{range .IPAM.Config}}", 0, "172.30.0.0/16 \n").
			on("network inspect -f {{range .Containers}}", 0, "ocbox-proxy 172.30.0.2/16\nocbox-fetch 172.30.0.3/16\nocbox-llm 172.30.0.4/16\nocbox-app-1 172.30.0.5/16\n").
			on("inspect -f {{.State.Running}}", 0, "true\n").
			on("run --rm", 0, "")
		a, out := f.app()
		a.S.Fetch = false
		a.S.EditorReadOnly = on
		os.WriteFile(filepath.Join(a.S.ConfigDir, "opencode.jsonc"), []byte("{}"), 0o644)
		proj, _ := filepath.EvalSymlinks(t.TempDir())
		idea := filepath.Join(proj, ".idea")
		if err := os.Mkdir(idea, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Chdir(proj)
		if err := a.Run(true, nil); err != nil {
			t.Fatal(err)
		}
		runs := f.calls("run --rm")
		if len(runs) != 1 {
			t.Fatalf("runs = %v", f.calls(""))
		}
		if got := hasArgs(runs[0].Args, "-v", idea+":"+idea+":ro"); got != on {
			t.Errorf("switch %v: read-only mount of .idea = %v\n%v", on, got, runs[0].Args)
		}
		if fileExists(filepath.Join(proj, ".vscode")) {
			t.Error(".vscode was created in the project")
		}
		if strings.Contains(out.String(), "editor settings") {
			t.Errorf("warned although the session created nothing:\n%s", out.String())
		}
	}
}
