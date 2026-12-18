package oc

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Other spellings of protected names.
//
// A mount hangs on one name. On a file system that ignores letter case (NTFS
// on C:\ with ocbox.exe, the same drive as /mnt/c in WSL) the sandbox reaches
// .git/config also as .GIT/config, and where NTFS keeps 8.3 short names also
// as GIT~1/config: the same file on the host, but in the container another
// path, past the read-only mounts of GitProtectMounts and ProjectMounts.
//
// Two measures close this:
//
//   - Letter case: NTFS can look up the entries of a single directory
//     case-sensitively (a flag on the directory, made for WSL). Every
//     directory that holds a protected name, and those on the way there from
//     the mounted directory, must have it: .GIT then no longer names .git,
//     for any program. Windows sets the flag only on an EMPTY directory, and
//     directories created in a flagged one inherit it. So a project has to
//     be cloned or copied into a folder made by `ocbox casedir` once; at session
//     start ocbox sets the flag where it still can (empty directories), and
//     warns if a protected name is reachable in another spelling.
//   - Short names: a protected name has at most one, and it does not change
//     while the name is a mount point. ocbox mounts the same file or directory
//     read-only at the short name as well.
//
// The sandbox runs as a Linux process without access to the Windows API, but
// WSL's file system driver offers the flag as an extended attribute. So the
// flags are checked again when the session ends.

// For tests: a Linux runner has neither the flag nor short names.
var (
	lstat               = os.Lstat
	dirCaseSensitive    = platformCaseSensitive
	setDirCaseSensitive = platformSetCaseSensitive
	exactShortName      = platformShortName
)

// mountSources returns the host paths of the `-v source:target[:ro]`
// arguments that GitProtectMounts and ProjectMounts build (the target is the
// source's ContainerPath).
func mountSources(args []string) []string {
	var out []string
	for i := 0; i+1 < len(args); i++ {
		if args[i] != "-v" {
			continue
		}
		v := strings.TrimSuffix(args[i+1], ":ro")
		for j := 1; j < len(v); j++ {
			if v[j] == ':' && ContainerPath(v[:j]) == v[j+1:] {
				out = append(out, v[:j])
				break
			}
		}
	}
	return out
}

// CaseGuard is what keeps other spellings of the protected paths away.
type CaseGuard struct {
	Dirs   []string // directories whose entries must be looked up case-sensitively
	Mounts []string // docker args: read-only mounts at the short names
}

// NewCaseGuard looks at every protected path below the mounted directory wd
// and at each directory between the two: one spelled differently on the way
// leads past the mounts just the same (Sub/.git/config for sub/.git/config).
func NewCaseGuard(wd string, protected []string) CaseGuard {
	var g CaseGuard
	dirs := map[string]bool{}
	aliases := map[string]bool{}
	for _, p := range protected {
		for q := p; hasPathPrefix(q, wd); q = filepath.Dir(q) {
			parent := filepath.Dir(q)
			if !dirs[parent] {
				dirs[parent] = true
				g.Dirs = append(g.Dirs, parent)
			}
			for _, s := range shortNames(q) {
				alias := filepath.Join(parent, s)
				if !aliases[alias] {
					aliases[alias] = true
					g.Mounts = append(g.Mounts, "-v", q+":"+ContainerPath(alias)+":ro")
				}
			}
		}
	}
	sort.Strings(g.Dirs)
	return g
}

// shortNames returns the 8.3 short names under which p is reachable in its
// directory: the one Windows reports, and the usual ones (GIT~1 for .git)
// where it cannot be asked (a Windows drive in WSL). Only names that lead to
// p itself count.
func shortNames(p string) []string {
	fi, err := lstat(p)
	if err != nil {
		return nil
	}
	dir, base := filepath.Dir(p), filepath.Base(p)
	cands := shortNameGuesses(base)
	if s := exactShortName(p); s != "" {
		cands = append([]string{s}, cands...)
	}
	var out []string
	seen := map[string]bool{}
	for _, c := range cands {
		key := strings.ToUpper(c)
		if seen[key] || strings.EqualFold(c, base) {
			continue
		}
		seen[key] = true
		if afi, err := lstat(filepath.Join(dir, c)); err == nil && os.SameFile(fi, afi) {
			out = append(out, c)
		}
	}
	return out
}

// shortNameGuesses are the short names NTFS gives a long name first: six
// characters, ~1 to ~4, three of the extension. (After four names with the
// same beginning it uses a hash; only Windows itself knows that one.)
func shortNameGuesses(name string) []string {
	n := []rune(strings.ReplaceAll(strings.ToUpper(strings.TrimLeft(name, ".")), " ", ""))
	base, ext := n, []rune(nil)
	for i := len(n) - 1; i >= 0; i-- {
		if n[i] == '.' {
			base, ext = n[:i], n[i:]
			break
		}
	}
	b := strings.ReplaceAll(string(base), ".", "")
	if r := []rune(b); len(r) > 6 {
		b = string(r[:6])
	}
	if len(ext) > 4 {
		ext = ext[:4]
	}
	if b == "" {
		return nil
	}
	var out []string
	for i := 1; i <= 4; i++ {
		out = append(out, fmt.Sprintf("%s~%d%s", b, i, string(ext)))
	}
	return out
}

