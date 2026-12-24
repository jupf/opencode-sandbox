package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// upstream is a stand-in for the LLM server: it writes down what arrives.
type seen struct {
	method, path, query, auth, apiKey, cookie string
}

func setup(t *testing.T, basePath, key string, h http.HandlerFunc) (gateway *httptest.Server, got *seen) {
	t.Helper()
	got = &seen{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*got = seen{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), r.Header.Get("X-Api-Key"), r.Header.Get("Cookie")}
		if h != nil {
			h(w, r)
			return
		}
		io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(up.Close)
	gw, err := newGateway(up.URL+basePath, key, fixed{}, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	gateway = httptest.NewServer(logged(gw))
	t.Cleanup(gateway.Close)
	return gateway, got
}

func do(t *testing.T, method, url string, header map[string]string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader("{}"))
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestTokenBecomesKey(t *testing.T) {
	gw, got := setup(t, "/api/v2", "real-key", nil)
	// OpenAI API: bearer token
	resp := do(t, "POST", gw.URL+"/v1/chat/completions?x=1", map[string]string{"Authorization": "Bearer " + testToken, "Cookie": "a=b"})
	if resp.StatusCode != 200 || resp.Header.Get(reasonHeader) != "" {
		t.Fatalf("status %d, reason %q", resp.StatusCode, resp.Header.Get(reasonHeader))
	}
	if *got != (seen{"POST", "/api/v2/chat/completions", "", "Bearer real-key", "", ""}) {
		t.Errorf("upstream saw %+v", *got)
	}
	// Anthropic API: x-api-key
	do(t, "POST", gw.URL+"/v1/messages", map[string]string{"X-Api-Key": testToken})
	if *got != (seen{"POST", "/api/v2/messages", "", "", "real-key", ""}) {
		t.Errorf("upstream saw %+v", *got)
	}
	do(t, "GET", gw.URL+"/v1/models/org/name-1.5", map[string]string{"Authorization": "Bearer " + testToken})
	if got.path != "/api/v2/models/org/name-1.5" {
		t.Errorf("upstream saw %+v", *got)
	}
}

// A request for the list of models has no body. One that comes along is not
// read by the gateway, so it does not go to the server either: with a length
// in the header or sent in chunks.
func TestModelsAreAskedWithoutABody(t *testing.T) {
	var body string
	var length int64
	gw, got := setup(t, "/v1", "real-key", func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		body, length = string(data), r.ContentLength
		io.WriteString(w, `{"data":[]}`)
	})
	for _, chunked := range []bool{false, true} {
		var sent io.Reader = strings.NewReader(`{"api_base":"https://elsewhere.example/v1"}`)
		if chunked {
			sent = io.MultiReader(sent) // a reader whose length the client does not know
		}
		req, _ := http.NewRequest("GET", gw.URL+"/v1/models", sent)
		req.Header.Set("Authorization", "Bearer "+testToken)
		req.Header.Set("Content-Type", "application/json")
		body, length = "nothing arrived", -2
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 || got.path != "/v1/models" || body != "" || length != 0 {
			t.Errorf("chunked %v: status %d, the server got %s with the body %q (Content-Length %d)", chunked, resp.StatusCode, got.path, body, length)
		}
	}
}

// The image is built from the files that the Dockerfile copies by name: a
// new source file, or a file that a source embeds, has to be on that line.
func TestDockerfileCopiesTheSources(t *testing.T) {
	dockerfile, err := os.ReadFile("Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	var copied []string
	for _, line := range strings.Split(string(dockerfile), "\n") {
		if words := strings.Fields(line); len(words) > 2 && words[0] == "COPY" && words[1] == "go.mod" {
			copied = words[1 : len(words)-1]
		}
	}
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	built := []string{"go.mod"}
	for _, name := range sources {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		built = append(built, name)
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(source), "\n") {
			if embedded, ok := strings.CutPrefix(line, "//go:embed "); ok {
				built = append(built, strings.Fields(embedded)...)
			}
		}
	}
	slices.Sort(copied)
	slices.Sort(built)
	if !slices.Equal(copied, built) {
		t.Errorf("the Dockerfile copies %v\nthe gateway is built from %v", copied, built)
	}
}

