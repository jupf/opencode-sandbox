package oc

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Included git config files.
//
// A config file can pull in others: `[include] path = ../.gitconfig` and
// `[includeIf "<condition>"] path = …`. Git on the host reads them like the
// config itself. One that lies in the mounted directory would be a second,
// writable config next to the read-only .git/config: the sandbox writes
// core.fsmonitor into it, and the next "git status" on the host runs that.
//
// ocbox therefore follows the include lines of every config it protects
// (and of the user's own git config, which can name a file in the project
// too) and mounts each included file that lies in the mounted directory
// read-only. The directories on the way to it become mount points, as for
// core.hooksPath. A condition of includeIf is not evaluated: the file is
// protected whether it applies right now or not.
//
// An included file that does not exist stops the start: the sandbox could
// create it, and docker cannot mount a file that is not there.

// maxIncludeFiles limits the included files followed in one start (git
// itself stops at a depth of 10).
const maxIncludeFiles = 200

// gitGlobalConfigs returns the user's own git config files (a variable for
// the tests).
var gitGlobalConfigs = func() []string {
	if p := os.Getenv("GIT_CONFIG_GLOBAL"); p != "" {
		return []string{p}
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	xdg := os.Getenv("XDG_CONFIG_HOME")
	if xdg == "" {
		xdg = filepath.Join(home, ".config")
	}
	return []string{filepath.Join(xdg, "git", "config"), filepath.Join(home, ".gitconfig")}
}

// gitIncludes returns the paths the config file f includes, as written
// there (include.path and includeIf.<condition>.path). Git reads the file:
// its syntax has quoting, continuation lines and a section header that may
// share a line with a variable, and a parser of our own that reads it
// differently would protect the wrong files. A file without the word
// "include" is not handed to git at all.
//
// The file can be the user's own (a symlink, with a dotfiles manager) or one
// in a repository the sandbox created. One that is larger than ocbox reads
// stops the start: its include lines would stay unknown. So does one that
// makes git print more than ocbox takes (ExecGit).
func gitIncludes(f string, git GitRunner) ([]string, error) {
	data, err := readLimited(f, maxGitFile, true)
	if errors.Is(err, errTooLarge) {
		return nil, tooLarge(f, moreThan(maxGitFile))
	}
	if err != nil || !bytes.Contains(bytes.ToLower(data), []byte("include")) {
		return nil, nil
	}
	// --file: this file only, without following its includes
	out, err := git(filepath.Dir(f), "config", "--file", f, "--null", "--list")
	if errors.Is(err, errTooLarge) {
		return nil, tooLarge(f, "git lists more than "+sizeWord(maxGitOutput)+" of settings from it")
	}
	if err != nil {
		return nil, note("git config has include lines, and ocbox needs git to read them").at(f, fmt.Sprint(err)).
			do("install git or remove the include").why("warnings")
	}
	var paths []string
	for entry := range strings.SplitSeq(out, "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		if key == "include.path" || (strings.HasPrefix(key, "includeif.") && strings.HasSuffix(key, ".path")) {
			paths = append(paths, value)
		}
	}
	return paths, nil
}

// includeTarget joins an include path the way git does: "~/" is the home
// directory, a relative path starts at the directory of the including
// file. The result is not cleaned: what ".." means there depends on the
// symlinks on the way (followPath). ok is false for what ocbox cannot
// resolve ("~user/", an empty value).
func includeTarget(from, value, home string) (target string, ok bool) {
	value = filepath.FromSlash(value)
	sep := string(filepath.Separator)
	switch {
	case value == "":
		return "", false
	case value == "~" || strings.HasPrefix(value, "~"+sep):
		if home == "" {
			return "", false
		}
		return home + value[1:], true
	case strings.HasPrefix(value, "~"):
		return "", false // another user's home
	case !filepath.IsAbs(value):
		return filepath.Dir(from) + sep + value, true
	}
	return value, true
}

// maxIncludeLinks is the number of symlinks followPath follows for one path
// (the kernel stops at 40 as well).
const maxIncludeLinks = 40

