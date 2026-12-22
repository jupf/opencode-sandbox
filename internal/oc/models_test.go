package oc

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestStripJSONC(t *testing.T) {
	in := "{\n // c \"x\"\n \"a\": \"http://x/*y*/\", /* b\n c */ \"b\": \"q\\\"//\"\n}"
	var v map[string]string
	if err := json.Unmarshal(StripJSONC([]byte(in)), &v); err != nil {
		t.Fatal(err)
	}
	if v["a"] != "http://x/*y*/" || v["b"] != `q"//` {
		t.Errorf("got %v", v)
	}
	if strings.Count(string(StripJSONC([]byte(in))), "\n") != strings.Count(in, "\n") {
		t.Error("newlines must stay")
	}
}

func TestModelKeys(t *testing.T) {
	keys, err := ModelKeys([]byte(`// x
{ "z": {"modelID": "a/b"}, /* y */ "a": {"modelID": "c", "variants": [{"id": "fast"}]} }`))
	if err != nil || !reflect.DeepEqual(keys, []string{"z", "a"}) {
		t.Errorf("got %v %v", keys, err)
	}
	for in, want := range map[string]string{
		`{"a": {"modelID": "x"},}`:                  "line 1",
		"{\n\"a\": {\"modelID\": \"x\"}\n\"b\": 1}": "line 3",
		`[]`:                        "object of models",
		`{"a": 1}`:                  "must be an object",
		`{}`:                        "no models",
		`{"a b": {"modelID": "x"}}`: "only letters",
		`{"a": {"name": "x"}}`:      "modelID missing",
	} {
		if _, err := ModelKeys([]byte(in)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", in, want, err)
		}
	}
}

func TestModelsExample(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(ModelsExample)))
	if err != nil {
		t.Fatal(err)
	}
	keys, err := ModelKeys(data)
	if err != nil || keys[0] != "coder" {
		t.Errorf("%v %v", keys, err)
	}
	// the commented-out example must be valid too once uncommented
	var lines []string
	for _, l := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(l, "  // "); ok && (strings.HasPrefix(rest, "\"") || strings.HasPrefix(rest, "}") || strings.HasPrefix(rest, "  ")) {
			l = "  " + l[5:]
		}
		lines = append(lines, l)
	}
	full := strings.Replace(strings.Join(lines, "\n"), "16384 }\n  }", "16384 }\n  },", 1)
	if keys, err := ModelKeys([]byte(full)); err != nil || len(keys) != 2 {
		t.Errorf("uncommented example: %v %v\n%s", keys, err, full)
	}
}

// set-models.sh puts the models file into the managed config; the result
// must be valid JSONC with the models and default model in place.
func TestSetModelsScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh, awk, sed")
	}
	src := filepath.Join("..", "..", "image", "opencode")
	managed, err := os.ReadFile(filepath.Join(src, "managed.jsonc"))
	if err != nil {
		t.Fatal(err)
	}
	example, _ := os.ReadFile(filepath.Join(src, "models.example.jsonc"))
	run := func(models, def string) (map[string]any, error) {
		dir := t.TempDir()
		cfg := filepath.Join(dir, "opencode.jsonc")
		os.WriteFile(cfg, managed, 0o644)
		os.WriteFile(filepath.Join(dir, "models.example.jsonc"), example, 0o644)
		if models != "" {
			os.WriteFile(filepath.Join(dir, "models.jsonc"), []byte(models), 0o644)
		}
		cmd := exec.Command("sh", filepath.Join(src, "set-models.sh"), cfg, dir)
		cmd.Env = append(os.Environ(), "LLM_DEFAULT_MODEL="+def)
		if out, err := cmd.CombinedOutput(); err != nil {
			return nil, &exec.ExitError{Stderr: out}
		}
		out, _ := os.ReadFile(cfg)
		var v map[string]any
		if err := json.Unmarshal(StripJSONC(out), &v); err != nil {
			t.Fatalf("result is not JSONC: %v\n%s", err, out)
		}
		return v, nil
	}
	models := func(v map[string]any) map[string]any {
		return v["providers"].(map[string]any)["selfhosted"].(map[string]any)["models"].(map[string]any)
	}

	v, err := run("", "")
	if err != nil || v["model"] != "selfhosted/coder" || models(v)["coder"] == nil {
		t.Errorf("example: %v %v", v["model"], err)
	}
	own := "// team models\n{\n  \"coder\": { \"modelID\": \"a\" },\n  \"deep\": { \"modelID\": \"b\", \"variants\": [{ \"id\": \"x\" }] }\n}\n"
	v, err = run(own, "deep")
	if err != nil || v["model"] != "selfhosted/deep" || len(models(v)) != 2 {
		t.Errorf("own: %v %v %v", v["model"], models(v), err)
	}
	if _, err := run(own, ""); err == nil {
		t.Error("models.jsonc without LLM_DEFAULT_MODEL should fail")
	}
	if _, err := run(own, "nope"); err == nil {
		t.Error("unknown default should fail")
	}
	if _, err := run("", "a;b"); err == nil {
		t.Error("invalid default should fail")
	}
}

