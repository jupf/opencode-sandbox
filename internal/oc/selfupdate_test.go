package oc

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// updateServer serves a fake ocbox and SHA256SUMS like the download folder
// of a release; sums overrides the checksum file.
func updateServer(t *testing.T, sums string) *httptest.Server {
	bin := []byte("fake ocbox binary")
	h := sha256.Sum256(bin)
	if sums == "" {
		sums = hex.EncodeToString(h[:]) + "  " + binaryName() + "\n" + strings.Repeat("0", 64) + "  ocbox-other-arch\n"
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest/" + binaryName():
			w.Write(bin)
		case "/latest/SHA256SUMS":
			w.Write([]byte(sums))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

type ranBinary struct {
	calls   [][]string
	version string
	content string
}

func fakeUpdate(t *testing.T, srv *httptest.Server, current, newVersion string) *ranBinary {
	oldV, oldT, oldU, oldH, oldR := Version, ImageTag, DownloadURL, updateHTTP, runBinary
	t.Cleanup(func() { Version, ImageTag, DownloadURL, updateHTTP, runBinary = oldV, oldT, oldU, oldH, oldR })
	Version, ImageTag, DownloadURL, updateHTTP = current, "", srv.URL+"/latest/", srv.Client()
	ran := &ranBinary{version: newVersion}
	runBinary = func(a *App, path string, args ...string) (string, error) {
		ran.calls = append(ran.calls, args)
		data, _ := os.ReadFile(path)
		ran.content = string(data)
		if fi, err := os.Stat(path); err == nil && fi.Mode().Perm()&0o100 == 0 && os.PathSeparator == '/' {
			t.Errorf("downloaded ocbox is not executable: %v", fi.Mode())
		}
		if args[0] == "version" {
			return "ocbox " + ran.version + "\nimage x: not present\n", nil
		}
		return "", nil
	}
	return ran
}

func TestSelfUpdate(t *testing.T) {
	srv := updateServer(t, "")
	ran := fakeUpdate(t, srv, "v1.4.0", "v1.5.0")
	f := newFakeDocker(t)
	a, out := f.app()
	if err := a.Update([]string{"--no-pull"}); err != nil {
		t.Fatal(err)
	}
	if len(ran.calls) != 2 || strings.Join(ran.calls[1], " ") != "setup --no-pull" || ran.content != "fake ocbox binary" {
		t.Errorf("calls %v, content %q", ran.calls, ran.content)
	}
	if !strings.Contains(out.String(), "installing ocbox v1.5.0 (was v1.4.0)") {
		t.Errorf("out %q", out.String())
	}

	// the same or an older release: nothing is installed
	for _, v := range []string{"v1.4.0", "v1.3.9"} {
		ran = fakeUpdate(t, srv, "v1.4.0", v)
		a, out = f.app()
		if err := a.Update(nil); err != nil || len(ran.calls) != 1 || !strings.Contains(out.String(), "already the newest release") {
			t.Errorf("%s: %v, calls %v, out %q", v, err, ran.calls, out.String())
		}
	}
	// a build from a checkout with a download address takes the release
	ran = fakeUpdate(t, srv, "v1.4.0-3-gabc1234", "v1.4.0")
	a, _ = f.app()
	if err := a.Update(nil); err != nil || len(ran.calls) != 2 || ran.calls[1][0] != "setup" {
		t.Errorf("checkout build: %v, calls %v", err, ran.calls)
	}
	// what is downloaded must be a release
	ran = fakeUpdate(t, srv, "v1.4.0", "abc1234")
	a, _ = f.app()
	if err := a.Update(nil); err == nil || !strings.Contains(err.Error(), "downloaded ocbox is no release") || len(ran.calls) != 1 {
		t.Errorf("no release: %v, calls %v", err, ran.calls)
	}
}

func TestSelfUpdateRefuses(t *testing.T) {
	f := newFakeDocker(t)
	for _, c := range []struct {
		name, sums, url, want string
	}{
		{"wrong checksum", strings.Repeat("a", 64) + "  " + binaryName() + "\n", "", "checksum of the downloaded ocbox does not match"},
		{"no line", strings.Repeat("a", 64) + "  ocbox-other-arch\n", "", "SHA256SUMS has no line for " + binaryName()},
		{"missing file", "", "/missing/", "download of ocbox failed"},
		{"no address", "", "-", "no download address in this build of ocbox"},
		{"http", "", "http://files.example/", "download address is not https"},
	} {
		srv := updateServer(t, c.sums)
		ran := fakeUpdate(t, srv, "v1.4.0", "v1.5.0")
		switch {
		case c.url == "-":
			DownloadURL = ""
		case strings.HasPrefix(c.url, "http://"):
			DownloadURL = c.url
		case c.url != "":
			DownloadURL = srv.URL + c.url
		}
		a, _ := f.app()
		err := a.Update(nil)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
		if len(ran.calls) != 0 {
			t.Errorf("%s: ran the download: %v", c.name, ran.calls)
		}
	}
	// a temp folder on a file system that runs nothing
	fakeUpdate(t, updateServer(t, ""), "v1.4.0", "v1.5.0")
	runBinary = func(_ *App, path string, _ ...string) (string, error) {
		return "", &os.PathError{Op: "fork/exec", Path: path, Err: fs.ErrPermission}
	}
	a, _ := f.app()
	if err := a.Update(nil); err == nil || !strings.Contains(err.Error(), "mounted noexec? Set TMPDIR") {
		t.Errorf("noexec: %v", err)
	}
	a, _ = f.app()
	if err := a.Update([]string{"--now"}); err == nil || !strings.Contains(err.Error(), "--now") {
		t.Errorf("unknown option: %v", err)
	}
}

func TestUpdateCheck(t *testing.T) {
	oldV, oldT, oldU := Version, ImageTag, DownloadURL
	defer func() { Version, ImageTag, DownloadURL = oldV, oldT, oldU }()
	Version, ImageTag, DownloadURL = "v1.4.0", "", "https://files.example/latest"
	f := newFakeDocker(t)
	f.on("buildx imagetools inspect reg.example/x/opencode-sandbox-proxy:release --format {{json .Image}}", 0, `{"config":{"Labels":{"ocbox-version":"v1.5.0"}}}`+"\n")
	a, out := f.app()
	a.S.Registry = "reg.example/x"
	if err := a.Update([]string{"--check"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "newer ocbox release: v1.5.0") || !strings.Contains(out.String(), "do: ocbox update") || len(f.calls("pull")) != 0 {
		t.Errorf("out %q", out.String())
	}
	Version = "v1.5.0"
	out.Reset()
	if err := a.Update([]string{"--check"}); err != nil || !strings.Contains(out.String(), "ocbox v1.5.0 is the newest release") {
		t.Errorf("newest: %v %q", err, out.String())
	}
	Version = "dev"
	out.Reset()
	if err := a.Update([]string{"--check"}); err != nil || !strings.Contains(out.String(), "not a release build") {
		t.Errorf("dev: %v %q", err, out.String())
	}
	// no answer from the registry is an error here, unlike the daily check
	Version = "v1.4.0"
	f = newFakeDocker(t)
	f.on("buildx imagetools inspect", 1, "")
	a, _ = f.app()
	a.S.Registry = "reg.example/x"
	if err := a.Update([]string{"--check"}); err == nil || !strings.Contains(err.Error(), "registry did not name its newest release") {
		t.Errorf("no answer: %v", err)
	}
}

func TestUpdateRedirectStaysHTTPS(t *testing.T) {
	r, _ := http.NewRequest("GET", "http://files.example/ocbox", nil)
	if err := httpsOnly(r, nil); err == nil {
		t.Error("redirect to http accepted")
	}
	r, _ = http.NewRequest("GET", "https://objects.example/ocbox", nil)
	if err := httpsOnly(r, nil); err != nil {
		t.Errorf("redirect to https refused: %v", err)
	}
}
