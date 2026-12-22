package oc

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestPullAllLocalVariants(t *testing.T) {
	f := newFakeDocker(t)
	// only node and java are present locally
	for _, v := range []string{"base", "dotnet", "full", "browser"} {
		f.on("image inspect reg.example/x/opencode-sandbox:"+v, 1, "")
	}
	a, out := f.app()
	a.S.Registry = "reg.example/x"
	if err := a.Pull(""); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range f.calls("pull") {
		got = append(got, strings.TrimPrefix(c.Args[1], "reg.example/x/"))
	}
	if strings.Join(got, " ") != "opencode-sandbox-proxy:latest opencode-sandbox-fetch:latest opencode-sandbox-llm:latest opencode-sandbox:node opencode-sandbox:java" {
		t.Errorf("pulled %v", got)
	}
	if !strings.Contains(out.String(), "node, java") {
		t.Errorf("out = %q", out.String())
	}
}

func updateFixture(t *testing.T, answer string) (*fakeDocker, *App, *strings.Builder) {
	f := newFakeDocker(t)
	f.on("image inspect -f {{json .RepoDigests}}", 0, `["reg.example/x/opencode-sandbox@sha256:aaa"]`+"\n").
		on("buildx imagetools inspect reg.example/x/opencode-sandbox:full", 0, `{"mediaType":"x","digest":"sha256:bbb","size":1}`+"\n").
		on("buildx imagetools inspect reg.example/x/opencode-sandbox-proxy:release --format {{json .Image}}", 0, `{"config":{"Labels":{"ocbox-version":"v1.5.0"}}}`+"\n").
		on("buildx imagetools inspect", 0, `{"mediaType":"x","digest":"sha256:aaa","size":1}`+"\n")
	a, out := f.app()
	a.S.Registry = "reg.example/x"
	a.tty = true
	a.Stdin = strings.NewReader(answer)
	return f, a, out
}

func TestOfferUpdate(t *testing.T) {
	f, a, out := updateFixture(t, "n\n")
	a.offerUpdate(f.d, "full")
	if !strings.Contains(out.String(), "reg.example/x/opencode-sandbox:full\n") || strings.Contains(out.String(), "proxy:latest\n") ||
		len(f.calls("pull")) != 0 || !strings.Contains(out.String(), "asks again tomorrow") {
		t.Errorf("declined: out %q, pulls %v", out.String(), f.calls("pull"))
	}
	// the answer holds for a day: no second question, no call to the registry
	n := len(f.calls("buildx"))
	out.Reset()
	a.Stdin = strings.NewReader("y\n")
	a.offerUpdate(f.d, "full")
	if out.Len() != 0 || len(f.calls("buildx")) != n {
		t.Errorf("asked again within a day: %q", out.String())
	}
	// the next day
	next := time.Now().Add(-time.Minute).Format(time.RFC3339)
	writeFile(t, a.updateStamp(), next+"\n")
	a.offerUpdate(f.d, "full")
	if len(f.calls("pull")) == 0 {
		t.Errorf("yes did not pull: %q", out.String())
	}
}

func TestOfferUpdateSilent(t *testing.T) {
	// up to date, switched off, no terminal, registry not reachable: no question
	for name, prep := range map[string]func(*fakeDocker, *App){
		"off":         func(_ *fakeDocker, a *App) { a.S.UpdateCheck = false },
		"no terminal": func(_ *fakeDocker, a *App) { a.tty = false },
		"no registry": func(_ *fakeDocker, a *App) { a.S.Registry = "" },
	} {
		f, a, out := updateFixture(t, "y\n")
		prep(f, a)
		if name == "no terminal" && isTerminal(os.Stdin) {
			continue
		}
		a.offerUpdate(f.d, "full")
		if out.Len() != 0 || len(f.calls("pull")) != 0 {
			t.Errorf("%s: %q", name, out.String())
		}
	}
	f := newFakeDocker(t)
	f.on("image inspect -f {{json .RepoDigests}}", 0, `["r@sha256:aaa"]`).on("buildx", 1, "")
	a, out := f.app()
	a.S.Registry, a.tty, a.Stdin = "reg.example/x", true, strings.NewReader("y\n")
	a.offerUpdate(f.d, "full")
	if out.Len() != 0 {
		t.Errorf("registry down: %q", out.String())
	}
	// a failed check is repeated after an hour, not after a day
	data, _ := os.ReadFile(a.updateStamp())
	next, err := time.Parse(time.RFC3339, strings.TrimSpace(string(data)))
	if err != nil || time.Until(next) > 2*time.Hour {
		t.Errorf("stamp %q %v", data, err)
	}
}

