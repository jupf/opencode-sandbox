package oc

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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
// protected (about six mounts each, see mounthelpers.go).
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

// gitSeenPath is where ocbox keeps the git directories a project had at the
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

// gitWalk looks for the git directories below a folder once and keeps the
// answer. A start asks twice (to protect them, to remember them) and the end
// of a session twice more (new ones, unfinished operations); in a large
// folder on a Windows drive every walk takes seconds. again forgets the
// answer: the session lies between the two pairs.
type gitWalk struct {
	a           *App
	done        bool
	dirs, files []string
}

func (w *gitWalk) find(wd string) (dirs, files []string) {
	if !w.done {
		w.a.slow("looking for git repositories in this folder", func() { w.dirs, w.files = FindGitDirs(wd) })
		w.done = true
	}
	return w.dirs, w.files
}

func (w *gitWalk) again() { w.done = false }

// startGitScan lists the git directories below wd, warns about those that
// were not there at the start of the previous session (the sandbox may have
// created them) and remembers the list.
func (a *App) startGitScan(wd, key string, find func(string) (dirs, files []string)) (scan *gitScan, warned bool) {
	dirs, files := find(wd)
	now := slices.Concat(dirs, files)
	p := gitSeenPath(a.S.DataDir, key)
	if data, err := os.ReadFile(p); err == nil {
		warned = a.warnNewGit(wd, newSince(now, strings.Split(strings.TrimSpace(string(data)), "\n")), "since the last session started")
	}
	// the list also holds the git directories of linked worktrees (not
	// compared above: the .git file of the checkout is) for
	// concurrentGitCheck
	record := now
	for _, d := range dirs {
		record = append(record, worktreeDirs(d)...)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err == nil {
		_ = os.WriteFile(p, []byte(strings.Join(record, "\n")+"\n"), 0o600)
	}
	return &gitScan{wd: wd, known: now}, warned
}

// end warns about git directories that appeared during the session and
// reports whether it did.
func (g *gitScan) end(a *App, find func(string) (dirs, files []string)) bool {
	if g == nil {
		return false
	}
	dirs, files := find(g.wd)
	return a.warnNewGit(g.wd, newSince(append(dirs, files...), g.known), "during this session")
}

func (a *App) warnNewGit(wd string, paths []string, when string) bool {
	if len(paths) == 0 {
		return false
	}
	a.caution(note("new git repositories %s (%d)", when, len(paths)).at(most(shown(wd, paths), 20)...).
		do("check config and hooks there before using git, or delete them").why("warnings"))
	return true
}

// unfinishedGitStates are what an interrupted rebase, cherry-pick or revert
// leaves in a git directory. "git rebase --continue" (or "cherry-pick
// --continue") on the host runs the rest of the todo list, and the sandbox
// can write that list: an "exec" line in it runs on the host.
var unfinishedGitStates = []string{"rebase-merge", "rebase-apply", "sequencer"}

// unfinishedGit returns, per git directory, the unfinished operations in it
// and the exec lines of their todo lists.
func unfinishedGit(gitDirs []string) (found []string, execs []string) {
	for _, gd := range gitDirs {
		for _, st := range unfinishedGitStates {
			p := filepath.Join(gd, st)
			if _, err := os.Lstat(p); err != nil {
				continue
			}
			found = append(found, p)
			for _, todo := range []string{"git-rebase-todo", "todo"} {
				for _, line := range strings.Split(readTodo(filepath.Join(p, todo)), "\n") {
					f := strings.Fields(line)
					if len(f) > 1 && (f[0] == "exec" || f[0] == "x") {
						execs = append(execs, strings.TrimSpace(line))
					}
				}
			}
		}
	}
	return found, execs
}

// maxTodo is how much of a todo list ocbox looks at.
const maxTodo = 1 << 20

// readTodo reads a todo list the sandbox can have written: only a regular
// file (a FIFO would block, a device never end), and only its start.
func readTodo(p string) string {
	if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, _ := io.ReadAll(io.LimitReader(f, maxTodo))
	return string(data)
}

// warnUnfinishedGit warns about a rebase, cherry-pick or revert that is
// still in progress when the session ends and reports whether it did.
func (a *App) warnUnfinishedGit(wd string, gitDirs []string) bool {
	found, execs := unfinishedGit(gitDirs)
	if len(found) == 0 {
		return false
	}
	m := note("rebase, cherry-pick or revert still in progress").at(shown(wd, found)...).why("warnings")
	if len(execs) > 0 {
		m.at("its todo list runs ON THIS COMPUTER at the next '--continue':")
		for _, e := range most(execs, 10) {
			m.at("  " + visible(e))
		}
	}
	a.caution(m.do("read the todo list before 'git rebase --continue', or 'git rebase --abort'"))
	return true
}

// worktreeDirs are the git directories of the linked worktrees of the
// repository gd: a rebase in such a worktree leaves its files there.
func worktreeDirs(gd string) []string {
	wt := filepath.Join(gd, "worktrees")
	entries, err := os.ReadDir(wt)
	if err != nil {
		return nil
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, filepath.Join(wt, e.Name()))
		}
	}
	return dirs
}

