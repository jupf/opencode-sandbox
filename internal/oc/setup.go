package oc

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	templates "github.com/jupf/opencode-sandbox/config"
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
			return usageError("setup", "unknown option %q", arg)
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
	a.installCompletions(completionFiles(a.checkout() != ""))
	repo := runningFromRepo()
	if repo != "" {
		if err := a.rememberRepo(repo); err != nil {
			return err
		}
	}
	pulled := false
	if _, err := a.dockerCLI(); err != nil {
		a.caution(messageOf(err))
	} else if a.S.Registry != "" && repo == "" && !noPull {
		a.info("pulling the sandbox images (first time: a few GB) …")
		if err := a.Pull(""); err != nil {
			a.caution(note("pulling the images failed").at(err.Error()).do("ocbox pull (maybe after 'docker login <registry>')"))
		} else {
			pulled = true
		}
	}
	for _, hint := range dialogHints() {
		a.tell(hint)
	}
	a.askLLMKey()
	a.askSearch()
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
		steps = append(steps, "images:            "+a.imageAdvice("")+
			"\n     or with a registry: OCBOX_REGISTRY in "+filepath.Join(a.S.ConfigDir, "settings")+", then ocbox pull")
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
// its URL goes into build.conf, from there into the image of the LLM
// gateway. The server needs no entry on the allowlist: the sandbox does not
// talk to it, the gateway does.
func (a *App) llmHostSteps(repo string) []string {
	conf, _, _ := LoadBuildConf(repo)
	if _, err := NormalizeHost(conf["LLM_BASE_URL"]); conf["LLM_BASE_URL"] == "" || err != nil {
		return []string{"LLM server:        copy build.conf.example to build.conf in " + repo + " and set LLM_BASE_URL"}
	}
	return nil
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
	key := a.readAnswer(true)
	if key == "" {
		return
	}
	if !plainValue(key) {
		a.tell(note("key not saved: it has spaces or quotes").do("put it into %s", env))
		return
	}
	if a.setEnvValues(map[string]string{"OCBOX_LLM_API_KEY": key}) {
		a.info("saved the key in %s", env)
	}
}

// askSearch offers the web search (research_search) while the env file has
// no search provider or no key: pick a provider, then type its key. Only in a terminal;
// Enter skips each question, and the search stays off.
func (a *App) askSearch() {
	env := filepath.Join(a.S.ConfigDir, "env")
	set := envValue(env, "OCBOX_SEARCH_PROVIDER") != "" && envValue(env, "OCBOX_SEARCH_API_KEY") != ""
	if set || !a.interactive() {
		return
	}
	var choices []string
	for i, p := range SearchProviders {
		choices = append(choices, fmt.Sprintf("%d %s", i+1, p))
	}
	fmt.Fprintf(a.Stderr, "\nWeb search for the agent (research_search), provider?\n  %s (Enter = none): ", strings.Join(choices, ", "))
	provider := ""
	answer := strings.ToLower(a.readAnswer(false))
	for i, p := range SearchProviders {
		if answer == p || answer == fmt.Sprint(i+1) {
			provider = p
		}
	}
	switch {
	case answer == "":
		return
	case provider == "":
		a.tell(note("unknown search provider: %s", visible(answer)).
			at("known: "+strings.Join(SearchProviders, ", ")).
			do("put OCBOX_SEARCH_PROVIDER and OCBOX_SEARCH_API_KEY into %s", env))
		return
	}
	fmt.Fprintf(a.Stderr, "API key of %s (hidden while you type; Enter = later, in %s): ", provider, env)
	key := a.readAnswer(true)
	if key == "" {
		return
	}
	if !plainValue(key) {
		a.tell(note("search key not saved: it has spaces or quotes").do("put it into %s", env))
		return
	}
	if a.setEnvValues(map[string]string{"OCBOX_SEARCH_PROVIDER": provider, "OCBOX_SEARCH_API_KEY": key}) {
		a.info("saved %s and its key in %s", provider, env)
	}
}

// readAnswer reads one line of the user's answer, hidden for a secret. It
// reads byte by byte, so that the next question still gets its own line.
func (a *App) readAnswer(secret bool) string {
	if a.Stdin == nil && secret {
		key := readSecret(os.Stdin)
		fmt.Fprintln(a.Stderr)
		return strings.TrimSpace(key)
	}
	r := a.Stdin
	if r == nil {
		r = os.Stdin
	}
	var line []byte
	b := make([]byte, 1)
	for {
		n, err := r.Read(b)
		if n == 1 {
			if b[0] == '\n' {
				break
			}
			line = append(line, b[0])
		}
		if err != nil {
			break
		}
	}
	return strings.TrimSpace(string(line))
}

