package oc

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestUpstreamHost(t *testing.T) {
	for u, want := range map[string]string{
		"https://LLM.example.internal/v1":      "llm.example.internal",
		"https://llm.example.internal:443/v1":  "llm.example.internal",
		"http://llm.example.internal:80":       "llm.example.internal",
		"https://llm.example.internal:8443/v1": "llm.example.internal:8443",
		"http://10.0.0.5:4000/v1":              "10.0.0.5:4000",
		"http://host.docker.internal:11434/v1": "host.docker.internal:11434",
		"":                                     "",
		"https:///v1":                          "",
	} {
		if got := upstreamHost(u); got != want {
			t.Errorf("upstreamHost(%q) = %q, want %q", u, got, want)
		}
	}
}

func TestCoversHost(t *testing.T) {
	for _, c := range []struct {
		entry, host string
		want        bool
	}{
		{"llm.example.internal", "llm.example.internal", true},
		{".example.internal", "llm.example.internal", true},
		{"example.internal", "llm.example.internal", false},
		{"llm.example.internal", "llm.example.internal:4000", false},
		{"llm.example.internal:4000", "llm.example.internal:4000", true},
		{".example.internal", "llm.example.internal:4000", false},
		{"other.example.internal", "llm.example.internal", false},
		{"10.0.0.5:4000", "10.0.0.5:4000", true},
		{"10.0.0.0/24:4000", "10.0.0.5:4000", true},
		{"10.0.0.0/24", "10.0.0.5:4000", false},
		{"10.0.0.0/24", "10.0.0.5", true},
		{"10.0.1.0/24", "10.0.0.5", false},
	} {
		if got := coversHost(c.entry, c.host); got != c.want {
			t.Errorf("coversHost(%q, %q) = %v", c.entry, c.host, got)
		}
	}
}

// llmApp is an app whose gateway image forwards to upstream.
func llmApp(t *testing.T, upstream string) (*fakeDocker, *App, *strings.Builder) {
	t.Helper()
	f := newFakeDocker(t)
	f.on("image inspect -f {{range .Config.Env}}{{println .}}{{end}}", 0, "PATH=/bin\nOCBOX_LLM_UPSTREAM="+upstream+"\n").
		on("inspect -f {{.State.Running}} ocbox-proxy", 0, "true\n")
	a, out := f.app()
	return f, a, out
}

// The LLM server cannot be put on the allowlist: not by name, not by a
// domain above it, not for one project and not for all.
func TestAllowRefusesTheLLMServer(t *testing.T) {
	_, a, _ := llmApp(t, "https://llm.example.internal/v1")
	proj, _ := filepath.EvalSymlinks(t.TempDir())
	t.Chdir(proj)
	for _, args := range [][]string{{"llm.example.internal"}, {"-g", "https://llm.example.internal/v1"}, {"docs.example.com", ".example.internal"}} {
		err := a.Allow(args)
		if err == nil || !strings.Contains(err.Error(), "LLM server not added: it never goes on the allowlist") {
			t.Errorf("allow %v: %v", args, err)
		}
	}
	if ReadAllowlist(UserAllowlist(a.S.ConfigDir)) != nil || ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, HomeKey(proj))) != nil {
		t.Error("something was added")
	}
	// another port of the same machine is another service
	if err := a.Allow([]string{"-g", "llm.example.internal:8081"}); err != nil {
		t.Error(err)
	}
	_, a, _ = llmApp(t, "http://10.0.0.5:4000/v1")
	if err := a.Allow([]string{"-g", "10.0.0.5:4000"}); err == nil {
		t.Error("the address of the LLM server was added")
	}
	if err := a.Allow([]string{"-g", "10.0.0.5"}); err != nil {
		t.Error(err)
	}
}

// A project cannot ask for the LLM server in .sandbox/allowlist.txt, and
// an entry that is already there is named with the command that removes it.
func TestProjectCannotAskForTheLLMServer(t *testing.T) {
	_, a, out := llmApp(t, "https://llm.example.internal/v1")
	root := t.TempDir()
	key := HomeKey(root)
	writeFile(t, filepath.Join(root, ProjectDir, projectRequestName), "registry.npmjs.org\nllm.example.internal\n.example.internal\n")
	miss, raw, err := a.pendingProjectHosts(root, key)
	if strings.Join(miss, " ") != "registry.npmjs.org" || raw == nil || err != nil {
		t.Errorf("pending = %v, %v", miss, err)
	}
	if !strings.Contains(out.String(), "warning: entry ignored: it names the LLM server\n") || !strings.Contains(out.String(), "allowlist.txt: llm.example.internal\n") {
		t.Errorf("no word about it:\n%s", out)
	}
	if got := a.missingRequested(root, raw); strings.Join(got, " ") != "registry.npmjs.org" {
		t.Errorf("draft summary = %v", got)
	}
	if err := a.applyRequest(root, key, raw); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ReadAllowlist(ProjectAllowlist(a.S.ConfigDir, key)), " "); got != "registry.npmjs.org" {
		t.Errorf("project list = %q", got)
	}

	if _, remove := a.llmHostAllowed(key); remove != nil {
		t.Errorf("nothing to remove yet: %v", remove)
	}
	writeFile(t, UserAllowlist(a.S.ConfigDir), "# mine\n.example.internal  # team\nexample.com\n")
	writeFile(t, ProjectAllowlist(a.S.ConfigDir, key), "llm.example.internal\n")
	host, remove := a.llmHostAllowed(key)
	if host != "llm.example.internal" || strings.Join(remove, "; ") != "ocbox disallow -g .example.internal; ocbox disallow llm.example.internal" {
		t.Errorf("%s: %v", host, remove)
	}
	if _, remove := a.llmHostAllowed(""); len(remove) != 1 {
		t.Errorf("without a project: %v", remove)
	}
}

