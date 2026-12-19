package oc

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// homeConfigRel is the folder in the home of a project that OpenCode loads
// agents, commands, plugins, skills and an AGENTS.md from, in every session
// of that project. The sandbox writes it (all but the user's opencode.jsonc,
// which is mounted over it): what a prompt injection leaves there is still
// at work in the next session. ocbox does not forbid that, a home that
// keeps nothing is no home, but it says so when the folder changed.
const homeConfigRel = ".config/opencode"

// homeConfigLimits: a folder with more is not read to its end, the state
// then says so and the rest is not compared.
const (
	homeConfigMaxFiles = 2000
	homeConfigMaxBytes = 4 << 20 // per file; a larger one counts by its size
)

// dirHomePath is where the home of a project lies when homes are folders
// (Linux, see dirHome). Where they are Docker volumes (Windows) there is no
// such folder, and nothing ocbox could read without a container.
func dirHomePath(dataDir, project string) string {
	return filepath.Join(dataDir, "homes", HomeKey(project))
}

// homeConfigState is what lies in the config folder of a home: the path of
// every file (with forward slashes) and a mark of its content. A home that
// does not exist yet has none.
//
// The home belongs to the sandbox, so nothing in it is followed out of it:
// it is read through an os.Root of the home, and a symlink counts by where
// it points.
func homeConfigState(home string) map[string]string {
	state := map[string]string{}
	root, err := os.OpenRoot(home)
	if err != nil {
		return state
	}
	defer root.Close()
	dir, err := fs.Sub(root.FS(), homeConfigRel)
	if err != nil {
		return state
	}
	_ = fs.WalkDir(dir, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			// packages a plugin pulled in: thousands of files, and the
			// plugin that names them is compared itself
			if d.Name() == "node_modules" {
				return fs.SkipDir
			}
			return nil
		}
		// the mount point of the user's own config
		if p == "opencode.jsonc" {
			return nil
		}
		if len(state) >= homeConfigMaxFiles {
			state["..."] = "more files than ocbox compares"
			return fs.SkipAll
		}
		state[p] = homeConfigMark(root, path.Join(homeConfigRel, p), d)
		return nil
	})
	return state
}

func homeConfigMark(root *os.Root, p string, d fs.DirEntry) string {
	if d.Type()&fs.ModeSymlink != 0 {
		target, _ := root.Readlink(p)
		return "-> " + target
	}
	fi, err := d.Info()
	if err != nil || !fi.Mode().IsRegular() {
		return "special"
	}
	if fi.Size() > homeConfigMaxBytes {
		return fmt.Sprintf("size %d", fi.Size())
	}
	f, err := root.Open(p)
	if err != nil {
		return "unreadable"
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, homeConfigMaxBytes+1)); err != nil {
		return "unreadable"
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// homeConfigFile keeps the state ocbox saw last, next to the home and out
// of reach of the sandbox.
func homeConfigFile(dataDir, key string) string {
	return filepath.Join(dataDir, "homes", key+".opencode-config")
}

// homeConfigChanges compares the folder with the state of the last look and
// keeps the new one. changes are lines like "new: plugin/x.js" and
// "changed: AGENTS.md", sorted; a file that is gone loads nothing and is no
// line. The first look at a home only keeps the state. The folder itself
// cannot be a symlink at a start (dirHome refuses that home).
func homeConfigChanges(dataDir, project string) (changes []string) {
	if !homesAreDirs {
		return nil
	}
	now := homeConfigState(dirHomePath(dataDir, project))
	p := homeConfigFile(dataDir, HomeKey(project))
	var before map[string]string
	data, err := os.ReadFile(p)
	known := err == nil && json.Unmarshal(data, &before) == nil
	if known {
		for file, mark := range now {
			// what lies behind a symlink is not compared: the line names it
			line := visible(file)
			if strings.HasPrefix(mark, "-> ") {
				line += " " + visible(mark) + " (a symlink: its target is not compared)"
			}
			switch old, ok := before[file]; {
			case !ok:
				changes = append(changes, "new: "+line)
			case old != mark:
				changes = append(changes, "changed: "+line)
			}
		}
		slices.Sort(changes)
	}
	if !known || len(changes) > 0 || len(now) != len(before) {
		if data, err := json.Marshal(now); err == nil && os.MkdirAll(filepath.Dir(p), 0o700) == nil {
			_ = os.WriteFile(p, data, 0o600)
		}
	}
	return changes
}

// warnHomeConfig says that the OpenCode config in the home of the project
// changed since ocbox last looked (when), and reports whether it did. At a
// start that is a warning that waits for Enter the first time: the change
// comes from a session that ended without its checks or from one that still
// runs.
func (a *App) warnHomeConfig(project, when string, atStart bool) bool {
	changes := homeConfigChanges(a.S.DataDir, project)
	if len(changes) == 0 {
		return false
	}
	dir := filepath.Join(dirHomePath(a.S.DataDir, project), filepath.FromSlash(homeConfigRel))
	m := note("OpenCode config in the sandbox home changed %s (%d)", when, len(changes)).
		at("in "+dir).at(most(changes, 12)...).
		do("look at the files, or reset the home with 'ocbox homes rm %s'", HomeKey(project)).why("warnings")
	if atStart {
		a.warn(m)
	} else {
		a.caution(m)
	}
	return true
}
