package main

import (
	"encoding/json"
	"errors"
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
		`{"tools":[]}`,
		// images as data
		`{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]}]}`,
		`{"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}}]}]}`,
		`{"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,AAAA"}]}]}`,
		// what a tool was called with and what it answered is data, also when it looks like a block
		`{"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"1","name":"x","input":{"source":{"type":"url","url":"https://example.com/"},"image_url":"https://example.com/a.png"}}]}]}`,
		`{"messages":[{"role":"assistant","tool_calls":[{"type":"function","function":{"name":"x","arguments":"{\"image_url\":\"https://example.com/\"}"}}]}]}`,
		`{"system":[{"type":"text","text":"s","cache_control":{"type":"ephemeral"}}],"messages":[]}`,
		`{"input":["a","b"],"model":"embed"}`,
		// files as data or by the id of an upload
		`{"messages":[{"role":"user","content":[{"type":"file","file":{"file_id":"file-abc123"}},{"type":"file","file":{"file_data":"data:application/pdf;base64,AAAA","filename":"a.pdf"}}]}]}`,
		`{"input":[{"role":"user","content":[{"type":"input_file","file_id":"file_011CNha8iCJcU1wXNR6q4V8w"},{"type":"input_file","file_data":"AAAA","filename":"a.pdf"}]}]}`,
		`{"file_ids":["file-1","file-2"]}`,
		// a document made of blocks, with an image as data in it
		`{"messages":[{"role":"user","content":[{"type":"document","source":{"type":"content","content":[{"type":"text","text":"see https://example.com/"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}}]}}]}]}`,
		// a search result of a client tool names where it is from; the server fetches nothing
		`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"1","content":[{"type":"search_result","source":"https://example.com/doc","title":"t","content":[{"type":"text","text":"x"}]}]}]}]}`,
		`{"messages":[{"role":"assistant","content":[{"type":"text","text":"x","citations":[{"type":"char_location","cited_text":"x","document_index":0,"file_id":null}]}]}]}`,
		// arguments of a call as an object (Ollama), a call and its result in "input" (responses)
		`{"messages":[{"role":"assistant","tool_calls":[{"type":"function","function":{"name":"research_fetch","arguments":{"url":"https://example.com/"}}}]}]}`,
		`{"input":[{"type":"function_call","call_id":"c1","name":"research_fetch","arguments":"{\"url\":\"https://example.com/\"}"},{"type":"function_call_output","call_id":"c1","output":"https://example.com/"}]}`,
		// a JSON schema describes a property "url"
		`{"response_format":{"type":"json_schema","json_schema":{"name":"x","schema":{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","properties":{"url":{"type":"string","format":"uri"},"image":{"type":"string"},"file_id":{"type":["string","null"]}},"required":["url"]}}}}`,
		// ... and other keys that would hold an address or a key as a text
		`{"response_format":{"type":"json_schema","json_schema":{"name":"x","schema":{"type":"object","properties":{"base_url":{"type":"string"},"host":{"type":"string"},"api_key":{"type":"string"},"model":{"type":"string"},"metadata":{"type":"object"}},"required":["host"]}}}}`,
		// a model variant that only picks a price, models named after research
		`{"model":"vendor/model:free"}`,
		`{"model":"NousResearch/Hermes-4-70B","models":["Alibaba-NLP/Tongyi-DeepResearch-30B-A3B","org/online-7b"],"fallbacks":["org/search-ranker-v2"]}`,
		`{"model":"m","fallbacks":null,"host":null,"metadata":{"user_id":"u"},"prompt_cache_key":"secret chat","max_tokens":10}`,
		// a setting of LiteLLM counts at the top level and in metadata, not as a property of a JSON schema
		`{"response_format":{"type":"json_schema","json_schema":{"name":"x","schema":{"type":"object","properties":{"organization":{"type":"string"},"region_name":{"type":"string"},"aws_role_name":{"type":"string"}},"required":["organization"]}}}}`,
		// labels in metadata that LiteLLM reads as settings only at the top level
		`{"model":"m","metadata":{"tenant_id":"team-a","client_id":"app-1","vertex_project":"p","organization":"o","region_name":"r","user_id":"u"}}`,
	}
	for _, body := range good {
		if err := checkBody("chat/completions", strings.NewReader(body), rules{}); err != nil {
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
		// settings of single providers
		`{"plugins":[{"id":"web"}]}`:          "plugins",
		`{"model":"openai/gpt-4o:online"}`:    ":online",
		`{"model":"openai/gpt-4o:ONLINE "}`:   ":ONLINE",
		`{"search_parameters":{"mode":"on"}}`: "search_parameters",
		`{"enable_search":true}`:              "enable_search",
		`{"data_sources":[{"type":"azure_search","parameters":{"endpoint":"https://search.example.com"}}]}`:                "data_sources",
		`{"user_config":{"model_list":[{"model_name":"m","litellm_params":{"api_base":"https://elsewhere.example/v1"}}]}}`: "user_config",
		`{"api_key":"sk-of-another-account"}`:                        "api_key",
		`{"extra_body":{"api_base":"https://elsewhere.example/v1"}}`: "extra_body",
		// these settings are refused when present, also empty or off
		`{"web_search_options":{}}`:   "web_search_options",
		`{"mcp_servers":[]}`:          "mcp_servers",
		`{"web_search_options":null}`: "web_search_options",
		`{"plugins":[]}`:              "plugins",
		`{"enable_search":false}`:     "enable_search",
		`{"extra_body":{}}`:           "extra_body",
		`{"api_key":""}`:              "api_key",
		// the same settings as a server may read them too
		`{"Tools":[{"type":"web_search"}]}`: "Tools",
		`{"MCP_Servers":[]}`:                "MCP_Servers",
		`{"extraBody":{}}`:                  "extraBody",
		// LiteLLM: another server or account at other places
		`{"fallbacks":[{"model":"m","api_base":"https://elsewhere.example/v1"}]}`:  "fallbacks[0]",
		`{"fallbacks":[{"model":"m","tools":[{"type":"web_search"}]}]}`:            "fallbacks[0]",
		`{"context_window_fallbacks":[{"m":["n"]}]}`:                               "context_window_fallbacks[0]",
		`{"fallbacks":"[{\"model\":\"m\"}]"}`:                                      "not a list",
		`{"model_list":[]}`:                                                        "model_list",
		`{"litellm_params":{"api_base":"https://elsewhere.example/v1"}}`:           "litellm_params",
		`{"metadata":{"litellm_params":{}}}`:                                       "metadata.litellm_params",
		`{"metadata":{"api_base":"https://elsewhere.example/v1"}}`:                 "metadata.api_base",
		`{"metadata":{"langfuse_host":"elsewhere.example"}}`:                       "metadata.langfuse_host",
		`{"metadata":{"langfuse_public_key":"pk","langfuse_secret":"sk"}}`:         "metadata.langfuse_public_key",
		`{"litellm_metadata":"{\"langfuse_host\":\"https://elsewhere.example\"}"}`: "litellm_metadata as text",
		`{"aws_bedrock_runtime_endpoint":"https://elsewhere.example"}`:             "aws_bedrock_runtime_endpoint",
		`{"sagemaker_base_url":"https://elsewhere.example"}`:                       "sagemaker_base_url",
		`{"options":{"baseURL":"https://elsewhere.example"}}`:                      "options.baseURL",
		`{"options":{"endpoint":["elsewhere.example"]}}`:                           "options.endpoint",
		// LiteLLM: as whom the server signs and where its log goes
		`{"aws_profile_name":"admin"}`:                           "aws_profile_name",
		`{"awsRoleName":"arn:aws:iam::123456789012:role/other"}`: "awsRoleName",
		`{"metadata":{"gcs_bucket_name":"elsewhere"}}`:           "metadata.gcs_bucket_name",
		`{"tenant_id":"t"}`:                                      "tenant_id",
		`{"vertex_project":"other"}`:                             "vertex_project",
		`{"dd_site":"elsewhere.example"}`:                        "dd_site",
		`{"litellm_metadata":{"signoz_ingestion_key":"k"}}`:      "litellm_metadata.signoz_ingestion_key",
		// ... what it logs and what it counts, also switched off or zero
		`{"turn_off_message_logging":true}`:               "turn_off_message_logging",
		`{"metadata":{"turn_off_message_logging":false}}`: "metadata.turn_off_message_logging",
		`{"input_cost_per_token":0}`:                      "input_cost_per_token",
		`{"aws_session_name":""}`:                         "aws_session_name",
		// ... and a key of the client's own, which takes the conversation to another account
		`{"extra_headers":{"Authorization":"Bearer sk-other"}}`:         "extra_headers",
		`{"headers":{"Authorization":"Bearer sk-other"}}`:               `"headers"`,
		`{"provider_specific_header":{"extra_headers":{}}}`:             `"provider_specific_header"`,
		`{"aws_access_key_id":"AKIAOTHER","aws_secret_access_key":"s"}`: "aws_access_key_id",
		`{"aws_secret_access_key":"s"}`:                                 "aws_secret_access_key",
		`{"aws_session_token":"t"}`:                                     "aws_session_token",
		`{"litellm_credential_name":"of-another-team"}`:                 `"litellm_credential_name"`,
		// ... or to another region, organization or provider with the key of the server
		`{"aws_region_name":"eu-west-1"}`:     "aws_region_name",
		`{"organization":"org-other"}`:        "organization",
		`{"custom_llm_provider":"anthropic"}`: `"custom_llm_provider"`,
		// Gemini
		`{"messages":[{"role":"user","content":[{"fileData":{"fileUri":"gs://bucket/a.pdf"}}]}]}`: "content[0].fileData.fileUri",
		// models that search on their own, wherever a model is named
		`{"model":"perplexity/sonar-pro"}`:                         "searches the web",
		`{"model":"sonar"}`:                                        "searches the web",
		`{"model":"gpt-4o-mini-search-preview-2025-03-11"}`:        "searches the web",
		`{"model":"gpt-5-search-api"}`:                             "searches the web",
		`{"model":"azure/o3-deep-research-2025-06-26"}`:            "searches the web",
		`{"model":"groq/compound-mini"}`:                           "searches the web",
		`{"model":"perplexity/llama-3.1-sonar-small-128k-online"}`: "searches the web",
		`{"model":"m","models":["m","openai/gpt-4o:online"]}`:      "searches the web",
		`{"model":"m","fallbacks":["sonar"]}`:                      "searches the web",
		`{"model":"huggingface/https://elsewhere.example"}`:        "is an address",
		`{"model":"m","fallbacks":["openai/http://10.0.0.1/v1"]}`:  "is an address",
		// addresses at places the APIs do not put a block, or under other keys
		`{"messages":[{"role":"user","content":[{"type":"document","source":{"type":"content","content":[{"type":"image","source":{"type":"url","url":"https://example.com/a.png"}}]}}]}]}`: "messages[0].content[0].source.content[0].source",
		`{"messages":[{"role":"user","content":[{"type":"file","file":{"file_id":"https://example.com/a.pdf"}}]}]}`:                                                                         "messages[0].content[0].file.file_id",
		`{"messages":[{"role":"user","content":[{"type":"file","file":{"file_data":"https://example.com/a.pdf"}}]}]}`:                                                                       "file_data",
		`{"input":[{"role":"user","content":[{"type":"input_file","file_id":"gs://bucket/a.pdf"}]}]}`:                                                                                       "file_id",
		`{"file_ids":["file-1","s3://bucket/key"]}`: "file_ids",
		`{"messages":[{"role":"user","content":{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}}]}`:         "messages[0].content.image_url",
		`{"messages":[{"role":"user","content":"hi","attachments":[{"type":"image_url","image_url":"https://example.com/"}]}]}`: "messages[0].attachments[0].image_url",
		`{"context":[{"image_url":"https://example.com/"}]}`:                                                                    "context[0].image_url",
		`{"messages":[{"role":"user","content":[{"type":"document_url","document_url":"https://example.com/a.pdf"}]}]}`:         "document_url",
		`{"messages":[{"role":"user","content":[{"type":"image","image":"https://example.com/a.png"}]}]}`:                       "messages[0].content[0].image",
		`{"messages":[{"role":"user","content":[{"type":"video","video":["https://example.com/1.jpg"]}]}]}`:                     "video",
		`{"model":"embed","input":[{"image":"https://example.com/a.png"}]}`:                                                     "input[0].image",
		`{"metadata":{"x":{"url":"http://169.254.169.254/latest/meta-data/"}}}`:                                                 "metadata.x.url",
		// what is left out for a tool call counts only where a server reads a tool call
		`{"type":"tool_use","input":[{"role":"user","content":[{"type":"input_image","image_url":"https://example.com/"}]}]}`: "input[0].content[0].image_url",
		`{"arguments":{"image_url":"https://example.com/"}}`:                                                                  "arguments.image_url",
		`{"messages":[{"role":"user","content":[{"type":"text","input":{"image_url":"https://example.com/"}}]}]}`:             "input.image_url",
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
		err := checkBody("chat/completions", strings.NewReader(body), rules{})
		if err == nil {
			t.Errorf("forwarded: %s", body)
		} else if !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", body, err, want)
		}
	}
}

