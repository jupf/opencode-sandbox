package oc

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

// ExecGit is the production GitRunner.
func ExecGit(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	return strings.TrimSpace(string(out)), err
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
// core.fsmonitor, aliases, ...) and a repo-internal core.hooksPath (husky).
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
// become mount points too.
func GitProtectMounts(wd string, git GitRunner, nested bool) ([]string, error) {
	return GitProtectMountsChecked(wd, git, nested, nil)
}

// GitProtectMountsChecked is GitProtectMounts with an extra check for each
// git directory before it is mounted (nil: none). See concurrentGitCheck.
func GitProtectMountsChecked(wd string, git GitRunner, nested bool, check func(gitDir string) error) ([]string, error) {
	return gitProtectMounts(wd, git, nested, check, FindGitDirs)
}

// gitProtectMounts: find lists the git directories below wd (FindGitDirs, or
// the answer a start already has, see gitWalk).
func gitProtectMounts(wd string, git GitRunner, nested bool, check func(gitDir string) error, find func(string) (dirs, files []string)) ([]string, error) {
	var args []string
	mounted := map[string]bool{} // docker refuses two mounts at one path
	mount := func(p, opt string) {
		if !mounted[p] {
			mounted[p] = true
			args = append(args, "-v", p+":"+ContainerPath(p)+opt)
		}
	}
	rw := func(p string) { mount(p, "") }
	ro := func(p string) { mount(p, ":ro") }
	// pin makes the directories between wd and p mount points: the sandbox
	// could otherwise rename one of them (a mount moves along with its
	// directory) and put a directory with its own p in its place
	pin := func(p string) {
		for q := filepath.Dir(p); !samePath(q, wd) && hasPathPrefix(q, wd); q = filepath.Dir(q) {
			rw(q)
		}
	}
	// files that a config includes (gitinclude.go)
	includes := &includeWalk{seen: map[string]bool{}}
	// gitDir protects a .git directory inside the mount
	gitDir := func(gd string) error {
		if mounted[gd] {
			return nil
		}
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
		config := filepath.Join(gd, "config")
		if _, err := os.Lstat(config); err == nil {
			if err := noSymlink(config, false); err != nil {
				return err
			}
			ro(config)
		}
		if err := protectGitDirFiles(gd, rw, ro); err != nil {
			return err
		}
		return includes.protect(wd, gitDirConfigs(gd), git, ro, pin)
	}
	isMounted := func(p string) bool {
		for m := range mounted {
			if samePath(m, p) {
				return true
			}
		}
		return false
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
		if target, ok := gitFileTarget(f); ok && (samePath(target, wd) || hasPathPrefix(target, wd)) && !isMounted(target) {
			return note("a .git file points at a folder that ocbox does not protect").at("file: "+f, "points at: "+target).
				do("look at it, then repair it ('git submodule update --init') or remove it").why("warnings")
		}
		ro(f)
		pin(f)
		return nil
	}
	// the other repositories below wd; called on every way out
	others := func() ([]string, error) {
		// the user's own git config can include a file in the project too
		if err := includes.protect(wd, gitGlobalConfigs(), git, ro, pin); err != nil {
			return nil, err
		}
		if !nested {
			return args, nil
		}
		dirs, files := find(wd)
		if len(dirs)+len(files) > maxGitDirs {
			return nil, note("too many git repositories to protect (%d)", len(dirs)+len(files)).at(wd).
				do("start ocbox in one of the projects (or OCBOX_GIT_SCAN=0: only %s is protected)", filepath.Join(wd, ".git"))
		}
		for _, d := range dirs {
			if err := gitDir(d); err != nil {
				return nil, err
			}
			pin(d)
		}
		// after the directories: a .git file may only point at one of them
		for _, f := range files {
			if err := gitFile(f); err != nil {
				return nil, err
			}
		}
		return args, nil
	}
	top, err := git(wd, "rev-parse", "--show-toplevel")
	if err != nil || top == "" {
		// no git on the host (or a broken repo): protect a .git directory
		// in the mounted directory anyway – a git installed later would run
		// hooks planted now
		gd := filepath.Join(wd, ".git")
		if fi, err := os.Lstat(gd); err == nil && (fi.IsDir() || fi.Mode()&os.ModeSymlink != 0) {
			if err := gitDir(gd); err != nil {
				return nil, err
			}
		}
		return others()
	}
	top = filepath.Clean(top) // Git for Windows prints C:/x/y
	gd, err := git(wd, "rev-parse", "--absolute-git-dir")
	if err != nil || !samePath(filepath.Clean(gd), filepath.Join(top, ".git")) {
		// the checkout of a linked worktree or a submodule: its git
		// directory is elsewhere. What that config includes may still lie
		// in the mounted directory.
		if err == nil && gd != "" {
			configs := gitDirConfigs(filepath.Clean(gd))
			if cd, err := git(wd, "rev-parse", "--path-format=absolute", "--git-common-dir"); err == nil && cd != "" {
				configs = append(configs, gitDirConfigs(filepath.Clean(cd))...)
			}
			if err := includes.protect(wd, configs, git, ro, pin); err != nil {
				return nil, err
			}
		}
		return others()
	}
	// use the spelling of wd (drive letter case on Windows)
	if samePath(top, wd) {
		top = wd
	} else if hasPathPrefix(wd, top) {
		top = wd[:len(top)]
	} else {
		return others()
	}
	gd = filepath.Join(top, ".git")
	if fi, err := os.Stat(gd); err != nil || !fi.IsDir() {
		return others()
	}
	// only relevant if the git dir is inside the mount; one outside (ocbox
	// started in a subdirectory) may still include a file in the mount
	if hasPathPrefix(gd, wd) {
		if err := gitDir(gd); err != nil {
			return nil, err
		}
	} else if err := includes.protect(wd, gitDirConfigs(gd), git, ro, pin); err != nil {
		return nil, err
	}
	if hp, err := git(top, "config", "--get", "core.hooksPath"); err == nil && hp != "" {
		hp = filepath.Clean(hp)
		if !filepath.IsAbs(hp) {
			hp = filepath.Join(top, hp)
		}
		if fi, err := os.Stat(hp); err == nil && fi.IsDir() && hasPathPrefix(hp, wd) {
			// no part of the path below the mount may be a symlink
			for p := hp; hasPathPrefix(p, wd); p = filepath.Dir(p) {
				if err := noSymlink(p, true); err != nil {
					return nil, fmt.Errorf("core.hooksPath: %w", err)
				}
			}
			// every directory between the project and the hooks as a mount
			// point, so that none of them can be renamed (.husky/_ ->
			// .husky) and replaced
			if !mounted[hp] {
				for p := filepath.Dir(hp); hasPathPrefix(p, wd); p = filepath.Dir(p) {
					rw(p)
				}
			}
			ro(hp)
		}
	}
	return others()
}

// protectGitDirFiles protects the files besides config and hooks through
// which a git directory can make git on the host run something:
//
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
//     mount points so that none of them can be renamed and replaced.
func protectGitDirFiles(gd string, rw, ro func(string)) error {
	// file protects gd/name: refuses a symlink, creates it with content if
	// missing (create=false: leaves it missing) and mounts it read-only
	file := func(dir, name, content string, create bool) error {
		p := filepath.Join(dir, name)
		if _, err := os.Lstat(p); os.IsNotExist(err) {
			if !create {
				return nil
			}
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
	commondir := func(dir, want string) error {
		p := filepath.Join(dir, "commondir")
		data, err := os.ReadFile(p)
		if err != nil {
			return nil // missing: file() creates it
		}
		target := strings.TrimSpace(string(data))
		if !filepath.IsAbs(target) {
			target = filepath.Join(dir, target)
		}
		if !samePath(filepath.Clean(target), filepath.Clean(want)) {
			return note("a file points git at another folder (written by the sandbox?)").
				at("file: "+p, "points at: "+strings.TrimSpace(string(data))).do("look at it and remove it").why("warnings")
		}
		return nil
	}
	if err := commondir(gd, gd); err != nil {
		return err
	}
	if err := file(gd, "commondir", ".\n", true); err != nil {
		return err
	}
	if err := file(gd, "config.worktree", "", true); err != nil {
		return err
	}
	wt := filepath.Join(gd, "worktrees")
	if _, err := os.Lstat(wt); err != nil {
		return nil
	}
	if err := noSymlink(wt, true); err != nil {
		return err
	}
	entries, err := os.ReadDir(wt)
	if err != nil {
		return err
	}
	rw(wt)
	for _, e := range entries {
		w := filepath.Join(wt, e.Name())
		if e.Type().IsRegular() {
			continue // not a worktree, git ignores it
		}
		if err := noSymlink(w, true); err != nil {
			return err
		}
		rw(w)
		if err := commondir(w, gd); err != nil {
			return err
		}
		if err := file(w, "commondir", "../..\n", true); err != nil {
			return err
		}
		if err := file(w, "config.worktree", "", true); err != nil {
			return err
		}
	}
	return nil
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
		data, err := os.ReadFile(p)
		if err != nil || strings.TrimSpace(string(data)) == "" {
			continue
		}
		gd := filepath.Dir(p)
		if wt := filepath.Dir(gd); filepath.Base(wt) == "worktrees" {
			gd = filepath.Dir(wt) // a linked worktree: the config is the main one
		}
		if cfg, err := os.ReadFile(filepath.Join(gd, "config")); err == nil &&
			strings.Contains(strings.ToLower(string(cfg)), "worktreeconfig") {
			continue
		}
		out = append(out, p)
	}
	return out
}

// gitFileTarget returns the git directory a .git file names ("gitdir:
// <path>", relative to the file's directory), as an absolute, cleaned path.
// ok is false when the file does not have that form (git ignores it then).
func gitFileTarget(f string) (target string, ok bool) {
	data, err := os.ReadFile(f)
	if err != nil {
		return "", false
	}
	rest, ok := strings.CutPrefix(string(data), "gitdir:")
	if !ok {
		return "", false
	}
	target = strings.TrimSpace(rest)
	if target == "" {
		return "", false
	}
	target = filepath.FromSlash(target)
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(f), target)
	}
	return filepath.Clean(target), true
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
	Image      string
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
		"--label", ProjectLabel + "=" + o.HostDir,
		"--network", o.Network,
	}
	args = append(args, o.UserArgs...)
	args = append(args,
		"--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--pids-limit", o.Pids, "--memory", o.Memory,
	)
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
// (SEARCH_URLS in fetch/server.py). With another one it does not offer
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
