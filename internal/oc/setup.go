package oc

import (
	"bufio"
	"errors"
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
	pulled := false
	if _, err := a.dockerCLI(); err != nil {
		a.info("warning: %v", err)
	} else if a.S.Registry != "" && repo == "" && !noPull {
		a.info("pulling the sandbox images (first time: a few GB) …")
		if err := a.Pull(""); err != nil {
			a.info("warning: pulling the images failed (%v) – maybe 'docker login <registry>' is needed; retry with: ocbox pull", err)
		} else {
			pulled = true
		}
	}
	for _, hint := range dialogHints() {
		a.info("%s", hint)
	}
	a.askLLMKey()
	// The check belongs behind the last step. Only when setup itself has just
	// pulled the images is nothing left: images that are merely there may be
	// older than this ocbox, and the steps below would follow a verdict
	// about them.
	checked := pulled && a.setupDoctor()
	env := filepath.Join(a.S.ConfigDir, "env")
	var steps []string
	keyMissing := a.llmKey() == "" || a.llmKey() == "changeme"
	if keyMissing {
		steps = append(steps, "API key into       "+env)
	}
	switch {
	case repo != "":
		// own build: nothing is in the image yet
		steps = append(steps, a.llmHostSteps(repo)...)
		steps = append(steps, modelsSteps(repo)...)
		steps = append(steps, certSteps(repo)...)
		steps = append(steps, "images:            ocbox build")
	case a.S.Registry == "":
		steps = append(steps, "images:            set OCBOX_REGISTRY in "+filepath.Join(a.S.ConfigDir, "settings")+", then: ocbox pull")
	case noPull:
		steps = append(steps, "images:            ocbox pull")
	}
	if !checked || keyMissing {
		steps = append(steps, "check:             ocbox doctor")
	}
	steps = append(steps, "start:             cd <project> && ocbox")
	fmt.Fprint(a.Stderr, "\nDone. Next steps:\n")
	for i, st := range steps {
		fmt.Fprintf(a.Stderr, "  %d. %s\n", i+1, st)
	}
	fmt.Fprint(a.Stderr, "\nAll commands: ocbox help   (one command: ocbox help <command>)\n")
	if hint := completionHint(); hint != "" {
		fmt.Fprint(a.Stderr, "\n"+hint)
	}
	return nil
}

// modelsSteps: an own build needs the models of the LLM server in
// models.jsonc; without the file the image only knows the example models.
func modelsSteps(repo string) []string {
	if fileExists(filepath.Join(repo, filepath.FromSlash(ModelsFile))) {
		return nil
	}
	return []string{"models:            copy " + filepath.Base(ModelsExample) + " to " + filepath.Base(ModelsFile) + " in " +
		filepath.Join(repo, filepath.FromSlash(filepath.Dir(ModelsFile))) + " and enter the models of your server"}
}

// certSteps: behind TLS inspection, or with servers whose certificates come
// from an internal CA, the images need those root certificates. ocbox cannot tell
// whether that is the case, so the step says when it applies.
func certSteps(repo string) []string {
	dir := filepath.Join(repo, "image", "certs")
	if certs, _ := filepath.Glob(filepath.Join(dir, "*.crt")); len(certs) > 0 {
		return nil
	}
	return []string{"certificates:      root certificates of your own (company CA: TLS inspection, internal servers such as the LLM server) go as *.crt (PEM) into " + dir}
}

// llmHostSteps are the steps of an own build that concern the LLM server:
// the host of LLM_BASE_URL in build.conf must be on the allowlist, in the
// user's global list or in the one the proxy image is built from. Without
// a URL in build.conf the host is not known yet, and both steps are left.
func (a *App) llmHostSteps(repo string) []string {
	conf, _, _ := LoadBuildConf(repo)
	host, err := NormalizeHost(conf["LLM_BASE_URL"])
	if conf["LLM_BASE_URL"] == "" || err != nil {
		return []string{
			"LLM server:        copy build.conf.example to build.conf in " + repo + " and set LLM_BASE_URL",
			"LLM host:          ocbox allow -g <your-llm-host>[:port]   (-g = for all projects)",
		}
	}
	entries := ReadAllowlist(UserAllowlist(a.S.ConfigDir))
	lists, _ := filepath.Glob(filepath.Join(repo, "proxy", "allowlist.d", "*.txt"))
	for _, l := range lists {
		entries = append(entries, ReadAllowlist(l)...)
	}
	for _, e := range entries {
		if allowlistCovers(e, host) {
			return nil
		}
	}
	return []string{"LLM host:          ocbox allow -g " + host + "   (the host of LLM_BASE_URL in build.conf is not on the allowlist)"}
}

