package oc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// buildRepo is a minimal repo checkout for `ocbox build`.
func buildRepo(t *testing.T, buildConf string) string {
	repo := t.TempDir()
	writeFile(t, filepath.Join(repo, "image", "Dockerfile"), "FROM scratch\n")
	writeFile(t, filepath.Join(repo, "image", "certs", "corp.crt"), "CERT\n")
	writeFile(t, filepath.Join(repo, "fetch", "certs", "README.md"), "")
	writeFile(t, filepath.Join(repo, "llm", "certs", "README.md"), "")
	os.MkdirAll(filepath.Join(repo, "proxy"), 0o755)
	if buildConf != "" {
		writeFile(t, filepath.Join(repo, "build.conf"), buildConf)
	}
	return repo
}

func TestBuild(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	a.S.Repo = buildRepo(t, "LLM_API=anthropic\nLLM_BASE_URL=https://llm.example.internal/v1\nLLM_PROVIDER_NAME=\"Firma LLM\"\n")
	a.S.Registry = "reg.example/x"
	if err := a.Build([]string{"node", "java"}); err != nil {
		t.Fatal(err)
	}
	b := f.calls("build")
	if len(b) != 5 {
		t.Fatalf("builds = %v", b)
	}
	// the URL of the LLM server goes into the image of the LLM gateway only
	if b[0].String() != "build -t reg.example/x/opencode-sandbox-proxy:latest "+filepath.Join(a.S.Repo, "proxy") ||
		b[1].String() != "build -t reg.example/x/opencode-sandbox-fetch:latest "+filepath.Join(a.S.Repo, "fetch") ||
		b[2].String() != "build --build-arg LLM_BASE_URL=https://llm.example.internal/v1 -t reg.example/x/opencode-sandbox-llm:latest "+filepath.Join(a.S.Repo, "llm") {
		t.Errorf("infra builds: %v / %v / %v", b[0], b[1], b[2])
	}
	for i, v := range []string{"node", "java"} {
		args := b[3+i].Args
		if strings.Contains(strings.Join(args, " "), "LLM_BASE_URL") {
			t.Errorf("%s build gets the URL of the LLM server: %v", v, args)
		}
		for _, want := range [][]string{{"--target", v},
			{"--build-arg", "LLM_PROVIDER_NAME=Firma LLM"}, {"--build-arg", "LLM_API=anthropic"}, {"-t", "reg.example/x/opencode-sandbox:" + v}} {
			if !hasArgs(args, want...) {
				t.Errorf("%s build lacks %v: %v", v, want, args)
			}
		}
		// no models.jsonc and no default in build.conf: the image keeps its example default
		if strings.Contains(strings.Join(args, " "), "LLM_DEFAULT_MODEL") {
			t.Errorf("%s build sets a default model: %v", v, args)
		}
	}
	// the images of fetcher and LLM gateway get the corporate CA too
	for _, dir := range []string{"fetch", "llm"} {
		if data, _ := os.ReadFile(filepath.Join(a.S.Repo, dir, "certs", "corp.crt")); string(data) != "CERT\n" {
			t.Errorf("CA not copied to %s/certs", dir)
		}
	}
}

func TestBuildRefusesBadConfigBeforeBuilding(t *testing.T) {
	for conf, want := range map[string]string{
		"LLM_BASE_URL=https://h/v1?a=1&b=2\n": "LLM_BASE_URL",
		"LLM_PROVIDER_NAME=a\"b\n":            "LLM_PROVIDER_NAME",
		"LLM_DEFAULT_MODEL=big\n":             "LLM_DEFAULT_MODEL",
		"LLM_API=claude\n":                    "LLM_API",
	} {
		f := newFakeDocker(t)
		a, _ := f.app()
		a.S.Repo = buildRepo(t, conf)
		if err := a.Build(nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error = %v", conf, err)
		}
		if len(f.calls("build")) != 0 {
			t.Errorf("%q: built anyway", conf)
		}
	}
	f := newFakeDocker(t)
	a, _ := f.app()
	a.S.Repo = buildRepo(t, "")
	if err := a.Build([]string{"python"}); err == nil || len(f.calls("build")) != 0 {
		t.Errorf("unknown variant: %v", err)
	}
	a.S.Repo = t.TempDir()
	if err := a.Build(nil); err == nil || !strings.Contains(err.Error(), "not an opencode-sandbox checkout") {
		t.Errorf("OCBOX_REPO elsewhere: %v", err)
	}
}