// plainValue: a value the env file can hold as it is (KEY=value, no quotes).
func plainValue(v string) bool { return !strings.ContainsAny(v, " \t\r\n\"'") }

// envValue is the value of key in the env file ("" = not there or empty).
func envValue(env, key string) string {
	data, _ := os.ReadFile(env)
	for _, l := range strings.Split(string(data), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok && strings.TrimSpace(strings.TrimPrefix(k, "export ")) == key {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// setEnvValues writes values into the env file: over the line of each key,
// at the end for a key the file does not have yet.
func (a *App) setEnvValues(values map[string]string) bool {
	env := filepath.Join(a.S.ConfigDir, "env")
	data, err := os.ReadFile(env)
	if err != nil {
		a.caution(note("unreadable env file: the key is not saved").at(err.Error()))
		return false
	}
	lines := strings.Split(string(data), "\n")
	done := map[string]bool{}
	for i, l := range lines {
		k, _, ok := strings.Cut(strings.TrimSpace(l), "=")
		k = strings.TrimSpace(strings.TrimPrefix(k, "export "))
		if v, want := values[k]; ok && want {
			lines[i] = k + "=" + v
			done[k] = true
		}
	}
	text := strings.Join(lines, "\n")
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if !done[k] {
			if text != "" && !strings.HasSuffix(text, "\n") {
				text += "\n"
			}
			text += k + "=" + values[k] + "\n"
		}
	}
	if err := os.WriteFile(env, []byte(text), 0o600); err != nil {
		a.caution(note("env file not written: the key is not saved").at(err.Error()))
		return false
	}
	return true
}

// setupDoctor runs `ocbox doctor` at the end of a setup that pulled the
// images, so that the installation ends with "all good" or with what is
// left to do. Reports whether it ran.
func (a *App) setupDoctor() bool {
	d, err := a.dockerCLI()
	if err != nil {
		return false
	}
	for _, img := range append(a.infraImages(), a.S.ImageMain(a.S.DefaultVariant)) {
		if !d.Exists("image", img) {
			return false
		}
	}
	fmt.Fprint(a.Stderr, "\nChecking the installation (ocbox doctor):\n")
	if err := a.Doctor(); err != nil {
		a.caution(messageOf(err))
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
		return false, note("'ocbox uninstall --all' asks before it removes anything").do("run it in a terminal")
	}
	ids := func(args ...string) []string {
		out, _ := d.Output(false, args...)
		return strings.Fields(out)
	}
	if len(ids("ps", "-q", "--filter", "label=ocbox-sandbox-session=1")) > 0 {
		return false, note("sessions are still running").do("end them first ('ocbox status' lists them)")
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
	// what it is comes first in every line, the count behind it
	a.info("this removes everything the sandbox keeps on this computer")
	fmt.Fprintf(a.Stderr, "\n  containers (%d) and networks (%d): proxy, fetcher, LLM gateway, leftovers\n", len(containers), len(networks))
	fmt.Fprintf(a.Stderr, "  images (%d)\n", len(images))
	for _, l := range imageLines {
		fmt.Fprintf(a.Stderr, "      %s\n", l)
	}
	fmt.Fprintf(a.Stderr, "  project homes (%d): OpenCode history and package caches\n", len(homes))
	for _, h := range homes {
		fmt.Fprintf(a.Stderr, "      %s  %s\n", visible(h.Project), sizes[h.Key])
	}
	fmt.Fprintf(a.Stderr, "  config: %s  (your API keys, allowlists, settings)\n", a.S.ConfigDir)
	fmt.Fprintf(a.Stderr, "  data:   %s\n", a.S.DataDir)
	var stays []string
	for _, dir := range slices.Compact([]string{a.S.ConfigDir, a.S.DataDir}) {
		for _, name := range notOwn(dir, slices.Concat(configEntries, dataEntries)) {
			// one of the two folders can lie inside the other
			p := filepath.Join(dir, name)
			if !slices.ContainsFunc([]string{a.S.ConfigDir, a.S.DataDir}, func(d string) bool { return samePath(d, p) || hasPathPrefix(d, p) }) {
				stays = append(stays, p)
			}
		}
	}
	if len(stays) > 0 {
		slices.Sort(stays)
		fmt.Fprintf(a.Stderr, "\nNot from ocbox, stays (%d):\n", len(stays))
		for _, p := range stays[:min(len(stays), 10)] {
			fmt.Fprintf(a.Stderr, "      %s\n", visible(p))
		}
		if len(stays) > 10 {
			fmt.Fprintln(a.Stderr, "      ...")
		}
	}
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
	left(a.S.DataDir, removeOwn(a.S.DataDir, dataEntries))
	if a.S.AccountDataDir != "" {
		// the confirmed warnings are with the account, the rest of that
		// folder belongs to an ocbox without the variable
		left(a.seenDir(), removeOwn(a.S.AccountDataDir, []string{filepath.Base(a.seenDir())}))
	}
	left(a.S.ConfigDir, removeOwn(a.S.ConfigDir, configEntries))
	a.info("removed containers, networks, images, project homes, config and data")
	return true, nil
}

// Uninstall undoes setup: the platform part (Windows: context menu and PATH
// entry), then the installed binary where the system allows it. Proxy,
// fetcher and LLM gateway end too. Config, data, images and project homes
// stay, unless --all removes them.
func (a *App) Uninstall(args []string) error {
	all := false
	for _, arg := range args {
		if arg != "--all" {
			return usageError("uninstall", "unknown option %q", arg)
		}
		all = true
	}
	if all {
		if ok, err := a.removeEverything(); err != nil || !ok {
			return err
		}
	} else {
		a.removeInfra()
	}
	if err := a.uninstallPlatform(); err != nil {
		return err
	}
	a.removeCompletions(completionFiles(false))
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
		a.tell(note("config, data and what Docker holds are left in place").
			at("config: "+a.S.ConfigDir, "data: "+a.S.DataDir, "Docker: images, project homes").do("to remove those too, install ocbox again and run: ocbox uninstall --all"))
	}
	return nil
}

// removeInfra ends proxy, fetcher and LLM gateway, which would start again
// with Docker, and removes the copies of the keys they got (splitEnvFiles,
// the next start writes them again).
func (a *App) removeInfra() {
	byHand := "docker rm -f " + strings.Join(allInfra, " ")
	d, err := a.dockerCLI()
	if err != nil {
		a.caution(note("Docker does not answer: ocbox containers may still be there").at(err.Error()).do("when Docker runs: %s", byHand))
		return
	}
	if len(runningSessions(d)) > 0 {
		a.caution(note("a session is running: proxy, fetcher and LLM gateway stay").do("when it is over: %s", byHand))
		return
	}
	_ = d.Quiet(append([]string{"rm", "-f"}, allInfra...)...)
	a.info("removed proxy, fetcher and LLM gateway")
	for _, name := range []string{"sandbox.env", "fetch.env", "llm.env"} {
		p := filepath.Join(a.S.DataDir, "run", name)
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			a.info("left to remove by hand: %s (%v)", p, err)
		}
	}
}

// What ocbox keeps in its two folders. OCBOX_CONFIG_DIR and OCBOX_DATA_DIR
// can name a folder that holds other things too: --all removes only these.
var (
	configEntries = []string{"settings", "env", "opencode.jsonc", "allowlist.d", "forward"}
	dataEntries   = []string{"homes", "run", "git-dirs", "images.json", "project-allowlist", "project-images",
		"session-history", "update-check", "warnings-seen"}
)

// notOwn names what else is in one of the folders.
func notOwn(dir string, own []string) []string {
	var names []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !slices.Contains(own, e.Name()) {
			names = append(names, e.Name())
		}
	}
	return names
}

