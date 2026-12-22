package oc

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// Images -----------------------------------------------------------------------

// findRepo locates the repo checkout (for `ocbox build`): OCBOX_REPO, then upwards
// from the executable and from the working directory.
func (a *App) findRepo() (string, error) {
	isRepo := func(d string) bool { return fileExists(filepath.Join(d, "image", "Dockerfile")) }
	if a.S.Repo != "" {
		if isRepo(a.S.Repo) {
			return a.S.Repo, nil
		}
		return "", fmt.Errorf("OCBOX_REPO=%s is not an opencode-sandbox checkout", a.S.Repo)
	}
	var starts []string
	if exe, err := os.Executable(); err == nil {
		if exe, err = filepath.EvalSymlinks(exe); err == nil {
			starts = append(starts, filepath.Dir(exe))
		}
	}
	if wd, err := os.Getwd(); err == nil {
		starts = append(starts, wd)
	}
	for _, s := range starts {
		for d := s; ; d = filepath.Dir(d) {
			if isRepo(d) {
				return d, nil
			}
			if filepath.Dir(d) == d {
				break
			}
		}
	}
	return "", note("repo checkout not found").do("set OCBOX_REPO or run 'ocbox build' inside the repo")
}

// Build builds proxy, fetcher, LLM gateway and the given variants from the repo, or
// with --project the image of the current project (always, without cache).
func (a *App) Build(variants []string) error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	if len(variants) > 0 && variants[0] == "--project" {
		if len(variants) > 1 {
			return usageError("build", "--project takes no other argument")
		}
		return a.buildProject(d)
	}
	repo, err := a.findRepo()
	if err != nil {
		return err
	}
	if len(variants) == 0 {
		variants = []string{a.S.DefaultVariant}
	}
	for _, v := range variants {
		if !validVariant(v) {
			return unknownVariant(v)
		}
	}
	conf, warns, err := LoadBuildConf(repo)
	if err != nil {
		return err
	}
	for _, w := range warns {
		a.caution(w.at("in " + filepath.Join(repo, "build.conf")))
	}
	if !fileExists(filepath.Join(repo, "build.conf")) && conf["LLM_BASE_URL"] == "" {
		a.caution(note("no build.conf: the image gets the example LLM URL and model").at(filepath.Join(repo, "build.conf")).
			do("copy build.conf.example to build.conf and fill it in"))
	}
	if err := checkModels(repo, conf); err != nil {
		return err
	}
	if err := checkProviderName(conf["LLM_PROVIDER_NAME"]); err != nil {
		return err
	}
	if err := checkBaseURL(conf["LLM_BASE_URL"]); err != nil {
		return err
	}
	for _, e := range teamAllowlistCovers(repo, conf["LLM_BASE_URL"]) {
		a.caution(note("an allowlist file of the proxy image names the LLM server").at("proxy/allowlist.d/" + e).do("remove the entry").why("warnings"))
	}
	if err := checkLLMAPI(conf["LLM_API"]); err != nil {
		return err
	}
	for _, k := range []string{"LLM_SERVER_TOOLS", "LLM_STRICT"} {
		if v := conf[k]; v != "" && v != "0" && v != "1" {
			return fmt.Errorf("build.conf: %s must be 0 or 1 (got %q)", k, visible(v))
		}
	}
	if v := conf["NETWORK_POOL"]; v != "" {
		if _, err := parseNetworkPool(v); err != nil {
			return fmt.Errorf("build.conf: NETWORK_POOL %s: %w", visible(v), err)
		}
	}
	if conf["LLM_SERVER_TOOLS"] == "1" && conf["LLM_STRICT"] == "1" {
		return note("build.conf: LLM_STRICT=1 has no effect with LLM_SERVER_TOOLS=1").
			at("LLM_SERVER_TOOLS=1 turns the check of requests off").do("set one of them")
	}
	// fetcher and LLM gateway need the corporate CA too
	certs, _ := filepath.Glob(filepath.Join(repo, "image", "certs", "*.crt"))
	for _, c := range certs {
		for _, dir := range []string{"fetch", "llm"} {
			dst := filepath.Join(repo, dir, "certs", filepath.Base(c))
			if !fileExists(dst) {
				if data, err := os.ReadFile(c); err == nil {
					_ = os.WriteFile(dst, data, 0o644)
				}
			}
		}
	}
	if err := d.Run("build", "-t", a.S.ImageProxy(), filepath.Join(repo, "proxy")); err != nil {
		return err
	}
	if err := d.Run("build", "-t", a.S.ImageFetch(), filepath.Join(repo, "fetch")); err != nil {
		return err
	}
	// the URL of the LLM server is in the gateway image only: the sandbox
	// images name the gateway
	llm := []string{"build"}
	for _, k := range GatewayConfKeys {
		if conf[k] != "" {
			llm = append(llm, "--build-arg", k+"="+conf[k])
		}
	}
	if err := d.Run(append(llm, "-t", a.S.ImageLLM(), filepath.Join(repo, "llm"))...); err != nil {
		return err
	}
	for _, v := range variants {
		args := []string{"build", "--target", v}
		for _, k := range BuildConfKeys {
			if conf[k] != "" && !slices.Contains(GatewayConfKeys, k) {
				args = append(args, "--build-arg", k+"="+conf[k])
			}
		}
		args = append(args, "-t", a.S.ImageMain(v), filepath.Join(repo, "image"))
		if err := d.Run(args...); err != nil {
			return err
		}
	}
	a.tell(note("images built").at("proxy, fetcher and LLM gateway use them from the next start on").do("ocbox restart, to use them now"))
	return nil
}

