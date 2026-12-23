package oc

import (
	"os"
	"path/filepath"
	"strings"
)

// llmKey is OCBOX_LLM_API_KEY of the user's env file.
func (a *App) llmKey() string {
	data, _ := os.ReadFile(filepath.Join(a.S.ConfigDir, "env"))
	_, llm := SplitEnv(string(data), LLMEnvKeys)
	for _, l := range strings.Split(llm, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok && strings.TrimSpace(strings.TrimPrefix(k, "export ")) == "OCBOX_LLM_API_KEY" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// llmKeyHint says what is wrong with the LLM key in the env file ("" =
// nothing). The template value is fine for a server that needs no key.
func (a *App) llmKeyHint() string {
	env := filepath.Join(a.S.ConfigDir, "env")
	switch a.llmKey() {
	case "":
		return "no OCBOX_LLM_API_KEY in " + env + " (!)"
	case "changeme":
		return "OCBOX_LLM_API_KEY in " + env + " is still the template value 'changeme' (fine only if your server needs no key)"
	}
	return ""
}

// splitEnvFiles writes the user's env file as three files under DataDir/run:
// one for the sandbox without the keys, one for the fetcher with the search
// API keys and one for the LLM gateway with the LLM key (llmEnvFile). What
// the sandbox presents to the gateway instead of the key is not in here:
// every session gets a token of its own (llmSession). All are rewritten on
// every call (0600), each in one step: a container that starts at the same
// moment reads the old file or the new one, never half of one.
func (a *App) splitEnvFiles() (sandbox, fetch string, err error) {
	dir := filepath.Join(a.S.DataDir, "run")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	var content []byte
	if data, err := os.ReadFile(filepath.Join(a.S.ConfigDir, "env")); err == nil {
		content = data
	} else if !os.IsNotExist(err) {
		return "", "", err
	}
	sb, fe := SplitEnv(string(content), FetchEnvKeys)
	sb, llm := SplitEnv(sb, LLMEnvKeys)
	sandbox, fetch = filepath.Join(dir, "sandbox.env"), filepath.Join(dir, "fetch.env")
	for p, data := range map[string]string{sandbox: sb, fetch: fe, a.llmEnvFile(): llm} {
		if err := writePrivate(p, data); err != nil {
			return "", "", err
		}
	}
	return sandbox, fetch, nil
}

// llmEnvFile is the env file of the LLM gateway (written by splitEnvFiles).
func (a *App) llmEnvFile() string { return filepath.Join(a.S.DataDir, "run", "llm.env") }

// llmUpstream is the LLM server the gateway image forwards to ("" = image
// missing or without one), for the messages of `ocbox doctor`.
func (a *App) llmUpstream(d *Docker) string {
	env, _ := a.llmImageEnv(d)
	if v := env["OCBOX_LLM_UPSTREAM"]; visible(v) == v {
		return v
	}
	return ""
}

// llmImageEnv are the build settings in the image of the LLM gateway (its
// ENV line, llm/Dockerfile). false: there is no such image.
func (a *App) llmImageEnv(d *Docker) (map[string]string, bool) {
	image := a.S.ImageLLM()
	if id := a.imageIDs[image]; id != "" {
		image = id
	}
	out, err := d.Output(false, "image", "inspect", "-f", "{{range .Config.Env}}{{println .}}{{end}}", image)
	if err != nil {
		return nil, false
	}
	env := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			env[k] = v
		}
	}
	return env, true
}

// llmFilterInfo says which requests the LLM gateway forwards (llm/body.go):
// the two build settings change it, and nothing else shows them.
func llmFilterInfo(env map[string]string) string {
	switch {
	case env["OCBOX_LLM_SERVER_TOOLS"] == "1":
		return "also requests that make the LLM server act itself: its own tools, MCP servers, files by address (LLM_SERVER_TOOLS=1 of the build)"
	case env["OCBOX_LLM_STRICT"] == "1":
		return "strict: only known keys and block types, nothing that makes the LLM server act itself (LLM_STRICT=1 of the build)"
	}
	return "nothing that makes the LLM server act itself (its own tools, MCP servers, files by address)"
}
