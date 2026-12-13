package oc

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// `ocbox setup` does the same on every platform, for the current user and
// without admin rights:
//  1. copies the running ocbox to installDir() (Linux: ~/.local/bin or
//     OCBOX_INSTALL_DIR, Windows: %LOCALAPPDATA%\Programs\opencode-sandbox)
//  2. makes it findable (setupPlatform: Windows adds the folder to the user
//     PATH and an Explorer context menu entry; Linux checks PATH)
//  3. remembers the repo checkout (OCBOX_REPO) when run from one, for `ocbox build`
//  4. creates the missing config files and (Linux) the bash/fish completion
//  5. pulls the images if a registry is set and ocbox does not come from a
//     checkout (there: `ocbox build`); --no-pull skips it
//  6. checks Docker and the approval dialog and says what is missing
//
// install.sh (Linux) and install.cmd (Windows) only get or build the binary and
// then run `ocbox setup`. Running it again with a newer ocbox updates it.
func (a *App) Setup(args []string) error {
	noPull := false
	for _, arg := range args {
		switch arg {
		case "--no-pull":
			noPull = true
		default:
			return fmt.Errorf("unknown option %q (ocbox setup [--no-pull])", arg)
		}
	}
	dir := installDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	dst := filepath.Join(dir, exeName)
	if err := installSelf(dst); err != nil {
		return fmt.Errorf("copying ocbox: %w", err)
	}
	a.info("installed %s (%s)", dst, Version)
	if err := a.setupPlatform(dir, dst); err != nil {
		return err
	}
	if err := a.createConfig(); err != nil {
		return err
	}
	a.installCompletions(completionFiles())
	repo := runningFromRepo()
	if repo != "" {
		if err := a.rememberRepo(repo); err != nil {
			return err
		}
	}
	if _, err := a.dockerCLI(); err != nil {
		a.info("warning: %v", err)
	} else if a.S.Registry != "" && repo == "" && !noPull {
		a.info("pulling the sandbox images (first time: a few GB) …")
		if err := a.Pull(""); err != nil {
			a.info("warning: pulling the images failed (%v) – maybe 'docker login <registry>' is needed; retry with: ocbox pull", err)
		}
	}
	for _, hint := range dialogHints() {
		a.info("%s", hint)
	}
	env := filepath.Join(a.S.ConfigDir, "env")
	steps := []string{"API key into       " + env}
	switch {
	case repo != "":
		// own build: nothing is in the image yet
		steps = append(steps,
			"LLM host:          ocbox allow -g <your-llm-host>[:port]   (-g = for all projects)",
			"images:            ocbox build   (build.conf in the repo, see build.conf.example)")
	case a.S.Registry == "":
		steps = append(steps, "images:            set OCBOX_REGISTRY in "+filepath.Join(a.S.ConfigDir, "settings")+", then: ocbox pull")
	case noPull:
		steps = append(steps, "images:            ocbox pull")
	}
	steps = append(steps, "check:             ocbox doctor", "start:             cd <project> && ocbox")
	fmt.Fprint(a.Stderr, "\nDone. Next steps:\n")
	for i, st := range steps {
		fmt.Fprintf(a.Stderr, "  %d. %s\n", i+1, st)
	}
	return nil
}

// Uninstall undoes setup: the platform part (Windows: context menu and PATH
// entry), then the installed binary where the system allows it. Config,
// data, images and project homes stay.
func (a *App) Uninstall() error {
	if err := a.uninstallPlatform(); err != nil {
		return err
	}
	a.removeCompletions(completionFiles())
	dst := filepath.Join(installDir(), exeName)
	olds, _ := filepath.Glob(dst + ".old-*")
	for _, o := range olds {
		_ = os.Remove(o)
	}
	if err := os.Remove(dst); err == nil {
		a.info("removed %s", dst)
	} else if !os.IsNotExist(err) {
		a.info("left to delete by hand: %s (%v)", dst, err)
	}
	a.info("left in place: config %s, data %s", a.S.ConfigDir, a.S.DataDir)
	a.info("containers, images and the project homes stay in Docker: 'ocbox homes' lists them, 'ocbox homes rm <name>' removes one; 'ocbox down', then remove the images in Docker")
	return nil
}

// runningFromRepo: the repo checkout the running ocbox was built in
// (<repo>/bin/ocbox), or "".
func runningFromRepo() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if e, err := filepath.EvalSymlinks(exe); err == nil {
		exe = e
	}
	repo := filepath.Dir(filepath.Dir(exe))
	if filepath.Base(filepath.Dir(exe)) == "bin" && fileExists(filepath.Join(repo, "image", "Dockerfile")) {
		return repo
	}
	return ""
}

// rememberRepo writes OCBOX_REPO into settings, so that `ocbox build` finds the
// checkout although the installed binary lives elsewhere. An OCBOX_REPO that
// points elsewhere (an older or moved checkout) is replaced: `ocbox build`
// would otherwise keep building from there.
func (a *App) rememberRepo(repo string) error {
	p := filepath.Join(a.S.ConfigDir, "settings")
	data, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		k, v, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "export "), "=")
		if !ok || strings.TrimSpace(k) != "OCBOX_REPO" {
			continue
		}
		if unquote(strings.TrimSpace(v)) == repo {
			return nil
		}
		lines[i] = "OCBOX_REPO=" + repo
		if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
			return err
		}
		a.info("updated the repo checkout for 'ocbox build': OCBOX_REPO=%s (was %s)", repo, unquote(strings.TrimSpace(v)))
		return nil
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := fmt.Fprintf(f, "\n# repo checkout for ocbox build\nOCBOX_REPO=%s\n", repo); err != nil {
		return err
	}
	a.info("noted the repo checkout for 'ocbox build': OCBOX_REPO=%s", repo)
	return nil
}

// installSelf copies the running ocbox to dst. Linux replaces a running
// program by rename. Windows cannot, but it can rename the running one: it
// moves aside and is deleted by the next setup.
func installSelf(dst string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if e, err := filepath.EvalSymlinks(exe); err == nil {
		exe = e
	}
	olds, _ := filepath.Glob(dst + ".old-*")
	for _, o := range olds {
		_ = os.Remove(o) // fails while that version still runs: next time
	}
	if samePath(exe, dst) {
		return nil
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		return err
	}
	tmp := dst + ".new"
	if err := os.WriteFile(tmp, data, 0o755); err != nil {
		return err
	}
	if fileExists(dst) && runtime.GOOS == "windows" {
		if err := os.Rename(dst, fmt.Sprintf("%s.old-%d", dst, time.Now().UnixNano())); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	return os.Rename(tmp, dst)
}
