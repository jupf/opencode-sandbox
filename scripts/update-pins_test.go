// Package scripts holds the tests of scripts that run without Docker.
package scripts

import (
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// A registry as update-pins.sh sees it: tags, manifests, and for some images
// a token for reading without an account.
type registry struct {
	t   *testing.T
	srv *httptest.Server

	mu        sync.Mutex
	manifests map[string]string   // "repo:tag" -> what the tag points to
	tags      map[string][]string // repo -> its tags
	token     map[string]bool     // repos that want a token
	pageSize  int                 // tags per page, 0: all on one
	named     map[string]string   // "repo:tag" -> another digest in the header
	typed     map[string]string   // "repo:tag" -> another content type
	asked     []string
}

func newRegistry(t *testing.T) *registry {
	r := &registry{
		t:         t,
		manifests: map[string]string{},
		tags:      map[string][]string{},
		token:     map[string]bool{},
		named:     map[string]string{},
		typed:     map[string]string{},
	}
	r.srv = httptest.NewTLSServer(http.HandlerFunc(r.serve))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *registry) host() string { return strings.TrimPrefix(r.srv.URL, "https://") }

// push lets a tag point to new content and returns its digest.
func (r *registry) push(repo, tag, content string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	body := fmt.Sprintf(`{"schemaVersion":2,"content":%q}`, repo+":"+tag+" "+content)
	if _, known := r.manifests[repo+":"+tag]; !known {
		r.tags[repo] = append(r.tags[repo], tag)
	}
	r.manifests[repo+":"+tag] = body
	return digestOf(body)
}

func digestOf(body string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body)))
}

// set changes how the registry answers. The server reads the same fields
// from its own goroutines.
func (r *registry) set(change func(r *registry)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	change(r)
}

// paths are the paths the script asked for so far.
func (r *registry) paths() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.asked...)
}

func (r *registry) askedFor(part string) bool {
	for _, path := range r.paths() {
		if strings.Contains(path, part) {
			return true
		}
	}
	return false
}

func (r *registry) serve(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asked = append(r.asked, req.URL.Path)
	path := req.URL.Path
	switch {
	case path == "/token":
		repo := strings.TrimSuffix(strings.TrimPrefix(req.URL.Query().Get("scope"), "repository:"), ":pull")
		if req.URL.Query().Get("service") != "registry.test" || !r.token[repo] {
			http.Error(w, "no token for this", http.StatusBadRequest)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"token": "token-for-" + repo})
	case strings.HasPrefix(path, "/v2/") && strings.HasSuffix(path, "/tags/list"):
		repo := strings.TrimSuffix(strings.TrimPrefix(path, "/v2/"), "/tags/list")
		if !r.allowed(w, req, repo) {
			return
		}
		tags := append([]string(nil), r.tags[repo]...)
		sort.Strings(tags)
		if last := req.URL.Query().Get("last"); last != "" {
			for len(tags) > 0 && tags[0] <= last {
				tags = tags[1:]
			}
		}
		if r.pageSize > 0 && len(tags) > r.pageSize {
			tags = tags[:r.pageSize]
			w.Header().Set("Link", fmt.Sprintf(`</v2/%s/tags/list?last=%s&n=1000>; rel="next"`, repo, tags[len(tags)-1]))
		}
		json.NewEncoder(w).Encode(map[string]any{"name": repo, "tags": tags})
	case strings.HasPrefix(path, "/v2/") && strings.Contains(path, "/manifests/"):
		repo, tag, _ := strings.Cut(strings.TrimPrefix(path, "/v2/"), "/manifests/")
		if !r.allowed(w, req, repo) {
			return
		}
		body, ok := r.manifests[repo+":"+tag]
		if !ok {
			http.NotFound(w, req)
			return
		}
		if !strings.Contains(req.Header.Get("Accept"), "application/vnd.oci.image.index.v1+json") {
			// what a registry does without the list of formats: an old one
			// with another digest
			body = `{"schemaVersion":1}`
			w.Header().Set("Content-Type", "application/vnd.docker.distribution.manifest.v1+prettyjws")
		} else if other := r.typed[repo+":"+tag]; other != "" {
			w.Header().Set("Content-Type", other)
		} else {
			w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
		}
		digest := digestOf(body)
		if other := r.named[repo+":"+tag]; other != "" {
			digest = other
		}
		w.Header().Set("Docker-Content-Digest", digest)
		w.Write([]byte(body))
	// the two other servers of the script: no release of anything, and a Go
	// that leaves the go line as it is
	case strings.HasPrefix(path, "/repos/"):
		w.Write([]byte("[]"))
	case path == "/go":
		w.Write([]byte(req.URL.Query().Get("versions")))
	default:
		http.NotFound(w, req)
	}
}

