package oc

import (
	"encoding/json"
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
	if len(warns) != 1 || !strings.Contains(warns[0], "LLM_MODELS") {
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
	for _, n := range []string{"", "Firma LLM", "LLM (intern) / v2", "Größe"} {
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
