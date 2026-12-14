package oc

import (
	"fmt"
	"os"
	"path/filepath"
)

// EditorDirs are the folders of a project that an editor or IDE on the host
// takes its settings from: tasks and launch configurations it runs, paths of
// the programs it starts (interpreter, git, formatter), run configurations
// and external tools. What the sandbox writes there, the editor on the host
// runs later, like a git hook.
var EditorDirs = []string{".vscode", ".idea"}

// EditorMounts returns docker args that mount the EditorDirs of the mounted
// directory read-only (OCBOX_EDITOR_READONLY=1). A mount point cannot be
// renamed or removed either, so the sandbox cannot move the folder aside.
// A symlink is refused, as for the git files: docker follows it in the
// source of a mount.
//
// missing are the EditorDirs that do not exist: nothing can be mounted
// there without creating the folder in the project, so the session may
// create them (editorDirsCreated tells at its end).
func EditorMounts(wd string) (args, missing []string, err error) {
	for _, name := range EditorDirs {
		p := filepath.Join(wd, name)
		fi, err := os.Lstat(p)
		if os.IsNotExist(err) {
			missing = append(missing, p)
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		if err := noSymlink(p, fi.IsDir()); err != nil {
			return nil, nil, err
		}
		args = append(args, "-v", p+":"+ContainerPath(p)+":ro")
	}
	return args, missing, nil
}

// editorDirsCreated are those of missing (EditorMounts) that exist now.
func editorDirsCreated(missing []string) []string {
	var created []string
	for _, p := range missing {
		if _, err := os.Lstat(p); err == nil {
			created = append(created, p)
		}
	}
	return created
}

// warnEditorDirs warns after a session about editor folders it created.
func (a *App) warnEditorDirs(missing []string) bool {
	created := editorDirsCreated(missing)
	if len(created) == 0 {
		return false
	}
	fmt.Fprint(a.Stderr, "\nocbox: warning: the session created editor settings that were not there before:\n")
	for _, p := range created {
		fmt.Fprintf(a.Stderr, "  %s\n", visible(p))
	}
	fmt.Fprint(a.Stderr, "Your editor runs what it finds there (tasks, launch and run configurations, tool paths).\n"+
		"Look at the files before you open the project in it. From the next start they are read-only in the sandbox.\n")
	return true
}
