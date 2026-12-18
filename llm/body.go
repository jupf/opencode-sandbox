package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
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
//     somewhere else or make it search (serverSettings, the model variant
//     ":online"),
//   - images, audio, video and files come as data in the request (data: URL,
//     base64), not as an address the server would fetch. The whole request
//     is searched for such addresses, not only the places where the OpenAI
//     and the Anthropic API put a block: a server in front of the model may
//     read more than these (walk).
//
// The lists of settings and keys name what is known. A server can have
// more. LLM_STRICT=1 at build time turns the check around for a server that
// does: only top-level keys and block types from a list are forwarded
// (strictKeys, strictTypes), and a new option of the client is refused with
// a message that names it until it is on the list.
//
// LLM_SERVER_TOOLS=1 at build time turns the check off, for a server whose
// own tools are wanted.

// serverSettings are top-level settings of a request that make a server
// act on the web or talk to another server.
var serverSettings = []string{
	// MCP servers and the web search of the OpenAI and the Anthropic API
	"mcp_servers", "web_search_options",
	// another server or another account: LiteLLM takes these from the
	// client ("extra_body" is how its clients pass them)
	"api_base", "base_url", "api_key", "user_config", "extra_body",
	// search and data sources of single providers: OpenRouter, xAI, Azure
	// ("on your data"), Alibaba
	"plugins", "search_parameters", "data_sources", "enable_search",
}

// Keys that hold an address, wherever they are in a request.
var (
	// an address or a data: URL, as a string or as {"url": ...}
	addressKeys = []string{"url", "uri", "image_url", "audio_url", "video_url", "file_url", "document_url", "file_uri"}
	// the id of an uploaded file or the data itself; some servers take an
	// address there ({"type": "file", "file": {"file_id": "https://..."}})
	fileKeys = []string{"file_id", "file_ids", "file_data"}
	// a block or data; some servers take an address as a string
	mediaKeys = []string{"image", "audio", "video", "document", "file"}
)

// toolCalls are the block types whose "input" is what the model called a
// tool with: data of the conversation, whatever it looks like.
var toolCalls = []string{"tool_use", "server_tool_use", "mcp_tool_use"}

// strictKeys are the top-level keys of a request per endpoint that are
// forwarded with LLM_STRICT=1: what the OpenAI and the Anthropic API
// document for a prompt and what common servers take in addition for
// sampling and reasoning. Not on it, among others: stored prompts and
// conversations of the server, background requests, containers.
var strictKeys = map[string][]string{
	"chat/completions": {
		"model", "messages", "tools", "tool_choice", "parallel_tool_calls", "functions", "function_call",
		"stream", "stream_options", "max_tokens", "max_completion_tokens", "n", "stop", "seed", "user",
		"temperature", "top_p", "top_k", "min_p", "presence_penalty", "frequency_penalty", "repetition_penalty",
		"logit_bias", "logprobs", "top_logprobs", "response_format", "prediction", "modalities", "audio",
		"reasoning_effort", "reasoning", "thinking", "enable_thinking", "chat_template_kwargs", "verbosity",
		"metadata", "store", "service_tier", "safety_identifier", "usage",
		"prompt_cache_key", "prompt_cache_retention", "prompt_cache_options", "cache_control",
	},
	"completions": {
		"model", "prompt", "suffix", "stream", "stream_options", "max_tokens", "n", "stop", "seed", "user",
		"temperature", "top_p", "top_k", "min_p", "presence_penalty", "frequency_penalty", "repetition_penalty",
		"logit_bias", "logprobs", "echo", "best_of",
	},
	"responses": {
		"model", "input", "instructions", "tools", "tool_choice", "parallel_tool_calls",
		"stream", "stream_options", "max_output_tokens", "max_tool_calls", "user",
		"temperature", "top_p", "top_logprobs", "reasoning", "text", "truncation", "include",
		"previous_response_id", "context_management", "metadata", "store", "service_tier", "safety_identifier",
		"prompt_cache_key", "prompt_cache_retention", "prompt_cache_options",
	},
	"embeddings": {"model", "input", "dimensions", "encoding_format", "user", "input_type", "truncate"},
	"messages": {
		"model", "messages", "system", "tools", "tool_choice", "max_tokens", "stop_sequences", "stream",
		"temperature", "top_p", "top_k", "thinking", "output_config", "context_management", "cache_control",
		"metadata", "service_tier", "speed", "inference_geo",
	},
	"messages/count_tokens": {
		"model", "messages", "system", "tools", "tool_choice", "thinking", "output_config", "context_management", "cache_control",
	},
}

// strictTypes are the types of blocks that are forwarded with LLM_STRICT=1.
// A block is an object with a "type" in a list, or under a key where the
// APIs put blocks (blockKeys).
var strictTypes = []string{
	// content of a message: OpenAI chat completions, Anthropic, OpenAI responses
	"text", "image_url", "input_audio", "file", "refusal",
	"image", "document", "search_result", "tool_use", "tool_result", "thinking", "redacted_thinking",
	"input_text", "output_text", "input_image", "input_file", "summary_text", "reasoning_text",
	// items of "input" (responses)
	"message", "function_call", "function_call_output", "reasoning", "item_reference",
	// a tool call of an earlier answer, the place of a citation in it, how it reasoned
	"function", "char_location", "page_location", "content_block_location", "search_result_location",
	"reasoning.text", "reasoning.summary", "reasoning.encrypted",
	// a JSON schema (response_format) lists types too
	"string", "number", "integer", "boolean", "object", "array", "null",
}