func TestCheckModels(t *testing.T) {
	repo := t.TempDir()
	conf := map[string]string{}
	if err := checkModels(repo, conf); err != nil {
		t.Error(err)
	}
	if err := checkModels(repo, map[string]string{"LLM_DEFAULT_MODEL": "deep"}); err == nil {
		t.Error("default without models.jsonc should fail")
	}
	os.MkdirAll(filepath.Join(repo, "image", "opencode"), 0o755)
	os.WriteFile(filepath.Join(repo, filepath.FromSlash(ModelsFile)), []byte(`{"deep": {"modelID": "x"}, "fast": {"modelID": "y"}}`), 0o644)
	if err := checkModels(repo, conf); err != nil || conf["LLM_DEFAULT_MODEL"] != "deep" {
		t.Errorf("first key as default: %v %v", conf, err)
	}
	if err := checkModels(repo, map[string]string{"LLM_DEFAULT_MODEL": "coder"}); err == nil || !strings.Contains(err.Error(), "deep, fast") {
		t.Errorf("unknown default: %v", err)
	}
}

func TestLoadBuildConf(t *testing.T) {
	repo := t.TempDir()
	if vals, _, err := LoadBuildConf(repo); err != nil || len(vals) != 0 {
		t.Errorf("missing build.conf: %v %v", vals, err)
	}
	os.WriteFile(filepath.Join(repo, "build.conf"), []byte("# team\r\nLLM_BASE_URL=https://llm.example.internal/v1\r\nLLM_DEFAULT_MODEL=\"deep\"\nLLM_MODELS=a=x\n"), 0o644)
	vals, warns, err := LoadBuildConf(repo)
	if err != nil || vals["LLM_BASE_URL"] != "https://llm.example.internal/v1" || vals["LLM_DEFAULT_MODEL"] != "deep" {
		t.Errorf("got %v %v", vals, err)
	}
	if len(warns) != 1 || warns[0].text() != "unknown key ignored: LLM_MODELS\n  line 4" {
		t.Errorf("want a warning for LLM_MODELS, got %v", warns)
	}
}

func TestBuildConfExample(t *testing.T) {
	repo := t.TempDir()
	data, err := os.ReadFile(filepath.Join("..", "..", "build.conf.example"))
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(repo, "build.conf"), data, 0o644)
	vals, warns, err := LoadBuildConf(repo)
	if err != nil || len(warns) != 0 || vals["LLM_BASE_URL"] == "" {
		t.Fatalf("example: %v %v %v", vals, warns, err)
	}
	if err := checkModels(repo, vals); err != nil {
		t.Error(err)
	}
}

func TestCheckProviderName(t *testing.T) {
	for _, n := range []string{"", "Company LLM", "LLM (internal) / v2", "Größe"} {
		if err := checkProviderName(n); err != nil {
			t.Errorf("%q: %v", n, err)
		}
	}
	for _, n := range []string{`a"b`, `a\b`, "a#b", "a&b", "a\nb"} {
		if err := checkProviderName(n); err == nil {
			t.Errorf("%q should be refused", n)
		}
	}
}

