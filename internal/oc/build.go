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

// checkout is the repo checkout 'ocbox build' builds from, "" when this
// installation has none: OCBOX_REPO of the settings file, else the checkout
// the running ocbox lies in. Neither the current folder nor the environment
// names one, both can come from a project: what is built here becomes the
// proxy and the gateway that gets the key of the LLM server.
func (a *App) checkout() string {
	if a.S.Repo != "" {
		return a.S.Repo
	}
	return runningFromRepo()
}

// imageAdvice is how this installation gets its images, for the 'do:' line
// of a message: only commands that work here. variant names one sandbox image,
// "" stands for all of them.
func (a *App) imageAdvice(variant string) string {
	var ways []string
	if a.S.Registry != "" {
		ways = append(ways, strings.TrimSpace("ocbox pull "+variant))
	}
	if a.checkout() != "" {
		ways = append(ways, strings.TrimSpace("ocbox build "+variant))
	}
	if len(ways) == 0 {
		return "docker load -i <file with the images of this ocbox>"
	}
	return strings.Join(ways, " or ")
}

// Build builds proxy, fetcher, LLM gateway and the given variants from the repo.
func (a *App) Build(variants []string) error {
	repo := a.checkout()
	if repo == "" {
		return note("no checkout of the ocbox repo to build from").
			at("'ocbox build' is for work on that repo: install.sh or install.cmd in a checkout sets it up",
				"the images of ocbox without a checkout: "+a.imageAdvice("")).
			do("for the image of a project: ocbox project build")
	}
	// a relative path would name another folder in every project
	if !filepath.IsAbs(repo) || !fileExists(filepath.Join(repo, "image", "Dockerfile")) {
		return note("repo checkout not found at OCBOX_REPO").at(visible(repo)).
			do("set the full path of a checkout in %s", filepath.Join(a.S.ConfigDir, "settings"))
	}
	d, err := a.dockerCLI()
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
	a.info("building from %s", repo)
	build := func(image string, args ...string) error {
		id, err := a.builtID(func(idArgs ...string) error {
			return d.Run(slices.Concat([]string{"build"}, idArgs, args[:len(args)-1], []string{"-t", image, args[len(args)-1]})...)
		})
		if err != nil {
			return err
		}
		a.recordImage(image, id, fromBuild)
		return nil
	}
	if err := build(a.S.ImageProxy(), filepath.Join(repo, "proxy")); err != nil {
		return err
	}
	if err := build(a.S.ImageFetch(), filepath.Join(repo, "fetch")); err != nil {
		return err
	}
	// the URL of the LLM server is in the gateway image only: the sandbox
	// images name the gateway
	var llm []string
	for _, k := range GatewayConfKeys {
		if conf[k] != "" {
			llm = append(llm, "--build-arg", k+"="+conf[k])
		}
	}
	if err := build(a.S.ImageLLM(), append(llm, filepath.Join(repo, "llm"))...); err != nil {
		return err
	}
	for _, v := range variants {
		args := []string{"--target", v}
		for _, k := range BuildConfKeys {
			if conf[k] != "" && !slices.Contains(GatewayConfKeys, k) {
				args = append(args, "--build-arg", k+"="+conf[k])
			}
		}
		if err := build(a.S.ImageMain(v), append(args, filepath.Join(repo, "image"))...); err != nil {
			return err
		}
	}
	a.tell(note("images built").at("proxy, fetcher and LLM gateway use them from the next start on").do("ocbox restart, to use them now"))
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
