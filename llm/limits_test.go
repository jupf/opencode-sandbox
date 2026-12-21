package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSessionFields(t *testing.T) {
	tok := "ocbox-" + strings.Repeat("a", 64)
	until := "2026-12-20T21:00:00Z"
	s := parseSession("ocbox-app-1", tok+" 172.20.0.0/16 requests=500 until="+until+" server-tools=0\n")
	if s == nil || s.name != "ocbox-app-1" || s.token != tok || s.requests != 500 || !s.noTools || s.unknown != "" {
		t.Fatalf("parsed %+v", s)
	}
	if want, _ := time.Parse(time.RFC3339, until); !s.until.Equal(want) {
		t.Errorf("until = %v", s.until)
	}
	if s := parseSession("x", tok+" 172.20.0.0/16\n"); s == nil || s.requests != 0 || !s.until.IsZero() || s.noTools || s.unknown != "" {
		t.Errorf("a session without fields has limits: %+v", s)
	}
	// what the gateway cannot read is not left out: the session stops
	for line, want := range map[string]string{
		tok + " 172.20.0.0/16 tokens=1000":                       "tokens",
		tok + " 172.20.0.0/16 requests=0":                        "requests",
		tok + " 172.20.0.0/16 requests=-5":                       "requests",
		tok + " 172.20.0.0/16 requests=many":                     "requests",
		tok + " 172.20.0.0/16 until=tomorrow":                    "until",
		tok + " 172.20.0.0/16 server-tools=1":                    "server-tools",
		tok + " 172.20.0.0/16 job":                               "job",
		tok + " 172.20.0.0/16 " + strings.Repeat("x", 50) + "=1": "?",
	} {
		if s := parseSession("x", line); s == nil || s.unknown != want {
			t.Errorf("%q: unknown = %+v", line[len(tok):], s)
		}
	}
}

// limitSetup: a gateway that reads the session files in dir, from
// loopback, with h as the LLM server (nil: answers {"ok":true}).
func limitSetup(t *testing.T, serverTools bool, h http.HandlerFunc) (gw *httptest.Server, dir string, count *counter, hits *atomic.Int32) {
	t.Helper()
	hits = new(atomic.Int32)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if h != nil {
			h(w, r)
			return
		}
		io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(up.Close)
	dir = t.TempDir()
	count = newCounter("")
	g, err := newGateway(up.URL+"/v1", "k", sessionDir(dir), count, serverTools, false)
	if err != nil {
		t.Fatal(err)
	}
	gw = httptest.NewServer(logged(g))
	t.Cleanup(gw.Close)
	return gw, dir, count, hits
}