func (r *registry) allowed(w http.ResponseWriter, req *http.Request, repo string) bool {
	if !r.token[repo] || req.Header.Get("Authorization") == "Bearer token-for-"+repo {
		return true
	}
	w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s/token",service="registry.test",scope="repository:%s:pull"`, r.srv.URL, repo))
	http.Error(w, "token needed", http.StatusUnauthorized)
	return false
}

// A copy of what the script reads and writes, with images of the test
// registry in place of those of real registries.
type checkout struct {
	t    *testing.T
	reg  *registry
	dir  string
	seen string
	env  []string
}

var registryImage = regexp.MustCompile(`(?m)^FROM +[^ /]*[.:][^ /]*/.*\n`)

func newCheckout(t *testing.T, reg *registry, pins ...string) *checkout {
	if runtime.GOOS == "windows" {
		t.Skip("scripts/update-pins.sh needs a POSIX shell")
	}
	for _, tool := range []string{"sh", "curl", "jq", "sha256sum", "awk", "sed"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("scripts/update-pins.sh needs %s", tool)
		}
	}
	if exec.Command("date", "-u", "-d", "-3 days", "+%s").Run() != nil {
		t.Skip("scripts/update-pins.sh needs GNU date")
	}
	c := &checkout{t: t, reg: reg, dir: t.TempDir()}
	c.seen = filepath.Join(c.dir, "seen")
	files := []string{
		"scripts/update-pins.sh", "go.mod", ".github/workflows/ci.yml",
		"image/Dockerfile", "fetch/Dockerfile", "proxy/Dockerfile", "llm/Dockerfile", "tools/Dockerfile",
	}
	examples, err := filepath.Glob(filepath.Join("..", "ci", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, example := range examples {
		files = append(files, "ci/"+filepath.Base(example))
	}
	for _, file := range files {
		data, err := os.ReadFile(filepath.Join("..", filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(file) == "Dockerfile" {
			data = registryImage.ReplaceAll(data, nil)
		}
		if file == "tools/Dockerfile" {
			for i, pin := range pins {
				data = append(data, fmt.Sprintf("FROM %s/%s AS test%d\n", reg.host(), pin, i)...)
			}
		}
		target := filepath.Join(c.dir, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, data, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	ca := filepath.Join(c.dir, "ca.pem")
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: reg.srv.Certificate().Raw})
	if err := os.WriteFile(ca, cert, 0o644); err != nil {
		t.Fatal(err)
	}
	// the go line stays: the oldest Go with fixes is the one of go.mod
	mod, err := os.ReadFile(filepath.Join("..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	line := regexp.MustCompile(`(?m)^go (\d+)\.(\d+)`).FindStringSubmatch(string(mod))
	if line == nil {
		t.Fatal("go.mod has no go line")
	}
	var minor int
	fmt.Sscan(line[2], &minor)
	versions := fmt.Sprintf(`[{"version":"go%s.%d.0","stable":true},{"version":"go%s.%d.7","stable":true}]`, line[1], minor+1, line[1], minor)
	// No proxy and no certificates of the machine: the script reaches the
	// test registry and nothing else.
	c.env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + c.dir,
		"TMPDIR=" + c.dir,
		"CURL_CA_BUNDLE=" + ca,
		"GITHUB_API=" + reg.srv.URL,
		"GO_DL=" + reg.srv.URL + "/go?versions=" + strings.NewReplacer(`"`, "%22", "{", "%7B", "}", "%7D", "[", "%5B", "]", "%5D").Replace(versions),
	}
	return c
}

// run starts the script and returns what it prints as changes, its notes and
// whether it ended without an error.
func (c *checkout) run(args ...string) (changes, notes string, ok bool) {
	c.t.Helper()
	cmd := exec.Command("sh", append([]string{"scripts/update-pins.sh"}, args...)...)
	cmd.Dir = c.dir
	cmd.Env = c.env
	var out, errs strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	return out.String(), errs.String(), err == nil
}

// withSeen keeps what was seen in a file, as the workflow does.
func (c *checkout) withSeen(lines ...string) *checkout {
	c.t.Helper()
	if err := os.WriteFile(c.seen, []byte(strings.Join(lines, "")), 0o644); err != nil {
		c.t.Fatal(err)
	}
	c.env = append(c.env, "SEEN_FILE="+c.seen)
	return c
}

// sawAt is a line of the file: the tag showed this digest for the first time
// so many days ago.
func (c *checkout) sawAt(ref, digest string, daysAgo int) string {
	when := time.Now().UTC().Add(-time.Duration(daysAgo) * 24 * time.Hour).Add(-time.Minute)
	return fmt.Sprintf("%s/%s %s %s\n", c.reg.host(), ref, digest, when.Format("2006-01-02T15:04:05Z"))
}

func (c *checkout) read(file string) string {
	c.t.Helper()
	data, err := os.ReadFile(filepath.Join(c.dir, filepath.FromSlash(file)))
	if err != nil {
		c.t.Fatal(err)
	}
	return string(data)
}

func (c *checkout) write(file, content string) {
	c.t.Helper()
	if err := os.WriteFile(filepath.Join(c.dir, filepath.FromSlash(file)), []byte(content), 0o644); err != nil {
		c.t.Fatal(err)
	}
}

func TestUpdatePinsWaitsForAnImage(t *testing.T) {
	reg := newRegistry(t)
	old := reg.push("tool/scan", "v1.2.3-slim", "first")
	fresh := reg.push("tool/scan", "v1.2.4-slim", "first")
	c := newCheckout(t, reg, "tool/scan:v1.2.3-slim@"+old).withSeen()

	changes, notes, ok := c.run()
	if !ok {
		t.Fatalf("the script failed:\n%s", notes)
	}
	if strings.Contains(changes, "tool/scan") {
		t.Errorf("a tag seen for the first time was taken:\n%s", changes)
	}
	if !strings.Contains(c.read("tools/Dockerfile"), "tool/scan:v1.2.3-slim@"+old+" AS test0") {
		t.Errorf("the pin changed:\n%s", c.read("tools/Dockerfile"))
	}
	if !strings.Contains(notes, "tool/scan:v1.2.4-slim waits") {
		t.Errorf("the script does not say what waits:\n%s", notes)
	}
	// what it saw is kept for the next run
	if seen := c.read("seen"); !strings.Contains(seen, reg.host()+"/tool/scan:v1.2.4-slim "+fresh+" ") {
		t.Errorf("the new tag is not in the file:\n%s", seen)
	}

	// The same file three days later: now it is old enough.
	lines := strings.Split(strings.TrimSpace(c.read("seen")), "\n")
	for i, line := range lines {
		fields := strings.Fields(line)
		lines[i] = c.sawAt(strings.TrimPrefix(fields[0], reg.host()+"/"), fields[1], 3)
	}
	c.withSeen(lines...)
	changes, notes, ok = c.run()
	if !ok {
		t.Fatalf("the script failed:\n%s", notes)
	}
	if !strings.Contains(changes, "tool/scan v1.2.3-slim -> v1.2.4-slim\n") {
		t.Errorf("the change is not named:\n%s", changes)
	}
	if !strings.Contains(c.read("tools/Dockerfile"), "FROM "+reg.host()+"/tool/scan:v1.2.4-slim@"+fresh+" AS test0\n") {
		t.Errorf("the pin did not change:\n%s", c.read("tools/Dockerfile"))
	}
}

func TestUpdatePinsLeavesTheRestOfTheDockerfiles(t *testing.T) {
	reg := newRegistry(t)
	old := reg.push("tool/scan", "v1.2.3-slim", "first")
	fresh := reg.push("tool/scan", "v1.2.4-slim", "first")
	c := newCheckout(t, reg, "tool/scan:v1.2.3-slim@"+old)
	c.withSeen(c.sawAt("tool/scan:v1.2.4-slim", fresh, 5))
	// Docker Hub also has names with a slash, and lines can start with a flag
	c.write("tools/Dockerfile", c.read("tools/Dockerfile")+
		"FROM vendor/tool:1.2.3@"+old+" AS hub\n"+
		"FROM --platform=$BUILDPLATFORM vendor/tool:1.2.3@"+old+" AS hub2\n")
	before := map[string]string{}
	for _, file := range []string{"image/Dockerfile", "fetch/Dockerfile", "proxy/Dockerfile", "llm/Dockerfile", "tools/Dockerfile"} {
		before[file] = c.read(file)
	}
	if !strings.Contains(before["image/Dockerfile"]+before["fetch/Dockerfile"]+before["proxy/Dockerfile"], "@sha256:") {
		t.Fatal("the Dockerfiles of the repo pin no image of Docker Hub, the test has nothing to compare")
	}
	if _, notes, ok := c.run(); !ok {
		t.Fatalf("the script failed:\n%s", notes)
	}
	for file, was := range before {
		want := strings.Replace(was, "tool/scan:v1.2.3-slim@"+old, "tool/scan:v1.2.4-slim@"+fresh, 1)
		if got := c.read(file); got != want {
			t.Errorf("%s changed in more than the one image:\n%s", file, got)
		}
	}
	// An image without a registry in its name is on Docker Hub. The script
	// asks nobody about it.
	for _, path := range reg.paths() {
		if strings.HasPrefix(path, "/v2/") && !strings.HasPrefix(path, "/v2/tool/scan/") {
			t.Errorf("the script asked for %s", path)
		}
	}
}

func TestUpdatePinsReadsALineWithAFlag(t *testing.T) {
	reg := newRegistry(t)
	old := reg.push("tool/scan", "1.0.0", "first")
	fresh := reg.push("tool/scan", "1.0.1", "first")
	c := newCheckout(t, reg)
	c.withSeen(c.sawAt("tool/scan:1.0.1", fresh, 5))
	line := "FROM --platform=$BUILDPLATFORM " + reg.host() + "/tool/scan:%s AS build\n"
	c.write("tools/Dockerfile", c.read("tools/Dockerfile")+fmt.Sprintf(line, "1.0.0@"+old))

	changes, notes, ok := c.run()
	if !ok {
		t.Fatalf("the script failed:\n%s", notes)
	}
	if !strings.Contains(changes, "tool/scan 1.0.0 -> 1.0.1\n") {
		t.Errorf("the image behind a flag was not updated:\n%s\n%s", changes, notes)
	}
	if !strings.HasSuffix(c.read("tools/Dockerfile"), fmt.Sprintf(line, "1.0.1@"+fresh)) {
		t.Errorf("the line is not the same around the image:\n%s", c.read("tools/Dockerfile"))
	}
}

func TestUpdatePinsWantsATag(t *testing.T) {
	reg := newRegistry(t)
	old := reg.push("tool/scan", "1.0.0", "first")
	c := newCheckout(t, reg, "tool/scan@"+old).withSeen()

	changes, notes, ok := c.run()
	if ok || !strings.Contains(notes, "/tool/scan has no tag") {
		t.Errorf("an image that only has a digest is not updated by anyone, and the script does not say so:\n%s\n%s", changes, notes)
	}
}

func TestUpdatePinsPicksTheHighestVersionThatIsOldEnough(t *testing.T) {
	reg := newRegistry(t)
	old := reg.push("tool/scan", "v1.2.3-slim", "first")
	four := reg.push("tool/scan", "v1.2.4-slim", "first")
	ten := reg.push("tool/scan", "v1.10.0-slim", "first")
	eleven := reg.push("tool/scan", "v1.11.0-slim", "first")
	two := reg.push("tool/scan", "v2.0.0-slim", "first")
	c := newCheckout(t, reg, "tool/scan:v1.2.3-slim@"+old)
	lines := []string{
		c.sawAt("tool/scan:v1.2.4-slim", four, 9),
		c.sawAt("tool/scan:v1.10.0-slim", ten, 4),
		c.sawAt("tool/scan:v1.11.0-slim", eleven, 2),
		c.sawAt("tool/scan:v2.0.0-slim", two, 30),
	}
	// Tags that are no newer version of this line of the image, each higher
	// than all the others and there for long enough.
	for _, tag := range []string{"v1.99.0", "v1.99.0-slim-amd64", "v1.99.0-rc1-slim", "1.99.0-slim", "x1.99.0-slim", "v1.99.0-slam", "v1.99-slim", "v1.2.2-slim", "latest"} {
		lines = append(lines, c.sawAt("tool/scan:"+tag, reg.push("tool/scan", tag, "first"), 30))
	}
	c.withSeen(lines...)

	changes, notes, ok := c.run()
	if !ok {
		t.Fatalf("the script failed:\n%s", notes)
	}
	if !strings.Contains(c.read("tools/Dockerfile"), "tool/scan:v1.10.0-slim@"+ten+" AS test0") {
		t.Errorf("not the highest version that is old enough:\n%s", c.read("tools/Dockerfile"))
	}
	if !strings.Contains(changes, "tool/scan v1.2.3-slim -> v1.10.0-slim\n") {
		t.Errorf("the change is not named:\n%s", changes)
	}
	if !strings.Contains(changes, "tool/scan v2.0.0-slim (new major version, not taken)\n") {
		t.Errorf("the new major version is not named:\n%s", changes)
	}
	// The file keeps the tags that can still be taken and forgets the rest.
	seen := c.read("seen")
	for _, tag := range []string{"v1.2.3-slim", "v1.2.4-slim", "v1.10.0-slim", "v1.11.0-slim"} {
		if !strings.Contains(seen, "/tool/scan:"+tag+" ") {
			t.Errorf("%s is missing in the file:\n%s", tag, seen)
		}
	}
	if got := strings.Count(seen, "\n"); got != 4 {
		t.Errorf("the file has %d lines, want 4:\n%s", got, seen)
	}
}

func TestUpdatePinsStartsToWaitAgainAfterANewPush(t *testing.T) {
	reg := newRegistry(t)
	old := reg.push("tool/scan", "v1.2.3-slim", "first")
	was := reg.push("tool/scan", "v1.2.4-slim", "first")
	c := newCheckout(t, reg, "tool/scan:v1.2.3-slim@"+old)
	c.withSeen(c.sawAt("tool/scan:v1.2.4-slim", was, 6))
	now := reg.push("tool/scan", "v1.2.4-slim", "second")

	changes, notes, ok := c.run()
	if !ok {
		t.Fatalf("the script failed:\n%s", notes)
	}
	if strings.Contains(changes, "tool/scan") {
		t.Errorf("a tag that was pushed again was taken:\n%s", changes)
	}
	if !strings.Contains(c.read("tools/Dockerfile"), "tool/scan:v1.2.3-slim@"+old) {
		t.Errorf("the pin changed:\n%s", c.read("tools/Dockerfile"))
	}
	seen := c.read("seen")
	if strings.Contains(seen, was) || !strings.Contains(seen, "/tool/scan:v1.2.4-slim "+now+" ") {
		t.Errorf("the file does not have the new digest alone:\n%s", seen)
	}
}

func TestUpdatePinsReadsOnlyDaysFromTheFile(t *testing.T) {
	// what would sort before every day
	for _, when := range []string{" 0", "", " 2000-01-01", " -", " 1999-12-31T00:00:00"} {
		t.Run("the line ends with"+when, func(t *testing.T) {
			reg := newRegistry(t)
			old := reg.push("tool/scan", "v1.2.3-slim", "first")
			fresh := reg.push("tool/scan", "v1.2.4-slim", "first")
			c := newCheckout(t, reg, "tool/scan:v1.2.3-slim@"+old)
			c.withSeen(reg.host() + "/tool/scan:v1.2.4-slim " + fresh + when + "\n")

			changes, notes, ok := c.run()
			if !ok {
				t.Fatalf("the script failed:\n%s", notes)
			}
			if strings.Contains(changes, "tool/scan") {
				t.Errorf("a line without a day made the tag old enough:\n%s", changes)
			}
			today := time.Now().UTC().Format("2006-01-02")
			yesterday := time.Now().UTC().Add(-24 * time.Hour).Format("2006-01-02")
			line := regexp.MustCompile(`/tool/scan:v1\.2\.4-slim ` + fresh + ` (\S+)\n`).FindStringSubmatch(c.read("seen"))
			if line == nil || !(strings.HasPrefix(line[1], today) || strings.HasPrefix(line[1], yesterday)) {
				t.Errorf("the tag does not start to wait today:\n%s", c.read("seen"))
			}
		})
	}
}

func TestUpdatePinsOnlyChangesTheDigestOfALine(t *testing.T) {
	reg := newRegistry(t)
	old := reg.push("tool/sdk", "10.0", "first")
	reg.push("tool/sdk", "10.1", "first")
	reg.push("tool/sdk", "11.0", "first")
	c := newCheckout(t, reg, "tool/sdk:10.0@"+old)
	now := reg.push("tool/sdk", "10.0", "second")
	c.withSeen(c.sawAt("tool/sdk:10.0", now, 3))

	changes, notes, ok := c.run()
	if !ok {
		t.Fatalf("the script failed:\n%s", notes)
	}
	if !strings.Contains(c.read("tools/Dockerfile"), "FROM "+reg.host()+"/tool/sdk:10.0@"+now+" AS test0\n") {
		t.Errorf("the digest did not change:\n%s", c.read("tools/Dockerfile"))
	}
	want := fmt.Sprintf("tool/sdk:10.0 %s -> %s\n", old[7:19], now[7:19])
	if !strings.Contains(changes, want) {
		t.Errorf("want the line %q in:\n%s", want, changes)
	}
	if reg.askedFor("/tags/list") {
		t.Error("the script looked for other tags of a line that moves")
	}
}

func TestUpdatePinsSeenChangesNoFile(t *testing.T) {
	reg := newRegistry(t)
	old := reg.push("tool/scan", "v1.2.3-slim", "first")
	fresh := reg.push("tool/scan", "v1.2.4-slim", "first")
	newest := reg.push("tool/scan", "v1.2.5-slim", "first")
	c := newCheckout(t, reg, "tool/scan:v1.2.3-slim@"+old)
	kept := c.sawAt("tool/scan:v1.2.4-slim", fresh, 5)
	c.withSeen(kept)
	before := c.read("tools/Dockerfile")

	changes, notes, ok := c.run("--seen")
	if !ok {
		t.Fatalf("the script failed:\n%s", notes)
	}
	if changes != "" {
		t.Errorf("--seen names changes:\n%s", changes)
	}
	if c.read("tools/Dockerfile") != before {
		t.Errorf("--seen changed the Dockerfile:\n%s", c.read("tools/Dockerfile"))
	}
	if reg.askedFor("/repos/") || reg.askedFor("/go") {
		t.Errorf("--seen looked for more than the images: %v", reg.paths())
	}
	// the day it first saw a tag stays, a new tag gets today
	seen := c.read("seen")
	if !strings.Contains(seen, kept) {
		t.Errorf("the day of v1.2.4-slim changed:\n%s", seen)
	}
	today := time.Now().UTC().Format("2006-01-02")
	yesterday := time.Now().UTC().Add(-24 * time.Hour).Format("2006-01-02")
	line := regexp.MustCompile(`/tool/scan:v1\.2\.5-slim ` + newest + ` (\S+)`).FindStringSubmatch(seen)
	if line == nil || !(strings.HasPrefix(line[1], today) || strings.HasPrefix(line[1], yesterday)) {
		t.Errorf("v1.2.5-slim is not in the file with today:\n%s", seen)
	}
}

func TestUpdatePinsTakesNoImageWithoutAFile(t *testing.T) {
	reg := newRegistry(t)
	old := reg.push("tool/scan", "v1.2.3-slim", "first")
	reg.push("tool/scan", "v1.2.4-slim", "first")
	c := newCheckout(t, reg, "tool/scan:v1.2.3-slim@"+old)

	changes, notes, ok := c.run()
	if !ok {
		t.Fatalf("the script failed:\n%s", notes)
	}
	if strings.Contains(changes, "tool/scan") {
		t.Errorf("an image was taken without a file that says since when it is there:\n%s", changes)
	}
	if !strings.Contains(notes, "SEEN_FILE is not set") {
		t.Errorf("the script does not say why:\n%s", notes)
	}
}

func TestUpdatePinsReadsARegistryWithATokenAndPages(t *testing.T) {
	reg := newRegistry(t)
	reg.set(func(reg *registry) {
		reg.token["tool/scan"] = true
		reg.pageSize = 2
	})
	old := reg.push("tool/scan", "0.5.0", "first")
	for _, tag := range []string{"0.1.0", "0.2.0", "0.3.0", "0.4.0", "0.5.0-alpine", "0.5.1-alpine", "latest"} {
		reg.push("tool/scan", tag, "first")
	}
	fresh := reg.push("tool/scan", "0.5.1", "first")
	c := newCheckout(t, reg, "tool/scan:0.5.0@"+old)
	c.withSeen(c.sawAt("tool/scan:0.5.1", fresh, 4))

	changes, notes, ok := c.run()
	if !ok {
		t.Fatalf("the script failed:\n%s", notes)
	}
	if !strings.Contains(changes, "tool/scan 0.5.0 -> 0.5.1\n") {
		t.Errorf("the version on a later page was not found:\n%s\n%s", changes, notes)
	}
	if !strings.Contains(c.read("tools/Dockerfile"), "tool/scan:0.5.1@"+fresh+" AS test0") {
		t.Errorf("the pin did not change:\n%s", c.read("tools/Dockerfile"))
	}
}

func TestUpdatePinsStopsAtAnAnswerItCannotTrust(t *testing.T) {
	cases := []struct {
		name   string
		break_ func(reg *registry)
		note   string
	}{
		{"another digest in the header", func(reg *registry) {
			reg.named["tool/scan:v1.2.4-slim"] = "sha256:" + strings.Repeat("0", 64)
		}, "the registry names sha256:0000"},
		{"no digest in the header", func(reg *registry) {
			reg.named["tool/scan:v1.2.4-slim"] = " "
		}, "the registry names none"},
		{"not an image", func(reg *registry) {
			reg.typed["tool/scan:v1.2.4-slim"] = "application/vnd.docker.distribution.manifest.v1+prettyjws"
		}, "not as an image"},
		{"a tag that is gone", func(reg *registry) {
			delete(reg.manifests, "tool/scan:v1.2.4-slim")
		}, "answers 404"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := newRegistry(t)
			old := reg.push("tool/scan", "v1.2.3-slim", "first")
			fresh := reg.push("tool/scan", "v1.2.4-slim", "first")
			c := newCheckout(t, reg, "tool/scan:v1.2.3-slim@"+old)
			kept := c.sawAt("tool/scan:v1.2.4-slim", fresh, 5)
			c.withSeen(kept)
			before := c.read("tools/Dockerfile")
			reg.set(tc.break_)

			changes, notes, ok := c.run()
			if ok {
				t.Errorf("the script went on:\n%s\n%s", changes, notes)
			}
			if !strings.Contains(notes, tc.note) {
				t.Errorf("want %q in:\n%s", tc.note, notes)
			}
			if c.read("tools/Dockerfile") != before {
				t.Errorf("the pin changed:\n%s", c.read("tools/Dockerfile"))
			}
			if c.read("seen") != kept {
				t.Errorf("the file changed:\n%s", c.read("seen"))
			}
		})
	}
}

// The script handles the images that Dependabot leaves out, and no others:
// an image in between would get no updates, one on both sides two kinds.
func TestImagesWithoutADateBelongToUpdatePins(t *testing.T) {
	read := func(file string) string {
		data, err := os.ReadFile(filepath.Join("..", filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	config := read(".github/dependabot.yml")
	start := strings.Index(config, "- package-ecosystem: docker\n")
	if start < 0 {
		t.Fatal("dependabot.yml has no entry for docker")
	}
	docker := config[start+1:]
	if end := strings.Index(docker, "- package-ecosystem:"); end >= 0 {
		docker = docker[:end]
	}
	dirs := regexp.MustCompile(`directories: \[([^\]]*)\]`).FindStringSubmatch(docker)
	if dirs == nil {
		t.Fatal("the entry for docker names no directories")
	}
	// an ignore that names neither versions nor kinds of update leaves the
	// image out altogether
	left := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^ *- dependency-name: "([^"]+)"\n( *(?:update-types|versions):)?`).FindAllStringSubmatch(docker, -1) {
		if m[2] == "" {
			left[m[1]] = true
		}
	}

	script := read("scripts/update-pins.sh")
	files := regexp.MustCompile(`(?m)^dockerfiles="([^"]*)"`).FindStringSubmatch(script)
	if files == nil {
		t.Fatal("scripts/update-pins.sh names no Dockerfiles")
	}
	var want []string
	for _, dir := range strings.Split(dirs[1], ",") {
		want = append(want, strings.Trim(strings.TrimSpace(dir), `"/`)+"/Dockerfile")
	}
	if got := strings.Fields(files[1]); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("scripts/update-pins.sh reads %v, Dependabot reads %v", got, want)
	}

	from := regexp.MustCompile(`(?m)^FROM +(?:--\S+ +)*(\S+?)(:[^@/\s]+)?@sha256:`)
	found := map[string]bool{}
	for _, file := range want {
		for _, m := range from.FindAllStringSubmatch(read(file), -1) {
			host, name, hasHost := strings.Cut(m[1], "/")
			if !hasHost || !(strings.ContainsAny(host, ".:") || host == "localhost") {
				// Docker Hub: the registry that gives Dependabot a date
				if left[m[1]] {
					t.Errorf("%s: Dependabot leaves out %s, and the script does not read Docker Hub", file, m[1])
				}
				continue
			}
			found[name] = true
			if !left[name] {
				t.Errorf("%s: %s is on a registry without a date, but dependabot.yml does not leave out %q", file, m[1], name)
			}
		}
	}
	for name := range left {
		if !found[name] {
			t.Errorf("dependabot.yml leaves out %q, and no Dockerfile has such an image for the script", name)
		}
	}
}