func TestCheckBaseURL(t *testing.T) {
	for _, u := range []string{"", "https://llm.example.internal/v1", "http://10.0.0.5:4000/v1", "http://[fd00::5]:4000/v1", "https://h"} {
		if err := checkBaseURL(u); err != nil {
			t.Errorf("%q: %v", u, err)
		}
	}
	// sed in image/Dockerfile: "#" ends the expression, "&" inserts the
	// placeholder; quotes and backslashes break the JSON string
	for _, u := range []string{"llm.example.internal/v1", "ftp://h/", "https://h/v1?a=1&b=2", "https://h/#x",
		`https://h/"x`, `https://h/\x`, "https://h/ v1", "https://h/v1\n", "https://h/\tv1",
		// what the gateway refuses to start with: a password would be
		// readable in the image, a query cannot be combined with a path
		"https://user:secret@h/v1", "https://user@h/v1", "https://h/v1?key=x", "https://h/v1?", "https:///v1", "https://:4000/v1", "https://"} {
		err := checkBaseURL(u)
		if err == nil {
			t.Errorf("%q should be refused", u)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("the message repeats the password: %v", err)
		}
	}
}

// dockerfileStep is the RUN step of a Dockerfile in the repo that starts
// with prefix, as a shell script.
func dockerfileStep(t *testing.T, dockerfile, prefix string) string {
	t.Helper()
	df, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(dockerfile)))
	if err != nil {
		t.Fatal(err)
	}
	var step []string
	for _, l := range strings.Split(string(df), "\n") {
		if len(step) == 0 && !strings.HasPrefix(l, prefix) {
			continue
		}
		step = append(step, strings.TrimSuffix(strings.TrimPrefix(l, "RUN "), "\\"))
		if !strings.HasSuffix(l, "\\") {
			break
		}
	}
	if len(step) == 0 {
		t.Fatalf("step %q not found in %s", prefix, dockerfile)
	}
	return strings.Join(step, "\n")
}

// TestDockerfileConfigStep runs the RUN step of image/Dockerfile that fills
// in the managed config (with the paths moved to a temp dir) and the one of
// llm/Dockerfile that checks the URL of the LLM server: what ocbox build
// accepts must end up unchanged in valid JSON, what it refuses must also fail
// in a CI build without ocbox.
func TestDockerfileConfigStep(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh, awk, sed")
	}
	step := dockerfileStep(t, "image/Dockerfile", `RUN case "$LLM_API"`)
	src := filepath.Join("..", "..", "image", "opencode")
	run := func(name, api string) (map[string]any, error) {
		dir := t.TempDir()
		cfg, models := filepath.Join(dir, "opencode.jsonc"), filepath.Join(dir, "models")
		os.MkdirAll(models, 0o755)
		for _, f := range []struct{ from, to string }{
			{filepath.Join(src, "managed.jsonc"), cfg},
			{filepath.Join(src, "set-models.sh"), filepath.Join(models, "set-models.sh")},
			{filepath.Join(src, "models.example.jsonc"), filepath.Join(models, "models.example.jsonc")},
		} {
			data, err := os.ReadFile(f.from)
			if err != nil {
				t.Fatal(err)
			}
			os.WriteFile(f.to, data, 0o644)
		}
		script := strings.NewReplacer("/etc/opencode/opencode.jsonc", cfg, "/tmp/models", models).Replace(step)
		cmd := exec.Command("sh", "-c", script)
		cmd.Env = append(os.Environ(), "LLM_PROVIDER_NAME="+name, "LLM_DEFAULT_MODEL=", "LLM_API="+api)
		if out, err := cmd.CombinedOutput(); err != nil {
			return nil, fmt.Errorf("%v: %s", err, out)
		}
		data, _ := os.ReadFile(cfg)
		var m map[string]any
		if err := json.Unmarshal(StripJSONC(data), &m); err != nil {
			return nil, fmt.Errorf("result is no valid JSON: %v", err)
		}
		return m, nil
	}
	// the sandbox image names the LLM gateway, never the LLM server
	m, err := run("Company LLM", "openai")
	if err != nil {
		t.Fatal(err)
	}
	p, _ := m["providers"].(map[string]any)["selfhosted"].(map[string]any)
	if got := p["settings"].(map[string]any)["baseURL"]; got != LLMURL {
		t.Errorf("baseURL = %q, want %q", got, LLMURL)
	}
	if p["name"] != "Company LLM" {
		t.Errorf("name = %q", p["name"])
	}
	// the URL of the server: the gateway image checks it like ocbox build
	urlStep := dockerfileStep(t, "llm/Dockerfile", `RUN case "$LLM_BASE_URL"`)
	for _, url := range []string{"https://llm.example.internal/v1", "http://10.0.0.5:4000/v1", "https://h/v1?key=x",
		"https://h/v1?a=1&b=2", "https://h/#x", `https://h/"x`, "https://h/ v1", "llm/v1",
		"https://user:secret@h/v1", "https://user@h/v1", "https://h/v1?", "https:///v1", "https://:4000/v1", "https://",
		"https://h", "http://[fd00::5]:4000/v1", "https://h/v1/a@b"} {
		cmd := exec.Command("sh", "-c", urlStep)
		cmd.Env = append(os.Environ(), "LLM_BASE_URL="+url)
		err := cmd.Run()
		if want := checkBaseURL(url); (want == nil) != (err == nil) {
			t.Errorf("%q: ocbox build says %v, the Dockerfile step says %v", url, want, err)
		}
	}
	// LLM_API picks the provider package (OpenAI chat completions / Anthropic
	// Messages API with prompt caching), anything else fails like in ocbox build
	for api, pkg := range map[string]string{"openai": "@opencode/ai/providers/openai-compatible",
		"anthropic": "@opencode/ai/providers/anthropic-compatible", "claude": "", "": "", "openai#x": ""} {
		m, err := run("Claude", api)
		if pkg == "" {
			if err == nil {
				t.Errorf("LLM_API=%q should fail", api)
			}
			if api != "" && checkLLMAPI(api) == nil {
				t.Errorf("ocbox build accepts LLM_API=%q", api)
			}
			continue
		}
		if err != nil || checkLLMAPI(api) != nil {
			t.Errorf("LLM_API=%s: %v", api, err)
			continue
		}
		if got := m["providers"].(map[string]any)["selfhosted"].(map[string]any)["package"]; got != pkg {
			t.Errorf("LLM_API=%s: package = %v, want %s", api, got, pkg)
		}
	}
	for _, name := range []string{"Größe (v2) / x", `a"b`, "a&b", "a#b", ""} {
		_, err := run(name, "openai")
		want := checkProviderName(name)
		if name == "" {
			want = errors.New("the Dockerfile refuses an empty name") // ocbox build then passes no build arg
		}
		if (want == nil) != (err == nil) {
			t.Errorf("name %q: ocbox build says %v, the Dockerfile step says %v", name, want, err)
		}
	}
}

