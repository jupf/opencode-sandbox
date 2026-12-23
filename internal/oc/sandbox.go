package oc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Network and container names of the shared sandbox infrastructure.
const (
	NetEgress = "ocbox-egress" // normal bridge network for proxy, LLM gateway and the fetcher's egress
	ProxyName = "ocbox-proxy"
	FetchName = "ocbox-fetch"
	LLMName   = "ocbox-llm"
	// The fetcher has no route out: its only network besides the session
	// networks is the internal NetFetch, where the egress container
	// (fetch/egress.py) resolves names for it and tunnels to public
	// addresses only.
	FetchEgressName = "ocbox-fetch-egress"
	FetchEgressAddr = FetchEgressName + ":8001"
	NetFetch        = "ocbox-fetch-net"
	ProxyURL        = "http://" + ProxyName + ":3128"
	NoProxy         = FetchName + "," + LLMName + ",localhost,127.0.0.1"
	// LLMURL is the base URL of the LLM gateway, as the managed config of
	// the sandbox images names it (image/opencode/managed.jsonc).
	LLMURL = "http://" + LLMName + ":8080/v1"
	// ProjectLabel holds the host directory of a session container (shown in
	// the research_fetch approval dialog).
	ProjectLabel = "ocbox-sandbox-project"
	// OpenCodeLabel is the label of the sandbox images that holds the
	// OpenCode version (image/Dockerfile), for `ocbox version`.
	OpenCodeLabel = "ocbox-opencode-version"
	// VersionLabel is the label of all images that holds the ocbox release
	// they belong to (set by CI), ReleaseTag the tag CI moves to the newest
	// release: together they tell an older ocbox that there is a newer one.
	VersionLabel = "ocbox-version"
	ReleaseTag   = "release"
	// ImageLabel on a session container is the name of its image: it runs by
	// its ID, which is all that docker shows.
	ImageLabel = "ocbox-image"
	// SessionNetLabel marks the internal network of one session; its value
	// is the name of the session container.
	SessionNetLabel = "ocbox-sandbox-session-net"
)

var windowsDriveRoot = regexp.MustCompile(`^/mnt/[a-z]$`)
var windowsDrivePath = regexp.MustCompile(`^/mnt/[a-z]/`)

// workdirRefused are directories that are never mounted themselves (their
// subdirectories are fine: /home/u/proj, /srv/x, /tmp/build).
var workdirRefused = []string{"/", "/home", "/root", "/mnt", "/tmp", "/var", "/opt", "/srv", "/media"}

// workdirRefusedTree are system directories that are never mounted, nor
// anything below them: /run and /var/run hold docker.sock (full control of
// the Docker engine = out of the sandbox), /proc, /sys and /dev the kernel's
// view, /mnt/wsl and /mnt/wslg the WSL plumbing, /var/lib/docker the
// engine's data.
var workdirRefusedTree = []string{"/run", "/var/run", "/proc", "/sys", "/dev", "/boot", "/etc", "/usr",
	"/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32",
	"/var/lib/docker", "/var/lib/containerd", "/mnt/wsl", "/mnt/wslg"}

// homeRefused are the folders in the home directory that are never mounted,
// nor anything below them, nor a folder that holds one (~/.local): keys,
// settings with keys, browser profiles, and the programs of the user (ocbox
// itself is in ~/.local/bin).
var homeRefused = []string{".ssh", ".config", ".gnupg", ".docker", ".kube", ".aws", ".azure",
	".password-store", ".local/share/keyrings", ".m2", ".mozilla", ".local/bin"}

// homeRefusedKind says for all of homeRefused what is in there.
const homeRefusedKind = "keys, settings or programs"