func writeSession(t *testing.T, dir, name, fields string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte(testToken+" 127.0.0.0/8 "+fields+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func postAs(t *testing.T, url, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("POST", url+"/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func gatewayMessage(t *testing.T, resp *http.Response) string {
	t.Helper()
	var e struct {
		Error struct{ Type, Message string }
	}
	if err := json.NewDecoder(resp.Body).Decode(&e); err != nil || e.Error.Type != "ocbox_llm_gateway" {
		t.Fatalf("no answer of the gateway: %v %+v", err, e)
	}
	return e.Error.Message
}

func TestRequestLimit(t *testing.T) {
	gw, dir, _, hits := limitSetup(t, false, nil)
	writeSession(t, dir, "ocbox-job-1", "requests=2")
	for i := 0; i < 2; i++ {
		if s := postAs(t, gw.URL, "{}").StatusCode; s != 200 {
			t.Fatalf("request %d: %d", i+1, s)
		}
	}
	resp := postAs(t, gw.URL, "{}")
	if resp.StatusCode != http.StatusPaymentRequired || resp.Header.Get(reasonHeader) != "limit" {
		t.Fatalf("over the limit: %d %q", resp.StatusCode, resp.Header.Get(reasonHeader))
	}
	if m := gatewayMessage(t, resp); !strings.Contains(m, "2 requests") {
		t.Errorf("message: %s", m)
	}
	if hits.Load() != 2 {
		t.Errorf("the server got %d requests", hits.Load())
	}
	// the list of models is no request to the model
	if s := do(t, "GET", gw.URL+"/v1/models", map[string]string{"Authorization": "Bearer " + testToken}).StatusCode; s != 200 {
		t.Errorf("models after the limit: %d", s)
	}
	// a refused request is not counted: a new session file with a higher
	// limit lets exactly one more through
	writeSession(t, dir, "ocbox-job-1", "requests=3")
	if s := postAs(t, gw.URL, `{"tools":[{"type":"web_search"}]}`).StatusCode; s != 403 {
		t.Fatalf("server tool: %d", s)
	}
	if s := postAs(t, gw.URL, "{}").StatusCode; s != 200 {
		t.Errorf("after raising the limit: %d", s)
	}
	if s := postAs(t, gw.URL, "{}").StatusCode; s != 402 {
		t.Errorf("over the raised limit: %d", s)
	}
}

func TestNoLimitWithoutFields(t *testing.T) {
	gw, dir, count, _ := limitSetup(t, false, nil)
	writeSession(t, dir, "ocbox-app-1", "")
	for i := 0; i < 50; i++ {
		if s := postAs(t, gw.URL, "{}").StatusCode; s != 200 {
			t.Fatalf("request %d: %d", i+1, s)
		}
	}
	if c := count.counts(dir); c["ocbox-app-1"] != 50 {
		t.Errorf("counts: %v", c)
	}
}

func TestTimeLimit(t *testing.T) {
	gw, dir, _, hits := limitSetup(t, false, nil)
	writeSession(t, dir, "ocbox-job-1", "until="+time.Now().Add(-time.Second).UTC().Format(time.RFC3339))
	resp := postAs(t, gw.URL, "{}")
	if resp.StatusCode != 402 || resp.Header.Get(reasonHeader) != "limit" {
		t.Fatalf("after the time limit: %d %q", resp.StatusCode, resp.Header.Get(reasonHeader))
	}
	if m := gatewayMessage(t, resp); !strings.Contains(m, "time limit") {
		t.Errorf("message: %s", m)
	}
	// after the time limit nothing at all goes through
	if s := do(t, "GET", gw.URL+"/v1/models", map[string]string{"Authorization": "Bearer " + testToken}).StatusCode; s != 402 {
		t.Errorf("models after the time limit: %d", s)
	}
	if hits.Load() != 0 {
		t.Errorf("the server got %d requests", hits.Load())
	}
	writeSession(t, dir, "ocbox-job-1", "until="+time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	if s := postAs(t, gw.URL, "{}").StatusCode; s != 200 {
		t.Errorf("before the time limit: %d", s)
	}
}

// An answer that is still streaming when the time is up ends there.
func TestTimeLimitCutsAnswer(t *testing.T) {
	gw, dir, _, _ := limitSetup(t, false, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := 0; i < 50; i++ {
			if _, err := io.WriteString(w, "data: {}\n\n"); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	})
	writeSession(t, dir, "ocbox-job-1", "until="+time.Now().Add(1500*time.Millisecond).UTC().Format(time.RFC3339Nano))
	start := time.Now()
	resp := postAs(t, gw.URL, "{}")
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	io.Copy(io.Discard, resp.Body)
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("the answer ran on for %s after the time limit", d)
	}
	// a server that does not answer in time: the session gets the reason
	gw2, dir2, _, _ := limitSetup(t, false, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	})
	writeSession(t, dir2, "ocbox-job-2", "until="+time.Now().Add(500*time.Millisecond).UTC().Format(time.RFC3339Nano))
	resp = postAs(t, gw2.URL, "{}")
	if resp.StatusCode != 402 || resp.Header.Get(reasonHeader) != "limit" {
		t.Errorf("server too slow for the time limit: %d %q", resp.StatusCode, resp.Header.Get(reasonHeader))
	}
}

func TestUnknownLimitStops(t *testing.T) {
	gw, dir, _, hits := limitSetup(t, false, nil)
	writeSession(t, dir, "ocbox-job-1", "tokens=100000")
	resp := postAs(t, gw.URL, "{}")
	if resp.StatusCode != 402 || hits.Load() != 0 {
		t.Fatalf("unknown limit: %d, server got %d", resp.StatusCode, hits.Load())
	}
	if m := gatewayMessage(t, resp); !strings.Contains(m, "(tokens)") || !strings.Contains(m, "ocbox pull") {
		t.Errorf("message: %s", m)
	}
}

// server-tools=0 in the session file wins over LLM_SERVER_TOOLS=1 of the
// build: a session without anyone watching never gets the server's tools.
func TestServerToolsOffForSession(t *testing.T) {
	gw, dir, _, hits := limitSetup(t, true, nil)
	tool := `{"model":"m","messages":[],"tools":[{"type":"web_search"}]}`
	writeSession(t, dir, "ocbox-app-1", "")
	if s := postAs(t, gw.URL, tool).StatusCode; s != 200 {
		t.Fatalf("interactive session, server tools on: %d", s)
	}
	writeSession(t, dir, "ocbox-app-1", "server-tools=0")
	if s := postAs(t, gw.URL, tool).StatusCode; s != 403 {
		t.Errorf("session with server-tools=0: %d", s)
	}
	if s := postAs(t, gw.URL, `{"model":"m","messages":[]}`).StatusCode; s != 200 {
		t.Errorf("plain prompt with server-tools=0: %d", s)
	}
	if hits.Load() != 2 {
		t.Errorf("the server got %d requests", hits.Load())
	}
}

// The gateway starts again (a crash, `ocbox restart`): the limit goes on.
func TestCountOutlivesTheGateway(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "{}") }))
	defer up.Close()
	dir, counts := t.TempDir(), t.TempDir()
	start := func(counts string) (*httptest.Server, *counter) {
		c := newCounter(counts)
		g, err := newGateway(up.URL+"/v1", "k", sessionDir(dir), c, false, false)
		if err != nil {
			t.Fatal(err)
		}
		gw := httptest.NewServer(logged(g))
		t.Cleanup(gw.Close)
		return gw, c
	}
	writeSession(t, dir, "ocbox-job-1", "requests=3")
	gw, _ := start(counts)
	for i := range 2 {
		if s := postAs(t, gw.URL, "{}").StatusCode; s != 200 {
			t.Fatalf("request %d: %d", i+1, s)
		}
	}
	gw, c := start(counts)
	if n := c.counts(dir); n["ocbox-job-1"] != 2 {
		t.Errorf("counts after a restart: %v", n)
	}
	for i, want := range []int{200, 402} {
		if s := postAs(t, gw.URL, "{}").StatusCode; s != want {
			t.Errorf("request %d after a restart: %d, want %d", i+1, s, want)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(counts, "ocbox-job-1.txt")); strings.Contains(string(data), testToken) || !strings.HasSuffix(string(data), " 3\n") {
		t.Errorf("file of the count: %q", data)
	}
	// a later session with the same name has another token
	if n := newCounter(counts).of(&session{name: "ocbox-job-1", token: strings.Repeat("b", 64)}).n; n != 0 {
		t.Errorf("a new session starts with %d", n)
	}
	// a count that cannot be saved ends a session with a limit, no other
	gw, _ = start(filepath.Join(counts, "missing"))
	if resp := postAs(t, gw.URL, "{}"); resp.StatusCode != 402 || !strings.Contains(gatewayMessage(t, resp), "cannot save") {
		t.Errorf("count not saved, with a limit: %d", resp.StatusCode)
	}
	writeSession(t, dir, "ocbox-job-1", "")
	if s := postAs(t, gw.URL, "{}").StatusCode; s != 200 {
		t.Errorf("count not saved, without a limit: %d", s)
	}
}