// removeOwn removes the entries of ocbox from one of the folders, and the
// folder itself when nothing else is in it.
func removeOwn(dir string, own []string) error {
	var errs []error
	for _, name := range own {
		errs = append(errs, os.RemoveAll(filepath.Join(dir, name)))
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	if len(notOwn(dir, own)) > 0 {
		return nil
	}
	if err := os.Remove(dir); !os.IsNotExist(err) {
		return err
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

// Config -------------------------------------------------------------------------

// createConfig creates the user config from the embedded templates (never
// overwrites). Part of `ocbox setup` on every platform.
func (a *App) createConfig() error {
	allow := filepath.Join(a.S.ConfigDir, "allowlist.d")
	if err := os.MkdirAll(allow, 0o755); err != nil {
		return err
	}
	files := []struct {
		name string
		data []byte
		mode os.FileMode
		note string
	}{
		{"opencode.jsonc", templates.OpenCodeConfig, 0o644, ""},
		{"env", templates.Env, 0o600, " (put API keys here)"},
		{"settings", templates.Settings, 0o644, ""},
		{filepath.Join("allowlist.d", "user.txt"), []byte("# personal allowlist additions (ocbox allow / ocbox disallow)\n"), 0o644, ""},
	}
	for _, f := range files {
		p := filepath.Join(a.S.ConfigDir, f.name)
		if fileExists(p) {
			continue
		}
		if err := os.WriteFile(p, f.data, f.mode); err != nil {
			return err
		}
		a.info("created %s%s", p, f.note)
	}
	return nil
}