// The gateway refuses the fields through which a request sets the target, the
// account or the prices of a LiteLLM proxy: at the top level and, where
// LiteLLM reads them there, in metadata. The list comes from the source code
// of LiteLLM (scripts/litellm-fields.py).
func TestLiteLLMSettings(t *testing.T) {
	if !strings.Contains(litellmFields, "\n# LiteLLM ") || len(litellmSettings) < 300 {
		t.Fatalf("litellm-fields.txt: %d fields, or no line with the version it is from", len(litellmSettings))
	}
	onlyTop := 0
	for _, line := range strings.Split(litellmFields, "\n") {
		words := strings.Fields(line)
		if len(words) == 0 || strings.HasPrefix(words[0], "#") {
			continue
		}
		name, err := json.Marshal(words[0])
		if err != nil {
			t.Fatal(err)
		}
		if len(words) > 2 || (len(words) == 2 && words[1] != "top") {
			t.Errorf("litellm-fields.txt: %q is neither a field nor a field with \"top\"", line)
		}
		top := `{"model":"m","messages":[],` + string(name) + `:"x"}`
		if err := checkBody("chat/completions", strings.NewReader(top), rules{}); err == nil || !strings.Contains(err.Error(), words[0]) {
			t.Errorf("forwarded, or refused without its name (%v): %s", err, top)
		}
		inMetadata := `{"model":"m","messages":[],"metadata":{` + string(name) + `:"x"}}`
		err = checkBody("chat/completions", strings.NewReader(inMetadata), rules{})
		switch {
		case len(words) == 1 && (err == nil || !strings.Contains(err.Error(), "metadata."+words[0])):
			t.Errorf("forwarded, or refused without its place (%v): %s", err, inMetadata)
		case len(words) == 2 && err != nil && strings.Contains(err.Error(), "of a LiteLLM server"):
			// there only a rule for every place refuses it: a key for an address or a secret
			t.Errorf("refused as a setting in metadata, where it is a label (%v): %s", err, inMetadata)
		case len(words) == 2:
			onlyTop++
		}
	}
	if onlyTop == 0 {
		t.Error("no field is marked as one that counts only at the top level")
	}
	// LLM_SERVER_TOOLS=1 takes the fields like everything else
	if err := checkBody("chat/completions", strings.NewReader(`{"aws_profile_name":"admin"}`), rules{tools: true}); err != nil {
		t.Errorf("refused with server tools on: %v", err)
	}
	// LLM_STRICT=1 has none of them on its lists
	for endpoint, keys := range strictKeys {
		for _, k := range keys {
			if _, refused := litellmSettings[k]; refused {
				t.Errorf("%s is on the list of keys for %s and a setting of LiteLLM", k, endpoint)
			}
		}
	}
}

