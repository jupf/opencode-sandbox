package oc

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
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
	a.S.Repo = buildRepo(t, "LLM_API=anthropic\nLLM_BASE_URL=https://llm.example.internal/v1\nLLM_PROVIDER_NAME=\"Company LLM\"\n")
	a.S.Registry = "reg.example/x"
	if err := a.Build([]string{"node", "java"}); err != nil {
		t.Fatal(err)
	}
	b := f.calls("build")
	if len(b) != 5 {
		t.Fatalf("builds = %v", b)
	}
	for i := range b {
		// the ID of each comes from the build itself, and is recorded
		at := slices.Index(b[i].Args, "--iidfile")
		if at < 0 {
			t.Fatalf("no --iidfile: %v", b[i])
		}
		b[i].Args = slices.Delete(b[i].Args, at, at+2)
	}
	for _, name := range append(a.infraImages(), a.S.ImageMain("node"), a.S.ImageMain("java")) {
		if k := loadKnownImages(a.S.DataDir)[name]; k.ID != fakeImageID(name) || k.From != fromBuild {
			t.Errorf("%s recorded as %+v", name, k)
		}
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
			{"--build-arg", "LLM_PROVIDER_NAME=Company LLM"}, {"--build-arg", "LLM_API=anthropic"}, {"-t", "reg.example/x/opencode-sandbox:" + v}} {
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
	if err := a.Build(nil); err == nil || !strings.Contains(err.Error(), "repo checkout not found at OCBOX_REPO") {
		t.Errorf("OCBOX_REPO elsewhere: %v", err)
	}
}

// What `ocbox build` builds holds the key of the LLM server and enforces the
// allowlist: a project must not be able to put its own Dockerfiles there.
func TestBuildTakesNoCheckoutFromTheProject(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	project := buildRepo(t, "LLM_BASE_URL=https://llm.example.internal/v1\n")
	t.Chdir(project)
	err := a.Main([]string{"build"})
	if err == nil || !strings.Contains(err.Error(), "no checkout of the ocbox repo") || !strings.Contains(err.Error(), "ocbox project build") {
		t.Errorf("the current folder counts as a checkout: %v", err)
	}
	// a relative path in the settings file names another folder everywhere
	a.S.Repo = "."
	if err := a.Main([]string{"build"}); err == nil || !strings.Contains(err.Error(), "repo checkout not found") {
		t.Errorf("relative OCBOX_REPO: %v", err)
	}
	if len(f.calls("")) != 0 {
		t.Errorf("docker was called: %v", f.calls(""))
	}
}

// A message names only the commands that work with this installation.
func TestImageAdvice(t *testing.T) {
	a, _ := newFakeDocker(t).app()
	for _, c := range []struct{ registry, repo, variant, want string }{
		{"", "", "java", "docker load -i <file with the images of this ocbox>"},
		{"reg.example/x", "", "java", "ocbox pull java"},
		{"", "/src/ocbox", "java", "ocbox build java"},
		{"", "/src/ocbox", "", "ocbox build"},
		{"reg.example/x", "/src/ocbox", "", "ocbox pull or ocbox build"},
	} {
		a.S.Registry, a.S.Repo = c.registry, c.repo
		if got := a.imageAdvice(c.variant); got != c.want {
			t.Errorf("registry %q, checkout %q: %q, want %q", c.registry, c.repo, got, c.want)
		}
	}
}

// A value of build.conf reaches an image in five files nothing else ties
// together: the template, ocbox build (BuildConfKeys, GatewayConfKeys), the
// Dockerfile that takes it, and the three CI examples, which no pipeline of
// this repository runs.
func TestBuildArgumentsAreKnownEverywhere(t *testing.T) {
	read := func(parts ...string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, parts...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	keys := slices.Clone(BuildConfKeys)
	for _, k := range GatewayConfKeys {
		if !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	template := read("build.conf.example")
	dockerfiles := map[string]string{
		"image/Dockerfile": read("image", "Dockerfile"),
		"llm/Dockerfile":   read("llm", "Dockerfile"),
	}
	examples := map[string]string{}
	for _, name := range []string{"Jenkinsfile.example", "github-actions.example.yml", "gitlab-ci.example.yml"} {
		examples["ci/"+name] = read("ci", name)
	}
	has := func(text, pattern string) bool { return regexp.MustCompile(pattern).MatchString(text) }

	for _, k := range keys {
		if !has(template, `(?m)^#?`+k+`=`) {
			t.Errorf("build.conf.example has no line for %s", k)
		}
		// the gateway keys go to the gateway image, the others to the sandbox image
		file := "image/Dockerfile"
		if slices.Contains(GatewayConfKeys, k) {
			file = "llm/Dockerfile"
		}
		if !has(dockerfiles[file], `(?m)^ARG `+k+`\b`) {
			t.Errorf("%s takes no ARG %s", file, k)
		}
		for name, text := range examples {
			if !has(text, `--build-arg `+k+`\b`) {
				t.Errorf("%s passes no --build-arg %s", name, k)
			}
		}
	}

	// the other way round: an argument only a Dockerfile knows never gets a
	// value. Versions and checksums are pins of the Dockerfile itself.
	pin := regexp.MustCompile(`^(TARGETARCH|OCBOX_BASE|[A-Z]+_VERSION|[A-Z]+_SHA256_[A-Z0-9]+)$`)
	arg := regexp.MustCompile(`(?m)^ARG ([A-Za-z0-9_]+)`)
	for name, text := range dockerfiles {
		for _, m := range arg.FindAllStringSubmatch(text, -1) {
			if !pin.MatchString(m[1]) && !slices.Contains(keys, m[1]) {
				t.Errorf("%s takes ARG %s, which is no key of build.conf", name, m[1])
			}
		}
	}
	for _, m := range regexp.MustCompile(`(?m)^#?([A-Z_]+)=`).FindAllStringSubmatch(template, -1) {
		if !slices.Contains(keys, m[1]) {
			t.Errorf("build.conf.example sets %s, which is no key of build.conf", m[1])
		}
	}
}

// The Python of the fetcher is named in three files nothing else ties
// together: the image, the head of the lock file (pip-compile resolves for
// one version of Python) and the CI job that installs from the lock file.
// An update that moves only one of them still builds.
func TestFetcherPythonIsTheSameEverywhere(t *testing.T) {
	places := []struct{ file, pattern string }{
		{"fetch/Dockerfile", `(?m)^FROM python:(\d+\.\d+)\b`},
		{"fetch/requirements.txt", `(?m)^#.*pip-compile with Python (\d+\.\d+)\b`},
		{".github/workflows/ci.yml", `python-version: ["']?(\d+\.\d+)\b`},
	}
	var version, first string
	for _, p := range places {
		data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(p.file)))
		if err != nil {
			t.Fatal(err)
		}
		found := regexp.MustCompile(p.pattern).FindAllStringSubmatch(string(data), -1)
		if len(found) == 0 {
			t.Errorf("%s names no version of Python", p.file)
		}
		for _, m := range found {
			if version == "" {
				version, first = m[1], p.file
			} else if m[1] != version {
				t.Errorf("%s has Python %s, %s has %s", p.file, m[1], first, version)
			}
		}
	}
}
