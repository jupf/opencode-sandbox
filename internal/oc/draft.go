package oc

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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
// `ocbox project apply` shows all changes at once, asks once, copies them into
// .sandbox/, records the approvals of the image and of the requested hosts
// (so the next start does not ask again) and builds the image. The build
// output goes to .sandbox/draft/build.log, where the agent can read it.
//
// The draft is no part of the build context. Its .gitignore ("*") keeps it
// out of git, so the folder ocbox creates on start does not show up there.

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
// special files are refused. Everything is read through an os.Root: the
// agent can change the draft while ocbox reads it, and a file or directory
// swapped for a symlink to a host file between the check and the read
// must not bring that file into the diff (and into .sandbox).
func readTree(dir string, skip func(rel string, isDir bool) bool) ([]ContextFile, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var files []ContextFile
	total := 0
	err = fs.WalkDir(root.FS(), ".", func(rel string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		p := filepath.Join(dir, filepath.FromSlash(rel))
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
			return note("only regular files are allowed here (no symlinks)").at(p)
		}
		total += int(info.Size())
		if total > maxContextBytes || len(files) >= maxContextFiles {
			return note("folder is too large (max %d MiB, %d files)", maxContextBytes>>20, maxContextFiles).at(dir)
		}
		f, err := root.OpenFile(rel, os.O_RDONLY, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		// what was opened, not what was listed: a regular file that
		// still fits (it may have grown, or be another file by now)
		fi, err := f.Stat()
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return note("only regular files are allowed here (no symlinks)").at(p)
		}
		data, err := readAllSized(f, fi.Size(), int64(maxContextBytes-total+int(info.Size())+1))
		if err != nil {
			return err
		}
		total += len(data) - int(info.Size())
		if total > maxContextBytes {
			return note("folder is too large (max %d MiB, %d files)", maxContextBytes>>20, maxContextFiles).at(dir)
		}
		files = append(files, ContextFile{Path: rel, Exec: fi.Mode()&0o111 != 0, Data: data})
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, err
}

// readAllSized reads at most limit bytes of r like io.ReadAll, but starts
// with a buffer of the size the file had when it was opened. io.ReadAll
// starts small and grows the buffer again and again, which takes several
// times the file's size (a draft or .sandbox may hold up to 64 MiB). The
// size only sets the first buffer: a file that grows meanwhile is read on,
// up to limit.
func readAllSized(r io.Reader, size, limit int64) ([]byte, error) {
	size = max(0, min(size, limit))
	b := make([]byte, 0, size+1) // +1: the read that finds the end needs room
	lr := io.LimitReader(r, limit)
	for {
		n, err := lr.Read(b[len(b):cap(b)])
		b = b[:len(b)+n]
		if err != nil {
			if err == io.EOF {
				err = nil
			}
			return b, err
		}
		if len(b) == cap(b) {
			b = append(b, 0)[:len(b)]
		}
	}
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
		return nil, note("not a directory").at(dir)
	}
	files, err := readTree(dir, func(rel string, isDir bool) bool {
		return !isDir && draftOwnFile(rel)
	})
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if f.Path == draftDirName || strings.HasPrefix(f.Path, draftDirName+"/") {
			return nil, note("a draft cannot contain %s/", draftDirName).at(dir)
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

// checkProjectDir refuses a .sandbox that is no directory, before anything
// in it is read: through a symlink ocbox would read the variant, build an
// image from and show a diff of whatever it points at.
func checkProjectDir(root string) error {
	d := filepath.Join(root, ProjectDir)
	if fi, err := os.Lstat(d); err == nil && !fi.IsDir() {
		return note("must be a directory, not a symlink").at(d)
	}
	return nil
}

// ensureDraftDir creates .sandbox/draft with its .gitignore. A symlinked
// .sandbox or draft is refused: ocbox would write wherever it points.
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
			return note("must be a directory, not a symlink").at(d)
		}
	}
	gi := filepath.Join(DraftDir(root), draftGitignore)
	if _, err := os.Lstat(gi); os.IsNotExist(err) {
		return os.WriteFile(gi, []byte("*\n"), 0o644)
	}
	return nil
}

