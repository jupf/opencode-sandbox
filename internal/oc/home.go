package oc

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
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
// user who runs the container). Windows: a docker volume oc-home-<key>
// (SQLite locking does not work on Docker Desktop bind mounts).

// HomeLabel marks a home volume; its value is the project directory.
const HomeLabel = "oc-sandbox-home"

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

// HomeEntry is one project home for `oc homes`.
type HomeEntry struct {
	Key     string
	Project string
	Missing bool // the project directory is gone
}

// Homes lists the project homes, or removes some (`oc homes rm <key|dir>...`).
func (a *App) Homes(args []string) error {
	if len(args) > 0 && args[0] != "rm" {
		return errors.New("usage: oc homes [rm <name|project dir>...]")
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
		for _, h := range homes {
			gone := ""
			if h.Missing {
				gone = "  (project directory gone)"
			}
			fmt.Fprintf(a.Stdout, "%-45s %s%s\n", h.Key, h.Project, gone)
		}
		if len(homes) == 0 {
			a.info("no project homes yet")
		}
		return nil
	}
	if len(args) == 1 {
		return errors.New("usage: oc homes rm <name|project dir>...")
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
			return fmt.Errorf("no home %q (see oc homes)", want)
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
	if err := os.MkdirAll(home, 0o755); err != nil {
		return "", err
	}
	// The sandbox writes this directory. Create the folders one level at a
	// time and never through a symlink: with .config -> /some/host/path,
	// MkdirAll would create directories there.
	for _, sub := range []string{".config/opencode", ".local/share", ".cache"} {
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
				return "", fmt.Errorf("%s in the sandbox home is not a directory (a symlink?) – remove it, or reset the home with 'oc homes rm %s'", p, key)
			}
		}
	}
	// the user's opencode.jsonc is mounted at .config/opencode/opencode.jsonc.
	// A symlink there (the sandbox can rename .config/opencode and make a new
	// one) would redirect that mount inside the container, e.g. over the
	// managed config in /etc/opencode.
	uc := filepath.Join(home, ".config", "opencode", "opencode.jsonc")
	if fi, err := os.Lstat(uc); err == nil && !fi.Mode().IsRegular() {
		return "", fmt.Errorf("%s in the sandbox home is not a regular file (a symlink?) – remove it, or reset the home with 'oc homes rm %s'", uc, key)
	}
	if err := os.WriteFile(filepath.Join(root, key+".project"), []byte(project+"\n"), 0o644); err != nil {
		return "", err
	}
	return home, nil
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
	return os.Remove(filepath.Join(root, key+".project"))
}
