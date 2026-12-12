package oc

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Git repositories below the mounted directory.
//
// Git on the host runs what a repository's config and hooks say
// (core.fsmonitor on every `git status`, also the one of a shell prompt).
// GitProtectMounts protects the repositories that exist when a session
// starts: the project's own .git, repositories in subdirectories (a folder
// with several projects, vendored repositories) and submodules
// (.git/modules). What it cannot protect is a repository the sandbox creates
// during the session – in a folder without git, or a nested one that it
// registers in the outer index (git then enters it on `git status`). Those
// are reported when the session ends and again at the next start.

// maxGitDirs is how many repositories below the mounted directory get
// protected (three mounts each).
const maxGitDirs = 100

// looksLikeGitDir reports whether p has the files git needs to accept a
// directory as a repository (also a bare one, whatever its name).
func looksLikeGitDir(p string) bool {
	if fi, err := os.Lstat(filepath.Join(p, "HEAD")); err != nil || fi.IsDir() {
		return false
	}
	for _, sub := range []string{"objects", "refs"} {
		if fi, err := os.Stat(filepath.Join(p, sub)); err != nil || !fi.IsDir() {
			return false
		}
	}
	return true
}

// FindGitDirs returns the git directories below wd (not wd itself): entries
// named .git (directories, and symlinks – GitProtectMounts refuses those),
// directories that look like a repository, and the repositories of
// submodules below a git directory's modules/. files are .git files
// (worktrees, submodule checkouts), which point to a git directory.
// Symlinks are not followed. Both lists are sorted.
func FindGitDirs(wd string) (dirs, files []string) {
	var modules func(dir string)
	record := func(p string) {
		dirs = append(dirs, p)
		modules(filepath.Join(p, "modules"))
	}
	modules = func(dir string) {
		_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
			if err != nil || !e.IsDir() {
				return nil
			}
			if p != dir && looksLikeGitDir(p) {
				record(p)
				return fs.SkipDir
			}
			return nil
		})
	}
	_ = filepath.WalkDir(wd, func(p string, e fs.DirEntry, err error) error {
		if err != nil || p == wd {
			return nil
		}
		switch {
		case e.Name() == ".git" && e.Type().IsRegular():
			files = append(files, p)
		case e.Name() == ".git" && e.Type()&fs.ModeSymlink != 0:
			dirs = append(dirs, p)
		case e.IsDir() && (e.Name() == ".git" || looksLikeGitDir(p)):
			record(p)
			return fs.SkipDir
		}
		return nil
	})
	sort.Strings(dirs)
	sort.Strings(files)
	return dirs, files
}

// gitSeenPath is where oc keeps the git directories a project had at the
// start of its last session.
func gitSeenPath(dataDir, key string) string {
	return filepath.Join(dataDir, "git-dirs", key+".txt")
}

// newSince returns the entries of now that are not in before.
func newSince(now, before []string) []string {
	seen := map[string]bool{}
	for _, b := range before {
		seen[b] = true
	}
	var out []string
	for _, n := range now {
		if !seen[n] {
			out = append(out, n)
		}
	}
	return out
}

// gitScan is the state of a project's git directories at session start.
type gitScan struct {
	wd    string
	known []string // directories and .git files
}

// startGitScan lists the git directories below wd, warns about those that
// were not there at the start of the previous session (the sandbox may have
// created them) and remembers the list.
func (a *App) startGitScan(wd, key string) (scan *gitScan, warned bool) {
	dirs, files := FindGitDirs(wd)
	now := append(dirs, files...)
	p := gitSeenPath(a.S.DataDir, key)
	if data, err := os.ReadFile(p); err == nil {
		warned = a.warnNewGit(newSince(now, strings.Split(strings.TrimSpace(string(data)), "\n")), "since the last session started")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err == nil {
		_ = os.WriteFile(p, []byte(strings.Join(now, "\n")+"\n"), 0o600)
	}
	return &gitScan{wd: wd, known: now}, warned
}

// end warns about git directories that appeared during the session and
// reports whether it did.
func (g *gitScan) end(a *App) bool {
	if g == nil {
		return false
	}
	dirs, files := FindGitDirs(g.wd)
	return a.warnNewGit(newSince(append(dirs, files...), g.known), "during this session")
}

func (a *App) warnNewGit(paths []string, when string) bool {
	if len(paths) == 0 {
		return false
	}
	fmt.Fprintf(a.Stderr, "\noc: warning: new git repositories appeared %s:\n", when)
	for i, p := range paths {
		if i == 20 {
			fmt.Fprintf(a.Stderr, "  ... and %d more\n", len(paths)-i)
			break
		}
		fmt.Fprintf(a.Stderr, "  %s\n", visible(p))
	}
	fmt.Fprint(a.Stderr, "If you did not create them yourself, the sandbox did. Git on this computer runs what their\n"+
		"config and hooks say (a 'git status' is enough, also the one of a shell prompt or an editor).\n"+
		"Look at 'config' and 'hooks' in there, or delete them, before you use git in that folder.\n\n")
	return true
}