// clearDraft removes the applied files (and the empty directories they
// leave) and the old build log; the .gitignore stays. Through an os.Root:
// the agent can swap a directory of the draft for a symlink while the user
// reads the diff, and a plain os.Remove would then delete the file of the
// same name wherever the symlink points.
func clearDraft(root string, files []ContextFile) {
	r, err := os.OpenRoot(DraftDir(root))
	if err != nil {
		return
	}
	defer r.Close()
	_ = r.Remove(buildLogName)
	dirs := map[string]bool{}
	for _, f := range files {
		_ = r.Remove(filepath.FromSlash(f.Path))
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
		_ = r.Remove(filepath.FromSlash(d)) // only if empty
	}
}

// writeSandboxFiles writes the draft files into .sandbox, through an
// os.Root: a directory in .sandbox that is a symlink (e.g. from a pulled
// repository) must not lead the write out of it.
func writeSandboxFiles(root string, files []ContextFile) error {
	r, err := os.OpenRoot(filepath.Join(root, ProjectDir))
	if err != nil {
		return err
	}
	defer r.Close()
	for _, f := range files {
		p := filepath.FromSlash(f.Path)
		if err := r.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if f.Exec {
			mode = 0o755
		}
		// replace instead of writing through: never follow a symlink
		_ = r.Remove(p)
		if err := r.WriteFile(p, f.Data, mode); err != nil {
			return err
		}
		if err := r.Chmod(p, mode); err != nil {
			return err
		}
	}
	return nil
}

// draftWaiting reports whether .sandbox/draft holds files to apply. It runs
// at every start and end of a session, and the agent can fill the draft up
// to the limit of LoadDraft, so it looks at the names only and reads no
// content. Any entry that is not a directory and not the draft's own counts,
// also one that `ocbox project apply` refuses (a symlink, a draft/ inside):
// the user hears of the draft and apply says what is wrong with it.
func draftWaiting(root string) bool {
	dir := DraftDir(root)
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return false
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer r.Close()
	found := false
	_ = fs.WalkDir(r.FS(), ".", func(rel string, e fs.DirEntry, err error) error {
		if err != nil || rel == "." || e.IsDir() || draftOwnFile(rel) {
			return nil
		}
		found = true
		return fs.SkipAll
	})
	return found
}

// interactive reports whether the user can answer in the terminal.
func (a *App) interactive() bool {
	if a.Stdin != nil {
		return a.tty // tests: the reader decides, not the stdin of the test run
	}
	return a.tty || isTerminal(os.Stdin)
}

// ProjectApply runs `ocbox project apply`.
func (a *App) ProjectApply(root string) error {
	if err := checkProjectDir(root); err != nil {
		return err
	}
	draft, err := LoadDraft(root)
	if err != nil {
		return err
	}
	dd := DraftDir(root)
	if len(draft) == 0 {
		a.tell(note("nothing to apply: the draft folder has no files").at(dd))
		return nil
	}
	cur, err := loadSandboxFiles(root)
	if err != nil {
		return err
	}
	next := mergeDraft(cur, draft)
	changes := DescribeChanges(cur, next)
	if changes == "" {
		a.tell(note("draft removed: it equals the project files").at(filepath.Join(root, ProjectDir)))
		clearDraft(root, draft)
		return nil
	}
	if !a.interactive() {
		return errors.New("'ocbox project apply' needs a terminal to ask you")
	}
	if err := a.applyBaseReady(root, next); err != nil {
		return err
	}
	a.tell(note("changes of the draft").at(dd))
	a.showChanges(changes)
	if _, ok := fileByPath(draft, "Dockerfile"); ok {
		a.info("%s", buildNetworkNote)
	}
	fmt.Fprintf(a.Stderr, "Apply these changes%s? [y/N] ", a.applyWhat(root, draft))
	line, _ := bufio.NewReader(a.stdin()).ReadString('\n')
	if !isYes(strings.TrimSpace(line)) {
		a.tell(note("nothing applied: the draft stays").at(dd))
		return nil
	}
	if err := writeSandboxFiles(root, draft); err != nil {
		return err
	}
	clearDraft(root, draft)
	a.info("applied to %s", filepath.Join(root, ProjectDir))
	key := HomeKey(root)
	// The yes was to what the question showed, not to what lies in .sandbox
	// by now: hosts only from the draft (a host the user declined at a start
	// is not in the question), and as the approved image the files of the
	// diff. If .sandbox holds something else, the build below asks again.
	if f, ok := fileByPath(draft, projectRequestName); ok {
		if err := a.applyRequest(root, key, f.Data); err != nil {
			return err
		}
	}
	pc := projectContextOf(next)
	if pc == nil || DockerfileIsEmpty(pc.Dockerfile()) {
		return nil
	}
	if err := saveApproval(a.S.DataDir, key, root, pc, time.Now()); err != nil {
		return err
	}
	return a.applyBuild(root)
}