// CheckWorkdir refuses directories that must never be mounted into the
// sandbox. dir must be absolute and symlink-resolved; home is compared as
// given and symlink-resolved (a $HOME that is a symlink must not slip
// through). It returns a warning for slow Windows-filesystem paths in WSL.
func CheckWorkdir(dir, home string) (warning *Message, err error) {
	refuse := func() (*Message, error) {
		return nil, neverMounted(dir, "")
	}
	under := func(p, root string) bool { return p == root || strings.HasPrefix(p, root+"/") }
	for _, r := range workdirRefused {
		if dir == r {
			return refuse()
		}
	}
	for _, r := range workdirRefusedTree {
		if under(dir, r) {
			return nil, neverMounted(dir, "system folder")
		}
	}
	if windowsDriveRoot.MatchString(dir) {
		return refuse()
	}
	homes := []string{}
	if home != "" {
		homes = append(homes, home)
		if real, err := filepath.EvalSymlinks(home); err == nil && real != home {
			homes = append(homes, filepath.ToSlash(real))
		}
	}
	for _, h := range homes {
		h = strings.TrimRight(h, "/")
		if under(h, dir) { // the home itself, or a folder it is in
			return refuse()
		}
		for _, sub := range homeRefused {
			p := h + "/" + sub // Linux paths, also when checked from ocbox.exe
			if under(dir, p) || under(p, dir) {
				return nil, neverMounted(dir, homeRefusedKind)
			}
		}
	}
	if windowsDrivePath.MatchString(dir) {
		// a Windows drive in WSL: what ocbox.exe refuses there is refused
		// here too. "wsl" typed in a Windows console starts in the user
		// profile, so ocbox is easily started right there.
		if kind, refused := windowsRefused(wslDriveDirs(dir)); refused {
			return nil, neverMounted(dir, kind)
		}
		warning = note("project is on the Windows filesystem: slow, permission quirks").at(dir).do("prefer a folder inside WSL")
	}
	return warning, nil
}

// GitRunner runs git with args in dir and returns trimmed stdout.
type GitRunner func(dir string, args ...string) (string, error)

// ExecGit is the production GitRunner. It takes at most maxGitOutput of
// what git prints: how much that is, the config of a repository decides,
// and the sandbox can have written one. More is no answer to anything
// ocbox asks git, so the command then counts as failed (errTooLarge).
func ExecGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out := &limitedBuffer{max: maxGitOutput}
	cmd.Stdout = out
	err := cmd.Run()
	if out.full {
		return "", fmt.Errorf("git prints more than %s: %w", sizeWord(maxGitOutput), errTooLarge)
	}
	return strings.TrimSpace(out.buf.String()), err
}

// limitedBuffer keeps up to max bytes of what is written to it and refuses
// the write that goes beyond: the program that writes finds its output
// closed and ends. buf is not embedded: with its ReadFrom, a copy would
// not come through Write.
type limitedBuffer struct {
	buf  bytes.Buffer
	max  int
	full bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.max {
		b.full = true
		return 0, errTooLarge
	}
	return b.buf.Write(p)
}

// ProjectRoot returns the git top level of dir, or dir itself. Git's answer
// only counts if dir lies in it: a .git/config written in the sandbox could
// name another project as its work tree (core.worktree), and the session
// would get that project's home and allowlist.
func ProjectRoot(dir string, git GitRunner) string {
	if top, err := git(dir, "rev-parse", "--show-toplevel"); err == nil && top != "" {
		if top = filepath.Clean(top); samePath(top, dir) || hasPathPrefix(dir, top) {
			return top
		}
	}
	return dir
}

// GitProtectMounts returns docker args that mount the files the HOST executes
// later read-only: .git/hooks, .git/config (which could set core.hooksPath,
// core.fsmonitor, aliases, ...) and a core.hooksPath inside wd (husky). The
// latter for every repository: the one wd belongs to, also when wd is a
// linked worktree or a subdirectory, and those below wd (githooks.go).
//
// .git itself becomes a (writable) mount of its own: a mount point cannot be
// renamed, so the sandbox cannot move .git aside and put a new one with its
// own config and hooks in its place. The same goes for the directories
// between the project directory and a core.hooksPath directory.
//
// Symlinks are refused: docker follows a symlink in the source of a mount,
// so a .git/hooks that points to ~/.ssh would bring that directory into the
// session.
//
// A config can include further files (include.path, includeIf.*.path), and
// git reads them like the config itself. Those inside wd are mounted
// read-only too, whether a protected config, the user's own git config or
// the config of a repository above wd names them (gitinclude.go).
//
// nested: also protect the repositories below wd (FindGitDirs): those in
// subdirectories, the submodules in .git/modules and the .git files of
// submodule and worktree checkouts. The directories on the way to them
// become mount points too. Without it only wd's own .git counts.
func GitProtectMounts(wd string, git GitRunner, nested bool) ([]string, error) {
	return GitProtectMountsChecked(wd, git, nested, nil)
}