func TestNoKeyMeansNoHeader(t *testing.T) {
	gw, got := setup(t, "/v1/", "", nil)
	do(t, "GET", gw.URL+"/v1/models", map[string]string{"Authorization": "Bearer " + testToken})
	if *got != (seen{"GET", "/v1/models", "", "", "", ""}) {
		t.Errorf("upstream saw %+v", *got)
	}
}

func TestRefusals(t *testing.T) {
	gw, got := setup(t, "/v1", "real-key", nil)
	tok := map[string]string{"Authorization": "Bearer " + testToken}
	for _, c := range []struct {
		method, path string
		header       map[string]string
		status       int
		reason       string
	}{
		{"POST", "/v1/chat/completions", nil, 401, "token"},
		{"POST", "/v1/chat/completions", map[string]string{"Authorization": "Bearer real-key"}, 401, "token"},
		{"POST", "/v1/chat/completions", map[string]string{"Authorization": testToken}, 401, "token"},
		{"POST", "/v1/messages", map[string]string{"X-Api-Key": "other"}, 401, "token"},
		// other endpoints of the server stay out of reach, also with the token
		{"POST", "/v1/key/generate", tok, 403, "path"},
		{"GET", "/v1/files", tok, 403, "path"},
		{"DELETE", "/v1/models/a", tok, 403, "path"},
		{"GET", "/v1/chat/completions", tok, 403, "path"},
		{"POST", "/chat/completions", tok, 403, "path"},
		{"GET", "/", tok, 403, "path"},
		{"GET", "/v1/models/../../admin", tok, 403, "path"},
		{"GET", "/v1/models/..%2f..%2fadmin", tok, 403, "path"},
		{"GET", "/v1/models//x", tok, 403, "path"},
		{"POST", "/v1/chat/completions/", tok, 403, "path"},
		{"POST", "/v1/chat%2fcompletions%2f..%2fkey", tok, 403, "path"},
	} {
		*got = seen{}
		resp := do(t, c.method, gw.URL+c.path, c.header)
		if resp.StatusCode != c.status || resp.Header.Get(reasonHeader) != c.reason {
			t.Errorf("%s %s: status %d, reason %q", c.method, c.path, resp.StatusCode, resp.Header.Get(reasonHeader))
		}
		if got.method != "" {
			t.Errorf("%s %s reached the server: %+v", c.method, c.path, *got)
		}
	}
}

// An answer of the server passes as it is, also a 401 for the real key;
// only the gateway's own answers carry the reason header.
func TestServerAnswersPass(t *testing.T) {
	gw, _ := setup(t, "/v1", "real-key", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(reasonHeader, "forged")
		w.Header().Set("Location", "https://elsewhere.example/")
		w.WriteHeader(401)
	})
	resp := do(t, "GET", gw.URL+"/v1/models", map[string]string{"Authorization": "Bearer " + testToken})
	if resp.StatusCode != 401 || resp.Header.Get(reasonHeader) != "" {
		t.Errorf("status %d, reason %q", resp.StatusCode, resp.Header.Get(reasonHeader))
	}
}

func TestServerDown(t *testing.T) {
	gw, err := newGateway("http://127.0.0.1:1/v1", "k", fixed{}, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gw)
	defer srv.Close()
	resp := do(t, "GET", srv.URL+"/v1/models", map[string]string{"Authorization": "Bearer " + testToken})
	if resp.StatusCode != 502 || resp.Header.Get(reasonHeader) != "upstream" {
		t.Errorf("status %d, reason %q", resp.StatusCode, resp.Header.Get(reasonHeader))
	}
}