// followPath resolves p step by step, the way the operating system opens
// it: ".." leaves the directory a symlink points to, not the directory the
// symlink lies in, so a path that was only cleaned could name another file
// than the one git reads. (Windows resolves ".." before it looks at the
// disk, so there the path is cleaned first.) Parts that do not exist are
// taken as written.
//
// A symlink inside the mounted directory wd on that way is refused: the
// sandbox could point it elsewhere, and git would read a file that is not
// the protected one. Also used for core.hooksPath and .git files.
func followPath(p, wd string) (string, error) {
	if runtime.GOOS == "windows" {
		p = filepath.Clean(p)
	}
	sep := string(filepath.Separator)
	parts := func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool { return r < 0x80 && os.IsPathSeparator(uint8(r)) })
	}
	vol := filepath.VolumeName(p)
	cur := vol + sep
	todo := parts(p[len(vol):])
	for links := 0; len(todo) > 0; {
		part := todo[0]
		todo = todo[1:]
		switch part {
		case ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, part)
		fi, err := os.Lstat(next)
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			cur = next
			continue
		}
		if hasPathPrefix(next, wd) {
			return "", note("symlink on the way to a path that a git config names").at(next).
				do("replace the symlink or correct the path").why("warnings")
		}
		dest, err := os.Readlink(next)
		if links++; err != nil || links > maxIncludeLinks {
			// a loop or an unreadable link out of the sandbox's reach:
			// git finds no file there either
			return filepath.Join(append([]string{next}, todo...)...), nil
		}
		if v := filepath.VolumeName(dest); filepath.IsAbs(dest) {
			cur, dest = v+sep, dest[len(v):]
		} else if dest != "" && os.IsPathSeparator(dest[0]) {
			cur = filepath.VolumeName(cur) + sep // Windows: "\x" on the same drive
		}
		todo = append(parts(dest), todo...)
	}
	return cur, nil
}

// exactName reports whether dir has an entry spelled exactly name. On a
// file system that ignores case (or knows short names) a file is also found
// under other spellings, but a mount hangs on one.
func exactName(dir, name string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Name() == name {
			return true
		}
	}
	return false
}

// includeWalk follows include lines for one start of a session.
type includeWalk struct {
	seen     map[string]bool // config files already read
	included int             // included files followed so far
}

// protect follows the include lines of the config files in start and
// protects every included file in the mounted directory wd: ro mounts it
// read-only, pin makes the directories on the way to it mount points.
func (w *includeWalk) protect(wd string, start []string, git GitRunner, ro, pin func(string)) error {
	home, _ := os.UserHomeDir()
	queue := append([]string{}, start...)
	for len(queue) > 0 {
		f := queue[0]
		queue = queue[1:]
		if w.seen[f] {
			continue
		}
		w.seen[f] = true
		values, err := gitIncludes(f, git)
		if err != nil {
			return err
		}
		for _, v := range values {
			written, ok := includeTarget(f, v, home)
			if !ok {
				continue
			}
			if w.included++; w.included > maxIncludeFiles {
				return note("git includes too many files (more than %d)", maxIncludeFiles).at("last: " + v + " in " + f)
			}
			// the file this names on disk: a symlink outside the mount may
			// lead into it
			target, err := followPath(written, wd)
			if err != nil {
				return fmt.Errorf("git config %s includes %s: %w", f, v, err)
			}
			if !hasPathPrefix(target, wd) {
				queue = append(queue, target) // out of the sandbox's reach; it may include more
				continue
			}
			// the spelling of wd (drive letter case on Windows)
			target = wd + target[len(wd):]
			if err := protectIncluded(wd, f, target); err != nil {
				return err
			}
			ro(target)
			pin(target)
			queue = append(queue, target)
		}
	}
	return nil
}

// gitDirConfigs are the config files git reads from the git directory gd:
// config, config.worktree and the config.worktree of its linked worktrees.
func gitDirConfigs(gd string) []string {
	configs := []string{filepath.Join(gd, "config"), filepath.Join(gd, "config.worktree")}
	more, _ := filepath.Glob(filepath.Join(gd, "worktrees", "*", "config.worktree"))
	return append(configs, more...)
}

// protectIncluded checks a file in wd that the config file from includes:
// it must exist as a regular file, under exactly this spelling, and no part
// of its path below wd may be a symlink (docker follows a symlink in the
// source of a mount, and the sandbox can replace one).
func protectIncluded(wd, from, target string) error {
	var parts []string
	for p := target; hasPathPrefix(p, wd); p = filepath.Dir(p) {
		parts = append([]string{p}, parts...)
	}
	for i, p := range parts {
		last := i == len(parts)-1
		fi, err := os.Lstat(p)
		if os.IsNotExist(err) {
			return note("git include missing: the file does not exist").at("config: "+from, "include: "+target).
				do("create the file (it may be empty) or remove the include").why("warnings")
		}
		if err != nil {
			return err
		}
		if err := noSymlink(p, !last); err != nil {
			return messageOf(err).at("config: "+from, "include: "+target)
		}
		if !exactName(filepath.Dir(p), fi.Name()) {
			return note("git include under another spelling than the file on disk").
				at("config: "+from, "include: "+target, "on disk: "+p).do("correct the include").why("warnings")
		}
	}
	return nil
}