// GitProtectMountsChecked is GitProtectMounts with an extra check for each
// git directory before it is mounted (nil: none). See concurrentGitCheck.
func GitProtectMountsChecked(wd string, git GitRunner, nested bool, check func(gitDir string) error) ([]string, error) {
	return gitProtectMounts(wd, git, nested, check, FindGitDirs)
}

// mountList collects the mounts of one start: docker refuses two at one path.
type mountList struct {
	list  []protectMount
	index map[string]int
}

type protectMount struct {
	path string
	ro   bool
	pin  bool // only there so that the directory cannot be renamed
}

// add keeps the stricter of two mounts at one path: a directory can be on
// the way to one protected path and be a read-only hooks directory itself.
func (m *mountList) add(p string, ro, pin bool) {
	if i, ok := m.index[p]; ok {
		m.list[i].ro = m.list[i].ro || ro
		m.list[i].pin = m.list[i].pin && pin
		return
	}
	if m.index == nil {
		m.index = map[string]int{}
	}
	m.index[p] = len(m.list)
	m.list = append(m.list, protectMount{p, ro, pin})
}

// args are the mounts as docker args. A pin below a read-only directory is
// left out: nothing can be renamed there, and the pin would make its
// directory writable again.
func (m *mountList) args() []string {
	var args []string
	for _, e := range m.list {
		if e.pin && !e.ro && slices.ContainsFunc(m.list, func(o protectMount) bool { return o.ro && hasPathPrefix(e.path, o.path) }) {
			continue
		}
		opt := ""
		if e.ro {
			opt = ":ro"
		}
		args = append(args, "-v", e.path+":"+ContainerPath(e.path)+opt)
	}
	return args
}

