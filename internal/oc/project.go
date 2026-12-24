package oc

import (
	"archive/tar"
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	templates "github.com/jupf/opencode-sandbox/config"
)

// Project images.
//
// A project can bring its own image: .sandbox/Dockerfile builds on the
// sandbox image of its variant (ARG OCBOX_BASE / FROM ${OCBOX_BASE}). ocbox builds it
// on start, tagged with a hash of the build context and the base image ID,
// so it is rebuilt only when one of them changes.
//
// The project folder is writable by the agent, so a Dockerfile in it is
// never built without the user: every new content hash is shown (as a diff
// to the last approved version) and needs a yes in the terminal. Approvals
// live in DataDir/project-images, which no sandbox mounts. During a session
// .sandbox/ is mounted read-only on top. The context is read into memory
// once: the bytes that were hashed and approved are the bytes that are built.
//
// A second, generated stage puts the OpenCode policy (/etc/opencode), the
// opencode binary, entrypoint and command of the base image back on top, so
// a project image does not loosen the rules of the base by accident. The
// stage runs with the shell and the files of the project image, so it does
// not hold against a Dockerfile that wants to get around it: there the yes
// of the user is the only protection.

const (
	// ProjectDir holds the sandbox files of a project.
	ProjectDir = ".sandbox"
	// projectConfigName is the settings file in ProjectDir (like
	// allowlist.txt not part of the build context).
	projectConfigName = "config"
	// ProjectImageRepo is the local repository of project images.
	ProjectImageRepo = "opencode-sandbox-project"
	// ProjectImageLabel marks a project image; its value is the project key.
	ProjectImageLabel = "ocbox-sandbox-project-image"
	// finalStageVersion changes the image tags when finalDockerfile changes.
	finalStageVersion = "1"
	maxContextBytes   = 64 << 20
	maxContextFiles   = 2000
)

// ContextFile is one file of the build context.
type ContextFile struct {
	Path string `json:"path"` // slash-separated, relative to ProjectDir
	Exec bool   `json:"exec"`
	Data []byte `json:"data"`
}

// ProjectContext is the build context of a project image.
type ProjectContext struct {
	Files []ContextFile // sorted by Path
	Hash  string        // sha256 of all files (paths, modes, contents)
}

// ProjectConfigPath is the project's .sandbox/config.
func ProjectConfigPath(root string) string {
	return filepath.Join(root, ProjectDir, projectConfigName)
}

// LoadProjectContext reads root/.sandbox (without config, allowlist.txt and draft/). nil when the
// project has no .sandbox/Dockerfile. Symlinks and special files are
// refused: they could pull files from outside the folder into the build.
func LoadProjectContext(root string) (*ProjectContext, error) {
	if err := checkProjectDir(root); err != nil {
		return nil, err
	}
	dir := filepath.Join(root, ProjectDir)
	if fi, err := os.Lstat(filepath.Join(dir, "Dockerfile")); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	} else if !fi.Mode().IsRegular() {
		return nil, note("Dockerfile must be a regular file").at(dir)
	}
	files, err := readTree(dir, func(rel string, isDir bool) bool {
		if isDir {
			return rel == draftDirName
		}
		return !inProjectContext(rel)
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ProjectDir, err)
	}
	return projectContextOf(files), nil
}

// inProjectContext: config and allowlist.txt are settings of ocbox, not part
// of the build.
func inProjectContext(path string) bool {
	return path != projectConfigName && path != projectRequestName
}

// readProjectSetting reads one of these two files, p: nil without the
// file. Like the build context next to it, it must be a regular file. A
// repository from elsewhere can bring a symlink there, and ocbox would
// read a file outside the project and show lines of it in the terminal.
// A folder of that name is no settings file: it belongs to the build
// context ("COPY config/ ...").
func readProjectSetting(p string) ([]byte, error) {
	data, err := readLimited(p, maxProjectSetting, false)
	switch {
	case errors.Is(err, errNotRegular):
		if fi, err := os.Lstat(p); err == nil && fi.IsDir() {
			return nil, nil
		}
		return nil, note("only regular files are allowed here (no symlinks)").at(p)
	case errors.Is(err, errTooLarge):
		return nil, tooLarge(p, moreThan(maxProjectSetting))
	case err != nil:
		return nil, nil // as without the file
	}
	return data, nil
}

