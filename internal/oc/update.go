package oc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Image updates.
//
// The images are shared by all projects on the machine: one pull serves
// every project that uses the same variant. `ocbox pull` without a variant
// pulls proxy, fetcher and every variant that is present locally (the six
// variants together are several GB, and most people use one or two).
//
// Nobody runs `ocbox pull` on a hunch, so a session start asks the registry at
// most once a day whether it has something newer for the images this start
// uses, and offers to pull. Only digests are compared, nothing is downloaded
// without a yes.
//
// A release build of ocbox runs only the images released with it (see
// imageTag), so newer images come with a newer ocbox. The same check reads
// the version label of the proxy image under the tag ReleaseTag, which CI
// moves to every new release, and names a newer ocbox: the installer updates
// the binary, ocbox itself does not.

const (
	updateCheckEvery = 24 * time.Hour
	updateCheckRetry = time.Hour // after a check that failed (no network, no buildx)
	updateCheckLimit = 6 * time.Second
)

// localVariants are the variants whose image is present on this machine.
func (a *App) localVariants(d *Docker) []string {
	var vs []string
	for _, v := range Variants {
		if d.Exists("image", a.S.ImageMain(v)) {
			vs = append(vs, v)
		}
	}
	return vs
}

// Pull pulls the images from the registry: proxy, fetcher and the given
// variant, or without one every variant that is present locally (none yet:
// the default variant). Proxy and fetcher restart with their new images when
// no session is running.
func (a *App) Pull(variant string) error {
	d, err := a.dockerCLI()
	if err != nil {
		return err
	}
	if a.S.Registry == "" {
		return note("no registry to pull from").do("set OCBOX_REGISTRY in the settings file")
	}
	variants := []string{variant}
	if variant == "" {
		if variants = a.localVariants(d); len(variants) == 0 {
			variants = []string{a.S.DefaultVariant}
		}
	}
	images := []string{a.S.ImageProxy(), a.S.ImageFetch(), a.S.ImageLLM()}
	for _, v := range variants {
		if !validVariant(v) {
			return unknownVariant(v)
		}
		images = append(images, a.S.ImageMain(v))
	}
	for _, img := range images {
		if err := a.pullImage(d, img); err != nil {
			return err
		}
	}
	a.info("pulled: proxy, fetcher, LLM gateway and %s", strings.Join(variants, ", "))
	a.restartStaleInfra(d)
	return nil
}

// restartStaleInfra restarts proxy and fetcher when they run an older image
// than the one their tag names now. With a session running it only says so:
// a restart would cut that session's downloads and waiting web requests.
func (a *App) restartStaleInfra(d *Docker) {
	stale := false
	for name, image := range map[string]string{ProxyName: a.S.ImageProxy(), FetchName: a.S.ImageFetch(), FetchEgressName: a.S.ImageFetch(), LLMName: a.S.ImageLLM()} {
		if !d.Running(name) {
			continue
		}
		runs, err1 := d.Output(false, "inspect", "-f", "{{.Image}}", name)
		has, err2 := d.Output(false, "image", "inspect", "-f", "{{.Id}}", image)
		if err1 == nil && err2 == nil && strings.TrimSpace(runs) != strings.TrimSpace(has) {
			stale = true
		}
	}
	if !stale {
		return
	}
	if out, _ := d.Output(false, "ps", "-q", "--filter", "label=ocbox-sandbox-session=1"); strings.TrimSpace(out) != "" {
		a.tell(note("old images still running: sessions are running").at("proxy, fetcher or LLM gateway").
			do("ocbox restart, when the sessions are done"))
		return
	}
	_ = d.Quiet(append([]string{"rm", "-f"}, allInfra...)...)
	if err := a.Up(); err != nil {
		a.caution(note("restarting proxy, fetcher and LLM gateway failed").at(err.Error()).do("ocbox up"))
		return
	}
	a.info("proxy, fetcher and LLM gateway restarted with the new images")
}

// outputTimeout runs docker like Output, but gives up after the context ends.
func (d *Docker) outputTimeout(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, d.Path, args...).Output()
	return string(out), wrap(args, err)
}

// imageOutdated reports whether the registry has another image under the
// tag than the local one. err: could not tell (no network, no buildx plugin,
// image built locally).
func imageOutdated(ctx context.Context, d *Docker, image string) (bool, error) {
	local, err := d.outputTimeout(ctx, "image", "inspect", "-f", "{{json .RepoDigests}}", image)
	if err != nil {
		return false, err
	}
	var digests []string
	if json.Unmarshal([]byte(local), &digests) != nil || len(digests) == 0 {
		return false, errors.New("no registry digest (built locally?)")
	}
	remote, err := d.outputTimeout(ctx, "buildx", "imagetools", "inspect", image, "--format", "{{json .Manifest}}")
	if err != nil {
		return false, err
	}
	var m struct {
		Digest string `json:"digest"`
	}
	if json.Unmarshal([]byte(remote), &m) != nil || !strings.HasPrefix(m.Digest, "sha256:") {
		return false, errors.New("no digest in the registry's answer")
	}
	for _, dg := range digests {
		if strings.HasSuffix(dg, "@"+m.Digest) {
			return false, nil
		}
	}
	return true, nil
}

