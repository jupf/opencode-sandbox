package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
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
//     somewhere else or make it search (serverSettings, nestedSettings,
//     elsewhereKeys, litellmSettings), and no model that is known to search
//     on its own (checkModel),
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
	// the same, and on none of LiteLLM's own lists (litellmSettings): two
	// more ways to bring the header with the key along, the provider whose
	// API and address LiteLLM takes, a credential stored on the server
	"headers", "provider_specific_header", "custom_llm_provider", "litellm_credential_name",
	// search and data sources of single providers: OpenRouter, xAI, Azure
	// ("on your data"), Alibaba
	"plugins", "search_parameters", "data_sources", "enable_search",
}

// nestedSettings are refused wherever they are: LiteLLM takes a whole
// configuration of its own from them.
var nestedSettings = []string{"user_config", "extra_body", "model_list", "litellm_params", "litellm_embedding_config"}

// Keys whose value says where something is or on whose account, wherever
// they are in a request, written like snake writes them. The first two lists
// are the last words of a key: "url" is also "image_url" and "fileUri". A
// server in front of the model has many of them, with the names of the
// services it talks to ("aws_bedrock_runtime_endpoint", "langfuse_host",
// also inside "metadata"), and new ones come with every version.
var (
	// an address or a data: URL, as a string or as {"url": ...}
	addressKeys = []string{"url", "urls", "uri", "uris"}
	// another server or another account
	elsewhereKeys = []string{"api_base", "host", "endpoint",
		"api_key", "secret", "secret_key", "public_key", "credentials", "ad_token", "identity_token"}
	// the id of an uploaded file or the data itself; some servers take an
	// address there ({"type": "file", "file": {"file_id": "https://..."}})
	fileKeys = []string{"file_id", "file_ids", "file_data"}
	// a block or data; some servers take an address as a string
	mediaKeys = []string{"image", "audio", "video", "document", "file"}
)

// litellmSettings are the fields through which a request sets the target,
// the account or the prices of a LiteLLM server (litellm-fields.txt, read
// from the source code of LiteLLM): the server, the region, the project and
// the bucket a request and its log go to, the key and the identity LiteLLM
// signs with, and what a token costs. LiteLLM refuses most of them from a
// client itself. But the one in front of the model may be older than a
// field, or its operator lets other clients use it. The rest it takes from
// every client as the client's own: a key of another account
// ("aws_access_key_id", "extra_headers"), which takes the conversation
// there. The value says whether a field counts in metadata too, where
// LiteLLM reads some of them as well.
var litellmSettings = fieldList(litellmFields)

//go:embed litellm-fields.txt
var litellmFields string

// fieldList reads litellm-fields.txt: a field per line, with "top" after
// it when it counts only at the top level of a request.
func fieldList(text string) map[string]bool {
	settings := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		words := strings.Fields(line)
		if len(words) == 0 || strings.HasPrefix(words[0], "#") {
			continue
		}
		// only "top" takes a field out of metadata, and only when every
		// spelling of it has the mark: one this gateway does not know
		// opens nothing
		key := snake(words[0])
		settings[key] = settings[key] || len(words) != 2 || words[1] != "top"
	}
	return settings
}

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

// rules say what checkBody lets through.
type rules struct {
	tools  bool // also what makes the server act itself (LLM_SERVER_TOOLS=1)
	strict bool // only what is on the lists (LLM_STRICT=1)
	once   bool // only one answer per request: the session has a number of requests
}

