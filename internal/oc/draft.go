package oc

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Drafts.
//
// The agent cannot write .sandbox/ (it is mounted read-only), but it can
// prepare changes in .sandbox/draft/, which is mounted writable on top. The
// draft holds the files of .sandbox/ that are new or changed (Dockerfile,
// allowlist.txt, config, files the Dockerfile copies), at the same paths.
// `oc project apply` shows all changes at once, asks once, copies them into
// .sandbox/, records the approvals of the image and of the requested hosts
// (so the next start does not ask again) and builds the image. The build
// output goes to .sandbox/draft/build.log, where the agent can read it.
//
// The draft is no part of the build context. Its .gitignore ("*") keeps it
// out of git, so the folder oc creates on start does not show up there.

const (
	draftDirName   = "draft"
	buildLogName   = "build.log"
	draftGitignore = ".gitignore"
)

// DraftDir is the project's .sandbox/draft.
func DraftDir(root string) string {
	return filepath.Join(root, ProjectDir, draftDirName)
}

// draftOwnFile reports whether a path in the draft belongs to the draft
// itself and is never applied.
func draftOwnFile(rel string) bool {
	return rel == buildLogName || rel == draftGitignore
}

// readTree reads the regular files below dir (slash-separated paths, sorted).
// skip(rel, isDir) leaves out a file or a whole directory. Symlinks and
// special files are refused.
func readTree(dir string, skip func(rel string, isDir bool) bool) ([]ContextFile, error) {
	var files []ContextFile
	total := 0
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if skip != nil && skip(rel, e.IsDir()) {
			if e.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if e.IsDir() {
			return nil
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s: only regular files allowed (no symlinks)", p)
		}
		total += int(info.Size())
		if total > maxContextBytes || len(files) >= maxContextFiles {
			return fmt.Errorf("%s is too large (max %d MiB, %d files)", dir, maxContextBytes>>20, maxContextFiles)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files = append(files, ContextFile{Path: rel, Exec: info.Mode()&0o111 != 0, Data: data})
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, err
}

// LoadDraft reads the files of .sandbox/draft that are to be applied (nil
// when there is no draft).
func LoadDraft(root string) ([]ContextFile, error) {
	dir := DraftDir(root)
	fi, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%s must be a directory", dir)
	}
	files, err := readTree(dir, func(rel string, isDir bool) bool {
		return !isDir && draftOwnFile(rel)
	})
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if f.Path == draftDirName || strings.HasPrefix(f.Path, draftDirName+"/") {
			return nil, fmt.Errorf("%s: a draft cannot contain %s/", dir, draftDirName)
		}
	}
	return files, nil
}

// loadSandboxFiles reads all files of .sandbox except the draft.
func loadSandboxFiles(root string) ([]ContextFile, error) {
	dir := filepath.Join(root, ProjectDir)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return nil, nil
	}
	return readTree(dir, func(rel string, isDir bool) bool {
		return isDir && rel == draftDirName
	})
}