// applyBaseReady makes sure the base image the build after the yes needs
// is there, before the question: the yes copies the draft into .sandbox and
// empties the draft, so a build that cannot start leaves the user with an
// empty draft and an image that is not built. The variant is the one of the
// project config after the apply (the draft can change it). With a registry
// the base image is pulled now, as the build would do.
func (a *App) applyBaseReady(root string, next []ContextFile) error {
	df, ok := fileByPath(next, "Dockerfile")
	if !ok || DockerfileIsEmpty(df.Data) {
		return nil // nothing is built
	}
	v := a.S.Variant
	if v == "" {
		if cfg, ok := fileByPath(next, "config"); ok {
			v = configVariant(cfg.Data)
		}
	}
	variant, err := checkedVariant(a.S, v)
	if err != nil {
		return err
	}
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	image := a.S.ImageMain(variant)
	if d.Exists("image", image) {
		if err := a.checkImages(d, image); err != nil {
			return messageOf(err).at("nothing applied: the draft stays in " + DraftDir(root))
		}
		return nil
	}
	if a.S.Registry == "" {
		return note("base image for the draft is missing: nothing applied").
			at(image, "the draft stays in "+DraftDir(root)).
			do("%s, then ocbox project apply again", a.imageAdvice(variant))
	}
	if err := a.pullImage(d, image); err != nil {
		return messageOf(err).at("nothing applied: the draft stays").do("ocbox pull %s, then ocbox project apply again", variant)
	}
	return nil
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
	// the LLM server is never allowed (applyRequest says so)
	if llm := a.llmHost(); llm != "" {
		hosts = slices.DeleteFunc(hosts, func(h string) bool { return coversHost(h, llm) })
	}
	return missingHosts(hosts, ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, HomeKey(root))))
}

// applyRequest allows the hosts of the draft's allowlist.txt (raw): the yes
// to the changes was the yes to them, so the next start does not ask again.
func (a *App) applyRequest(root, key string, raw []byte) error {
	hosts, skipped := parseRequest(raw)
	a.reportSkipped(projectRequestName, skipped)
	hosts = a.dropLLMHost(hosts, projectRequestName)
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
	logf, err := createBuildLog(root)
	if err != nil {
		return err
	}
	defer logf.Close()
	fmt.Fprintf(logf, "ocbox project apply – %s\n\n", time.Now().Format(time.RFC3339))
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

// createBuildLog creates .sandbox/draft/build.log. The draft belongs to the
// agent: a build.log that is a symlink must not make ocbox overwrite the file
// it points to (~/.bashrc). Removed first and opened through an os.Root,
// which refuses a symlink that leads out of the draft (also one created
// again in between).
func createBuildLog(root string) (*os.File, error) {
	dr, err := os.OpenRoot(DraftDir(root))
	if err != nil {
		return nil, err
	}
	defer dr.Close()
	_ = dr.Remove(buildLogName)
	f, err := dr.OpenFile(buildLogName, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, fmt.Errorf("build log: %w", err)
	}
	return f, nil
}

func fileByPath(files []ContextFile, path string) (ContextFile, bool) {
	for _, f := range files {
		if f.Path == path {
			return f, true
		}
	}
	return ContextFile{}, false
}