// projectContextOf is the build context of the files of a .sandbox (sorted
// by path), nil without a Dockerfile.
func projectContextOf(files []ContextFile) *ProjectContext {
	pc := &ProjectContext{}
	for _, f := range files {
		if inProjectContext(f.Path) {
			pc.Files = append(pc.Files, f)
		}
	}
	if _, ok := fileByPath(pc.Files, "Dockerfile"); !ok {
		return nil
	}
	pc.Hash = contextHash(pc.Files)
	return pc
}

func contextHash(files []ContextFile) string {
	h := sha256.New()
	fmt.Fprintf(h, "ocbox-project-context-v1\n")
	for _, f := range files {
		fmt.Fprintf(h, "%s\x00%t\x00%d\x00", f.Path, f.Exec, len(f.Data))
		h.Write(f.Data)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Dockerfile is the content of the context's Dockerfile.
func (pc *ProjectContext) Dockerfile() []byte {
	for _, f := range pc.Files {
		if f.Path == "Dockerfile" {
			return f.Data
		}
	}
	return nil
}

// A parser directive is a comment in the first lines of a Dockerfile that
// the builder takes as an instruction to itself. "# syntax=<image>" has
// that image read the file in place of the builder, "# escape=" and
// "# check=" change how the builder reads it.
var directiveForm = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9]*)\s*=\s*(.+?)\s*$`)

// parserDirective reads a line the way BuildKit reads a parser directive
// (frontend/dockerfile/parser/directives.go): the comment mark at the very
// start of the line, a name, "=", a value. before is what stands in front
// of the name.
func parserDirective(line, comment string) (before, name, value string, ok bool) {
	rest, ok := strings.CutPrefix(line, comment)
	if !ok {
		return "", "", "", false
	}
	rest = strings.TrimLeftFunc(rest, unicode.IsSpace)
	m := directiveForm.FindStringSubmatch(rest)
	if m == nil {
		return "", "", "", false
	}
	switch strings.ToLower(m[1]) {
	case "syntax", "escape", "check":
		return line[:len(line)-len(rest)], m[1], m[2], true
	}
	return "", "", "", false
}

// dockerfileFrontend is the image a Dockerfile names to read it, "" for
// none: its parser directive "syntax". BuildKit looks for it after a byte
// order mark and a "#!" line, in comments with "#" or with "//" up to the
// first line that is no directive, and as the key "syntax" of a file that
// is a JSON object.
func dockerfileFrontend(data []byte) string {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if line, rest, _ := bytes.Cut(data, []byte("\n")); bytes.HasPrefix(line, []byte("#!")) {
		data = rest
	}
	for _, comment := range []string{"#", "//"} {
		seen := map[string]bool{}
		lines := bufio.NewScanner(bytes.NewReader(data))
		for lines.Scan() {
			_, name, value, ok := parserDirective(lines.Text(), comment)
			name = strings.ToLower(name)
			if !ok || seen[name] {
				break
			}
			if name == "syntax" {
				return value
			}
			seen[name] = true
		}
	}
	var object map[string]any
	if json.Unmarshal(data, &object) == nil {
		if value, ok := object["syntax"].(string); ok {
			return value
		}
	}
	return ""
}

var dockerInstr = regexp.MustCompile(`^\s*([A-Za-z]+)`)

// DockerfileIsEmpty reports whether a Dockerfile only has comments, ARG and
// FROM lines (like the untouched template of `ocbox project init`). Such a
// project uses the base image.
func DockerfileIsEmpty(data []byte) bool {
	cont := false
	for _, line := range strings.Split(string(data), "\n") {
		t := strings.TrimSpace(line)
		// comments and blank lines neither end nor start a continuation
		// (a "# note \\" line does not swallow the next instruction)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		wasCont := cont
		cont = strings.HasSuffix(t, "\\")
		if wasCont {
			continue
		}
		m := dockerInstr.FindStringSubmatch(t)
		if m == nil {
			return false
		}
		switch strings.ToUpper(m[1]) {
		case "ARG", "FROM":
		default:
			return false
		}
	}
	return true
}

// usesBase reports whether the Dockerfile builds on ${OCBOX_BASE}.
func usesBase(data []byte) bool {
	s := string(data)
	return strings.Contains(s, "${OCBOX_BASE}") || strings.Contains(s, "$OCBOX_BASE")
}

// ProjectImageTag is the tag of a project image: project key plus a hash of
// build context, base image ID and the generated final stage.
func ProjectImageTag(key, ctxHash, baseID string) string {
	sum := sha256.Sum256([]byte(ctxHash + "\x00" + baseID + "\x00" + finalStageVersion))
	return ProjectImageRepo + ":" + key + "-" + hex.EncodeToString(sum[:])[:12]
}

// finalDockerfile is the generated stage on top of the project's image.
func finalDockerfile(base, stage string) string {
	return `FROM ` + base + ` AS ocbox-base