// Without the gateway image nothing is known about the server: nothing is
// refused.
func TestNoLLMHostWithoutImage(t *testing.T) {
	f := newFakeDocker(t).on("image inspect", 1, "")
	a, _ := f.app()
	if a.llmHost() != "" {
		t.Errorf("host %q", a.llmHost())
	}
	if got := a.dropLLMHost([]string{"llm.example.internal"}, "x"); len(got) != 1 {
		t.Errorf("dropped: %v", got)
	}
}

func TestBuildWarnsAboutLLMServerInTeamAllowlist(t *testing.T) {
	f := newFakeDocker(t)
	a, out := f.app()
	a.S.Repo = buildRepo(t, "LLM_BASE_URL=http://llm.example.internal:4000/v1\nLLM_SERVER_TOOLS=1\n")
	writeFile(t, filepath.Join(a.S.Repo, "proxy", "allowlist.d", "10-team.txt"), "repo.example.internal\nllm.example.internal:4000\n")
	if err := a.Build([]string{"node"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "warning: an allowlist file of the proxy image names the LLM server\n  proxy/allowlist.d/10-team.txt: llm.example.internal:4000\n") {
		t.Errorf("no warning:\n%s", out)
	}
	// both settings of the gateway go into its image and into no other
	for _, b := range f.calls("build") {
		gateway := strings.HasSuffix(b.String(), filepath.Join(a.S.Repo, "llm"))
		if has := hasArgs(b.Args, "--build-arg", "LLM_SERVER_TOOLS=1") && hasArgs(b.Args, "--build-arg", "LLM_BASE_URL=http://llm.example.internal:4000/v1"); has != gateway {
			t.Errorf("build args: %v", b)
		}
	}
	a.S.Repo = buildRepo(t, "LLM_SERVER_TOOLS=yes\n")
	if err := a.Build([]string{"node"}); err == nil || !strings.Contains(err.Error(), "LLM_SERVER_TOOLS") {
		t.Errorf("want a refusal, got %v", err)
	}
	// the strict list of the gateway: into its image only, 0 or 1, not together with the switch that turns the check off
	f = newFakeDocker(t)
	a, _ = f.app()
	a.S.Repo = buildRepo(t, "LLM_BASE_URL=http://llm.example.internal:4000/v1\nLLM_STRICT=1\n")
	if err := a.Build([]string{"node"}); err != nil {
		t.Fatal(err)
	}
	for _, b := range f.calls("build") {
		gateway := strings.HasSuffix(b.String(), filepath.Join(a.S.Repo, "llm"))
		if has := hasArgs(b.Args, "--build-arg", "LLM_STRICT=1"); has != gateway {
			t.Errorf("build args: %v", b)
		}
	}
	for conf, want := range map[string]string{"LLM_STRICT=on\n": "LLM_STRICT must be 0 or 1", "LLM_STRICT=1\nLLM_SERVER_TOOLS=1\n": "has no effect"} {
		a.S.Repo = buildRepo(t, conf)
		if err := a.Build([]string{"node"}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: want a refusal with %q, got %v", conf, want, err)
		}
	}
}

// research_fetch refuses the LLM server (fetch/server.py): ocbox names it to
// the fetcher, without port, after the env file so that cannot change it.
func TestFetcherKnowsTheLLMServer(t *testing.T) {
	for upstream, want := range map[string]string{
		"https://LLM.Example.com./v1":   "llm.example.com",
		"http://10.0.0.5:4000/v1":       "10.0.0.5",
		"http://[2606:4700::1]:8000/v1": "2606:4700::1",
		"":                              "",
	} {
		f, a, _ := llmApp(t, upstream)
		os.WriteFile(filepath.Join(a.S.ConfigDir, "env"), []byte("OCBOX_LLM_HOST=other.example\n"), 0o600)
		if err := a.Up(); err != nil {
			t.Fatal(err)
		}
		var fetch []string
		for _, c := range f.calls("run -d") {
			if hasArgs(c.Args, "--name", FetchName) {
				fetch = c.Args
			}
		}
		if !hasArgs(fetch, "-e", "OCBOX_LLM_HOST="+want) {
			t.Errorf("%q: fetcher run lacks OCBOX_LLM_HOST=%s: %v", upstream, want, fetch)
		}
		if i, j := slices.Index(fetch, "--env-file"), slices.Index(fetch, "OCBOX_LLM_HOST="+want); i < 0 || j < i {
			t.Errorf("%q: OCBOX_LLM_HOST must come after the env file: %v", upstream, fetch)
		}
	}
}
