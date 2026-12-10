package oc

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestValidateModels(t *testing.T) {
	for _, tc := range []struct{ models, def string }{
		{"", ""}, {"coder=Qwen/Qwen3-Coder-30B-A3B-Instruct@131072/16384", ""},
		{"coder=a,fast=qwen2.5-coder:7b", "fast"}, {"", "coder"},
	} {
		if err := ValidateModels(tc.models, tc.def); err != nil {
			t.Errorf("%q %q: %v", tc.models, tc.def, err)
		}
	}
	for _, tc := range []struct{ models, def string }{
		{`a=x"y`, ""}, {"a=x,b", ""}, {"a=x@100", ""}, {"a=x", "b"}, {"", "a b"}, {"a=x;rm", ""},
	} {
		if err := ValidateModels(tc.models, tc.def); err == nil {
			t.Errorf("%q %q should be refused", tc.models, tc.def)
		}
	}
}

// The build script turns OC_LLM_MODELS into the managed config's models map.
func TestSetModelsScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh, awk, sed")
	}
	cfg := filepath.Join(t.TempDir(), "opencode.jsonc")
	data, err := os.ReadFile(filepath.Join("..", "..", "image", "opencode", "managed.jsonc"))
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(cfg, data, 0o644)
	cmd := exec.Command("sh", filepath.Join("..", "..", "image", "opencode", "set-models.sh"), cfg)
	cmd.Env = append(os.Environ(), "LLM_MODELS=coder=Qwen/Qwen3-Coder-30B-A3B-Instruct@131072/16384,fast=qwen2.5-coder:7b", "LLM_DEFAULT_MODEL=fast")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	out, _ := os.ReadFile(cfg)
	var modelsLine string
	for _, l := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), `"models":`) {
			modelsLine = strings.TrimSpace(l)
		}
	}
	var got struct {
		Models map[string]struct {
			ModelID string `json:"modelID"`
			Limit   *struct{ Context, Output int }
		} `json:"models"`
	}
	if err := json.Unmarshal([]byte("{"+modelsLine+"}"), &got); err != nil {
		t.Fatalf("models line is not JSON: %v\n%s", err, modelsLine)
	}
	if got.Models["fast"].ModelID != "qwen2.5-coder:7b" || got.Models["coder"].Limit == nil || got.Models["coder"].Limit.Context != 131072 {
		t.Errorf("unexpected models: %+v", got.Models)
	}
	if !strings.Contains(string(out), `"model": "selfhosted/fast",`) {
		t.Error("default model not set")
	}
	if strings.Contains(string(out), "Qwen3 Coder (self-hosted)") {
		t.Error("example model block not replaced")
	}
}
