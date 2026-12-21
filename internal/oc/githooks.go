package oc

import (
	"os"
	"path/filepath"
	"strings"
)

// The hooks directory of core.hooksPath.
//
// core.hooksPath replaces .git/hooks. When it names a directory in the
// mounted one (Husky, or a .githooks in the repository), the sandbox could
// write there what git on the host runs at the next commit. ocbox asks git
// for the value of every repository it protects (it can also come from the
// user's own config), and mounts that directory read-only, the directories
// on the way to it as mount points.
//
// A directory that does not exist is created (empty; git does not track
// it), as for .git/hooks: the sandbox could create it otherwise, with hooks
// in it.

// hooksWalk protects the hooks directories of one start of a session.
type hooksWalk struct {
	wd      string // the mounted directory
	git     GitRunner
	ro, pin func(string)
}

// config is a path from the config of the repository gd (a git directory or
// a .git file), "~/" expanded, or "". NUL ends the value: a space at its end
// is part of the path.
func (h *hooksWalk) config(gd, key string) string {
	out, err := h.git(filepath.Dir(gd), "--git-dir="+gd, "config", "--null", "--type=path", "--get", key)
	if err != nil {
		return ""
	}
	return filepath.FromSlash(strings.TrimSuffix(out, "\x00"))
}

// protect mounts the hooks directory of the repository gd read-only when it
// lies in wd. base is the directory a relative core.hooksPath starts at,
// the top of the working tree; "" = find it in the config of gd.
func (h *hooksWalk) protect(gd, base string) error {
	hp := h.config(gd, "core.hooksPath")
	if hp == "" {
		return nil
	}
	sep := string(filepath.Separator)
	written := hp
	if !filepath.IsAbs(hp) {
		if base == "" {
			base = h.base(gd)
		}
		hp = base + sep + hp
	}
	where := []string{"repository: " + gd, "core.hooksPath: " + written}
	// the directory this names on disk: a symlink outside the mount may
	// lead into it
	target, err := followPath(hp, h.wd)
	if err != nil {
		return messageOf(err).at(where...)
	}
	if samePath(target, h.wd) {
		return note("core.hooksPath is this folder: the sandbox could write hooks").at(where...).
			do("point core.hooksPath at a folder of its own").why("warnings")
	}
	if !hasPathPrefix(target, h.wd) {
		return nil // out of the sandbox's reach
	}
	target = h.wd + target[len(h.wd):] // the spelling of wd (drive letter case on Windows)
	if err := makeHooksDir(h.wd, target); err != nil {
		return messageOf(err).at(where...)
	}
	h.ro(target)
	h.pin(target)
	return nil
}

// base is the directory in which git runs the hooks of the git directory
// gd: its working tree, or gd itself for a bare repository.
func (h *hooksWalk) base(gd string) string {
	if wt := h.config(gd, "core.worktree"); wt != "" { // a submodule names its checkout there
		if filepath.IsAbs(wt) {
			return wt
		}
		return gd + string(filepath.Separator) + wt
	}
	bare, _ := h.git(filepath.Dir(gd), "--git-dir="+gd, "config", "--type=bool", "--get", "core.bare")
	if filepath.Base(gd) != ".git" || bare == "true" {
		return gd
	}
	return filepath.Dir(gd)
}

// makeHooksDir creates target (below wd) if it is missing, and checks every
// part of the path to it: a directory, no symlink, under exactly this
// spelling (a mount hangs on one).
func makeHooksDir(wd, target string) error {
	rel, err := filepath.Rel(wd, target)
	if err != nil {
		return err
	}
	r, err := os.OpenRoot(wd) // never follows a symlink out of wd
	if err != nil {
		return err
	}
	defer r.Close()
	if _, err := r.Lstat(rel); os.IsNotExist(err) {
		if err := r.MkdirAll(rel, 0o755); err != nil {
			return err
		}
	}
	for p := target; hasPathPrefix(p, wd); p = filepath.Dir(p) {
		if err := noSymlink(p, true); err != nil {
			return err
		}
		if !exactName(filepath.Dir(p), filepath.Base(p)) {
			return note("hooks folder under another spelling than the folder on disk").at("on disk: " + p).do("correct core.hooksPath").why("warnings")
		}
	}
	return nil
}
