package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheckBody(t *testing.T) {
	good := []string{
		`{}`,
		`{"model":"m","messages":[{"role":"user","content":"read https://example.com/ for me"}],"stream":true}`,
		// OpenAI function tools (chat completions and responses)
		`{"tools":[{"type":"function","function":{"name":"read","parameters":{"type":"object","properties":{"image_url":{"type":"string"}}}}}]}`,
		`{"tools":[{"type":"function","name":"read","parameters":{}}],"input":[{"role":"user","content":[{"type":"input_text","text":"x"}]}]}`,
		// Anthropic tools, with and without "custom", with a cache breakpoint
		`{"tools":[{"name":"bash","description":"d","input_schema":{"type":"object"},"cache_control":{"type":"ephemeral"}},{"type":"custom","name":"x","input_schema":{}}]}`,
		`{"tools":[],"mcp_servers":[],"web_search_options":null}`,
		// images as data
		`{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]}]}`,
		`{"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}}]}]}`,
		`{"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,AAAA"}]}]}`,
		// what a tool was called with and what it answered is data, also when it looks like a block
		`{"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"1","name":"x","input":{"source":{"type":"url","url":"https://example.com/"},"image_url":"https://example.com/a.png"}}]}]}`,
		`{"messages":[{"role":"assistant","tool_calls":[{"type":"function","function":{"name":"x","arguments":"{\"image_url\":\"https://example.com/\"}"}}]}]}`,
		`{"system":[{"type":"text","text":"s","cache_control":{"type":"ephemeral"}}],"messages":[]}`,
		`{"input":["a","b"],"model":"embed"}`,
	}
	for _, body := range good {
		if err := checkBody([]byte(body)); err != nil {
			t.Errorf("refused (%v): %s", err, body)
		}
	}
	bad := map[string]string{
		// tools the server runs itself
		`{"tools":[{"type":"web_search_20250305","name":"web_search"}]}`:                               "tools[0]",
		`{"tools":[{"name":"ok","input_schema":{}},{"type":"web_fetch_20250910","name":"web_fetch"}]}`: "tools[1]",
		`{"tools":[{"type":"web_search"}]}`:                                                            "tools[0]",
		`{"tools":[{"type":"mcp","server_url":"https://mcp.example.com/"}]}`:                           "tools[0]",
		`{"tools":[{"type":"code_execution_20250522","name":"code_execution"}]}`:                       "tools[0]",
		`{"tools":[{"googleSearch":{}}]}`:                                                              "tools[0]",
		`{"tools":[{"type":"Function"}]}`:                                                              "tools[0]",
		`{"tools":["web_search"]}`:                                                                     "tools[0]",
		`{"tools":{"type":"web_search"}}`:                                                              "not a list",
		`{"mcp_servers":[{"type":"url","url":"https://mcp.example.com/","name":"x"}]}`:                 "mcp_servers",
		`{"web_search_options":{"search_context_size":"low"}}`:                                         "web_search_options",
		`{"api_base":"https://elsewhere.example/v1"}`:                                                  "api_base",
		`{"base_url":"https://elsewhere.example/v1"}`:                                                  "base_url",
		// addresses the server would fetch
		`{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}]}`:   "messages[0].content[0].image_url",
		`{"messages":[{"role":"user","content":[{"type":"image_url","image_url":"http://10.0.0.1/"}]}]}`:                    "image_url",
		`{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":["data:x"]}}]}]}`:                    "image_url",
		`{"messages":[{"role":"user","content":[{"type":"video_url","video_url":{"url":"file:///etc/passwd"}}]}]}`:          "video_url",
		`{"messages":[{"role":"user","content":[{"type":"audio_url","audio_url":{"url":" data:x"}}]}]}`:                     "audio_url",
		`{"messages":[{"role":"user","content":[{"type":"image","source":{"type":"url","url":"https://example.com/a"}}]}]}`: "source",
		`{"messages":[{"role":"user","content":[{"type":"document","source":{"url":"https://example.com/a.pdf"}}]}]}`:       "source",
		`{"input":[{"role":"user","content":[{"type":"input_image","image_url":"https://example.com/a.png"}]}]}`:            "input[0].content[0].image_url",
		`{"input":[{"role":"user","content":[{"type":"input_file","file_url":"https://example.com/a.pdf"}]}]}`:              "file_url",
		// inside the result of a tool
		`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"1","content":[{"type":"image","source":{"type":"url","url":"https://example.com/"}}]}]}]}`: "content[0].content[0].source",
		// not one JSON object, or one that two parsers may read differently
		``:        "not JSON",
		`[]`:      "not a JSON object",
		`"tools"`: "not a JSON object",
		`{"tools":[]}{"tools":[{"type":"web_search"}]}`:                                          "after the JSON object",
		`{"tools":[],"tools":[{"type":"web_search"}]}`:                                           "twice",
		`{"tools":[{"type":"web_search"}],"tools":[]}`:                                           "twice",
		`{"messages":[{"content":[{"image_url":"data:x","image_url":"https://example.com/"}]}]}`: "twice",
		`{"tools":[{"type":"function","type":"web_search"}]}`:                                    "twice",
		`{"tools":[`:              "not JSON",
		strings.Repeat("[", 1000): "too deep",
		"\x1f\x8b\x08\x00 gzip":   "not JSON",
	}
	for body, want := range bad {
		err := checkBody([]byte(body))
		if err == nil {
			t.Errorf("forwarded: %s", body)
		} else if !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", body, err, want)
		}
	}
}

