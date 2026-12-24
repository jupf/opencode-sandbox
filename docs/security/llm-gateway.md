# LLM gateway

OpenCode must be able to use the LLM server, but the agent should not get hold of its API key: a key that it can read, it can pass along through an approved URL or a host on the allowlist, and the key then works everywhere.
So the sandbox does not talk to the LLM server but to the container `ocbox-llm`:

![How an LLM request is handled: The gateway checks path, token, limits and content, then it replaces the token with the key.](../images/llm-request.svg)

In addition, [size and volume limits](#size-and-volume-limits) apply.
With `LLM_SERVER_TOOLS=1`, the check of the content is dropped, see [No server-side tools](#no-server-side-tools).

## How a request is handled

The managed config names `http://ocbox-llm:8080/v1` as the fixed `baseURL`.
The gateway passes the request on to the LLM server and inserts the key.
The server's URL is only in the gateway image (`LLM_BASE_URL` from `build.conf` or CI), the key only in its environment (`ocbox` splits the `env` file: LLM key to the gateway, search key to the fetcher, the rest to the sandbox).

## Token instead of key

In the sandbox, `OCBOX_LLM_API_KEY` holds a token.
Every session gets its own: `ocbox` generates it at random at the start, gives it to the container and writes it, together with the network of the session, to a file that only the gateway reads (`~/.local/share/opencode-sandbox/run/llm-sessions/`, readable only for your own user, which is why the gateway runs under that user's ID).
The gateway accepts a token only from the network of its session and replaces it with the key, as `Authorization: Bearer` or `x-api-key`, depending on how the client sends it.
At the end of the session, `ocbox` deletes the file, and the token is no longer valid.
A token that the agent writes to a file of the project, gives to a web page or passes to another session is worthless there, and also on the host and in the other containers.
The files are on the host, so a restarted gateway still knows the running sessions.

## Only LLM endpoints

The gateway passes through `POST` to `chat/completions`, `completions`, `responses`, `embeddings`, `messages` and `messages/count_tokens`, and `GET` to `models` and `models/<id>` (an ID may contain slashes, `org/name`).
It answers everything else itself with 403, including every request that wants to switch the protocol (`Upgrade`, that is, WebSocket or h2c): after such a switch, the connection would be a tunnel to the server, past the list of paths.
So with the user's key the agent does not reach the key management, files or admin pages of the same server (for example with LiteLLM).
The path must match literally, `..` or encoded slashes do not get through.

## Size and volume limits

All sessions share one gateway with 512 MB of memory.
So that a sandbox does not block it or bring it down for the others, these limits apply:

- A request has at most 32 MB (otherwise 413) and at most 500,000 JSON values (otherwise 403).
    Its body must be there completely after two minutes, otherwise it ends with 408, and the connection is closed.
- At most 32 requests per address and 256 in total are open at the same time, every further one gets 429 at once.
- The bodies that the gateway is currently checking or sending to the server take up at most 96 MB together, those of one session at most 48 MB.
    What no longer fits gets 429, and OpenCode tries again by itself.
    What the server already has no longer counts, so a long answer takes up nothing.
- An address holds at most 64 connections, all together 512.
    The gateway closes every further one at once.

## Only what an LLM client needs

Of the headers of a request, the gateway passes on only those that describe the content and the API version (`Content-Type`, `Accept`, `Accept-Encoding`, `User-Agent`, `anthropic-version`, `anthropic-beta`, `OpenAI-Beta`, `Idempotency-Key`), plus the key.
All others stay in the gateway, including those with which a server in front of the model (for example LiteLLM) chooses the destination or account of a request.
The query is not passed on.

## No server-side tools

Some LLM servers do something themselves if the request asks for it: they search the web, fetch a URL, talk to an MCP server or load an image from an address.
Any process in the sandbox can build such a request, and the answer would come back without an approval on the host.
The gateway therefore reads the body of every request with a prompt (`POST`) and passes it on only if

- it is exactly one JSON object in which no key occurs twice (a server could read the other one),
- its tools are ones that the client runs itself: function tools of the OpenAI API (`"type": "function"`) and tools of the Anthropic API with an `input_schema`.
    Everything else under `tools` (`web_search`, `web_fetch`, `code_execution`, `mcp` and so on) is run by the server,
- it names no MCP servers (`mcp_servers`) and sets no option that makes the server search or sends it elsewhere: `web_search_options`, `api_base`, `base_url`, `api_key`, `headers`, `provider_specific_header`, `custom_llm_provider`, `litellm_credential_name`, `user_config` and `extra_body` (through these, LiteLLM accepts the destination and credentials from the client), `plugins` (OpenRouter), `search_parameters` (xAI), `data_sources` (Azure) and `enable_search` (Alibaba).
    The gateway rejects these keys even if they are merely there, also empty or with `false`: a server can react to the key alone (for OpenAI, `"web_search_options": {}` means "search with the defaults").
    Letter case does not matter here,
- nothing further inside sends the server elsewhere either, for example in `metadata`: the gateway rejects `user_config`, `extra_body`, `model_list`, `litellm_params` and `litellm_embedding_config` in any place.
    Under a key that ends in `api_base`, `host`, `endpoint`, `api_key`, `secret`, `secret_key`, `public_key`, `credentials`, `ad_token` or `identity_token` (`aws_bedrock_runtime_endpoint`, `langfuse_host`), there must be no text.
    `metadata` is an object, not a text that the server would read as JSON.
    `fallbacks` is a list of model names: LiteLLM also accepts whole requests there, with their own destination and tools,
- it has none of the fields through which a request sets the target, the account or the prices of a LiteLLM server: the key and the identity the server signs with (`aws_access_key_id`, `aws_role_name`), headers of its own for the model (`extra_headers`), the region, the project and the bucket that a request and its log go to (`aws_region_name`, `vertex_project`, `gcs_bucket_name`), switches such as `turn_off_message_logging`, and what a token costs (`input_cost_per_token`).
    LiteLLM rejects most of them from a client itself, but the server in front of the model can be older than a field, or its operator allows it to other clients.
    The rest it accepts from every client as the client's own: with a key of another account, the conversation goes there.
    The gateway rejects all of them at the top level of the request, even if they are empty or `false`, and in `metadata` those that LiteLLM reads there, too.
    In `metadata`, the others are labels (`tenant_id`, `organization`) and get through.
    The names and the version of LiteLLM they are from are in `llm/litellm-fields.txt`,
- it names no model that searches the web by itself, not under `models` or `fallbacks` either.
    Known names are recognized: the endings `:online`, `-online` and `-search`, and `search-preview`, `search-api`, `deep-research`, `sonar` and `compound` as part of the name.
    The gateway also rejects an address as a model name,
- images, audio, video and files are in the request as data (`data:` URL, Base64), not as an address that the server would fetch.
    For this, the gateway searches the whole request, not only the places where the OpenAI and the Anthropic API expect a block: a server in front of the model may read more than they do.
    In every place this rule applies: under a key that ends in `url`, `urls`, `uri` or `uris` (`image_url`, `fileUri`, `baseURL`), there is only a `data:` URL.
    Under `file_id`, `file_ids` and `file_data`, there is an ID or data, nothing with a scheme such as `https:` or `gs:`.
    `image`, `audio`, `video`, `document` and `file` are, as text, not an address.
    The exception is what the model has called a tool with (`input` of a `tool_use` block, `arguments` of a function call): `research_fetch` is called with a URL, and no server reads a block there.
    For the descriptions of the tools (`tools`), the rule above applies.

It answers everything else with 403 and names the place.
A request for the list of models (`GET`) goes to the server without a body, whatever the client sent along.
What OpenCode sends passes this check: its tools are function tools, and it sends an attached image as data.
If you want to use the server-side tools, set `LLM_SERVER_TOOLS=1` at build time (`build.conf` or CI).
The switch is in the image of the gateway, it cannot be changed from the sandbox.
The LLM server is then a way to the web without approval.

<a id="llm-strict"></a>

### Only what is known (`LLM_STRICT=1`)

The lists above name what is known.
A server can do more, and every new function would be a new gap.
`LLM_STRICT=1` at build time therefore turns the check around: the gateway then passes on only requests whose top-level keys are on the list for the endpoint and whose blocks have a type from the list (`strictKeys` and `strictTypes` in `llm/body.go`).
On the lists is what the OpenAI and the Anthropic API document for a prompt, plus common settings for sampling and reasoning.
Among other things, they do not contain stored prompts and conversations of the server, requests in the background and blocks of server tools.
The price: an option that a new version of OpenCode or a `body` entry in `models.jsonc` sends is rejected until it is on the list.
The answer names the key or the type.
That is why the mode is not the default.
It is meant for a server in front of the model that can do a lot itself (LiteLLM, OpenRouter).
OpenCode 2.6.6 gets through with both APIs, see [What is tested](../development/tested.md).

## Limits of a session

After the token and the network, the file of a session can name limits: `requests=<n>` (at most n requests to the model, that is, `POST`), `until=<time>` (RFC 3339, after that the gateway passes nothing through at all, not even a list of models) and `server-tools=0` (server-side tools are off for this session, even in an image with `LLM_SERVER_TOOLS=1`).
Interactive sessions have no limits, their file names only the token and the network.
If a limit is reached, the gateway answers with 402 and names the limit.
OpenCode takes a 402 for a used-up quota and ends the run at once, without trying again (with 429 and 5xx it repeats for minutes, a 403 it reports as a problem with the key).
Only what goes to the server is counted, a rejected request costs nothing.
In a session with `requests`, every request stands for one answer: the gateway rejects more than 1 under `n`, `best_of`, `num_generations`, `num_return_sequences` or `candidate_count`, a list of several prompts (`completions`) and several models with a comma (LiteLLM) with 403.
An answer that is still running at the deadline is broken off there.

The gateway writes the counter of every session to a file before every request (`~/.local/share/opencode-sandbox/run/llm-counts/`, with a hash of the token, not the token itself).
After a restart, it continues counting from there.
If the counter cannot be written, it passes nothing more through for a session with `requests`.
A field that the gateway does not know is not ignored, it then rejects every request of the session (so a gateway image that is older than `ocbox` loses no limit).
How many requests every running session has sent to the model is shown by `ocbox status`, with limits also the maximum and the deadline.
The gateway says this only on its own loopback (`docker exec ocbox-llm /ocbox-llm usage`), the sessions do not reach that.

## No way around the gateway

The LLM server does not belong on the proxy allowlist, neither globally nor for a project.
Then the sandbox does not reach it with `curl`.
If it were there, the sandbox would reach every path of the server through the proxy, without a key.
So `ocbox allow` does not accept the host of the LLM server, not even as a domain or network that it belongs to, and a project cannot request it in `.sandbox/allowlist.txt`.
If an entry is already in your own allowlist, `ocbox` names it as a warning before every session and `ocbox doctor` with `(!)`, each with the command that removes it.
`ocbox build` warns if the team's allowlist (`proxy/allowlist.d/`) contains it.
`ocbox` knows the host from the image of the gateway.
It does not check an allowlist inside a proxy image that was pulled ready-made.

`research_fetch` does not read from the LLM server either: `ocbox` tells the fetcher the host at the start (`OCBOX_LLM_HOST`, without a port), and the fetcher rejects it with `BLOCKED` without a dialog, on every port and also as the target of a redirect.
Without a key and only with GET, the agent would get at most pages there that the server delivers without a key, but it would not need this way, and the dialog would ask about something you never want to approve.
Only the name (or the address) from the gateway's URL is recognized, no other name of the same server.
An LLM server in the local network is blocked for the fetcher anyway, because it does not fetch private addresses.

## The gateway's network

Like the proxy, it is attached to `ocbox-egress` and goes directly to the server, without the proxy.
With Docker Desktop, it also reaches a server that your computer reaches only over IPv6, see [IPv6 for the way out](network.md#ipv6-for-the-way-out).
It connects only to the one server from its image and follows no redirects.
In the gateway, the name `host.docker.internal` points to the computer itself, for an LLM server that runs there.
Like the fetcher, it gets your own root certificates at build time (`llm/certs/`, `ocbox build` copies them from `image/certs/`).

## Hardening

A static Go program in an empty image (`scratch`), without capabilities, with `no-new-privileges` and a read-only root.
It runs under the ID of the user who calls `ocbox` (like the sandbox), because it reads that user's token files.
Only two folders are mounted: the one with the token files read-only and the one with the counters for writing.
Answers are streamed through.
For each request, the log (`docker logs ocbox-llm`) names the sender, method, path, status and duration, never headers or contents.
Method and path are in quotation marks there, control characters are encoded.

## What remains

The agent can use the model through the gateway as much as the key permits, and it can send data to the LLM server through prompts.
Any process in the sandbox can build a request to the gateway itself.
The check of the body knows the tools and address fields of the OpenAI and the Anthropic API and the settings of some providers.
A server that fetches something in another way (a field that is on no list, a model with built-in search whose name does not reveal it, a rule in a server in front of the model) is still a way to the web without approval.
Of these, `LLM_STRICT=1` rules out unknown top-level keys and unknown block types, but not such a model: which models the key may use is decided by the server.
With `LLM_SERVER_TOOLS=1`, this applies to every server with its own tools.
The gateway does not limit an interactive session, and it counts tokens or cost in no session.
Only the LLM server can set a budget (on the key).
Whoever can read the files under `run/` on the host (your own user and root) knows the key anyway, it is in the `env` file.