var blockKeys = []string{"content", "output", "input", "system"}

// checkBody returns why a request body is not forwarded, or nil. endpoint
// is the path relative to the base URL ("chat/completions"); strict: only
// what is on the lists (LLM_STRICT=1).
func checkBody(endpoint string, body []byte, strict bool) error {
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
	// OpenRouter: a model name with this ending searches the web
	if m, ok := req["model"].(string); ok && strings.HasSuffix(strings.ToLower(strings.TrimSpace(m)), ":online") {
		return errors.New(`the model variant ":online", which searches the web`)
	}
	if strict {
		known, ok := strictKeys[endpoint]
		if !ok {
			return fmt.Errorf("no list of keys for %q (LLM_STRICT=1 of the build)", endpoint)
		}
		for _, k := range sortedKeys(req) {
			if !slices.Contains(known, k) {
				return fmt.Errorf("%q is not on the list of keys for %s (LLM_STRICT=1 of the build)", short(k), endpoint)
			}
		}
	}
	if err := checkTools(req["tools"]); err != nil {
		return err
	}
	return walk("", req, strict)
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

const maxDepth = 256

// empty: not there, null, false, or a string, list or object with nothing
// in it.
func empty(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case bool:
		return !v
	case string:
		return v == ""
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

// walk goes through the whole request and looks at every object in it, at
// whatever key it hangs: the same request may be read by the model server
// and by a server in front of it, and each has places of its own for a
// block. at is the path for the message ("" = the request itself).
//
// Not looked at is what is data of the conversation or a description, and
// what no server reads as a block:
//   - "tools" of the request: checkTools; a JSON schema may name a property "url",
//   - what the model called a tool with: "input" of a tool_use block and
//     "arguments" of a function call. `research_fetch` is called with a URL.
func walk(at string, v any, strict bool) error {
	switch v := v.(type) {
	case []any:
		for i, item := range v {
			p := fmt.Sprintf("%s[%d]", at, i)
			if err := blockType(p, item, strict); err != nil {
				return err
			}
			if err := walk(p, item, strict); err != nil {
				return err
			}
		}
	case map[string]any:
		root := at == ""
		// Anthropic: "source": {"type": "url", "url": ...}
		if src, ok := v["source"].(map[string]any); ok && src["type"] == "url" {
			return fetched(join(at, "source"))
		}
		typ, _ := v["type"].(string)
		for _, k := range sortedKeys(v) {
			val, p := v[k], join(at, k)
			switch {
			case root && k == "tools":
				continue
			case !root && k == "arguments":
				continue
			case !root && k == "input" && slices.Contains(toolCalls, typ):
				continue
			case slices.Contains(addressKeys, k):
				if !noAddress(val, false, func(s string) bool { return strings.HasPrefix(s, "data:") }) {
					return fetched(p)
				}
			case slices.Contains(fileKeys, k):
				// an id has no scheme
				if !noAddress(val, true, func(s string) bool { return strings.HasPrefix(s, "data:") || !strings.Contains(s, ":") }) {
					return fetched(p)
				}
			case slices.Contains(mediaKeys, k):
				if !noAddress(val, true, func(s string) bool { return !strings.Contains(s, "://") }) {
					return fetched(p)
				}
			}
			if slices.Contains(blockKeys, k) {
				if err := blockType(p, val, strict); err != nil {
					return err
				}
			}
			if err := walk(p, val, strict); err != nil {
				return err
			}
		}
	}
	return nil
}

// noAddress reports whether the value under a key for addresses is none: a
// string that ok accepts, with lists also a list of such strings. Without
// lists a list of strings is refused: no API has one where one address
// belongs. An object is looked at by walk (a JSON schema describes a
// property "url" with one), other values are no address.
func noAddress(v any, lists bool, ok func(string) bool) bool {
	switch v := v.(type) {
	case string:
		return ok(v)
	case []any:
		for _, item := range v {
			if s, isString := item.(string); isString && (!lists || !ok(s)) {
				return false
			}
		}
	}
	return true
}

func fetched(at string) error {
	return fmt.Errorf("%s is an address the server would fetch", at)
}

// blockType refuses a block of a type that is not on the list (strict).
func blockType(at string, v any, strict bool) error {
	block, ok := v.(map[string]any)
	if !ok || !strict {
		return nil
	}
	if typ, typed := block["type"].(string); typed && !slices.Contains(strictTypes, typ) {
		return fmt.Errorf("%s of the type %q, which is not on the list of block types (LLM_STRICT=1 of the build)", at, short(typ))
	}
	return nil
}

func join(at, key string) string {
	if at == "" {
		return key
	}
	return at + "." + key
}

// sortedKeys: in a fixed order, so that the same request gets the same answer.
func sortedKeys(obj map[string]any) []string {
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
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