func TestCountsAndUsage(t *testing.T) {
	gw, dir, count, _ := limitSetup(t, false, nil)
	writeSession(t, dir, "ocbox-app-1", "")
	postAs(t, gw.URL, "{}")
	postAs(t, gw.URL, "{}")
	do(t, "GET", gw.URL+"/v1/models", map[string]string{"Authorization": "Bearer " + testToken})
	if c := count.counts(dir); len(c) != 1 || c["ocbox-app-1"] != 2 {
		t.Errorf("counts: %v", c)
	}
	// the session ends: its count goes
	os.Remove(filepath.Join(dir, "ocbox-app-1.txt"))
	if c := count.counts(dir); len(c) != 0 {
		t.Errorf("counts after the session: %v", c)
	}
	if len(count.used) != 0 {
		t.Errorf("left in memory: %v", count.used)
	}
	// the mode "usage" reads the counts from the loopback of the gateway
	ln, err := net.Listen("tcp", usageAddr)
	if err != nil {
		t.Skipf("port of the usage listener taken: %v", err)
	}
	ln.Close()
	writeSession(t, dir, "ocbox-app-2", "")
	postAs(t, gw.URL, "{}")
	go serveUsage(count, dir)
	var out bytes.Buffer
	for i := 0; i < 50; i++ {
		out.Reset()
		if err = runUsage(&out); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil || strings.TrimSpace(out.String()) != `{"ocbox-app-2":1}` {
		t.Errorf("usage: %v %q", err, out.String())
	}
}