func (a *App) buildProject(d *Docker) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	root := ProjectRoot(cwd, ExecGit)
	if pc, err := LoadProjectContext(root); err != nil {
		return err
	} else if pc == nil {
		return note("no Dockerfile of the project").at(filepath.Join(root, ProjectDir, "Dockerfile")).do("ocbox project init")
	}
	variant, err := PickVariant(a.S, root)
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

// checkProviderName: the name is put into a JSON string by sed in the
// Dockerfile, so no quotes, backslashes, sed specials or control chars.
func checkProviderName(n string) error {
	if strings.ContainsAny(n, "\"\\#&") || strings.IndexFunc(n, unicode.IsControl) >= 0 {
		return fmt.Errorf("build.conf: LLM_PROVIDER_NAME must not contain \" \\ # & (got %q)", n)
	}
	return nil
}

// checkBaseURL: the URL of the LLM server becomes OCBOX_LLM_UPSTREAM of the
// gateway image, readable for everyone who has the image, and the gateway
// refuses to start with one it cannot use (llm/main.go). So the same rules
// apply here, before anything is built: an http(s) URL with a host, without
// user or password (the key belongs in the env file), query or fragment, and
// without quotes, backslashes or whitespace. Empty = the image's example
// URL. The messages do not repeat the URL: it may hold a password.
func checkBaseURL(u string) error {
	if u == "" {
		return nil
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return errors.New("build.conf: LLM_BASE_URL must start with http:// or https://")
	}
	if strings.ContainsAny(u, "\"\\#& ") || strings.IndexFunc(u, unicode.IsSpace) >= 0 || strings.IndexFunc(u, unicode.IsControl) >= 0 {
		return errors.New("build.conf: LLM_BASE_URL must not contain \" \\ # & or spaces")
	}
	p, err := url.Parse(u)
	switch {
	case err != nil || p.Hostname() == "":
		return errors.New("build.conf: LLM_BASE_URL names no host")
	case p.User != nil:
		return note("build.conf: LLM_BASE_URL must not contain a user or password").do("put the key of the server into the env file (OCBOX_LLM_API_KEY)")
	case p.RawQuery != "" || p.ForceQuery:
		return errors.New("build.conf: LLM_BASE_URL must not contain a query (?...)")
	}
	return nil
}

// checkLLMAPI: the API the LLM server speaks, it picks OpenCode's provider
// package (openai-compatible / anthropic-compatible). Empty = openai.
func checkLLMAPI(api string) error {
	switch api {
	case "", "openai", "anthropic":
		return nil
	}
	return fmt.Errorf("build.conf: LLM_API must be openai or anthropic (got %q)", api)
}

// checkModels validates image/opencode/models.jsonc (if any) and
// LLM_DEFAULT_MODEL, and fills in the first model as default.
func checkModels(repo string, conf map[string]string) error {
	def := conf["LLM_DEFAULT_MODEL"]
	data, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(ModelsFile)))
	if os.IsNotExist(err) {
		if def != "" && def != "coder" {
			return fmt.Errorf("build.conf: LLM_DEFAULT_MODEL=%s, but there is no %s (template: %s)", def, ModelsFile, ModelsExample)
		}
		return nil
	} else if err != nil {
		return err
	}
	keys, err := ModelKeys(data)
	if err != nil {
		return fmt.Errorf("%s: %w", ModelsFile, err)
	}
	if def == "" {
		conf["LLM_DEFAULT_MODEL"] = keys[0]
		return nil
	}
	for _, k := range keys {
		if k == def {
			return nil
		}
	}
	return fmt.Errorf("build.conf: LLM_DEFAULT_MODEL=%s is not a model in %s (%s)", def, ModelsFile, strings.Join(keys, ", "))
}
