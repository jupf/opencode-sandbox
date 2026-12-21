package oc

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// `ocbox update` gets the newest release of ocbox from the place the
// installers download from (DownloadURL, built in by CI), checks it against
// SHA256SUMS from the same place and runs its `ocbox setup`: that replaces the
// installed ocbox (on Windows also while a session runs) and pulls the images
// of the new version. A release runs only the images of its own version, so
// this is how newer images arrive. `ocbox update --check` only asks the
// registry, like the daily check at a session start.
//
// The checksum comes from the same place as the program: it finds a broken
// download, not one that was swapped there (the same holds for the
// installers).

const (
	updateDownloadLimit = 10 * time.Minute
	updateMaxBinary     = 256 << 20
)

// updateHTTP downloads; tests replace it with a client for their server.
// A redirect (GitHub Releases has one for every file) must stay on https.
var updateHTTP = &http.Client{Timeout: updateDownloadLimit, CheckRedirect: httpsOnly}

func httpsOnly(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" {
		return errors.New("redirect away from https: " + req.URL.Redacted())
	}
	if len(via) >= 10 {
		return errors.New("too many redirects")
	}
	return nil
}

// runBinary runs a downloaded ocbox; tests replace it.
var runBinary = func(a *App, path string, args ...string) (string, error) {
	cmd := exec.Command(path, args...)
	if len(args) > 0 && args[0] == "version" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd = exec.CommandContext(ctx, path, args...)
		out, err := cmd.Output()
		return string(out), err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = a.stdin(), a.Stdout, a.Stderr
	return "", cmd.Run()
}

// binaryName is the file of this platform in the download folder.
func binaryName() string {
	name := "ocbox-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

// Update implements `ocbox update [--check] [--no-pull]`.
func (a *App) Update(args []string) error {
	check, noPull := false, false
	for _, arg := range args {
		switch arg {
		case "--check":
			check = true
		case "--no-pull":
			noPull = true
		default:
			return usageError("update", "unknown option %q", arg)
		}
	}
	if check {
		return a.updateCheck()
	}
	return a.selfUpdate(noPull)
}

// updateCheck says whether the registry has a newer release than this ocbox.
func (a *App) updateCheck() error {
	if ImageTag != "" || !releaseVersion.MatchString(Version) {
		a.say("not a release build: ocbox %s runs the newest images", Version)
		return nil
	}
	if a.S.Registry == "" {
		return note("releases unknown without a registry").do("ocbox update gets the newest release anyway")
	}
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	var latest string
	a.slow("asking the registry for the newest release", func() { latest, err = a.latestRelease(d) })
	if err != nil {
		return note("registry did not name its newest release").at(err.Error())
	}
	if versionLess(Version, latest) {
		a.report(note("newer ocbox release: %s", latest).at("this ocbox: " + Version).do("ocbox update"))
		return nil
	}
	a.say("ocbox %s is the newest release", Version)
	return nil
}

func (a *App) selfUpdate(noPull bool) error {
	base := strings.TrimSuffix(DownloadURL, "/")
	if base == "" {
		return note("no download address in this build of ocbox").
			do("update the checkout and build again (make build), or run the installer of your team")
	}
	if !strings.HasPrefix(base, "https://") {
		return note("download address is not https: %s", visible(base)).do("run the installer of your team")
	}
	tmp, err := os.MkdirTemp("", "ocbox-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	name := binaryName()
	bin := filepath.Join(tmp, name)
	a.info("downloading %s from %s", name, base)
	sum, err := download(base+"/"+name, bin)
	if err != nil {
		return note("download of ocbox failed").at(err.Error()).do("check the network, or run the installer of your team")
	}
	sums := filepath.Join(tmp, "SHA256SUMS")
	if _, err := download(base+"/SHA256SUMS", sums); err != nil {
		return note("download of SHA256SUMS failed").at(err.Error())
	}
	want, err := checksumOf(sums, name)
	if err != nil {
		return err
	}
	if want != sum {
		return note("checksum of the downloaded ocbox does not match").at("SHA256SUMS: "+want, "download:   "+sum)
	}
	if err := os.Chmod(bin, 0o755); err != nil {
		return err
	}
	out, err := runBinary(a, bin, "version")
	if err != nil {
		m := note("downloaded ocbox does not run").at(err.Error())
		if errors.Is(err, fs.ErrPermission) {
			m = m.do("is %s mounted noexec? Set TMPDIR to another folder and try again", os.TempDir())
		}
		return m
	}
	first, _, _ := strings.Cut(out, "\n")
	got := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(first), "ocbox "))
	if !releaseVersion.MatchString(got) {
		return note("downloaded ocbox is no release: %s", visible(got)).at(base)
	}
	if releaseVersion.MatchString(Version) && ImageTag == "" && !versionLess(Version, got) {
		a.info("already the newest release: %s (download: %s)", Version, got)
		return nil
	}
	a.info("installing ocbox %s (was %s)", got, Version)
	setup := []string{"setup"}
	if noPull {
		setup = append(setup, "--no-pull")
	}
	if _, err := runBinary(a, bin, setup...); err != nil {
		return note("setup of the new ocbox failed").at(err.Error()).do("run the installer of your team")
	}
	return nil
}

// download writes url to path and returns the SHA-256 of what it wrote.
func download(url, path string) (string, error) {
	resp, err := updateHTTP.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("answer %s for %s", resp.Status, url)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, updateMaxBinary+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	if n > updateMaxBinary {
		return "", fmt.Errorf("download larger than %d MiB: %s", updateMaxBinary>>20, url)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// checksumOf reads the hash of name from a sha256sum file.
func checksumOf(path, name string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			return strings.ToLower(fields[0]), nil
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", errors.New("SHA256SUMS has no line for " + name)
}
