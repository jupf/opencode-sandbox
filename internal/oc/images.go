package oc

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Which image runs.
//
// The images are what isolates a session: the proxy enforces the allowlist,
// the LLM gateway holds the key of the LLM server. But the name of an image
// is only a pointer, and Docker moves it without a word: `docker compose
// build` in any project whose compose file names our image, `docker load`,
// `docker tag`. The ID of an image is the hash of its content.
//
// So ocbox records the ID of every image that it builds or pulls, compares
// before it starts anything, and starts the ID and not the name: what was
// compared is what runs. An image with another ID starts only after a yes.
//
// This does not stop someone who controls Docker or the files of this user:
// they can change this record, ocbox itself, or an image under its ID.
// docs/security/images.md says so.

// knownImage is what ocbox knows about an image name.
type knownImage struct {
	ID    string    `json:"id"`
	From  string    `json:"from"`
	Since time.Time `json:"since"`
	// Before are earlier IDs of the name, the newest first: a container that
	// kept running because of open sessions still has one of them.
	Before []string `json:"before,omitempty"`
}

// where a recorded ID comes from
const (
	fromBuild = "build"
	fromPull  = "pull"
	fromUser  = "user" // confirmed by the user (confirmImages)
)

// earlierImages is how many earlier IDs of a name are kept.
const earlierImages = 5

func imagesFile(dataDir string) string { return filepath.Join(dataDir, "images.json") }

// loadKnownImages reads the record. One that is missing or cannot be read is
// empty: every image is then unknown, and the start asks.
func loadKnownImages(dataDir string) map[string]knownImage {
	known := map[string]knownImage{}
	if data, err := os.ReadFile(imagesFile(dataDir)); err == nil {
		if json.Unmarshal(data, &known) != nil || known == nil {
			return map[string]knownImage{}
		}
	}
	return known
}

// recordImage notes that name stands for id from now on, for this process
// (imageID) and for later ones.
func (a *App) recordImage(name, id, from string) {
	a.useImage(name, id)
	known := loadKnownImages(a.S.DataDir)
	old := known[name]
	k := knownImage{ID: id, From: from, Since: time.Now().UTC().Truncate(time.Second)}
	for _, b := range append([]string{old.ID}, old.Before...) {
		if b != "" && b != id && len(k.Before) < earlierImages {
			k.Before = append(k.Before, b)
		}
	}
	known[name] = k
	// the tag of a project image holds the hash of its content: a new
	// version has a new name, and ocbox removes the old image
	if project := projectOfImage(name); project != "" {
		for n := range known {
			if n != name && projectOfImage(n) == project {
				delete(known, n)
			}
		}
	}
	data, err := json.MarshalIndent(known, "", "  ")
	if err == nil {
		err = writePrivate(imagesFile(a.S.DataDir), string(data)+"\n")
	}
	if err != nil {
		a.caution(note("image IDs not recorded: the next start asks for them").at(err.Error()))
	}
}

// projectOfImage is the name of a project image without the hash of its
// version, "" for any other image.
func projectOfImage(name string) string {
	i := strings.LastIndex(name, "-")
	if !strings.HasPrefix(name, ProjectImageRepo+":") || i < 0 {
		return ""
	}
	return name[:i]
}

func (a *App) useImage(name, id string) {
	if a.imageIDs == nil {
		a.imageIDs = map[string]string{}
	}
	a.imageIDs[name] = id
}

