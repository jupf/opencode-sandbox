package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// What the gateway reads in the body of a request, and why.
//
// The path list keeps the agent away from other endpoints of the LLM server.
// But some servers do more than answer a prompt when the prompt asks for it:
// they search the web, fetch a URL, call an MCP server somewhere or download
// an image from an address in the request. Any process in the sandbox can
// build such a request, and the answer comes back without a question on the
// host: a way to the web past the fetcher and its approval.
//
// So a request is forwarded only when
//   - it is one JSON object, without a key that appears twice (a server may
//     read the other one),
//   - its tools are tools the client runs itself: OpenAI function tools
//     ("type": "function") and Anthropic tools with an input_schema,
//   - it names no MCP servers and none of the settings that send a server
//     somewhere else (serverSettings),
//   - images, audio, video and files come as data in the request (data: URL,
//     base64), not as an address the server would fetch.
//
// LLM_SERVER_TOOLS=1 at build time turns the check off, for a server whose
// own tools are wanted.

// serverSettings are top-level settings of a request that make a server
// act on the web or talk to another server.
var serverSettings = []string{"mcp_servers", "web_search_options", "api_base", "base_url"}

// urlKeys are the keys of a content block that hold an address or data.
var urlKeys = []string{"image_url", "audio_url", "video_url", "file_url"}

const maxDepth = 256

// checkBody returns why a request body is not forwarded, or nil.
func checkBody(body []byte) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	v, err := decode(dec, 0)
	if err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("text after the JSON object")
	}
	req, ok := v.(map[string]any)
	if !ok {
		return errors.New("the body is not a JSON object")
	}
	for _, k := range serverSettings {
		if !empty(req[k]) {
			return fmt.Errorf("%q", k)
		}
	}
	if err := checkTools(req["tools"]); err != nil {
		return err
	}
	// OpenAI chat and Anthropic: messages; OpenAI responses: input
	for _, k := range []string{"messages", "input", "system"} {
		if err := checkContent(k, req[k], 0); err != nil {
			return err
		}
	}
	return nil
}

// decode reads one JSON value. Unlike json.Unmarshal it refuses an object
// with a key that appears twice, and keys are compared as they are written
// (no folding of case).
func decode(dec *json.Decoder, depth int) (any, error) {
	if depth > maxDepth {
		return nil, errors.New("nested too deep")
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, errors.New("the body is not JSON")
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	switch delim {
	case '{':
		obj := map[string]any{}
		for dec.More() {
			k, err := dec.Token()
			if err != nil {
				return nil, errors.New("the body is not JSON")
			}
			key, _ := k.(string)
			if _, twice := obj[key]; twice {
				return nil, fmt.Errorf("the key %q appears twice", key)
			}
			if obj[key], err = decode(dec, depth+1); err != nil {
				return nil, err
			}
		}
		if _, err := dec.Token(); err != nil {
			return nil, errors.New("the body is not JSON")
		}
		return obj, nil
	case '[':
		list := []any{}
		for dec.More() {
			v, err := decode(dec, depth+1)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		if _, err := dec.Token(); err != nil {
			return nil, errors.New("the body is not JSON")
		}
		return list, nil
	}
	return nil, errors.New("the body is not JSON")
}

// empty: not there, null, or a list or object with nothing in it.
func empty(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	}
	return false
}

// checkTools lets through the tools a client runs itself.
func checkTools(v any) error {
	if v == nil {
		return nil
	}
	tools, ok := v.([]any)
	if !ok {
		return errors.New(`"tools" is not a list`)
	}
	for i, t := range tools {
		tool, _ := t.(map[string]any)
		typ, typed := tool["type"]
		_, schema := tool["input_schema"].(map[string]any)
		_, named := tool["name"].(string)
		switch {
		case tool == nil:
			return fmt.Errorf("tools[%d] is not an object", i)
		case typ == "function":
		case (!typed || typ == "custom") && schema && named:
		case !typed:
			return fmt.Errorf("tools[%d] is no function tool", i)
		default:
			return fmt.Errorf("tools[%d] of the type %q, which the server would run itself", i, short(typ))
		}
	}
	return nil
}

// checkContent looks at the content blocks of messages: v is a list of
// messages or blocks. A block may hold blocks again (the result of a tool).
func checkContent(where string, v any, depth int) error {
	list, ok := v.([]any)
	if !ok || depth > maxDepth {
		return nil // a string, or nothing
	}
	for i, item := range list {
		block, ok := item.(map[string]any)
		if !ok {
			continue
		}
		at := fmt.Sprintf("%s[%d]", where, i)
		// Anthropic: "source": {"type": "url", "url": ...}
		if src, ok := block["source"].(map[string]any); ok {
			if typ := src["type"]; typ == "url" || (typ != "base64" && src["url"] != nil) {
				return fmt.Errorf("%s.source is an address the server would fetch", at)
			}
		}
		// OpenAI and others: "image_url": "..." or {"url": "..."}
		for _, k := range urlKeys {
			u := block[k]
			if obj, ok := u.(map[string]any); ok {
				u = obj["url"]
			}
			if s, ok := u.(string); u != nil && (!ok || !strings.HasPrefix(s, "data:")) {
				return fmt.Errorf("%s.%s is an address the server would fetch", at, k)
			}
		}
		for _, k := range []string{"content", "output"} {
			if err := checkContent(at+"."+k, block[k], depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// short is a value of the request for a message: a string, cut.
func short(v any) string {
	s, ok := v.(string)
	if !ok {
		return "?"
	}
	if len(s) > 60 {
		s = s[:60] + "…"
	}
	return s
}
