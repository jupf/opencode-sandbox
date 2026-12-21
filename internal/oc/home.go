package oc

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Sandbox homes.
//
// Every project gets a home of its own (/home/dev in the container): the
// OpenCode database with the session transcripts, ~/.config/opencode
// (plugins, agents, commands), shell rc files and the package caches. A
// shared home would let one project read the transcripts of every other
// project, plant code that runs in all later sessions, and poison caches
// that are not re-verified on use (~/.m2, Gradle, ~/.nuget/packages).
//
// The project is the git top level of the working directory (else the
// directory itself), so sessions in subdirectories share one home.
// Linux: a directory DataDir/homes/<key> (bind mount, owned by the host
// user who runs the container). Windows: a docker volume ocbox-home-<key>
// (SQLite locking does not work on Docker Desktop bind mounts).

// HomeLabel marks a home volume; its value is the project directory.
const HomeLabel = "ocbox-sandbox-home"

// HomeKey names the home of a project: readable directory name plus a hash
// of the full path (case-folded where paths are, i.e. on Windows).
func HomeKey(project string) string {
	p := filepath.Clean(project)
	if pathsFoldCase {
		p = strings.ToLower(p)
	}
	sum := sha256.Sum256([]byte(p))
	// the key ends up in docker tags (project images), which must start
	// with a letter, digit or "_": no leading "." or "-" (~/.dotfiles)
	base := strings.TrimLeft(nameUnsafe.ReplaceAllString(filepath.Base(project), "-"), ".-")
	if len(base) > 30 {
		base = base[:30]
	}
	if base == "" {
		base = "project"
	}
	return base + "-" + hex.EncodeToString(sum[:])[:12]
}

// HomeEntry is one project home for `ocbox homes`.
type HomeEntry struct {
	Key     string
	Project string
	Missing bool // the project directory is gone
	Size    string
}