// mergeDraft puts the draft files over the current ones.
func mergeDraft(cur, draft []ContextFile) []ContextFile {
	m := map[string]ContextFile{}
	for _, f := range cur {
		m[f.Path] = f
	}
	for _, f := range draft {
		m[f.Path] = f
	}
	out := make([]ContextFile, 0, len(m))
	for _, f := range m {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// ensureDraftDir creates .sandbox/draft with its .gitignore. A symlinked
// .sandbox or draft is refused: oc would write wherever it points.
func ensureDraftDir(root string) error {
	for _, d := range []string{filepath.Join(root, ProjectDir), DraftDir(root)} {
		fi, err := os.Lstat(d)
		switch {
		case os.IsNotExist(err):
			if err := os.Mkdir(d, 0o755); err != nil {
				return err
			}
		case err != nil:
			return err
		case !fi.IsDir():
			return fmt.Errorf("%s must be a directory (no symlink)", d)
		}
	}
	gi := filepath.Join(DraftDir(root), draftGitignore)
	if _, err := os.Lstat(gi); os.IsNotExist(err) {
		return os.WriteFile(gi, []byte("*\n"), 0o644)
	}
	return nil
}

// clearDraft removes the applied files (and the empty directories they
// leave) and the old build log; the .gitignore stays.
func clearDraft(root string, files []ContextFile) {
	dir := DraftDir(root)
	_ = os.Remove(filepath.Join(dir, buildLogName))
	dirs := map[string]bool{}
	for _, f := range files {
		_ = os.Remove(filepath.Join(dir, filepath.FromSlash(f.Path)))
		for d := filepath.Dir(f.Path); d != "."; d = filepath.Dir(d) {
			dirs[d] = true
		}
	}
	var list []string
	for d := range dirs {
		list = append(list, d)
	}
	// deepest first
	sort.Slice(list, func(i, j int) bool { return len(list[i]) > len(list[j]) })
	for _, d := range list {
		_ = os.Remove(filepath.Join(dir, filepath.FromSlash(d))) // only if empty
	}
}

// writeSandboxFiles writes the draft files into .sandbox.
func writeSandboxFiles(root string, files []ContextFile) error {
	dir := filepath.Join(root, ProjectDir)
	for _, f := range files {
		p := filepath.Join(dir, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if f.Exec {
			mode = 0o755
		}
		// replace instead of writing through: never follow a symlink
		_ = os.Remove(p)
		if err := os.WriteFile(p, f.Data, mode); err != nil {
			return err
		}
		if err := os.Chmod(p, mode); err != nil {
			return err
		}
	}
	return nil
}

// draftWaiting reports whether .sandbox/draft holds files to apply.
func draftWaiting(root string) bool {
	files, err := LoadDraft(root)
	return err == nil && len(files) > 0
}

// interactive reports whether the user can answer in the terminal.
func (a *App) interactive() bool {
	return a.tty || isTerminal(os.Stdin)
}

// ProjectApply runs `oc project apply`.
func (a *App) ProjectApply(root string) error {
	draft, err := LoadDraft(root)
	if err != nil {
		return err
	}
	dd := DraftDir(root)
	if len(draft) == 0 {
		a.info("nothing to apply: %s has no files (the agent writes drafts there)", dd)
		return nil
	}
	cur, err := loadSandboxFiles(root)
	if err != nil {
		return err
	}
	next := mergeDraft(cur, draft)
	changes := DescribeChanges(cur, next)
	if changes == "" {
		a.info("the draft equals %s – removed it", filepath.Join(root, ProjectDir))
		clearDraft(root, draft)
		return nil
	}
	if !a.interactive() {
		return errors.New("'oc project apply' needs a terminal to ask you")
	}
	fmt.Fprintf(a.Stderr, "oc: changes from %s:\n\n%s\n", dd, changes)
	if _, ok := fileByPath(draft, "Dockerfile"); ok {
		fmt.Fprintf(a.Stderr, "oc: the build runs on your Docker engine with full network access (not through the allowlist).\n")
	}
	fmt.Fprintf(a.Stderr, "Apply these changes%s? [y/N] ", a.applyWhat(root, draft))
	line, _ := bufio.NewReader(a.stdin()).ReadString('\n')
	if !isYes(strings.TrimSpace(line)) {
		a.info("nothing applied – the draft stays in %s", dd)
		return nil
	}
	if err := writeSandboxFiles(root, draft); err != nil {
		return err
	}
	clearDraft(root, draft)
	a.info("applied to %s", filepath.Join(root, ProjectDir))
	key := HomeKey(root)
	if err := a.applyRequest(root, key); err != nil {
		return err
	}
	pc, err := LoadProjectContext(root)
	if err != nil {
		return err
	}
	if pc == nil || DockerfileIsEmpty(pc.Dockerfile()) {
		return nil
	}
	if err := saveApproval(a.S.DataDir, key, root, pc, time.Now()); err != nil {
		return err
	}
	return a.applyBuild(root)
}

// applyWhat names what a yes includes besides copying the files.
func (a *App) applyWhat(root string, draft []ContextFile) string {
	var parts []string
	if f, ok := fileByPath(draft, projectRequestName); ok {
		if miss := a.missingRequested(root, f.Data); len(miss) > 0 {
			parts = append(parts, "allow "+strings.Join(miss, ", ")+" for this project")
		}
	}
	if _, ok := fileByPath(draft, "Dockerfile"); ok {
		parts = append(parts, "build the image")
	}
	if len(parts) == 0 {
		return ""
	}
	return " (and " + strings.Join(parts, ", ") + ")"
}

func (a *App) missingRequested(root string, raw []byte) []string {
	hosts, _ := parseRequest(raw)
	return missingHosts(hosts, ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, HomeKey(root))))
}

// applyRequest allows the hosts of an applied allowlist.txt: the yes to
// the changes was the yes to them, so the next start does not ask again.
func (a *App) applyRequest(root, key string) error {
	hosts, invalid, raw := ProjectRequest(root)
	if raw == nil {
		return nil
	}
	for _, e := range invalid {
		a.info("warning: %s: not a host, ignored: %s", projectRequestName, visible(e))
	}
	if miss := missingHosts(hosts, ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, key))); len(miss) > 0 {
		added, err := addProjectHosts(a.S.ConfigDir, key, root, miss, time.Now())
		if err != nil {
			return err
		}
		for _, h := range added {
			a.info("allowed for this project: %s", h)
		}
		a.reloadProxyQuiet()
	}
	return writeState(requestStatePath(a.S.DataDir, key), raw)
}

// applyBuild builds the approved image and writes the output to
// .sandbox/draft/build.log for the agent.
func (a *App) applyBuild(root string) error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	variant, err := PickVariant(a.S, root)
	if err != nil {
		return err
	}
	base, err := a.baseImage(d, variant)
	if err != nil {
		return err
	}
	if err := ensureDraftDir(root); err != nil {
		return err
	}
	logPath := filepath.Join(DraftDir(root), buildLogName)
	logf, err := os.Create(logPath)
	if err != nil {
		return err
	}
	defer logf.Close()
	fmt.Fprintf(logf, "oc project apply – %s\n\n", time.Now().Format(time.RFC3339))
	ld := *d
	ld.Stdout = io.MultiWriter(d.Stdout, logf)
	ld.Stderr = io.MultiWriter(d.Stderr, logf)
	image, err := a.projectImage(&ld, root, base, false)
	if err != nil {
		fmt.Fprintf(logf, "\nRESULT: build failed: %v\n", err)
		a.info("build output: %s", logPath)
		return err
	}
	fmt.Fprintf(logf, "\nRESULT: built %s – used from the next start\n", image)
	a.info("project image: %s (log: %s)", image, logPath)
	return nil
}

func fileByPath(files []ContextFile, path string) (ContextFile, bool) {
	for _, f := range files {
		if f.Path == path {
			return f, true
		}
	}
	return ContextFile{}, false
}
