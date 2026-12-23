# Build configuration

What goes into the image at build time is in the repo, not in the user's settings: whoever pulls images from the registry needs none of this.

| What | Where |
|---|---|
| LLM API, LLM URL, provider name, default model | `build.conf` (template `build.conf.example`, git-ignored) or CI variables of the same name |
| Models (IDs, limits, capabilities, variants) | `image/opencode/models.jsonc` (template `models.example.jsonc`, git-ignored) or a CI variable/secret |
| Company CA | `image/certs/*.crt` or a CI secret |
| Allowlist of the team | `proxy/allowlist.d/*.txt` |

## The repo checkout

`ocbox build` builds the proxy, the fetcher, the LLM gateway and the variants you name (default: `OCBOX_DEFAULT_VARIANT`) from a checkout of this repo.
The checkout is the first of these two:

1. `OCBOX_REPO` in the file `settings`, with its full path.
    `ocbox setup` enters it when it runs from a checkout.
2. The checkout the program itself lies in (`<repo>/bin/ocbox`).

Neither the current folder nor an environment variable names a checkout.
Both can come from a project, and what is built here enforces the allowlist and holds the key of the LLM server.
`ocbox build` names the folder before it builds.

Without a checkout, `ocbox build` ends with an error, and messages of `ocbox` name only what works on this computer: `ocbox pull` with a registry, otherwise `docker load` for images that were handed over as a file.
The image of a project does not need a checkout, `ocbox project build` rebuilds it.

## `build.conf`

`build.conf` (format `KEY=value`, is parsed, not executed):

```
LLM_API=openai
LLM_BASE_URL=https://llm.example.internal/v1
LLM_PROVIDER_NAME=Company LLM
LLM_DEFAULT_MODEL=coder
```

- `LLM_API`: which API the server speaks, `openai` (default) or `anthropic`.
    - `openai`: OpenAI Chat Completions (`<LLM_BASE_URL>/chat/completions`), for example vLLM, SGLang, Ollama, LiteLLM.
        OpenCode uses the provider `openai-compatible`.
    - `anthropic`: Anthropic Messages API (`<LLM_BASE_URL>/messages`), OpenCode uses the provider `anthropic-compatible`.
        With it, OpenCode sets `cache_control` breakpoints by itself (last tool definition, system prompt, end of the history), so the long identical beginning of every request comes from the prompt cache.
        For the Anthropic API itself `LLM_BASE_URL=https://api.anthropic.com/v1`, the key in `OCBOX_LLM_API_KEY` goes along as `x-api-key`.
        LiteLLM offers the same API under `/v1/messages`, so also `LLM_BASE_URL=http://<host>:4000/v1`.
    - Anthropic's OpenAI-compatible interface (`api.anthropic.com/v1` with `LLM_API=openai`) works, too, but does not cache: according to Anthropic, there is no prompt caching there.
    - Caching cannot be turned off, with `anthropic` it is always on.
        If you do not want it, use `openai`.
        The lifetime of the cache entries (default 5 minutes) is set by `settings.cache.ttl` per model in `models.jsonc`, for example `"settings": { "cache": { "ttl": "1h" } }`.
        Longer entries cost more when written.
    - `models.jsonc` stays the same with both, `modelID` is the name at the provider (for Anthropic, for example, `claude-sonnet-4-5`).
        Because the image loads no model data from models.dev, capabilities such as `reasoning` and the limits belong in `models.jsonc`.
- `LLM_BASE_URL`: endpoint of the server, `http://` or `https://`, without user, password and query, without `" \ # &` and spaces (`ocbox build` and the image build check this).
    The host does not belong on the proxy's allowlist, `ocbox allow` rejects it.
    The URL is only in the image of the LLM gateway (`llm/`), the sandbox images name the gateway, see [LLM gateway](../security/llm-gateway.md).
    A server on your own computer (for example Ollama) is `http://host.docker.internal:<port>/v1` for the gateway, for that it must listen on the address of the Docker bridge.