// gitProtectMounts: find lists the git directories below wd (FindGitDirs, or
// the answer a start already has, see gitWalk).
func gitProtectMounts(wd string, git GitRunner, nested bool, check func(gitDir string) error, find func(string) (dirs, files []string)) ([]string, error) {
	var mounts mountList
	rw := func(p string) { mounts.add(p, false, false) }
	ro := func(p string) { mounts.add(p, true, false) }
	// pin makes the directories between wd and p mount points: the sandbox
	// could otherwise rename one of them (a mount moves along with its
	// directory) and put a directory with its own p in its place
	pin := func(p string) {
		for q := filepath.Dir(p); !samePath(q, wd) && hasPathPrefix(q, wd); q = filepath.Dir(q) {
			mounts.add(q, false, true)
		}
	}
	// files that a config includes (gitinclude.go)
	includes := &includeWalk{seen: map[string]bool{}}
	// the git directories protected so far, those of linked worktrees too
	var protected []string
	isProtected := func(p string) bool {
		return slices.ContainsFunc(protected, func(gd string) bool { return samePath(gd, p) })
	}
	// gitDir protects a git directory inside the mount
	gitDir := func(gd string) error {
		if check != nil {
			if err := check(gd); err != nil {
				return err
			}
		}
		if err := noSymlink(gd, true); err != nil {
			return err
		}
		hooks := filepath.Join(gd, "hooks")
		if _, err := os.Lstat(hooks); os.IsNotExist(err) {
			if err := os.Mkdir(hooks, 0o755); err != nil {
				return err
			}
		}
		if err := noSymlink(hooks, true); err != nil {
			return err
		}
		rw(gd)
		ro(hooks)
		worktrees, err := protectGitDirFiles(gd, check, rw, ro)
		if err != nil {
			return err
		}
		protected = append(append(protected, gd), worktrees...)
		pin(gd)
		return includes.protect(wd, gitDirConfigs(gd), git, ro, pin)
	}
	// gitFile protects a .git file (the checkout of a submodule or a linked
	// worktree): it names the git directory, so whoever writes it chooses
	// the config and hooks git on the host uses there. It is mounted
	// read-only. One that names a directory inside the mount which is not
	// protected stops the start: the sandbox may have written it, and could
	// write that directory.
	gitFile := func(f string) error {
		if err := noSymlink(f, false); err != nil {
			return err
		}
		target, ok, err := gitFileTarget(f)
		if err != nil {
			return err
		}
		if ok {
			// the directory this names on disk: a symlink outside the mount
			// may lead into it
			real, err := followPath(target, wd)
			if err != nil {
				return messageOf(err).at("named in: " + f)
			}
			if (samePath(real, wd) || hasPathPrefix(real, wd)) && !isProtected(real) {
				return note("a .git file points at a folder that ocbox does not protect").at("file: "+f, "points at: "+real).
					do("look at it, then repair it ('git submodule update --init') or remove it").why("warnings")
			}
		}
		ro(f)
		pin(f)
		return nil
	}
	hooks := &hooksWalk{wd: wd, git: git, ro: ro, pin: pin}

	// the user's own git config can include a file in the project too
	if err := includes.protect(wd, gitGlobalConfigs(), git, ro, pin); err != nil {
		return nil, err
	}
	dirs, files := ownGit(wd)
	if nested {
		dirs, files = find(wd)
		if len(dirs)+len(files) > maxGitDirs {
			return nil, note("too many git repositories to protect (%d)", len(dirs)+len(files)).at(wd).
				do("start ocbox in one of the projects (or OCBOX_GIT_SCAN=0: only %s is protected)", filepath.Join(wd, ".git"))
		}
	}
	for _, d := range dirs {
		if err := gitDir(d); err != nil {
			return nil, err
		}
	}
	// after the directories: a .git file may only point at one of them
	for _, f := range files {
		if err := gitFile(f); err != nil {
			return nil, err
		}
	}
	// The repository wd belongs to can have its git directory outside the
	// mount: ocbox started in a subdirectory, in a linked worktree or in the
	// checkout of a submodule. What its config includes and its hooks
	// directory may still lie in wd.
	if top, gd := workTree(wd, git); gd != "" {
		if !isProtected(gd) {
			configs := gitDirConfigs(gd)
			if cd, err := git(wd, "rev-parse", "--path-format=absolute", "--git-common-dir"); err == nil && cd != "" {
				configs = append(configs, gitDirConfigs(filepath.Clean(cd))...)
			}
			if err := includes.protect(wd, configs, git, ro, pin); err != nil {
				return nil, err
			}
		}
		if err := hooks.protect(gd, top); err != nil {
			return nil, err
		}
	}
	for _, d := range dirs {
		if err := hooks.protect(d, ""); err != nil {
			return nil, err
		}
	}
	for _, f := range files {
		if err := hooks.protect(f, filepath.Dir(f)); err != nil {
			return nil, err
		}
	}
	return mounts.args(), nil
}

// ownGit is wd's own .git: a directory (or a symlink, which gitDir refuses),
// or a .git file and, if it lies in wd, the git directory it names.
func ownGit(wd string) (dirs, files []string) {
	p := filepath.Join(wd, ".git")
	fi, err := os.Lstat(p)
	if err != nil {
		return nil, nil
	}
	if !fi.Mode().IsRegular() {
		return []string{p}, nil
	}
	// one that is too large: gitFile refuses the start
	if target, ok, _ := gitFileTarget(p); ok {
		real, err := followPath(target, wd) // on a symlink gitFile refuses the start
		if err == nil && hasPathPrefix(real, wd) && looksLikeGitDir(real) {
			dirs = []string{wd + real[len(wd):]}
		}
	}
	return dirs, []string{p}
}