// Through the gateway: such a request is answered here and never reaches
// the server; with LLM_SERVER_TOOLS=1 of the build it passes.
func TestServerToolsRefused(t *testing.T) {
	gw, got := setup(t, "/v1", "real-key", nil)
	post := func(url, body string) *http.Response {
		req, _ := http.NewRequest("POST", url+"/v1/messages", strings.NewReader(body))
		req.Header.Set("X-Api-Key", "session-token")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
	search := `{"model":"m","messages":[],"tools":[{"type":"web_search_20250305","name":"web_search"}]}`
	resp := post(gw.URL, search)
	answer, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 403 || resp.Header.Get(reasonHeader) != "body" || !strings.Contains(string(answer), "web_search_20250305") {
		t.Errorf("status %d, reason %q: %s", resp.StatusCode, resp.Header.Get(reasonHeader), answer)
	}
	if got.method != "" {
		t.Error("the request reached the server")
	}
	// the body arrives at the server as it was sent
	own := `{"model":"m","messages":[{"role":"user","content":"hi"}],"tools":[{"name":"bash","input_schema":{}}]}`
	var arrived string
	gw, _ = setup(t, "/v1", "real-key", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		arrived = string(b)
	})
	if resp := post(gw.URL, own); resp.StatusCode != 200 || arrived != own {
		t.Errorf("status %d, the server got %q", resp.StatusCode, arrived)
	}
	// a gateway with the switch on, in front of the server stand-in
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		arrived = string(b)
	}))
	t.Cleanup(up.Close)
	open, err := newGateway(up.URL+"/v1", "k", "session-token", true)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(open)
	t.Cleanup(srv.Close)
	if resp := post(srv.URL, search); resp.StatusCode != 200 || arrived != search {
		t.Errorf("with the switch: status %d, the server got %q", resp.StatusCode, arrived)
	}
}

// Only the headers an LLM client needs go to the server, and no query.
func TestHeadersAndQuery(t *testing.T) {
	var headers http.Header
	var query string
	gw, _ := setup(t, "/v1", "real-key", func(w http.ResponseWriter, r *http.Request) {
		headers, query = r.Header.Clone(), r.URL.RawQuery
	})
	do(t, "POST", gw.URL+"/v1/messages?api-version=1&key=abc", map[string]string{
		"X-Api-Key": "session-token", "Content-Type": "application/json", "Accept": "text/event-stream",
		"User-Agent": "client/1", "Anthropic-Version": "2023-06-01", "Anthropic-Beta": "prompt-caching-2024-07-31",
		// what a server in front of the model could act on
		"X-Litellm-Api-Base": "https://elsewhere.example/", "Openai-Organization": "org", "Api-Key": "other",
		"X-Forwarded-For": "10.0.0.1", "Cookie": "a=b", "Proxy-Authorization": "Basic eA==", "X-Custom": "x",
		"Content-Encoding": "identity",
	})
	if query != "" {
		t.Errorf("query %q reached the server", query)
	}
	for h, want := range map[string]string{"X-Api-Key": "real-key", "Content-Type": "application/json", "Accept": "text/event-stream",
		"User-Agent": "client/1", "Anthropic-Version": "2023-06-01", "Anthropic-Beta": "prompt-caching-2024-07-31"} {
		if headers.Get(h) != want {
			t.Errorf("%s: %q", h, headers.Get(h))
		}
	}
	for h := range headers {
		if !forwarded[h] && h != "X-Api-Key" && h != "Content-Length" {
			t.Errorf("header %s (%q) reached the server", h, headers.Get(h))
		}
	}
}