- `LLM_SERVER_TOOLS`: `0` (default) or `1`.
    With `0`, the gateway passes on only requests whose tools the client runs itself, and none that make the server fetch something, see [No server-side tools](../security/llm-gateway.md#no-server-side-tools).
    `1` turns this check off.
    Like the URL, the value is only in the image of the gateway.
- `LLM_STRICT`: `0` (default) or `1`.
    With `1`, the gateway passes on only requests whose top-level keys and block types are on its lists, see [Only what is known](../security/llm-gateway.md#llm-strict).
    Try it with your own models first: a `body` entry from `models.jsonc` must be on the list, too (`strictKeys` in `llm/body.go`).
    `ocbox build` rejects it together with `LLM_SERVER_TOOLS=1`, because that switch turns the check off completely.
- <a id="network-pool"></a>`NETWORK_POOL`: address range of the Docker networks that `ocbox` creates, for example `10.213.0.0/16`.
    Empty (default): Docker chooses, often `172.18.0.0/16` and the following.
    Needed if these addresses are taken in your own network, see [Address range of the networks](../security/network.md#address-range-of-the-networks).
    Permitted is a private range of `/24` or larger that nobody else uses.
    The value is in the image of the LLM gateway, and `ocbox` reads it there.
    So whoever gets the images needs no setting of their own and can override it with `OCBOX_NETWORK_POOL` in the settings.
- `LLM_PROVIDER_NAME`: display name of the provider in OpenCode (model selection, status line), default "Self-hosted LLM".
    Without `" \ # &`.
    The provider ID stays `selfhosted` (models `selfhosted/<key>`, policies).
- `LLM_DEFAULT_MODEL`: a key from `models.jsonc`.
    If it is missing, `ocbox build` takes the first.
- Without `build.conf`, the example URL stays, and `ocbox build` warns.

## Models

Copy `image/opencode/models.example.jsonc` to `image/opencode/models.jsonc` (git-ignored, like the certificates) and adjust it.
The content is exactly the `models` map of the OpenCode provider `selfhosted` ([schema](https://opencode.ai/config.json), `providers.*.models`).
So everything works that OpenCode knows per model:

```jsonc
{
  "coder": {
    "modelID": "Qwen/Qwen3-Coder-30B-A3B-Instruct",   // as under /v1/models
    "name": "Qwen3 Coder (self-hosted)",
    "limit": { "context": 131072, "output": 16384 }  // matching the server
  },
  "thinker": {
    "modelID": "Qwen/Qwen3-32B",
    "capabilities": {
      "tools": true,
      "input": ["text", "image"],
      "output": ["text"],
      "reasoning": { "supported": true, "toggle": true }
    },
    "variants": [
      { "id": "fast", "body": { "chat_template_kwargs": { "enable_thinking": false } } }
    ]
  }
}
```

- The key is the name in OpenCode: `selfhosted/coder`, variants with `#`, for example `selfhosted/thinker#fast`.
    You switch in the running session with `/models`, for a single task with `ocbox -- run -m selfhosted/thinker "…"`.
- Comments are permitted, commas after the last entry are not.
- `ocbox build` checks the file before the build (valid JSON, every entry an object with a `modelID`, default model present) and reports errors with the line number.
    `image/opencode/set-models.sh` inserts it into the managed config in the image.
    Without `models.jsonc`, the example goes into the image.
- After a change, run `ocbox build`.
    New sessions use the new image.

### More context when needed

The same model may be in `models.jsonc` several times, with the same `modelID` and different limits.
So the default stays small, and whoever needs more switches with `/models`:

```jsonc
{
  "coder": {
    "modelID": "Qwen/Qwen3-Coder-30B-A3B-Instruct",
    "name": "Qwen3 Coder",
    "limit": { "context": 131072, "output": 16384 }
  },
  "coder-long": {
    "modelID": "Qwen/Qwen3-Coder-30B-A3B-Instruct",
    "name": "Qwen3 Coder (large context)",
    "limit": { "context": 262144, "output": 16384 }
  }
}
```

- `limit.context` is not sent to the server.
    OpenCode only uses it to decide when to summarize the history.
    So the server must accept the largest context entered (for example vLLM `--max-model-len`).
- You can switch in the middle of a session, the history stays.
    If it is too long for the smaller limit when you switch back, OpenCode summarizes it first.
    After a restart, a new session begins with `LLM_DEFAULT_MODEL` again.
- Long requests need more memory and time on the server, so the small entry is the better default.
- It also works per user without a new image: an additional entry under `providers.selfhosted.models` in your own `opencode.jsonc` ([Configuration](../reference/configuration.md)) appears in `/models`, too.
    The limit of a model from the image and the default model cannot be changed there, the managed config wins.