// localImageID is the ID of the image name stands for in Docker right now,
// "" without one.
func localImageID(d *Docker, name string) string {
	id, err := d.Output(false, "image", "inspect", "-f", "{{.Id}}", name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(id)
}

// strangeImage is an image whose ID ocbox did not record.
type strangeImage struct{ name, id, recorded string }

func (s strangeImage) line() string {
	was := "first seen"
	if s.recorded != "" {
		was = "was " + shortID(s.recorded)
	}
	return s.name + "  (" + shortID(s.id) + ", " + was + ")"
}

// shortID is an image ID in the length docker shows.
func shortID(id string) string {
	algo, hash, ok := strings.Cut(id, ":")
	if !ok || len(hash) <= 12 {
		return visible(id)
	}
	return visible(algo + ":" + hash[:12])
}

// checkImages makes sure that every image is there (with a registry it pulls
// a missing one) and is the one ocbox built or pulled. It asks one question
// for all that are not. After it, imageID answers without a call of docker,
// so what a command starts is what was checked at its beginning.
func (a *App) checkImages(d *Docker, names ...string) error {
	var known map[string]knownImage
	var strange []strangeImage
	for _, name := range names {
		if a.imageIDs[name] != "" || slices.ContainsFunc(strange, func(s strangeImage) bool { return s.name == name }) {
			continue
		}
		id := localImageID(d, name)
		if id == "" {
			if err := a.getImage(d, name); err != nil {
				return err
			}
			continue
		}
		if known == nil {
			known = loadKnownImages(a.S.DataDir)
		}
		if known[name].ID != id {
			strange = append(strange, strangeImage{name, id, known[name].ID})
			continue
		}
		a.useImage(name, id)
	}
	if len(strange) == 0 {
		return nil
	}
	return a.confirmImages(strange)
}

// imageID is the ID to start for an image name, checked by checkImages.
func (a *App) imageID(d *Docker, name string) (string, error) {
	if err := a.checkImages(d, name); err != nil {
		return "", err
	}
	return a.imageIDs[name], nil
}

// infraImages are the images of proxy, LLM gateway and fetcher.
func (a *App) infraImages() []string {
	images := []string{a.S.ImageProxy(), a.S.ImageLLM()}
	if a.S.Fetch {
		images = append(images, a.S.ImageFetch())
	}
	return images
}

// getImage pulls an image that is missing, or says how to get it.
func (a *App) getImage(d *Docker, name string) error {
	if a.S.Registry != "" {
		return a.pullImage(d, name)
	}
	variant := ""
	for _, v := range Variants {
		if a.S.ImageMain(v) == name {
			variant = v
		}
	}
	missing := note("image missing").at(name).do("%s", a.imageAdvice(variant))
	if a.checkout() == "" {
		missing.at("to pull it, set the registry: OCBOX_REGISTRY in " + filepath.Join(a.S.ConfigDir, "settings"))
	}
	return missing
}

// pullImage pulls an image and records what came.
func (a *App) pullImage(d *Docker, name string) error {
	if err := d.Run("pull", name); err != nil {
		return err
	}
	id := localImageID(d, name)
	if id == "" {
		return note("image missing after the pull").at(name)
	}
	a.recordImage(name, id, fromPull)
	return nil
}

// confirmImages asks whether images ocbox did not build or pull may run.
func (a *App) confirmImages(strange []strangeImage) error {
	lines := make([]string, len(strange))
	for i, s := range strange {
		lines[i] = s.line()
	}
	unknown := note("images not built or pulled by ocbox (%d)", len(strange)).at(lines...).why("warnings")
	if !a.interactive() {
		return unknown.do("%s; if you built or loaded them yourself: start ocbox in a terminal and answer y", a.imageAdvice(""))
	}
	a.caution(unknown.do("answer y only if you built or loaded them yourself, otherwise: %s", a.imageAdvice("")))
	fmt.Fprint(a.Stderr, "Use these images from now on? [y/N] ")
	line, _ := bufio.NewReader(a.stdin()).ReadString('\n')
	if !isYes(strings.TrimSpace(line)) {
		return note("images not confirmed: nothing started").do("%s", a.imageAdvice(""))
	}
	for _, s := range strange {
		a.recordImage(s.name, s.id, fromUser)
	}
	return nil
}

// builtID runs a `docker build` and returns the ID of what it built. The ID
// comes from the build itself: a look at the name afterwards could find what
// something else has put there in between. build gets the arguments to add.
func (a *App) builtID(build func(idArgs ...string) error) (string, error) {
	// not the temp folder: docker as a snap has one of its own
	dir := filepath.Join(a.S.DataDir, "run")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "image-id-*")
	if err != nil {
		return "", err
	}
	f.Close()
	defer os.Remove(f.Name())
	if err := build("--iidfile", f.Name()); err != nil {
		return "", err
	}
	data, err := os.ReadFile(f.Name())
	id := strings.TrimSpace(string(data))
	if err != nil || !strings.HasPrefix(id, "sha256:") {
		return "", errors.New("docker build gave no image ID")
	}
	return id, nil
}

// imagesOrigin says for doctor where the images come from that ocbox starts.
func (a *App) imagesOrigin(names []string) string {
	known := loadKnownImages(a.S.DataDir)
	var confirmed []string
	for _, n := range names {
		if known[n].From == fromUser {
			confirmed = append(confirmed, n)
		}
	}
	if len(confirmed) > 0 {
		return "as recorded; not built or pulled by ocbox, but confirmed by you: " + strings.Join(confirmed, ", ")
	}
	return "as recorded, all built or pulled by ocbox (good)"
}