// workTree returns the top of the working tree wd lies in, in the spelling
// of wd, and its git directory; both empty without git, outside a
// repository, and when a core.worktree names a folder that wd is not in.
func workTree(wd string, git GitRunner) (top, gd string) {
	top, err := git(wd, "rev-parse", "--show-toplevel")
	if err != nil || top == "" {
		return "", ""
	}
	top = filepath.Clean(top) // Git for Windows prints C:/x/y
	switch {
	case samePath(top, wd):
		top = wd
	case hasPathPrefix(wd, top):
		top = wd[:len(top)] // drive letter case on Windows
	default:
		return "", ""
	}
	if gd, err = git(wd, "rev-parse", "--absolute-git-dir"); err != nil || gd == "" {
		return "", ""
	}
	return top, filepath.Clean(gd)
}

// protectGitDirFiles protects the files besides hooks through which a git
// directory can make git on the host run something, and returns the git
// directories of its linked worktrees:
//
//   - config: git also works without one. It is created (empty) if missing:
//     the sandbox could write one with core.fsmonitor in it.
//   - commondir: git takes config and hooks from the directory named there
//     (linked worktrees use it). Written by the sandbox, it points git at a
//     directory with its own config (core.fsmonitor), past the read-only
//     mounts. A repository normally has none, so ocbox writes one that names
//     the git directory itself (".") and mounts it read-only. One that
//     names anything else stops the start: the sandbox may have written it.
//   - config.worktree: read when the config sets extensions.worktreeConfig.
//     It is created (empty) if missing and mounted read-only, also while the
//     config does not set it: a file the sandbox planted would take effect
//     the day the host turns the extension on (git sparse-checkout does that
//     by itself). See unusedWorktreeConfigs.
//   - worktrees/<name>: the git directories of linked worktrees (outside
//     the mount, e.g. ../proj-feature). Their commondir and config.worktree
//     work the same way for git in that worktree; the directories become
//     mount points so that none of them can be renamed and replaced. check
//     as for the git directory itself.
func protectGitDirFiles(gd string, check func(string) error, rw, ro func(string)) (worktrees []string, err error) {
	// file protects dir/name: creates it with content if missing, refuses
	// a symlink and mounts it read-only
	file := func(dir, name, content string) error {
		p := filepath.Join(dir, name)
		if _, err := os.Lstat(p); os.IsNotExist(err) {
			f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if err != nil {
				return err
			}
			_, err = f.WriteString(content)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		}
		if err := noSymlink(p, false); err != nil {
			return err
		}
		ro(p)
		return nil
	}
	// commondir must name want (a directory, symlink-free)
	commondir := func(dir, content, want string) error {
		if err := file(dir, "commondir", content); err != nil {
			return err
		}
		p := filepath.Join(dir, "commondir")
		data, err := readLimited(p, maxGitFile, false)
		large := errors.Is(err, errTooLarge)
		if err != nil && !large {
			return err
		}
		written := strings.TrimSpace(string(data))
		target := written
		if !filepath.IsAbs(target) {
			target = filepath.Join(dir, target)
		}
		// one that is too large names no folder at all
		if large || !samePath(filepath.Clean(target), filepath.Clean(want)) {
			const shown = 200
			if len(written) > shown {
				written = strings.ToValidUTF8(written[:shown], "") + " ..."
			}
			return note("a file points git at another folder (written by the sandbox?)").
				at("file: "+p, "points at: "+written).do("look at it and remove it").why("warnings")
		}
		return nil
	}
	if err := file(gd, "config", ""); err != nil {
		return nil, err
	}
	if err := commondir(gd, ".\n", gd); err != nil {
		return nil, err
	}
	if err := file(gd, "config.worktree", ""); err != nil {
		return nil, err
	}
	wt := filepath.Join(gd, "worktrees")
	if _, err := os.Lstat(wt); err != nil {
		return nil, nil
	}
	if err := noSymlink(wt, true); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(wt)
	if err != nil {
		return nil, err
	}
	rw(wt)
	for _, e := range entries {
		w := filepath.Join(wt, e.Name())
		if e.Type().IsRegular() {
			continue // not a worktree, git ignores it
		}
		if check != nil {
			if err := check(w); err != nil {
				return nil, err
			}
		}
		if err := noSymlink(w, true); err != nil {
			return nil, err
		}
		rw(w)
		if err := commondir(w, "../..\n", gd); err != nil {
			return nil, err
		}
		if err := file(w, "config.worktree", ""); err != nil {
			return nil, err
		}
		worktrees = append(worktrees, w)
	}
	return worktrees, nil
}