// TestDockerfileBrowserStep: the managed config has the Playwright MCP
// server disabled, the sed of the browser stage enables it and nothing else.
func TestDockerfileBrowserStep(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh, sed")
	}
	df, err := os.ReadFile(filepath.Join("..", "..", "image", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	var sedCmd string
	for _, l := range strings.Split(string(df), "\n") {
		if i := strings.Index(l, "sed -i 's#\"disabled\": true, // >>> browser"); i >= 0 {
			sedCmd = strings.TrimSpace(strings.TrimSuffix(l[i:], "\\"))
		}
	}
	if sedCmd == "" {
		t.Fatal("browser sed not found in image/Dockerfile")
	}
	orig, err := os.ReadFile(filepath.Join("..", "..", "image", "opencode", "managed.jsonc"))
	if err != nil {
		t.Fatal(err)
	}
	disabled := func(data []byte) any {
		var m struct {
			MCP struct {
				Servers map[string]map[string]any `json:"servers"`
			} `json:"mcp"`
		}
		if err := json.Unmarshal(StripJSONC(data), &m); err != nil {
			t.Fatalf("no valid JSON: %v", err)
		}
		pw, ok := m.MCP.Servers["playwright"]
		if !ok {
			t.Fatal("no playwright server in the managed config")
		}
		return pw["disabled"]
	}
	if d := disabled(orig); d != true {
		t.Errorf("managed config: playwright disabled = %v, want true", d)
	}
	cfg := filepath.Join(t.TempDir(), "opencode.jsonc")
	os.WriteFile(cfg, orig, 0o644)
	script := strings.ReplaceAll(sedCmd, "/etc/opencode/opencode.jsonc", cfg)
	if out, err := exec.Command("sh", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	got, _ := os.ReadFile(cfg)
	if d := disabled(got); d != false {
		t.Errorf("browser image: playwright disabled = %v, want false", d)
	}
	if diff := len(strings.Split(string(got), "\n")) - len(strings.Split(string(orig), "\n")); diff != 0 {
		t.Errorf("sed changed the line count by %d", diff)
	}
}