// Homes lists the project homes, or removes some (`ocbox homes rm <key|dir>...`).
func (a *App) Homes(args []string) error {
	if len(args) > 0 && args[0] != "rm" {
		return usageError("homes", "unknown word %q", args[0])
	}
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	homes, err := a.listHomes(d)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		sizes := a.homeSizes(d, homes)
		anyGone := false
		for _, h := range homes {
			gone := ""
			if h.Missing {
				gone = "  (project directory gone)"
				anyGone = true
			}
			fmt.Fprintf(a.Stdout, "%-45s %8s  %s%s\n", h.Key, sizes[h.Key], h.Project, gone)
		}
		if len(homes) == 0 {
			a.say("no project homes yet")
		}
		if anyGone {
			a.report(note("some project directories are gone").do("ocbox homes rm --gone"))
		}
		return nil
	}
	if len(args) == 1 {
		return usageError("homes", "ocbox homes rm needs a home or --gone")
	}
	if len(args) == 2 && args[1] == "--gone" {
		n := 0
		for _, h := range homes {
			if !h.Missing {
				continue
			}
			if err := a.removeHome(d, h); err != nil {
				return fmt.Errorf("%s: %w", h.Key, err)
			}
			a.info("removed home of %s", h.Project)
			n++
		}
		if n == 0 {
			a.info("no home of a project that is gone")
		}
		return nil
	}
	for _, want := range args[1:] {
		key := want
		if strings.ContainsAny(want, `/\`) || want == "." || want == ".." {
			key = homeKeyOfDir(want)
		}
		found := false
		for _, h := range homes {
			if h.Key == key {
				found = true
				if err := a.removeHome(d, h); err != nil {
					return fmt.Errorf("%s: %w", h.Key, err)
				}
				a.info("removed home of %s", h.Project)
			}
		}
		if !found {
			return note("no home %q", want).do("'ocbox homes' lists them")
		}
	}
	return nil
}

// homeKeyOfDir is the key of the home a session started in dir uses: the
// key of its git project (symlinks resolved, like Run does). A directory
// that is gone keeps its absolute path.
func homeKeyOfDir(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return HomeKey(dir)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return HomeKey(ProjectRoot(real, ExecGit))
	}
	return HomeKey(abs)
}

// dirHome: Linux homes are directories DataDir/homes/<key>, the project path
// is in DataDir/homes/<key>.project.
func dirHome(dataDir, project string) (string, error) {
	key := HomeKey(project)
	root := filepath.Join(dataDir, "homes")
	home := filepath.Join(root, key)
	// only the user: the home holds the sessions and whatever the tools in
	// the sandbox store (tokens, histories)
	if err := os.MkdirAll(home, 0o700); err != nil {
		return "", err
	}
	for _, d := range []string{root, home} {
		if err := os.Chmod(d, 0o700); err != nil {
			return "", err
		}
	}
	// The sandbox writes this directory. Create the folders one level at a
	// time and never through a symlink: with .config -> /some/host/path,
	// MkdirAll would create directories there.
	for _, sub := range []string{".config/opencode", ".local/share", ".local/state", ".cache"} {
		p := home
		for _, part := range strings.Split(sub, "/") {
			p = filepath.Join(p, part)
			fi, err := os.Lstat(p)
			switch {
			case os.IsNotExist(err):
				if err := os.Mkdir(p, 0o755); err != nil {
					return "", err
				}
			case err != nil:
				return "", err
			case !fi.IsDir():
				return "", note("sandbox home: directory replaced by something else (a symlink?)").at(p).
					do("remove it, or reset the home with 'ocbox homes rm %s'", key)
			}
		}
	}
	// the user's opencode.jsonc is mounted at .config/opencode/opencode.jsonc
	if err := homeMountPoint(home, key, filepath.Join(".config", "opencode", "opencode.jsonc")); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(root, key+".project"), []byte(project+"\n"), 0o644); err != nil {
		return "", err
	}
	return home, nil
}

// homeMountPoint checks the place in a home where a file is mounted. The
// sandbox writes the home: a symlink there (it can rename a folder and make
// a new one) would redirect the mount inside the container, e.g. over the
// managed config in /etc/opencode.
func homeMountPoint(home, key, rel string) error {
	p := filepath.Join(home, rel)
	if fi, err := os.Lstat(p); err == nil && !fi.Mode().IsRegular() {
		return note("sandbox home: %s is no regular file (a symlink?)", filepath.Base(rel)).at(p).
			do("remove it, or reset the home with 'ocbox homes rm %s'", key)
	}
	return nil
}

func listDirHomes(dataDir string) ([]HomeEntry, error) {
	files, err := filepath.Glob(filepath.Join(dataDir, "homes", "*.project"))
	if err != nil {
		return nil, err
	}
	var homes []HomeEntry
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		project := strings.TrimSpace(string(data))
		homes = append(homes, HomeEntry{Key: strings.TrimSuffix(filepath.Base(f), ".project"), Project: project, Missing: !fileExists(project)})
	}
	return homes, nil
}

func removeDirHome(dataDir, key string) error {
	root := filepath.Join(dataDir, "homes")
	if err := os.RemoveAll(filepath.Join(root, key)); err != nil {
		return err
	}
	// what ocbox knew about the OpenCode config in it (homeconfig.go)
	_ = os.Remove(homeConfigFile(dataDir, key))
	return os.Remove(filepath.Join(root, key+".project"))
}

// humanSize prints a byte count like du -h does.
func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGT"[exp])
}

// dirHomeSizes adds up the files of each home directory (symlinks are not
// followed: the sandbox writes these directories).
func dirHomeSizes(dataDir string, homes []HomeEntry) map[string]string {
	sizes := map[string]string{}
	for _, h := range homes {
		var n int64
		_ = filepath.WalkDir(filepath.Join(dataDir, "homes", h.Key), func(_ string, e os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() {
				n += fi.Size()
			}
			return nil
		})
		sizes[h.Key] = humanSize(n)
	}
	return sizes
}