// unusedWorktreeConfigs returns the config.worktree files among the mount
// sources that have content although the config of their repository does
// not set extensions.worktreeConfig. Git ignores them today. Turned on
// later, the extension would make git on the host read what is in them,
// core.fsmonitor included, and the sandbox could have written them before
// they were protected.
func unusedWorktreeConfigs(sources []string) []string {
	var out []string
	for _, p := range sources {
		if filepath.Base(p) != "config.worktree" {
			continue
		}
		// one that is too large has content, whatever its start is
		data, err := readLimited(p, maxGitFile, false)
		if large := errors.Is(err, errTooLarge); (err != nil && !large) || (!large && strings.TrimSpace(string(data)) == "") {
			continue
		}
		gd := filepath.Dir(p)
		if wt := filepath.Dir(gd); filepath.Base(wt) == "worktrees" {
			gd = filepath.Dir(wt) // a linked worktree: the config is the main one
		}
		if cfg, err := readLimited(filepath.Join(gd, "config"), maxGitFile, false); err == nil &&
			strings.Contains(strings.ToLower(string(cfg)), "worktreeconfig") {
			continue
		}
		out = append(out, p)
	}
	return out
}

// gitFileTarget returns the git directory a .git file names ("gitdir:
// <path>", relative to the file's directory), as an absolute path. It reads
// the file as git does: only line breaks at the end are not part of the
// path, a space is. The path is not cleaned, see followPath. ok is false
// when the file does not have that form (git ignores it then). err: the
// file begins like one and is larger than ocbox reads. Git itself takes no
// .git file above one MiB, but not every program that reads repositories
// has such a limit, and ocbox cannot say where this one would lead them.
func gitFileTarget(f string) (target string, ok bool, err error) {
	data, err := readLimited(f, maxGitFile, false)
	large := errors.Is(err, errTooLarge)
	if err != nil && !large {
		return "", false, nil
	}
	rest, ok := strings.CutPrefix(string(data), "gitdir: ")
	if !ok {
		return "", false, nil
	}
	if large {
		return "", false, tooLarge(f, moreThan(maxGitFile))
	}
	target, _, _ = strings.Cut(strings.TrimRight(rest, "\r\n"), "\x00")
	if target == "" {
		return "", false, nil
	}
	target = filepath.FromSlash(target)
	if !filepath.IsAbs(target) {
		target = filepath.Dir(f) + string(filepath.Separator) + target
	}
	return target, true, nil
}

// noSymlink checks that p itself is a directory (or a regular file) and no
// symlink: a session must not start with a mount whose source the sandbox
// could have pointed elsewhere.
func noSymlink(p string, dir bool) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return note("symlink where ocbox mounts a protected path").at(p).do("remove it and check who created it").why("warnings")
	}
	if dir != fi.IsDir() || (!dir && !fi.Mode().IsRegular()) {
		what := "a regular file"
		if dir {
			what = "a directory"
		}
		return note("protected path has the wrong kind: it must be %s", what).at(p)
	}
	return nil
}

