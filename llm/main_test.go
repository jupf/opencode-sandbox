package main

import (
	"bufio"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
	gw, err := newGateway(up.URL+basePath, key, "session-token")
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
	resp := do(t, "POST", gw.URL+"/v1/chat/completions?x=1", map[string]string{"Authorization": "Bearer session-token", "Cookie": "a=b"})
	if resp.StatusCode != 200 || resp.Header.Get(reasonHeader) != "" {
		t.Fatalf("status %d, reason %q", resp.StatusCode, resp.Header.Get(reasonHeader))
	}
	if *got != (seen{"POST", "/api/v2/chat/completions", "x=1", "Bearer real-key", "", ""}) {
		t.Errorf("upstream saw %+v", *got)
	}
	// Anthropic API: x-api-key
	do(t, "POST", gw.URL+"/v1/messages", map[string]string{"X-Api-Key": "session-token"})
	if *got != (seen{"POST", "/api/v2/messages", "", "", "real-key", ""}) {
		t.Errorf("upstream saw %+v", *got)
	}
	do(t, "GET", gw.URL+"/v1/models/org/name-1.5", map[string]string{"Authorization": "Bearer session-token"})
	if got.path != "/api/v2/models/org/name-1.5" {
		t.Errorf("upstream saw %+v", *got)
	}
}

func TestNoKeyMeansNoHeader(t *testing.T) {
	gw, got := setup(t, "/v1/", "", nil)
	do(t, "GET", gw.URL+"/v1/models", map[string]string{"Authorization": "Bearer session-token"})
	if *got != (seen{"GET", "/v1/models", "", "", "", ""}) {
		t.Errorf("upstream saw %+v", *got)
	}
}

func TestRefusals(t *testing.T) {
	gw, got := setup(t, "/v1", "real-key", nil)
	tok := map[string]string{"Authorization": "Bearer session-token"}
	for _, c := range []struct {
		method, path string
		header       map[string]string
		status       int
		reason       string
	}{
		{"POST", "/v1/chat/completions", nil, 401, "token"},
		{"POST", "/v1/chat/completions", map[string]string{"Authorization": "Bearer real-key"}, 401, "token"},
		{"POST", "/v1/chat/completions", map[string]string{"Authorization": "session-token"}, 401, "token"},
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
	resp := do(t, "GET", gw.URL+"/v1/models", map[string]string{"Authorization": "Bearer session-token"})
	if resp.StatusCode != 401 || resp.Header.Get(reasonHeader) != "" {
		t.Errorf("status %d, reason %q", resp.StatusCode, resp.Header.Get(reasonHeader))
	}
}

func TestServerDown(t *testing.T) {
	gw, err := newGateway("http://127.0.0.1:1/v1", "k", "session-token")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gw)
	defer srv.Close()
	resp := do(t, "GET", srv.URL+"/v1/models", map[string]string{"Authorization": "Bearer session-token"})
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
	resp := do(t, "POST", gw.URL+"/v1/chat/completions", map[string]string{"Authorization": "Bearer session-token"})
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
		if _, err := newGateway(u, "k", "t"); err == nil {
			t.Errorf("upstream %q accepted", u)
		}
	}
	if _, err := newGateway("https://h/v1", "k", ""); err == nil {
		t.Error("empty token accepted")
	}
}