// TestNewerRelease: a release build names a newer ocbox from the version
// label of the proxy image under the release tag, other builds ask nothing.
func TestNewerRelease(t *testing.T) {
	oldV, oldT := Version, ImageTag
	defer func() { Version, ImageTag = oldV, oldT }()
	multi := `{"linux/amd64":{"config":{"Labels":{"ocbox-version":"v1.10.0"}}},"linux/arm64":{"config":{"Labels":{"ocbox-version":"v1.10.0"}}}}`
	for _, c := range []struct {
		version, tag, answer, want string
	}{
		{"v1.4.0", "", `{"config":{"Labels":{"ocbox-version":"v1.5.0"}}}`, "v1.5.0"},
		{"v1.9.3", "", multi, "v1.10.0"}, // numbers, not text
		{"v1.10.0", "", multi, ""},       // the same
		{"v2.0.0", "", multi, ""},        // older
		{"v1.4.0", "", `{"config":{"Labels":{}}}`, ""},
		{"v1.4.0", "", `{"config":{"Labels":{"ocbox-version":"latest"}}}`, ""},
		{"v1.4.0", "", `not json`, ""},
		{"dev", "", multi, ""},
		{"v1.4.0", "isolation-test", multi, ""},
	} {
		Version, ImageTag = c.version, c.tag
		f := newFakeDocker(t)
		f.on("buildx imagetools inspect reg.example/x/opencode-sandbox-proxy:release --format {{json .Image}}", 0, c.answer+"\n")
		a, _ := f.app()
		a.S.Registry = "reg.example/x"
		if got := a.newerRelease(f.d); got != c.want {
			t.Errorf("%s %s %s: %q, want %q", c.version, c.tag, c.answer, got, c.want)
		}
		if (c.version == "dev" || c.tag != "") && len(f.calls("buildx")) != 0 {
			t.Errorf("%s %s asked the registry", c.version, c.tag)
		}
	}
	// in the daily check, next to the question about images
	Version, ImageTag = "v1.4.0", ""
	f, a, out := updateFixture(t, "n\n")
	a.offerUpdate(f.d, "full")
	if !strings.Contains(out.String(), "newer ocbox release: v1.5.0") || !strings.Contains(out.String(), "this ocbox: v1.4.0") || !strings.Contains(out.String(), "run the installer again") {
		t.Errorf("no note about the release: %q", out.String())
	}
}

func TestPull(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	a.S.Registry = ""
	if err := a.Pull(""); err == nil {
		t.Error("pull without registry")
	}
	a.S.Registry = "reg.example/x"
	defer func(v string) { Version = v }(Version)
	Version = "v1.4.0"
	if err := a.Pull("java"); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range f.calls("pull") {
		got = append(got, c.Args[1])
	}
	if strings.Join(got, " ") != "reg.example/x/opencode-sandbox-proxy:v1.4.0 reg.example/x/opencode-sandbox-fetch:v1.4.0 reg.example/x/opencode-sandbox-llm:v1.4.0 reg.example/x/opencode-sandbox:v1.4.0-java" {
		t.Errorf("pulled %v", got)
	}
	if err := a.Pull("python"); err == nil {
		t.Error("unknown variant")
	}
}