FROM ` + stage + `
USER root
RUN rm -rf /etc/opencode && mkdir -p /home/dev && chown -R 1000:1000 /home/dev && chmod 1777 /home/dev
COPY --from=ocbox-base /etc/opencode /etc/opencode
COPY --from=ocbox-base /usr/local/bin/opencode /usr/local/bin/ocbox-entrypoint /usr/local/bin/
COPY --from=ocbox-base /usr/bin/tini /usr/bin/tini
COPY --from=ocbox-base /etc/gitconfig /etc/gitconfig
WORKDIR /home/dev
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/ocbox-entrypoint"]
CMD ["/usr/local/bin/opencode", "--standalone"]
`
}

// contextTar packs the files as a docker build context.
func contextTar(files []ContextFile) ([]byte, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	dirs := map[string]bool{}
	for _, f := range files {
		for d := path.Dir(f.Path); d != "." && !dirs[d]; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	var dl []string
	for d := range dirs {
		dl = append(dl, d)
	}
	sort.Strings(dl) // parents before children
	for _, d := range dl {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: d + "/", Mode: 0o755}); err != nil {
			return nil, err
		}
	}
	for _, f := range files {
		mode := int64(0o644)
		if f.Exec {
			mode = 0o755
		}
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: f.Path, Mode: mode, Size: int64(len(f.Data))}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(f.Data); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Approvals ---------------------------------------------------------------------

type projectApproval struct {
	Project  string        `json:"project"`
	Hash     string        `json:"hash"`
	Approved time.Time     `json:"approved"`
	Files    []ContextFile `json:"files"`
}

func approvalPath(dataDir, key string) string {
	return filepath.Join(dataDir, "project-images", key+".json")
}

func loadApproval(dataDir, key string) *projectApproval {
	data, err := os.ReadFile(approvalPath(dataDir, key))
	if err != nil {
		return nil
	}
	var ap projectApproval
	if json.Unmarshal(data, &ap) != nil {
		return nil
	}
	return &ap
}

func saveApproval(dataDir, key, project string, pc *ProjectContext, now time.Time) error {
	p := approvalPath(dataDir, key)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(projectApproval{Project: project, Hash: pc.Hash, Approved: now, Files: pc.Files})
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o600)
}

// DescribeChanges shows what changed in the build context since the last
// approved version (old nil = never approved: every file in full).
func DescribeChanges(old []ContextFile, cur []ContextFile) string {
	om := map[string]ContextFile{}
	for _, f := range old {
		om[f.Path] = f
	}
	var b strings.Builder
	var hidden []string  // files whose content the diff does not show in full
	var summary []string // one line per file, above the diff
	// header starts the part of one file, apart from the one before
	header := func(mark, path, what string) {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "%s %s (%s)\n", mark, visible(path), what)
		summary = append(summary, fmt.Sprintf("  %-8s %s", what, visible(path)))
	}
	seen := map[string]bool{}
	for _, f := range cur {
		seen[f.Path] = true
		o, had := om[f.Path]
		// the Dockerfile is always shown in full, also with a NUL byte
		// (visible prints it as \x00): it is what the build runs
		dockerfile := f.Path == "Dockerfile"
		switch {
		case !had:
			header("+++", f.Path, "new")
			if why := writeContent(&b, f.Data, "+ ", dockerfile); why != "" {
				hidden = append(hidden, visible(f.Path)+" ("+why+")")
			}
		case !bytes.Equal(o.Data, f.Data):
			header("***", f.Path, "changed")
			if (isText(o.Data) && isText(f.Data)) || dockerfile {
				diff := LineDiff(splitLines(o.Data), splitLines(f.Data), 2)
				if len(diff) == 1 && strings.HasPrefix(diff[0], tooLargeToDiff) {
					hidden = append(hidden, visible(f.Path)+" (too large to diff)")
					if dockerfile {
						b.WriteString(diff[0] + "\n")
						writeContent(&b, f.Data, "+ ", true)
						continue
					}
				}
				for _, l := range diff {
					b.WriteString(visible(l) + "\n")
				}
			} else {
				fmt.Fprintf(&b, "  (binary, %d -> %d bytes)\n", len(o.Data), len(f.Data))
				hidden = append(hidden, visible(f.Path)+" (binary)")
			}
		case o.Exec != f.Exec:
			header("***", f.Path, fmt.Sprintf("executable: %t", f.Exec))
		}
	}
	for _, o := range old {
		if !seen[o.Path] {
			header("---", o.Path, "removed")
		}
	}
	if len(hidden) > 0 {
		b.WriteString("\n!!! Not shown in full above – look at these files yourself before you answer:\n")
		for _, h := range hidden {
			b.WriteString("!!!   " + h + "\n")
		}
	}
	if len(summary) < 2 {
		return b.String()
	}
	// several files: first which ones, then their parts
	return fmt.Sprintf("Files (%d):\n%s\n\n%s", len(summary), strings.Join(summary, "\n"), b.String())
}

const maxShownLines = 200

// invisibleRune reports whether a reader does not see r, or sees something
// other than a character: control and format characters (direction
// overrides, zero-width joiners, soft hyphen, tag characters), private-use
// and unassigned code points, line and paragraph separators, spaces other
// than U+0020, variation selectors, fillers, and the replacement character
// that stands for invalid UTF-8.
func invisibleRune(r rune) bool {
	switch {
	case r == ' ':
		return false
	case r == 0xfffd, r == 0x2800:
		return true
	case !unicode.IsGraphic(r), unicode.Is(unicode.Zs, r):
		return true
	}
	return unicode.In(r, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
}

// visible makes text from the project safe to print in the terminal: what
// a reader would not see (invisibleRune: ESC, carriage return, backspace,
// direction overrides, zero-width characters, ...) is shown as \x1b, \u202e
// or \U000e0041 instead of being sent. With them a file could overwrite or
// hide lines of the very diff the user is asked to approve. Tabs stay.
func visible(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\t' || !invisibleRune(r):
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
	}
	return b.String()
}

// writeContent prints a new file. It returns why the content is not shown
// in full ("" = shown): binary, or longer than maxShownLines (all = no
// limit, binary data printed as text).
func writeContent(b *strings.Builder, data []byte, prefix string, all bool) string {
	if !isText(data) && !all {
		fmt.Fprintf(b, "  (binary, %d bytes)\n", len(data))
		return "binary"
	}
	lines := splitLines(data)
	for i, l := range lines {
		if i == maxShownLines && !all {
			fmt.Fprintf(b, "  ... %d more lines\n", len(lines)-i)
			return fmt.Sprintf("first %d of %d lines shown", maxShownLines, len(lines))
		}
		b.WriteString(prefix + visible(l) + "\n")
	}
	return ""
}

func isText(data []byte) bool {
	return !bytes.ContainsRune(data, 0)
}

func splitLines(data []byte) []string {
	s := strings.TrimSuffix(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

const tooLargeToDiff = "  (too large to diff"

// LineDiff is a small LCS line diff: changed lines with "- " / "+ ",
// ctx unchanged lines around them with "  ", gaps as "  ...".
func LineDiff(a, b []string, ctx int) []string {
	if len(a)*len(b) > 4_000_000 {
		return []string{fmt.Sprintf("%s: %d -> %d lines)", tooLargeToDiff, len(a), len(b))}
	}
	// lcs[i][j] = LCS length of a[i:], b[j:]
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	type op struct {
		kind byte // ' ', '-', '+'
		text string
	}
	var ops []op
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			ops = append(ops, op{' ', a[i]})
			i, j = i+1, j+1
		case j < len(b) && (i == len(a) || lcs[i][j+1] > lcs[i+1][j]):
			ops = append(ops, op{'+', b[j]})
			j++
		default:
			ops = append(ops, op{'-', a[i]})
			i++
		}
	}
	keep := make([]bool, len(ops))
	for k, o := range ops {
		if o.kind != ' ' {
			for m := max(0, k-ctx); m <= min(len(ops)-1, k+ctx); m++ {
				keep[m] = true
			}
		}
	}
	var out []string
	gap := false
	for k, o := range ops {
		if !keep[k] {
			gap = true
			continue
		}
		if gap {
			out = append(out, "  ...")
		}
		gap = false
		out = append(out, string(o.kind)+" "+o.text)
	}
	if gap && len(out) > 0 {
		out = append(out, "  ...")
	}
	return out
}

// App ------------------------------------------------------------------------------

// projectImage returns the name of the image for a session in root, checked
// like every image that ocbox starts (images.go): the project image
// (built if needed, after the user approved a new version) or base.
// force rebuilds without cache (`ocbox project build`).
func (a *App) projectImage(d *Docker, root, base string, force bool) (string, error) {
	pc, err := LoadProjectContext(root)
	if err != nil || pc == nil {
		return base, err
	}
	df := filepath.Join(root, ProjectDir, "Dockerfile")
	if DockerfileIsEmpty(pc.Dockerfile()) {
		a.caution(note("project Dockerfile has no build steps yet: using the base image").at(df, "base: "+base))
		return base, nil
	}
	if !usesBase(pc.Dockerfile()) {
		a.caution(note("project Dockerfile does not build on ${OCBOX_BASE}").at(df, "the image may lack what the sandbox needs"))
	}
	baseID, err := a.imageID(d, base)
	if err != nil {
		return "", err
	}
	key := HomeKey(root)
	tag := ProjectImageTag(key, pc.Hash, baseID)
	if id := localImageID(d, tag); id != "" && !force {
		if loadKnownImages(a.S.DataDir)[tag].ID == id {
			a.useImage(tag, id)
			return tag, nil
		}
		// no question: what is built below is what the user has approved
		a.tell(note("project image unknown to ocbox: building it again").at(tag))
	}
	if ap := loadApproval(a.S.DataDir, key); ap == nil || ap.Hash != pc.Hash {
		var old []ContextFile
		if ap != nil {
			old = ap.Files
		}
		// the hosts the project asks for (.sandbox/allowlist.txt) go into
		// the same question: one answer at the start instead of two
		hosts, raw, err := a.pendingProjectHosts(root, key)
		if err != nil {
			return "", err
		}
		ok, withHosts, err := a.confirmProjectImage(df, pc.Dockerfile(), DescribeChanges(old, pc.Files), hosts)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", note("nothing started: project image not approved")
		}
		if err := saveApproval(a.S.DataDir, key, root, pc, time.Now()); err != nil {
			return "", err
		}
		if len(hosts) > 0 {
			if err := a.answerProjectRequest(root, key, hosts, raw, withHosts); err != nil {
				return "", err
			}
		}
	}
	a.info("building project image %s", tag)
	stage := tag + "-stage"
	ctxTar, err := contextTar(pc.Files)
	if err != nil {
		return "", err
	}
	args := []string{"build", "--build-arg", "OCBOX_BASE=" + base, "-t", stage}
	if force {
		args = append(args, "--no-cache")
	}
	stageID, err := a.builtID(func(idArgs ...string) error {
		return d.RunInput(bytes.NewReader(ctxTar), append(append(args, idArgs...), "-")...)
	})
	if err != nil {
		return "", err
	}
	defer func() { _ = d.Quiet("rmi", stage) }()
	finalTar, err := contextTar([]ContextFile{{Path: "Dockerfile", Data: []byte(finalDockerfile(base, stage))}})
	if err != nil {
		return "", err
	}
	// quiet: only the output of the project's own build is of interest
	id, err := a.builtID(func(idArgs ...string) error {
		out, err := d.OutputInput(bytes.NewReader(finalTar), append(append([]string{"build",
			"--label", ProjectImageLabel + "=" + key, "-t", tag}, idArgs...), "-")...)
		return wrapErr(err, out)
	})
	if err != nil {
		return "", err
	}
	// a Dockerfile can only name what it builds on: BuildKit takes no ID of
	// a local image. So the names have to stand for the same images still.
	for name, want := range map[string]string{base: baseID, stage: stageID} {
		if localImageID(d, name) != want {
			return "", note("base image changed during the build: project image not used").at(name).do("start again")
		}
	}
	a.recordImage(tag, id, fromBuild)
	a.removeOldProjectImages(d, key, tag)
	return tag, nil
}

// buildNotes says, before a question that builds a project image, what the
// build does besides the instructions of its Dockerfile.
func (a *App) buildNotes(dockerfile []byte) {
	a.info("%s", buildNetworkNote)
	image := dockerfileFrontend(dockerfile)
	if image == "" {
		return
	}
	// the line looks like a comment, and the diff of a change shows it
	// only when it changed
	m := note("the Dockerfile names the image that reads it").at("# syntax=" + visible(image))
	if name, _, _ := strings.Cut(image, " "); !strings.Contains(name, "@sha256:") {
		m.do("name it with a digest (…@sha256:…): a tag can stand for another image at the next build")
	}
	a.tell(m)
}

// confirmProjectImage shows the changes and asks in the terminal. hosts are
// the hosts the project asks for and does not have yet: they are part of
// the same question ("i" builds the image without allowing them).
func (a *App) confirmProjectImage(df string, dockerfile []byte, changes string, hosts []string) (ok, withHosts bool, err error) {
	if !a.interactive() {
		return false, false, note("project image needs your approval: it is new or changed").at(df).do("run 'ocbox project build' in a terminal")
	}
	a.tell(note("project image is new or changed since you approved it").at(df))
	a.showChanges(changes)
	a.buildNotes(dockerfile)
	if len(hosts) == 0 {
		fmt.Fprint(a.Stderr, "Build this image? [y/N] ")
		line, _ := bufio.NewReader(a.stdin()).ReadString('\n')
		return isYes(strings.TrimSpace(line)), false, nil
	}
	a.tell(note("the project file asks for network access (%s)", counted(len(hosts), "host")).
		at("file: " + filepath.Join(filepath.Dir(df), projectRequestName)).at(hosts...))
	fmt.Fprint(a.Stderr, "Build this image and allow these hosts for this project? [y/N/i] (i = image only) ")
	line, _ := bufio.NewReader(a.stdin()).ReadString('\n')
	answer := strings.ToLower(strings.TrimSpace(line))
	if answer == "i" {
		return true, false, nil
	}
	return isYes(answer), true, nil
}

func (a *App) stdin() io.Reader {
	if a.Stdin != nil {
		return a.Stdin
	}
	return os.Stdin
}

// removeOldProjectImages drops the other tags of the project (best effort:
// an image a running session uses stays).
func (a *App) removeOldProjectImages(d *Docker, key, keep string) {
	out, err := d.Output(false, "image", "ls", "--filter", "label="+ProjectImageLabel+"="+key,
		"--format", "{{.Repository}}:{{.Tag}}")
	if err != nil {
		return
	}
	for _, img := range strings.Fields(out) {
		if img != keep && strings.HasPrefix(img, ProjectImageRepo+":") {
			_ = d.Quiet("rmi", img)
		}
	}
}

// ProjectMounts mounts .sandbox read-only when it lies inside the mounted
// directory, so the agent cannot change what the host builds next time,
// and .sandbox/draft writable on top, for the agent's drafts. Both are
// created if missing (the draft's .gitignore keeps them out of git).
func ProjectMounts(wd, root string) ([]string, error) {
	dir := filepath.Join(root, ProjectDir)
	if rel, err := filepath.Rel(wd, dir); err != nil || strings.HasPrefix(rel, "..") {
		return nil, nil
	}
	if err := ensureDraftDir(root); err != nil {
		return nil, err
	}
	draft := DraftDir(root)
	return []string{
		"-v", dir + ":" + ContainerPath(dir) + ":ro",
		"-v", draft + ":" + ContainerPath(draft),
	}, nil
}

// Project runs `ocbox project [init [variant] | apply]`.
func (a *App) Project(args []string) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	root := ProjectRoot(cwd, ExecGit)
	if len(args) == 0 {
		return a.projectStatus(root)
	}
	if args[0] == "apply" && len(args) == 1 {
		return a.ProjectApply(root)
	}
	if args[0] == "build" && len(args) == 1 {
		return a.projectBuild(root)
	}
	if args[0] != "init" || len(args) > 2 {
		return usageError("project", "unknown words: %s", strings.Join(args, " "))
	}
	variant := ""
	if len(args) == 2 {
		variant = args[1]
		if !validVariant(variant) {
			return unknownVariant(variant)
		}
	}
	return a.projectInit(root, variant)
}

// projectBuild rebuilds the image of the project (always, without cache).
func (a *App) projectBuild(root string) error {
	if pc, err := LoadProjectContext(root); err != nil {
		return err
	} else if pc == nil {
		return note("no Dockerfile of the project").at(filepath.Join(root, ProjectDir, "Dockerfile")).do("ocbox project init")
	}
	variant, err := PickVariant(a.S, root)
	if err != nil {
		return err
	}
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	base, err := a.baseImage(d, variant)
	if err != nil {
		return err
	}
	image, err := a.projectImage(d, root, base, true)
	if err != nil {
		return err
	}
	a.info("project image: %s", image)
	return nil
}

func (a *App) projectInit(root, variant string) error {
	dir := filepath.Join(root, ProjectDir)
	// the sandbox writes the project: nothing goes through a symlink it may
	// have left there, to a place outside
	if fi, err := os.Lstat(dir); err == nil && !fi.IsDir() {
		return note("must be a directory, not a symlink").at(dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	dockerfile := templates.ProjectDockerfile
	if variant == "browser" {
		dockerfile = templates.ProjectBrowserDockerfile
	}
	// without a variant the project runs with the default one
	tools := variant
	if tools == "" {
		tools = a.S.DefaultVariant
	}
	files := []struct {
		name string
		data []byte
	}{
		{"Dockerfile", dockerfile},
		{projectConfigName, bytes.ReplaceAll(templates.ProjectConfig, []byte("__VARIANT__"), []byte(variant))},
		{projectRequestName, bytes.ReplaceAll(templates.ProjectAllowlist, []byte("__REGISTRIES__\n"), []byte(RegistryBlock(tools)))},
	}
	for _, f := range files {
		p := filepath.Join(dir, f.name)
		// O_EXCL: also a symlink that leads nowhere exists
		w, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if os.IsExist(err) {
			a.info("exists, unchanged: %s", p)
			continue
		} else if err != nil {
			return err
		}
		_, err = w.Write(f.data)
		if err := errors.Join(err, w.Close()); err != nil {
			return err
		}
		a.info("created %s", p)
	}
	a.tell(note("templates are ready: add build steps to the Dockerfile").
		at("allowlist.txt asks for no host; the package registries are in it as comments").
		do("packages the project always needs: install them in the Dockerfile"))
	return nil
}

func (a *App) projectStatus(root string) error {
	line := func(k, v string) { fmt.Fprintf(a.Stdout, "%-16s%s\n", k, v) }
	line("project:", root)
	variant, err := PickVariant(a.S, root)
	if err != nil {
		return err
	}
	line("variant:", variant)
	key := HomeKey(root)
	allowed := ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, key))
	if len(allowed) == 0 {
		line("allowlist:", "none of its own (ocbox allow <host> in the project)")
	} else {
		line("allowlist:", strings.Join(allowed, " "))
	}
	if hosts, _, raw, err := ProjectRequest(root); err != nil {
		line("requested:", "error: "+err.Error())
	} else if raw != nil {
		if miss := missingHosts(hosts, allowed); len(miss) > 0 {
			line("requested:", strings.Join(miss, " ")+" (not allowed yet)")
		}
	}
	if draftWaiting(root) {
		line("draft:", "waiting in "+DraftDir(root)+" – review and apply with 'ocbox project apply'")
	}
	base := a.S.ImageMain(variant)
	pc, err := LoadProjectContext(root)
	switch {
	case err != nil:
		line("image:", "error: "+err.Error())
		return nil
	case pc == nil:
		line("image:", base+" (no "+filepath.Join(ProjectDir, "Dockerfile")+"; create one with 'ocbox project init')")
		return nil
	case DockerfileIsEmpty(pc.Dockerfile()):
		line("image:", base+" (Dockerfile has no build steps yet)")
		return nil
	}
	if ap := loadApproval(a.S.DataDir, key); ap != nil && ap.Hash == pc.Hash {
		line("approved:", "yes ("+ap.Approved.Local().Format("2006-01-02 15:04")+")")
	} else {
		line("approved:", "no – ocbox shows the changes and asks on the next start")
	}
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	baseID, err := d.Output(false, "image", "inspect", "-f", "{{.Id}}", base)
	if err != nil {
		line("image:", "base image "+base+" missing ("+a.imageAdvice(variant)+")")
		return nil
	}
	tag := ProjectImageTag(key, pc.Hash, strings.TrimSpace(baseID))
	if d.Exists("image", tag) {
		line("image:", tag+" (built)")
	} else {
		line("image:", tag+" (not built yet – built on the next start)")
	}
	return nil
}