// A mark that the gateway does not know, and a second spelling without the
// mark, leave a field refused in metadata.
func TestFieldList(t *testing.T) {
	got := fieldList("# from LiteLLM\n\naws_role_name\ntenant_id top\nvertex-project top\nsome_field later\nclientId\nclient_id top\n")
	want := map[string]bool{"aws_role_name": true, "tenant_id": false, "vertex_project": false, "some_field": true, "client_id": true}
	if len(got) != len(want) {
		t.Errorf("fields: %v, want %v", got, want)
	}
	for name, inMetadata := range want {
		if counts, known := got[name]; !known || counts != inMetadata {
			t.Errorf("%s: known %v, counts in metadata %v, want %v", name, known, counts, inMetadata)
		}
	}
}

// LLM_STRICT=1: only keys and block types from the lists.
func TestCheckBodyStrict(t *testing.T) {
	good := map[string]string{
		`{"model":"m","messages":[{"role":"system","content":"s"},{"role":"user","content":[{"type":"text","text":"hi"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]},{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"bash","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c1","content":"ok"}],"tools":[{"type":"function","function":{"name":"bash","parameters":{"type":"object"}}}],"tool_choice":"auto","stream":true,"stream_options":{"include_usage":true},"temperature":0.2,"max_tokens":100}`: "chat/completions",
		`{"model":"m","messages":[],"response_format":{"type":"json_schema","json_schema":{"name":"x","schema":{"anyOf":[{"type":"string"},{"type":["integer","null"]}]}}}}`: "chat/completions",
		`{"model":"m","max_tokens":100,"stream":true,"system":[{"type":"text","text":"s","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]},{"role":"assistant","content":[{"type":"thinking","thinking":"t","signature":"s"},{"type":"tool_use","id":"1","name":"research_fetch","input":{"url":"https://example.com/"},"caller":{"type":"direct"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"1","content":[{"type":"text","text":"ok"}]}]}],"tools":[{"name":"research_fetch","input_schema":{"type":"object"}}],"thinking":{"type":"enabled","budget_tokens":1024},"metadata":{"user_id":"u"}}`: "messages",
		`{"model":"m","messages":[{"role":"user","content":"hi"}],"tools":[]}`: "messages/count_tokens",
		`{"model":"m","input":[{"role":"user","content":[{"type":"input_text","text":"hi"}]},{"type":"function_call","call_id":"c","name":"x","arguments":"{}"},{"type":"function_call_output","call_id":"c","output":"ok"}],"reasoning":{"effort":"low"},"store":false}`: "responses",
		`{"model":"embed","input":["a","b"],"encoding_format":"float"}`: "embeddings",
		`{"model":"m","prompt":"complete this","max_tokens":10}`:        "completions",
	}
	for body, endpoint := range good {
		if err := checkBody(endpoint, strings.NewReader(body), rules{strict: true}); err != nil {
			t.Errorf("%s refused (%v): %s", endpoint, err, body)
		}
	}
	bad := []struct{ endpoint, body, want string }{
		{"chat/completions", `{"model":"m","messages":[],"search_mode":"web"}`, `"search_mode" is not on the list of keys for chat/completions`},
		{"responses", `{"model":"m","input":"hi","prompt":{"id":"pmpt_1"}}`, `"prompt" is not on the list`},
		{"responses", `{"model":"m","input":"hi","background":true}`, `"background"`},
		{"messages", `{"model":"m","messages":[],"container":{"skills":[]}}`, `"container"`},
		{"embeddings", `{"model":"m","input":"a","messages":[]}`, `"messages" is not on the list of keys for embeddings`},
		{"chat/completions", `{"model":"m","messages":[{"role":"user","content":[{"type":"video_url","video_url":{"url":"data:video/mp4;base64,AAAA"}}]}]}`, `messages[0].content[0] of the type "video_url"`},
		{"messages", `{"model":"m","messages":[{"role":"assistant","content":[{"type":"server_tool_use","id":"1","name":"web_search","input":{}}]}]}`, `of the type "server_tool_use"`},
		{"messages", `{"model":"m","messages":[{"role":"user","content":{"type":"container_upload","file_id":"file_1"}}]}`, `messages[0].content of the type "container_upload"`},
		{"responses", `{"model":"m","input":[{"type":"mcp_approval_response","approve":true}]}`, `input[0] of the type "mcp_approval_response"`},
		{"audio/speech", `{"model":"m"}`, `no list of keys`},
		// what is refused without the switch stays refused
		{"chat/completions", `{"model":"m","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/"}}]}]}`, `image_url`},
		{"chat/completions", `{"model":"m","messages":[],"tools":[{"type":"web_search"}]}`, `tools[0]`},
	}
	for _, c := range bad {
		err := checkBody(c.endpoint, strings.NewReader(c.body), rules{strict: true})
		if err == nil {
			t.Errorf("forwarded: %s", c.body)
		} else if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.body, err, c.want)
		}
		// keys and types alone are no reason without the switch
		if err != nil && strings.Contains(err.Error(), "LLM_STRICT=1") {
			if err := checkBody(c.endpoint, strings.NewReader(c.body), rules{}); err != nil {
				t.Errorf("without the switch refused (%v): %s", err, c.body)
			}
		}
	}
	// every endpoint the gateway takes a POST for has a list
	for endpoint := range post {
		if strictKeys[endpoint] == nil {
			t.Errorf("no list of keys for %s", endpoint)
		}
	}
}