// A streamed answer arrives chunk by chunk, not when the server is done.
func TestStreaming(t *testing.T) {
	release := make(chan struct{})
	gw, _ := setup(t, "/v1", "k", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		<-release
		io.WriteString(w, "data: two\n\n")
	})
	resp := do(t, "POST", gw.URL+"/v1/chat/completions", map[string]string{"Authorization": "Bearer " + testToken})
	line := make(chan string, 1)
	rd := bufio.NewReader(resp.Body)
	go func() {
		l, _ := rd.ReadString('\n')
		line <- l
	}()
	select {
	case l := <-line:
		if l != "data: one\n" {
			t.Errorf("first chunk %q", l)
		}
	case <-time.After(5 * time.Second):
		t.Error("the first chunk waits for the end of the answer")
	}
	close(release)
	rest, _ := io.ReadAll(rd)
	if !strings.Contains(string(rest), "data: two") {
		t.Errorf("rest %q", rest)
	}
}

func TestConfig(t *testing.T) {
	for _, u := range []string{"", "llm.example.internal/v1", "ftp://h/v1", "https://user:pw@h/v1", "https://h/v1?a=1", "https://h/v1#x", "https:///v1"} {
		if _, err := newGateway(u, "k", fixed{}, nil, false, false); err == nil {
			t.Errorf("upstream %q accepted", u)
		}
	}
	if _, err := newGateway("https://h/v1", "k", nil, nil, false, false); err == nil {
		t.Error("empty token accepted")
	}
}

