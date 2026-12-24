# Managed config and policies

Provider, models, web tools and the rules that matter for the network are in the **managed config** of the image (`image/opencode/managed.jsonc` → `/etc/opencode/opencode.jsonc`).
The API of the LLM server and the models are inserted at build time (`--build-arg LLM_API=…` and `LLM_DEFAULT_MODEL=…` from `build.conf` or CI variables, the models from `image/opencode/models.jsonc`).
The URL there is fixed to the [LLM gateway](llm-gateway.md), the URL of the server itself (`LLM_BASE_URL`) goes into the gateway image.
Both are then in the managed config, no user or project config can change it.
`{env:…}` placeholders are not provided for in the managed config.

## What policies achieve

They bind the OpenCode process that `ocbox` starts, and regulate which tools the model may use there.
They are no boundary against the shell: in the sandbox, the agent can start its own `opencode` with its own configuration or put its own `~/.config/opencode` in the home.
What it reaches with that is limited by the network (proxy, fetcher with approval) and the mounts, not by the policies.
So a rule such as "no `git push`" in the config keeps a model from doing it by accident, but not an agent that is set on it.

Policies are hard allow/deny rules, the last matching one wins.
Policies from the managed config are evaluated last, so an `allow` in a user or project config does not lift a `deny` from there.
The table shows what OpenCode denies the model, not what the sandbox prevents: any process in the sandbox can try the same without OpenCode (fetch a URL through the proxy, talk to the LLM gateway directly, start another client) and then fails at the network, mounts and gateway, or not at all.
Policies protect against accidents and guide the agent.
Tested with 2.5.0 and 2.6.6:

| What | How | Result |
|---|---|---|
| Only your own provider | `provider.use`: `deny *`, then `allow selfhosted` | ✅ Providers from the user config (`evil`) are not visible, `-m evil/m` gives "Model unavailable". Free/Zen models are gone. |
| Redirect the LLM URL | The user config sets `providers.selfhosted.settings.baseURL` | ✅ The managed config wins, no request arrives at the other server. |
| Get around a policy by user/project | `allow` in `~/.config/…` and `opencode.json` in the project | ✅ Has no effect. |
| **Only certain models** | `provider.use` with `selfhosted/model` | ❌ No effect, the resource is only the provider ID. User **and project** config can add further `models` to the provider `selfhosted`. |
| Built-in web tools off | `tool.use` deny `webfetch:*`, `websearch.use` deny `*` | Replaced by the web tools of the fetcher (`research_fetch`, `research_search`), which are approved on the host, regardless of `--auto`. The model is not offered `websearch` at all. `webfetch` is still in the tool list, but every call ends with "Blocked by configuration policy" (OpenCode 2.6.6, test in CI) |
| Turn `--auto` off completely | `experimental.tool.auto` deny `*` | ⚠️ This does not turn off the flag but makes *every* shell command ask, even without `--auto`. That takes away the autonomy in the sandbox, so it is not active. |

## Limiting models

Because the `baseURL` is fixed, additional model entries can run only against your own server.
So the actual model allowlist is what the server delivers.
If more models run on a server than OpenCode may use, the limit belongs on the server side, for example a gateway such as LiteLLM with API keys that are restricted to certain models.
With `OPENCODE_DISABLE_PROJECT_CONFIG=1`, project configs can be turned off completely, then no repo can enter models either.
But this costs project-specific agents and commands and is therefore not active.

## Instructions in every session

The managed config loads `/etc/opencode/AGENTS.md` (`"instructions"`, source `image/opencode/AGENTS.md`).
OpenCode sends the text to the model in every session.
It is therefore very short on purpose and only says what network errors in the sandbox mean: for a 403 of the proxy, the agent asks for `ocbox allow <host>`.
If the TLS handshake breaks off for an allowed host, the host is not reachable or the proxy has ended the connection (see [Name in the TLS handshake](proxy.md#name-in-the-tls-handshake)), and the agent should then not look for a certificate problem and not turn off the TLS check.
It also tells the agent to answer in the language the user writes in, because this text and the skills are English.
Everything else is in the skills.

## Files in `/tmp`

The managed config permits reading and writing under `/tmp` without a question (`external_directory`, `/tmp/*`).
OpenCode puts long tool outputs there (`/tmp/opencode`), the agent its intermediate files.
`/tmp` is a tmpfs of the session (like `/var/tmp`, both with the size `OCBOX_TMP_SIZE`), which the shell writes to anyway.
For other folders outside the project, what the user config says still applies, in the template a question.

## The mounted folder

OpenCode counts everything outside the folder it runs in as "external", also after a change with `/cd`.
If a workspace with several repos is mounted and OpenCode has changed into one of them, the neighboring repos would otherwise be a question at every access.
`ocbox` therefore gives the session a rule in `OPENCODE_CONFIG_CONTENT` that permits `external_directory` for the mounted folder and everything below it (`<folder>/*`).
OpenCode applies this config after the user and project config, an "ask" there does not change it.
If the path contains `*` or `?`, the rule is dropped, because OpenCode reads these characters as wildcards and other folders would be open, too.

## Skills

The managed config adds `/etc/opencode/skills` to the skill sources (`"skills"`).
`sandbox`, `sandbox-image` and `sandbox-browser` from `image/opencode/skills/` are there.
At every step, OpenCode shows the model only the ID and description and loads the content only when needed, through the `skill` tool (checked with 2.6.6 for `sandbox` and `sandbox-image`: both are in the skill list of the request).
After the project build, `ocbox` restores `/etc/opencode` from the base image, which undoes a change to the skills in a project Dockerfile.
This protects against a change by accident, not against a Dockerfile that wants to get around it, see [Project images](project-images.md).

## Further rules

Also set: `experimental.permission.save` deny, that is, no "Allow always" for questions in OpenCode, and `integration.use opencode` deny.
The "Allow always" behavior is not tested interactively in the TUI.