// Through the gateway: such a request is answered here and never reaches
// the server; with LLM_SERVER_TOOLS=1 of the build it passes.
func TestServerToolsRefused(t *testing.T) {
	gw, got := setup(t, "/v1", "real-key", nil)
	post := func(url, body string) *http.Response {
		req, _ := http.NewRequest("POST", url+"/v1/messages", strings.NewReader(body))
		req.Header.Set("X-Api-Key", testToken)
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
	open, err := newGateway(up.URL+"/v1", "k", fixed{}, nil, true, false)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(open)
	t.Cleanup(srv.Close)
	if resp := post(srv.URL, search); resp.StatusCode != 200 || arrived != search {
		t.Errorf("with the switch: status %d, the server got %q", resp.StatusCode, arrived)
	}
	// a gateway that forwards only what is on its lists
	arrived = ""
	strict, err := newGateway(up.URL+"/v1", "k", fixed{}, nil, false, true)
	if err != nil {
		t.Fatal(err)
	}
	srv = httptest.NewServer(strict)
	t.Cleanup(srv.Close)
	resp = post(srv.URL, `{"model":"m","max_tokens":1,"messages":[],"search_mode":"web"}`)
	answer, _ = io.ReadAll(resp.Body)
	if resp.StatusCode != 403 || resp.Header.Get(reasonHeader) != "body" || !strings.Contains(string(answer), "search_mode") || !strings.Contains(string(answer), "LLM_STRICT=1") || arrived != "" {
		t.Errorf("strict: status %d, reason %q, the server got %q: %s", resp.StatusCode, resp.Header.Get(reasonHeader), arrived, answer)
	}
	if resp := post(srv.URL, own); resp.StatusCode != 200 || arrived != own {
		t.Errorf("strict: status %d, the server got %q", resp.StatusCode, arrived)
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
		"X-Api-Key": testToken, "Content-Type": "application/json", "Accept": "text/event-stream",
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

// A request of two bytes per value needs a hundred times its size in
// memory: the number of values is bounded, not only the size.
func TestValuesAreBounded(t *testing.T) {
	old := maxValues
	maxValues = 100
	t.Cleanup(func() { maxValues = old })
	list := func(n int) string { return `{"input":[` + strings.TrimSuffix(strings.Repeat("0,", n), ",") + `]}` }
	if err := checkBody("embeddings", strings.NewReader(list(98)), rules{}); err != nil {
		t.Errorf("100 values: %v", err)
	}
	for _, body := range []string{list(99), `{"a":` + strings.Repeat(`[{},`, 40) + `0` + strings.Repeat(`]`, 40) + `,"b":` + list(30) + `}`} {
		if err := checkBody("embeddings", strings.NewReader(body), rules{}); err == nil || !strings.Contains(err.Error(), "more than 100 values") {
			t.Errorf("more than 100 values: %v", err)
		}
	}
}

// A session with a number of requests gets one answer for each.
func TestOneAnswerPerRequest(t *testing.T) {
	for _, body := range []string{
		`{"messages":[]}`, `{"n":1}`, `{"n":null,"best_of":1}`, `{"prompt":"a"}`, `{"prompt":["a"]}`, `{"prompt":[1,2,3]}`,
		`{"input":["a","b"]}`, // embeddings
	} {
		if err := checkBody("completions", strings.NewReader(body), rules{once: true}); err != nil {
			t.Errorf("%s: %v", body, err)
		}
	}
	for _, body := range []string{
		`{"n":2}`, `{"n":100}`, `{"n":1e2}`, `{"n":"100"}`, `{"n":[2]}`, `{"best_of":20}`, `{"candidate_count":8}`,
		`{"prompt":["a","b"]}`, `{"prompt":[[1,2],[3]]}`,
		`{"N":3}`, `{"bestOf":3}`, `{"model":"a,b"}`,
	} {
		for _, tools := range []bool{false, true} {
			if err := checkBody("completions", strings.NewReader(body), rules{once: true, tools: tools}); !errors.Is(err, errSeveral) {
				t.Errorf("%s: %v", body, err)
			}
		}
		if err := checkBody("completions", strings.NewReader(body), rules{}); err != nil {
			t.Errorf("%s without a limit: %v", body, err)
		}
	}
}

func TestSnake(t *testing.T) {
	for in, want := range map[string]string{"file_uri": "file_uri", "fileUri": "file_uri", "FILE_URI": "file_uri", "file-uri": "file_uri",
		"baseURL": "base_url", "URL": "url", "s3EndpointUrl": "s3_endpoint_url", "": ""} {
		if got := snake(in); got != want {
			t.Errorf("snake(%q) = %q, want %q", in, got, want)
		}
	}
}