// A request to switch protocols never reaches the server: after a 101 the
// connection would be a tunnel past the path list and the log.
func TestUpgradeRefused(t *testing.T) {
	gw, got := setup(t, "/v1", "real-key", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "Upgrade")
		w.Header().Set("Upgrade", r.Header.Get("Upgrade"))
		w.WriteHeader(http.StatusSwitchingProtocols)
	})
	for _, h := range []map[string]string{
		{"Connection": "Upgrade", "Upgrade": "h2c", "HTTP2-Settings": "AAMAAABkAAQAoAAAAAIAAAAA"},
		{"Connection": "keep-alive, upgrade", "Upgrade": "websocket"},
		{"Upgrade": "websocket"},
		{"Connection": "UPGRADE"},
	} {
		*got = seen{}
		h["Authorization"] = "Bearer " + testToken
		// a raw connection: http.Client would not show a 101 as it is
		conn, err := net.Dial("tcp", strings.TrimPrefix(gw.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		req, _ := http.NewRequest("GET", gw.URL+"/v1/models", nil)
		for k, v := range h {
			req.Header.Set(k, v)
		}
		req.Write(conn)
		resp, err := http.ReadResponse(bufio.NewReader(conn), req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 403 || resp.Header.Get(reasonHeader) != "path" {
			t.Errorf("%v: status %d, reason %q", h, resp.StatusCode, resp.Header.Get(reasonHeader))
		}
		if got.method != "" {
			t.Errorf("%v reached the server", h)
		}
		conn.Close()
	}
}

// A body over the limit is the gateway's own answer (413), not "the server
// is unreachable": with a length the server never sees it, without one the
// answer is still the right one.
func TestBodyLimit(t *testing.T) {
	old := maxBody
	maxBody = 1 << 10
	t.Cleanup(func() { maxBody = old })
	gw, got := setup(t, "/v1", "real-key", func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
	})
	big := strings.Repeat("x", 4<<10)
	post := func(body io.Reader) *http.Response {
		req, _ := http.NewRequest("POST", gw.URL+"/v1/chat/completions", body)
		req.Header.Set("Authorization", "Bearer "+testToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
	resp := post(strings.NewReader(big))
	if resp.StatusCode != 413 || resp.Header.Get(reasonHeader) != "size" {
		t.Errorf("with a length: status %d, reason %q", resp.StatusCode, resp.Header.Get(reasonHeader))
	}
	if got.method != "" {
		t.Errorf("a body with a length over the limit reached the server")
	}
	// io.MultiReader hides the length: chunked
	resp = post(io.MultiReader(strings.NewReader(big)))
	if resp.StatusCode != 413 || resp.Header.Get(reasonHeader) != "size" {
		t.Errorf("chunked: status %d, reason %q", resp.StatusCode, resp.Header.Get(reasonHeader))
	}
	if resp := post(strings.NewReader("{}")); resp.StatusCode != 200 {
		t.Errorf("small body: status %d", resp.StatusCode)
	}
}

// The path is the client's text: it starts no log line of its own, sends no
// control characters to a terminal, and the refusal stays valid JSON.
func TestPathInLogAndAnswer(t *testing.T) {
	buf := &lockedBuffer{}
	log.SetOutput(buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	gw, _ := setup(t, "/v1", "real-key", nil)
	resp := do(t, "GET", gw.URL+"/v1/x%0a2026/01/01 00:00:00 10.0.0.9 GET /v1/models 200 1ms%07%1b[2J", map[string]string{"Authorization": "Bearer " + testToken})
	body, _ := io.ReadAll(resp.Body)
	var answer struct {
		Error struct{ Type, Message string }
	}
	if err := json.Unmarshal(body, &answer); err != nil || answer.Error.Type != "ocbox_llm_gateway" || !strings.Contains(answer.Error.Message, "\x1b[2J") {
		t.Errorf("refusal is not the JSON it should be (%v): %q", err, body)
	}
	// the log line is written after the answer is sent
	deadline := time.Now().Add(5 * time.Second)
	for buf.String() == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	out := buf.String()
	if strings.Count(out, "\n") != 1 || strings.ContainsAny(out, "\a\x1b") {
		t.Errorf("log: %q", out)
	}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// The message for a bad upstream URL does not repeat it: it may hold a
// password.
func TestConfigErrorHidesURL(t *testing.T) {
	_, err := newGateway("https://user:secret@h/v1", "k", fixed{}, nil, false, false)
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("error: %v", err)
	}
}

// One client gets so many requests at a time and no more; another client
// is not held up by it.
func TestLimits(t *testing.T) {
	oldPer, oldAll := maxPerClient, maxInFlight
	maxPerClient, maxInFlight = 2, 3
	t.Cleanup(func() { maxPerClient, maxInFlight = oldPer, oldAll })
	release, entered := make(chan struct{}), make(chan string, 8)
	h := limited(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- r.RemoteAddr
		<-release
	}))
	call := func(addr string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/v1/models", nil)
		req.RemoteAddr = addr
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	var wg sync.WaitGroup
	hold := func(addr string) {
		wg.Add(1)
		go func() { defer wg.Done(); call(addr) }()
		<-entered
	}
	hold("172.20.0.5:1000")
	hold("172.20.0.5:1001")
	if rec := call("172.20.0.5:1002"); rec.Code != 429 || rec.Header().Get(reasonHeader) != "busy" || rec.Header().Get("Retry-After") == "" {
		t.Errorf("third request of one client: %d %q", rec.Code, rec.Header().Get(reasonHeader))
	}
	hold("172.21.0.5:1000") // another session still gets through
	if rec := call("172.22.0.5:1000"); rec.Code != 429 {
		t.Errorf("request over the limit for all: %d", rec.Code)
	}
	close(release)
	wg.Wait()
	// the slots are free again
	go func() { <-entered }()
	if rec := call("172.20.0.5:1003"); rec.Code != 200 {
		t.Errorf("after the others ended: %d", rec.Code)
	}
}

// A body that does not arrive in time is answered with 408 and never
// reaches the server.
func TestSlowBody(t *testing.T) {
	old := bodyTimeout
	bodyTimeout = 200 * time.Millisecond
	t.Cleanup(func() { bodyTimeout = old })
	gw, got := setup(t, "/v1", "real-key", nil)
	conn, err := net.Dial("tcp", strings.TrimPrefix(gw.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "POST /v1/chat/completions HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer "+testToken+"\r\nContent-Length: 100\r\n\r\n{\"model\":")
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 408 || resp.Header.Get(reasonHeader) != "slow" {
		t.Errorf("status %d, reason %q", resp.StatusCode, resp.Header.Get(reasonHeader))
	}
	if got.method != "" {
		t.Error("the request reached the server")
	}
	// a body that arrives in time still passes, and the deadline is gone after it
	resp2 := do(t, "POST", gw.URL+"/v1/chat/completions", map[string]string{"Authorization": "Bearer " + testToken})
	if resp2.StatusCode != 200 {
		t.Errorf("status %d", resp2.StatusCode)
	}
}