// outdatedImages checks proxy, fetcher and the image of variant against the
// registry within updateCheckLimit.
func (a *App) outdatedImages(d *Docker, variant string) (outdated []string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), updateCheckLimit)
	defer cancel()
	for _, img := range []string{a.S.ImageMain(variant), a.S.ImageProxy(), a.S.ImageFetch(), a.S.ImageLLM()} {
		old, e := imageOutdated(ctx, d, img)
		if e != nil {
			return nil, e
		}
		if old {
			outdated = append(outdated, img)
		}
	}
	return outdated, nil
}

func (a *App) updateStamp() string { return filepath.Join(a.S.DataDir, "update-check") }

// offerUpdate runs before a session: at most once a day it asks the registry
// for newer images and offers to pull them. A "no" holds until the next
// check. Silent when there is no registry, no terminal or no answer from
// the registry.
func (a *App) offerUpdate(d *Docker, variant string) {
	if !a.S.UpdateCheck || a.S.Registry == "" || !a.interactive() {
		return
	}
	now := time.Now()
	if data, err := os.ReadFile(a.updateStamp()); err == nil {
		if next, err := time.Parse(time.RFC3339, strings.TrimSpace(string(data))); err == nil && now.Before(next) {
			return
		}
	}
	var outdated []string
	var err error
	a.slow("asking the registry for newer images", func() { outdated, err = a.outdatedImages(d, variant) })
	next := now.Add(updateCheckEvery)
	if err != nil {
		next = now.Add(updateCheckRetry)
	}
	if e := os.MkdirAll(a.S.DataDir, 0o700); e == nil {
		_ = os.WriteFile(a.updateStamp(), []byte(next.Format(time.RFC3339)+"\n"), 0o600)
	}
	if v := a.newerRelease(d); v != "" {
		a.tell(note("newer ocbox release: %s", v).at("this ocbox: "+Version).do("%s", updateHint()))
	}
	if len(outdated) == 0 {
		return
	}
	a.tell(note("newer images in the registry (%d)", len(outdated)).at(outdated...))
	fmt.Fprint(a.Stderr, "Pull now (all variants you have, proxy, fetcher and LLM gateway)? [y/N] ")
	line, _ := bufio.NewReader(a.stdin()).ReadString('\n')
	if !isYes(strings.TrimSpace(line)) {
		a.info("not pulled: ocbox asks again tomorrow (any time: ocbox pull)")
		return
	}
	if err := a.Pull(""); err != nil {
		a.caution(note("pull failed: starting with the images you have").at(err.Error()))
	}
}

// newerRelease is the version of the newest ocbox release in the registry when
// it is newer than this one, else empty (not a release build, no answer,
// no label).
func (a *App) newerRelease(d *Docker) string {
	if ImageTag != "" || !releaseVersion.MatchString(Version) {
		return ""
	}
	v, err := a.latestRelease(d)
	if err != nil || !versionLess(Version, v) {
		return ""
	}
	return v
}

// latestRelease is the version label of the proxy image under ReleaseTag.
func (a *App) latestRelease(d *Docker) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), updateCheckLimit)
	defer cancel()
	image := a.S.registryPrefix() + "opencode-sandbox-proxy:" + ReleaseTag
	out, err := d.outputTimeout(ctx, "buildx", "imagetools", "inspect", image, "--format", "{{json .Image}}")
	if err != nil {
		return "", err
	}
	v := releaseLabel([]byte(out))
	if !releaseVersion.MatchString(v) {
		return "", fmt.Errorf("no release in label %s of %s", VersionLabel, image)
	}
	return v, nil
}

// releaseLabel reads VersionLabel from the image config that
// `buildx imagetools inspect --format '{{json .Image}}'` prints: one config,
// or for an image of several platforms one per platform.
func releaseLabel(data []byte) string {
	type config struct {
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"config"`
	}
	var one config
	if json.Unmarshal(data, &one) == nil && one.Config.Labels[VersionLabel] != "" {
		return one.Config.Labels[VersionLabel]
	}
	var many map[string]config
	if json.Unmarshal(data, &many) == nil {
		for _, c := range many {
			if v := c.Config.Labels[VersionLabel]; v != "" {
				return v
			}
		}
	}
	return ""
}

// versionLess compares two release versions (vX.Y.Z).
func versionLess(a, b string) bool {
	pa, pb := strings.Split(a[1:], "."), strings.Split(b[1:], ".")
	for i := 0; i < 3; i++ {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		if x != y {
			return x < y
		}
	}
	return false
}

// updateHint is how to get a newer release with this build.
func updateHint() string {
	if DownloadURL != "" {
		return "ocbox update (gets it and the images that belong to it)"
	}
	return "run the installer again (install.sh or install.cmd), it updates ocbox and pulls its images"
}