// samePath compares paths, case-insensitively where the file system is
// (Windows).
func samePath(a, b string) bool {
	if pathsFoldCase {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// hasPathPrefix reports whether p is below dir (not dir itself).
func hasPathPrefix(p, dir string) bool {
	dir = strings.TrimRight(dir, string(filepath.Separator))
	return len(p) > len(dir) && samePath(p[:len(dir)], dir) && os.IsPathSeparator(p[len(dir)])
}

// RunOptions describes one sandbox container.
type RunOptions struct {
	Name       string
	Network    string // the session's own internal network (SessionNetwork)
	Image      string // the ID (checkImages)
	ImageName  string // the name it has, for 'ocbox status'
	HostDir    string // project directory on the host
	HomeDir    string // persistent sandbox home: host dir or docker volume name
	UserConfig string // ~/.config/opencode-sandbox/opencode.jsonc
	EnvFile    string // optional
	// TokenFile: env file with the session's token for the LLM gateway
	// (optional). After EnvFile: a line there cannot replace the token.
	TokenFile string
	GitConfig string // optional ~/.gitconfig
	UserArgs  []string
	Memory    string
	CPUs      string
	Pids      string
	TmpSize   string
	Term      string
	ColorTerm string
	TTY       bool
	Protect   []string // from GitProtectMounts
	Extra     []string // OCBOX_DOCKER_ARGS
	Command   []string
}

// BuildRunArgs assembles the `docker run` arguments. Pure function: no I/O.
func BuildRunArgs(o RunOptions) []string {
	cdir := ContainerPath(o.HostDir)
	tty := "-i"
	if o.TTY {
		tty = "-it"
	}
	args := []string{
		"run", "--rm", tty, "--name", o.Name, "--hostname", "ocbox-sandbox",
		"--label", "ocbox-sandbox=session", "--label", "ocbox-sandbox-session=1",
		"--label", ProjectLabel + "=" + o.HostDir, "--label", ImageLabel + "=" + o.ImageName,
		"--network", o.Network,
	}
	args = append(args, o.UserArgs...)
	args = append(args,
		"--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--pids-limit", o.Pids, "--memory", o.Memory,
		// Docker would keep everything the session prints in a file of its
		// own, without a limit and until the container is gone
		"--log-driver", "none",
	)
	// --memory alone allows as much swap on top. Not with another --memory
	// from the user: Docker refuses one that is larger than --memory-swap.
	if !slices.ContainsFunc(o.Extra, func(x string) bool {
		name, _, _ := strings.Cut(x, "=")
		return name == "--memory" || name == "--memory-swap" || strings.HasPrefix(x, "-m")
	}) {
		args = append(args, "--memory-swap", o.Memory)
	}
	if o.CPUs != "" {
		args = append(args, "--cpus", o.CPUs)
	}
	args = append(args,
		"--read-only",
		"--tmpfs", "/tmp:exec,mode=1777,size="+o.TmpSize,
		"--tmpfs", "/var/tmp:mode=1777,size="+o.TmpSize,
		"-v", o.HomeDir+":/home/dev",
		"-v", o.UserConfig+":/home/dev/.config/opencode/opencode.jsonc:ro",
		"-v", o.HostDir+":"+cdir, "-w", cdir,
		"-e", "HTTP_PROXY="+ProxyURL, "-e", "HTTPS_PROXY="+ProxyURL, "-e", "NO_PROXY="+NoProxy,
		"-e", "http_proxy="+ProxyURL, "-e", "https_proxy="+ProxyURL, "-e", "no_proxy="+NoProxy,
		"-e", "TERM="+o.Term, "-e", "COLORTERM="+o.ColorTerm, "-e", "LANG=C.UTF-8",
	)
	if o.EnvFile != "" {
		args = append(args, "--env-file", o.EnvFile)
	}
	if o.TokenFile != "" {
		args = append(args, "--env-file", o.TokenFile)
	}
	if c := MountedDirConfig(cdir); c != "" {
		args = append(args, "-e", "OPENCODE_CONFIG_CONTENT="+c)
	}
	if o.GitConfig != "" {
		args = append(args, "-v", o.GitConfig+":/home/dev/.gitconfig:ro")
	}
	args = append(args, o.Protect...)
	args = append(args, o.Extra...)
	args = append(args, o.Image)
	return append(args, o.Command...)
}

// MountedDirConfig is an OpenCode config for the session (passed as
// OPENCODE_CONFIG_CONTENT, which OpenCode applies after the user and the
// project config): files anywhere under the mounted directory need no
// external_directory question. OpenCode counts as "external" everything
// outside the directory it was started in or moved to with /cd, so without
// this a move into one repo of a mounted workspace asks for every
// neighbouring repo. Everything else outside keeps what the user config
// says. A path with * or ? gets no rule: OpenCode reads them as wildcards
// and the rule would also free other directories.
func MountedDirConfig(cdir string) string {
	if strings.ContainsAny(cdir, "*?") {
		return ""
	}
	b, err := json.Marshal(map[string]any{"permissions": []map[string]string{
		{"action": "external_directory", "resource": strings.TrimSuffix(cdir, "/") + "/*", "effect": "allow"},
	}})
	if err != nil {
		return ""
	}
	return string(b)
}

// ContainerCommand picks what runs inside the container. Without a
// subcommand OpenCode gets --standalone (a private server per container
// instead of OpenCode's shared background service). OpenCode by its full
// path: a project image could put another "opencode" in front of it in
// PATH (ENV PATH survives the final stage), without the managed config.
func ContainerCommand(shell bool, args []string) []string {
	if shell {
		return append([]string{"bash"}, args...)
	}
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return append([]string{opencodeBin, "--standalone"}, args...)
	}
	return append([]string{opencodeBin}, args...)
}

// opencodeBin is where the images have OpenCode (image/Dockerfile, and the
// final stage of a project image copies it back there).
const opencodeBin = "/usr/local/bin/opencode"

var nameUnsafe = regexp.MustCompile(`[^A-Za-z0-9_.-]`)

// ContainerName: ocbox-<dir>-<pid>, docker-safe.
func ContainerName(dir string, pid int) string {
	base := nameUnsafe.ReplaceAllString(filepath.Base(dir), "-")
	if len(base) > 30 {
		base = base[:30]
	}
	return fmt.Sprintf("ocbox-%s-%d", base, pid)
}

// FetchEnvKeys are the env-file keys that only the research fetcher gets: the
// search API key must not be in the sandbox, or the agent could use the
// search API (most can also fetch arbitrary URLs) without any approval.
var FetchEnvKeys = []string{"OCBOX_SEARCH_API_KEY", "OCBOX_SEARCH_PROVIDER"}

// LLMEnvKeys are the env-file keys that only the LLM gateway gets: with the
// key of the LLM server in the sandbox, the agent could take it along. The
// sandbox gets a token instead that only the gateway accepts (llmSession).
var LLMEnvKeys = []string{"OCBOX_LLM_API_KEY"}

// SearchProviders are the values of OCBOX_SEARCH_PROVIDER the fetcher knows
// (SEARCH_URLS in fetch/providers.py). With another one it does not offer
// research_search.
var SearchProviders = []string{"tavily", "brave", "exa", "kagi"}

// SplitEnv splits a docker env file into the part for the sandbox and the
// part with fetchKeys (lines "KEY=value" or bare "KEY"). Comments and blank
// lines stay in the sandbox part. A fetch key is recognized also when
// written loosely ("export KEY = value", as in a shell file) and goes to the
// fetcher as KEY=value: whatever docker would read as another variable must
// not keep the key in the sandbox part.
func SplitEnv(content string, fetchKeys []string) (sandbox, fetch string) {
	var sb, fe strings.Builder
	// a byte order mark (Windows editors) would hide a key in the first line
	content = strings.TrimPrefix(content, "\ufeff")
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimRight(line, "\r") // edited with a Windows editor
		key, val, hasVal := strings.Cut(strings.TrimSpace(line), "=")
		key = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(key), "export "))
		isFetch := false
		for _, k := range fetchKeys {
			if key == k {
				isFetch = true
			}
		}
		if isFetch {
			if hasVal {
				fe.WriteString(key + "=" + strings.TrimSpace(val) + "\n")
			} else {
				fe.WriteString(key + "\n")
			}
		} else if line != "" {
			sb.WriteString(line + "\n")
		}
	}
	return sb.String(), fe.String()
}