// sessionGitDirs are the git directories in the mounted directory wd: its
// own .git and, with the scan, those below it, each with the ones of its
// linked worktrees.
func sessionGitDirs(wd string, scan bool, find func(string) (dirs, files []string)) []string {
	var dirs []string
	if fi, err := os.Lstat(filepath.Join(wd, ".git")); err == nil && fi.IsDir() {
		dirs = append(dirs, filepath.Join(wd, ".git"))
	}
	if scan {
		found, _ := find(wd)
		for _, d := range found {
			if !slices.Contains(dirs, d) { // the walk finds wd's own .git too
				dirs = append(dirs, d)
			}
		}
	}
	for _, d := range slices.Clone(dirs) {
		dirs = append(dirs, worktreeDirs(d)...)
	}
	return dirs
}

// overlaps reports whether two mounted directories share files (the same,
// or one below the other).
func overlaps(a, b string) bool {
	return samePath(a, b) || hasPathPrefix(a, b) || hasPathPrefix(b, a)
}

// concurrentGitCheck guards against a race with a session that is already
// running in an overlapping directory. ocbox checks that .git, hooks and config
// are no symlinks, and docker resolves the mount sources a moment later. In
// a repository that the running session created (and that is therefore not
// protected there), its agent could switch hooks between a directory and a
// symlink to e.g. ~/.ssh, and with luck docker mounts that directory into
// the new session. So while such a session runs, a git directory that no
// session start has seen before (the lists of startGitScan) stops the start,
// also the one of a linked worktree. mountsUnchanged looks at all of them
// once more right before docker does.
//
// Returns nil when no overlapping session runs or without the scan.
func (a *App) concurrentGitCheck(d *Docker, wd string) func(string) error {
	if !a.S.GitScan {
		return nil
	}
	out, err := d.Output(false, "ps", "--filter", "label=ocbox-sandbox-session=1", "--format", "{{.Label \""+ProjectLabel+"\"}}")
	if err != nil {
		return nil
	}
	busy := ""
	for _, dir := range strings.Split(out, "\n") {
		if dir = strings.TrimSpace(dir); dir != "" && overlaps(dir, wd) {
			busy = dir
		}
	}
	if busy == "" {
		return nil
	}
	seen := map[string]bool{}
	files, _ := filepath.Glob(filepath.Join(a.S.DataDir, "git-dirs", "*.txt"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, p := range strings.Split(string(data), "\n") {
			if p = strings.TrimSpace(p); p != "" {
				seen[p] = true
			}
		}
	}
	return func(gd string) error {
		if seen[gd] {
			return nil
		}
		return note("new git repository or worktree while another session runs here").at(visible(gd), "session: "+visible(busy)).
			do("start again once that session has ended; look at config and hooks of the repository first").why("warnings")
	}
}