// allowlistCovers reports whether the allowlist entry lets host through.
// host is a NormalizeHost result: with a port only an entry with that port
// counts, without one the name itself or a ".domain" entry above it.
func allowlistCovers(entry, host string) bool {
	entry = strings.ToLower(entry)
	if entry == host {
		return true
	}
	if strings.Contains(host, ":") || strings.Contains(entry, ":") || !strings.HasPrefix(entry, ".") {
		return false
	}
	return host == entry[1:] || strings.HasSuffix(host, entry)
}

// askLLMKey asks for the API key of the LLM server when the env file still
// holds the template value, and writes it there: the one step of the
// installation that needed an editor and a path. Only in a terminal; Enter
// skips it.
func (a *App) askLLMKey() {
	env := filepath.Join(a.S.ConfigDir, "env")
	if a.llmKey() != "changeme" || !a.interactive() {
		return
	}
	fmt.Fprintf(a.Stderr, "\nAPI key of your LLM server (hidden while you type; Enter = later, in %s): ", env)
	var key string
	if a.Stdin != nil {
		line, _ := bufio.NewReader(a.Stdin).ReadString('\n')
		key = strings.TrimSpace(line)
	} else {
		key = readSecret(os.Stdin)
		fmt.Fprintln(a.Stderr)
	}
	if key == "" {
		return
	}
	if strings.ContainsAny(key, " \t\r\n\"'") {
		a.info("that does not look like a key (spaces or quotes) – not saved, put it into %s", env)
		return
	}
	data, err := os.ReadFile(env)
	if err != nil {
		a.info("warning: %v", err)
		return
	}
	lines := strings.Split(string(data), "\n")
	for i, l := range lines {
		if k, _, ok := strings.Cut(strings.TrimSpace(l), "="); ok && strings.TrimSpace(strings.TrimPrefix(k, "export ")) == "OCBOX_LLM_API_KEY" {
			lines[i] = "OCBOX_LLM_API_KEY=" + key
		}
	}
	if err := os.WriteFile(env, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		a.info("warning: %v", err)
		return
	}
	a.info("saved the key in %s", env)
}

// setupDoctor runs `ocbox doctor` at the end of a setup that pulled the
// images, so that the installation ends with "all good" or with what is
// left to do. Reports whether it ran.
func (a *App) setupDoctor() bool {
	d, err := a.dockerCLI()
	if err != nil {
		return false
	}
	images := []string{a.S.ImageProxy(), a.S.ImageMain(a.S.DefaultVariant)}
	if a.S.Fetch {
		images = append(images, a.S.ImageFetch())
	}
	for _, img := range images {
		if !d.Exists("image", img) {
			return false
		}
	}
	fmt.Fprint(a.Stderr, "\nChecking the installation (ocbox doctor):\n")
	if err := a.Doctor(); err != nil {
		a.info("%v", err)
	}
	return true
}

