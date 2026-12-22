package oc

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestLLMKeyHint(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	if h := a.llmKeyHint(); !strings.Contains(h, "no OCBOX_LLM_API_KEY") {
		t.Errorf("no env file: %q", h)
	}
	env := filepath.Join(a.S.ConfigDir, "env")
	writeFile(t, env, "OCBOX_SEARCH_API_KEY=s\nOCBOX_LLM_API_KEY=changeme\n")
	if h := a.llmKeyHint(); !strings.Contains(h, "template value") {
		t.Errorf("changeme: %q", h)
	}
	writeFile(t, env, "export OCBOX_LLM_API_KEY = sk-1\n")
	if h := a.llmKeyHint(); h != "" || a.llmKey() != "sk-1" {
		t.Errorf("set: %q %q", h, a.llmKey())
	}
}
