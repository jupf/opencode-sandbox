package oc

import (
	"os"
	"path/filepath"
	"slices"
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
func (a *App) warnEditorDirs(wd string, missing []string) bool {
	created := editorDirsCreated(missing)
	if len(created) == 0 {
		return false
	}
	a.caution(note("editor settings created by the session").at(shown(wd, created)...).
		do("look at the files before you open the project in the editor").why("warnings"))
	return true
}

// mountsUnchanged repeats the checks of the folders and files ocbox mounts
// right before Docker mounts them. They were made before the questions of a
// start, before proxy, fetcher and LLM gateway were started and the network
// of the session was made: seconds in which a session that already runs in
// this project (or above it) could put a symlink where a folder was, and
// Docker follows a symlink in the source of a mount. What is left is the
// moment between this check and the mount. protect are all the mounts
// besides the project itself, those of git included.
func mountsUnchanged(wd, root string, project, editor []string, editorOn bool, protect []string) error {
	changed := func(p string) error {
		return note("folders that ocbox mounts changed while it was starting").at(p).do("start ocbox again")
	}
	// wd was resolved at the start: no part of it was a symlink
	if _, err := os.Lstat(wd); err != nil {
		return changed(wd)
	}
	if real, err := filepath.EvalSymlinks(wd); err == nil && real != wd {
		return changed(wd)
	}
	checked := map[string]bool{}
	for _, src := range mountSources(protect) {
		for p := src; !checked[p] && hasPathPrefix(p, wd); p = filepath.Dir(p) {
			checked[p] = true
			fi, err := os.Lstat(p)
			if err != nil {
				return changed(p)
			}
			if err := noSymlink(p, fi.IsDir()); err != nil {
				return err
			}
		}
	}
	now, err := ProjectMounts(wd, root)
	if err != nil {
		return err
	}
	var nowEditor []string
	if editorOn {
		if nowEditor, _, err = EditorMounts(wd); err != nil {
			return err
		}
	}
	if !slices.Equal(now, project) || !slices.Equal(nowEditor, editor) {
		return changed(wd)
	}
	return nil
}