// makeCaseSensitive sets the flag on the directories that do not have it.
// changed are those it set, failed those where that did not work (err: why,
// for the first one).
func makeCaseSensitive(dirs []string) (changed, failed []string, err error) {
	for _, d := range dirs {
		ok, e := dirCaseSensitive(d)
		if e == nil && !ok {
			if e = setDirCaseSensitive(d); e == nil {
				changed = append(changed, d)
			}
		}
		if e != nil {
			failed = append(failed, d)
			if err == nil {
				err = e
			}
		}
	}
	return changed, failed, err
}

// caseInsensitiveDirs returns the directories that have lost the flag.
func caseInsensitiveDirs(dirs []string) []string {
	var out []string
	for _, d := range dirs {
		if ok, err := dirCaseSensitive(d); err == nil && !ok {
			out = append(out, d)
		}
	}
	return out
}

// swapCase returns name in the other letter case ("" if it has no letters).
func swapCase(name string) string {
	if s := strings.ToUpper(name); s != name {
		return s
	}
	if s := strings.ToLower(name); s != name {
		return s
	}
	return ""
}

// caseAlias looks for a protected path below wd that is reachable in another
// letter case (asked of the file system itself, whatever kind it is) and
// returns the first: the path and its other spelling.
func caseAlias(wd string, protected []string) (path, alias string) {
	checked := map[string]bool{}
	for _, p := range protected {
		for q := p; hasPathPrefix(q, wd); q = filepath.Dir(q) {
			if checked[q] {
				break
			}
			checked[q] = true
			other := swapCase(filepath.Base(q))
			if other == "" {
				continue
			}
			fi, err := lstat(q)
			if err != nil {
				continue
			}
			o := filepath.Join(filepath.Dir(q), other)
			if afi, err := lstat(o); err == nil && os.SameFile(fi, afi) {
				return q, o
			}
		}
	}
	return "", ""
}

// guardCase applies the CaseGuard for a session in wd and returns the mounts
// for the short names and the directories to check when the session ends.
// What it cannot close, it warns about (the session starts anyway).
func (a *App) guardCase(wd string, protected []string) (mounts, watch []string) {
	g := NewCaseGuard(wd, protected)
	var failed []string
	var why error
	if _, _, inWSL := ParseWSLPath(wd); a.S.CaseSensitive && !inWSL {
		var changed []string
		changed, failed, why = makeCaseSensitive(g.Dirs)
		if len(changed) > 0 {
			a.tell(note("folders made case-sensitive (%d)", len(changed)).at(most(shown(wd, changed), 8)...).
				do("use the exact spelling of the names in there from now on").why("warnings"))
		}
		gone := map[string]bool{}
		for _, d := range failed {
			gone[d] = true
		}
		for _, d := range g.Dirs {
			if !gone[d] {
				watch = append(watch, d)
			}
		}
	}
	if p, alias := caseAlias(wd, protected); p != "" {
		reason := "OCBOX_CASE_SENSITIVE=0 is set"
		if why != nil {
			reason = fmt.Sprintf("ocbox could not make %s case-sensitive: %v", visible(failed[0]), why)
		} else if a.S.CaseSensitive {
			reason = "this file system has no case-sensitive folders"
		}
		a.warn(note("this drive ignores letter case: git protection is not reliable").
			at(shown(wd, []string{p})[0]+" is also reachable as "+shown(wd, []string{alias})[0], "reason: "+reason).
			do("ocbox casedir %s, then clone or copy the project into it", visible(wd+"-cs")).why("warnings"))
	}
	return g.Mounts, watch
}

// warnCaseLost warns when directories are no longer case-sensitive at the
// end of a session and reports whether it did.
func (a *App) warnCaseLost(wd string, watch []string) bool {
	lost := caseInsensitiveDirs(watch)
	if len(lost) == 0 {
		return false
	}
	a.caution(note("folders no longer case-sensitive (%d)", len(lost)).at(most(shown(wd, lost), 8)...).
		do("check config and hooks of the repositories there (and %s) before using git", ProjectDir).why("warnings"))
	return true
}

// CaseDir runs `ocbox casedir <folder>`: an empty folder whose entries are
// looked up case-sensitively. Folders created in it inherit that, so a
// project cloned or copied into it has no other spellings (.GIT) anywhere.
// Windows sets the flag only on an empty folder, hence a command of its own
// instead of a change to the project at session start.
func (a *App) CaseDir(args []string) error {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return usageError("casedir", "ocbox casedir needs one folder")
	}
	dir, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ok, err := dirCaseSensitive(dir)
	if err != nil {
		return fmt.Errorf("%s: %w", dir, err)
	}
	if ok {
		a.tell(note("already case-sensitive: nothing to do").at(dir))
		return nil
	}
	if entries, err := os.ReadDir(dir); err != nil {
		return err
	} else if len(entries) > 0 {
		return note("folder not empty: Windows makes only empty ones case-sensitive").at(dir).
			do("name a new folder and copy the project into it")
	}
	if err := setDirCaseSensitive(dir); err != nil {
		return fmt.Errorf("%s: %w", dir, err)
	}
	a.tell(note("folder is case-sensitive now, like every folder created in it").at(dir).
		do("clone the project into it, or copy it (a folder moved in keeps its old behaviour)").why("warnings"))
	return nil
}