// removeEverything is `ocbox uninstall --all`: it shows what the sandbox
// left on this machine, asks once and removes it – containers, networks,
// images, the homes of all projects, config and data. ok: it did.
func (a *App) removeEverything() (ok bool, err error) {
	d, err := a.dockerCLI()
	if err != nil {
		return false, err
	}
	if !a.interactive() {
		return false, errors.New("ocbox uninstall --all asks before it removes anything – run it in a terminal")
	}
	ids := func(args ...string) []string {
		out, _ := d.Output(false, args...)
		return strings.Fields(out)
	}
	if len(ids("ps", "-q", "--filter", "label=ocbox-sandbox-session=1")) > 0 {
		return false, errors.New("sessions are still running (ocbox status) – end them first")
	}
	containers := ids("ps", "-aq", "--filter", "label=ocbox-sandbox")
	networks := ids("network", "ls", "-q", "--filter", "label=ocbox-sandbox")
	var images, imageLines []string
	out, _ := d.Output(false, "image", "ls", "--format", "{{.Repository}}:{{.Tag}}\t{{.Size}}")
	for _, l := range strings.Split(out, "\n") {
		ref, size, _ := strings.Cut(strings.TrimSpace(l), "\t")
		repo := ref
		if i := strings.LastIndex(repo, ":"); i >= 0 {
			repo = repo[:i]
		}
		if i := strings.LastIndex(repo, "/"); i >= 0 {
			repo = repo[i+1:]
		}
		if strings.HasPrefix(repo, "opencode-sandbox") && !strings.HasSuffix(ref, ":<none>") {
			images = append(images, ref)
			imageLines = append(imageLines, fmt.Sprintf("%s  (%s)", ref, size))
		}
	}
	homes, _ := a.listHomes(d)
	sizes := a.homeSizes(d, homes)
	fmt.Fprint(a.Stderr, "ocbox: this removes everything the sandbox keeps on this computer:\n\n")
	fmt.Fprintf(a.Stderr, "  %d container(s) and %d network(s) (proxy, fetcher, leftovers)\n", len(containers), len(networks))
	fmt.Fprintf(a.Stderr, "  %d image(s)\n", len(images))
	for _, l := range imageLines {
		fmt.Fprintf(a.Stderr, "      %s\n", l)
	}
	fmt.Fprintf(a.Stderr, "  %d project home(s): OpenCode history and package caches\n", len(homes))
	for _, h := range homes {
		fmt.Fprintf(a.Stderr, "      %s  %s\n", visible(h.Project), sizes[h.Key])
	}
	fmt.Fprintf(a.Stderr, "  config  %s  (your API keys, allowlists, settings)\n", a.S.ConfigDir)
	fmt.Fprintf(a.Stderr, "  data    %s\n", a.S.DataDir)
	fmt.Fprint(a.Stderr, "\nYour projects themselves are not touched. This cannot be undone. Remove all of it? [y/N] ")
	line, _ := bufio.NewReader(a.stdin()).ReadString('\n')
	if !isYes(strings.TrimSpace(line)) {
		a.info("nothing removed")
		return false, nil
	}
	left := func(what string, err error) {
		if err != nil {
			a.info("left to remove by hand: %s (%v)", what, err)
		}
	}
	if len(containers) > 0 {
		left("containers", d.Quiet(append([]string{"rm", "-f"}, containers...)...))
	}
	if len(networks) > 0 {
		left("networks", d.Quiet(append([]string{"network", "rm"}, networks...)...))
	}
	for _, h := range homes {
		left("home of "+h.Project, a.removeHome(d, h))
	}
	if len(images) > 0 {
		left("images", d.Quiet(append([]string{"rmi", "-f"}, images...)...))
	}
	left(a.S.DataDir, os.RemoveAll(a.S.DataDir))
	left(a.S.ConfigDir, os.RemoveAll(a.S.ConfigDir))
	a.info("removed containers, networks, images, project homes, config and data")
	return true, nil
}

// Uninstall undoes setup: the platform part (Windows: context menu and PATH
// entry), then the installed binary where the system allows it. Config,
// data, images and project homes stay, unless --all removes them too.
func (a *App) Uninstall(args []string) error {
	all := false
	for _, arg := range args {
		if arg != "--all" {
			return fmt.Errorf("unknown option %q (ocbox uninstall [--all])", arg)
		}
		all = true
	}
	if all {
		if ok, err := a.removeEverything(); err != nil || !ok {
			return err
		}
	}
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
	if !all {
		a.info("left in place: config %s, data %s, and in Docker the containers, images and project homes", a.S.ConfigDir, a.S.DataDir)
		a.info("to remove those too, install ocbox again and run: ocbox uninstall --all")
	}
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