// checkBody returns why a request body is not forwarded, or nil. endpoint
// is the path relative to the base URL ("chat/completions").
func checkBody(endpoint string, body io.Reader, r rules) error {
	parsing.Lock()
	defer parsing.Unlock()
	dec := json.NewDecoder(body)
	dec.UseNumber()
	left := maxValues
	v, err := decode(dec, 0, &left)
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
	if r.once {
		if err := checkOnce(req); err != nil {
			return err
		}
	}
	if r.tools {
		return nil
	}
	// refused when present, also empty or false: a server may act on the
	// key alone (OpenAI takes "web_search_options": {} as "search with the
	// defaults"). In any case of letters: a server written in Go reads
	// "Tools" as "tools".
	for _, k := range sortedKeys(req) {
		same := func(name string) bool { return strings.EqualFold(k, name) || snake(k) == name }
		if slices.ContainsFunc(serverSettings, same) || (k != "tools" && same("tools")) {
			return fmt.Errorf("%q", short(k))
		}
	}
	if err := litellmSetting("", req, false); err != nil {
		return err
	}
	if r.strict {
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
	return walk("", req, r.strict)
}

// severalAnswers are the settings that make one request several: how many
// answers the model writes for it.
var severalAnswers = []string{"n", "best_of", "num_generations", "num_return_sequences", "candidate_count"}

var errSeveral = errors.New("this session may send a number of requests, and each may ask for one answer")

// checkOnce refuses a request that counts as one and asks for more.
func checkOnce(req map[string]any) error {
	for _, k := range sortedKeys(req) {
		several := slices.Contains(severalAnswers, snake(k))
		if v := req[k]; several && v != nil && v != json.Number("1") {
			return fmt.Errorf("%q: %w", k, errSeveral)
		}
	}
	// LiteLLM asks every model of "a,b"
	if m, _ := req["model"].(string); strings.Contains(m, ",") {
		return fmt.Errorf("several models: %w", errSeveral)
	}
	// "completions" answers every prompt of a list; a list of numbers is one
	// prompt (tokens)
	if list, ok := req["prompt"].([]any); ok && len(list) > 1 {
		if _, tokens := list[0].(json.Number); !tokens {
			return fmt.Errorf("a list as %q: %w", "prompt", errSeveral)
		}
	}
	return nil
}

// searching matches the models that search the web for every prompt, or
// decide to: the variant ":online" (OpenRouter), the search and
// deep-research models of OpenAI and Google, Perplexity, Groq's compound.
// Only the name says so, and a server can give a model any name.
var searching = regexp.MustCompile(`(?i)[:-]online$|-search$|(^|[/._-])(search-preview|search-api|deep-research|sonar|compound)([/:._-]|$)`)

// checkModel looks at the name of a model.
func checkModel(name string) error {
	name = strings.TrimSpace(name)
	if searching.MatchString(name) {
		return fmt.Errorf("the model %q, which searches the web", short(name))
	}
	if strings.Contains(name, "://") {
		return fmt.Errorf("the model %q, which is an address", short(name))
	}
	return nil
}

// decode reads one JSON value. Unlike json.Unmarshal it refuses an object
// with a key that appears twice, and keys are compared as they are written
// (no folding of case). left: so many values more.
func decode(dec *json.Decoder, depth int, left *int) (any, error) {
	if depth > maxDepth {
		return nil, errors.New("nested too deep")
	}
	if *left--; *left < 0 {
		return nil, fmt.Errorf("more than %d values", maxValues)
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
			if obj[key], err = decode(dec, depth+1, left); err != nil {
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
			v, err := decode(dec, depth+1, left)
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

// maxValues bounds the values in a request. A long conversation has some ten
// thousand; one value of two bytes needs up to a hundred times that in
// memory.
var maxValues = 500_000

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
// A key is compared as snake writes it. Its value counts when it is a text
// or a list of them: an object under "url" or "host" is a block, which is
// looked at itself, or the description of a property in a JSON schema.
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
			val, p, name := v[k], join(at, k), snake(k)
			switch {
			case root && k == "tools":
				continue
			case !root && k == "arguments":
				continue
			case !root && k == "input" && slices.Contains(toolCalls, typ):
				continue
			case slices.Contains(nestedSettings, name):
				return fmt.Errorf("%s", p)
			case name == "model":
				if m, ok := val.(string); ok {
					if err := checkModel(m); err != nil {
						return err
					}
				}
			case name == "models", lastWords(name, []string{"fallbacks"}):
				if err := checkModels(p, val, name == "models"); err != nil {
					return err
				}
			case lastWords(name, []string{"metadata"}):
				if _, text := val.(string); text {
					return fmt.Errorf("%s as text, which the server would read as JSON", p)
				}
				if err := litellmSetting(p, val, true); err != nil {
					return err
				}
			case lastWords(name, elsewhereKeys):
				if !noAddress(val, false, func(s string) bool { return s == "" }) {
					return fmt.Errorf("%s names another server or account", p)
				}
			case lastWords(name, addressKeys):
				if !noAddress(val, false, func(s string) bool { return strings.HasPrefix(s, "data:") }) {
					return fetched(p)
				}
			case slices.Contains(fileKeys, name):
				// an id has no scheme
				if !noAddress(val, true, func(s string) bool { return strings.HasPrefix(s, "data:") || !strings.Contains(s, ":") }) {
					return fetched(p)
				}
			case slices.Contains(mediaKeys, name):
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

// litellmSetting refuses an object with one of litellmSettings as a key,
// whatever its value: LiteLLM goes by the key, too. v is the request itself
// or its metadata, the two places LiteLLM reads these fields from.
func litellmSetting(at string, v any, metadata bool) error {
	obj, _ := v.(map[string]any)
	for _, k := range sortedKeys(obj) {
		if inMetadata, known := litellmSettings[snake(k)]; known && (inMetadata || !metadata) {
			return fmt.Errorf("%s sets the target, the account or the prices of a LiteLLM server", join(at, k))
		}
	}
	return nil
}

// checkModels looks at a list of models to use instead. Each is a name:
// LiteLLM also takes an object there, a request of its own with tools and
// settings that nothing here has looked at.
func checkModels(at string, v any, objects bool) error {
	if v == nil {
		return nil
	}
	list, ok := v.([]any)
	if !ok && !objects {
		return fmt.Errorf("%s is not a list of models", at)
	}
	for i, item := range list {
		if name, ok := item.(string); ok {
			if err := checkModel(name); err != nil {
				return err
			}
		} else if !objects {
			return fmt.Errorf("%s[%d] is not the name of a model", at, i)
		}
	}
	return nil
}

// snake writes a key like most APIs do: "fileUri", "FILE_URI" and "file-uri"
// are "file_uri".
func snake(key string) string {
	var b strings.Builder
	small := false
	for _, c := range key {
		if unicode.IsUpper(c) && small {
			b.WriteByte('_')
		}
		small = !unicode.IsUpper(c) && c != '_' && c != '-'
		if c == '-' {
			c = '_'
		}
		b.WriteRune(unicode.ToLower(c))
	}
	return b.String()
}

// lastWords reports whether a key (as snake writes it) is one of names or
// ends with one.
func lastWords(key string, names []string) bool {
	return slices.ContainsFunc(names, func(n string) bool {
		rest, ok := strings.CutSuffix(key, n)
		return ok && (rest == "" || strings.HasSuffix(rest, "_"))
	})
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
