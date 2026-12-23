# Interfaces between the parts

The wrapper `ocbox`, the proxy, the fetcher, the LLM gateway and the sandbox image are written separately in Go, Python, shell and Squid config.
No compiler checks what they agree on with each other.
This page names every agreement, who writes it, who reads it and where it is defined.
Whoever changes one side changes the other in the same pull request.

The exact formats are in the code at the named place, not here.
`scripts/test-isolation.sh` checks how it all works together with real containers (CI job `isolation`), a unit test also checks some of the contracts.

## Names

The names of the containers and networks are constants at the beginning of `internal/oc/sandbox.go`.
Other parts write them out.

| Name | Meaning | Is also in |
|---|---|---|
| `ocbox-proxy`, port 3128 | proxy, as `HTTP_PROXY` of every session | `proxy/squid.conf`, `image/` (Maven, Java) |
| `ocbox-llm`, port 8080 | LLM gateway, `baseURL` of the provider | `image/opencode/managed.jsonc`, `llm/` |
| `ocbox-fetch`, port 8000, path `/mcp` | fetcher as the MCP server `research` | `image/opencode/managed.jsonc`, `fetch/server.py` |
| `ocbox-fetch-egress`, port 8001 | the fetcher's way out | `fetch/egress.py`, `fetch/web.py` (`OCBOX_FETCH_EGRESS`) |
| `ocbox-egress`, `ocbox-fetch-net` | networks of the infrastructure | only in the wrapper |
| `selfhosted` | ID of the provider in OpenCode | `image/opencode/managed.jsonc`, `image/opencode/set-models.sh` |

Labels by which `ocbox` recognizes its containers, networks, volumes and images are where they are used: `ocbox-sandbox-project`, `ocbox-sandbox-session-net`, `ocbox-version`, `ocbox-opencode-version` (`sandbox.go`), `ocbox-image` (`sandbox.go`), `ocbox-config` (`infra.go`), `ocbox-ports` (`forward.go`), `ocbox-mounts` (`mounthelpers.go`), `ocbox-sandbox-home` (`home.go`), `ocbox-network-pool` (`netpool.go`), `ocbox-network-ipv6` (`netipv6.go`), `ocbox-sandbox-project-image` (`project.go`).
`image/Dockerfile` sets `ocbox-opencode-version`, the CI examples in `ci/` set `ocbox-version` for a release.

## Wrapper and proxy

| What | Written by | Read by | Defined in |
|---|---|---|---|
| Allowlist of the user and per project: `<ConfigDir>/allowlist.d/*.txt`, `projects/<key>.txt` | `ocbox allow`, `ocbox project apply` | `proxy/reload-allowlist.sh` under `/etc/squid/allowlist.user.d` | `internal/oc/allowlist.go`, `projectallow.go` |
| Session to project: `<DataDir>/run/sessions/<container>.txt` | `registerSession`, content from `SessionEntry` | `proxy/reload-allowlist.sh` under `/etc/squid/sessions` | `internal/oc/projectallow.go` |
| Reload: `docker exec ocbox-proxy reload-allowlist` | `reloadProxyErr` | `proxy/reload-allowlist.sh`, output and exit code | `internal/oc/infra.go` |
| Which entries are valid | `NormalizeHost` | `normalize` in the script | both check for themselves; `allowentry_test.go` reads `squid.conf`, `projectallow_test.go` runs the script |
| Log of the proxy (`logformat sandbox`) | `proxy/squid.conf` | `parseBlockedHits` for `ocbox blocked` and the summary at the end | `internal/oc/sessions.go`, `allowlist.go` |

## Wrapper and fetcher

| What | Written by | Read by | Defined in |
|---|---|---|---|
| Approval: `docker exec -i ocbox-fetch python -I /app/approve_bridge.py`, one JSON line per message | the fetcher asks, `ocbox` answers | both | protocol in the head of `fetch/approve_bridge.py`, other side `internal/oc/approvals.go` |
| Who asks: address of the caller | fetcher (`client`) | `ProjectForIP` finds the label `ocbox-sandbox-project` through the session network | `internal/oc/approvals.go` |
| Environment of the fetcher: `OCBOX_FETCH_EGRESS`, `OCBOX_LLM_HOST`, `APPROVE_SEARCH_RESULTS` | `App.Up` | `fetch/web.py`, `fetch/server.py` | `internal/oc/infra.go` |
| Search key and provider: `OCBOX_SEARCH_API_KEY`, `OCBOX_SEARCH_PROVIDER` from the user's env file | `splitEnvFiles` to `<DataDir>/run/fetch.env` (only to the fetcher, never to the sandbox) | `fetch/providers.py`, `fetch/server.py` | `internal/oc/llmenv.go` |
| State of the approvals: `/tmp/approvals-status.json` in the container | `fetch/approval.py` (`STATUS_FILE`) | `ocbox status` through `docker exec … cat` | `internal/oc/sessions.go` |
| Log of the fetcher | `fetch/approval.py` (the decisions) and the other modules in `fetch/` | `ocbox fetchlog`, summary at the end of a session | `internal/oc/sessions.go` |

Nobody sets the other environment variables of the fetcher (`APPROVE_*`, `FETCH_MAX_BYTES`, `EGRESS_*` and more) from outside, they have their default values in the file under `fetch/` that reads them.

## Wrapper and LLM gateway

| What | Written by | Read by | Defined in |
|---|---|---|---|
| Build settings in the image: `OCBOX_LLM_UPSTREAM`, `OCBOX_LLM_SERVER_TOOLS`, `OCBOX_LLM_STRICT`, `OCBOX_NETWORK_POOL` | `llm/Dockerfile` from `build.conf` | the gateway at its start, `ocbox` through `docker image inspect` (`llmImageEnv`) | `llm/Dockerfile`, `internal/oc/llmenv.go`, `netpool.go` |
| Key of the LLM server: `<DataDir>/run/llm.env` | `splitEnvFiles` from the user's env file | gateway (`OCBOX_LLM_API_KEY`) | `internal/oc/llmenv.go`, `llm/main.go` |
| Token of a session: `<DataDir>/run/llm-sessions/<container>.txt` with token, subnet and limits | `llmSession`, `LLMLimits.fields` | gateway under `/run/ocbox-llm/sessions`, rejects unknown fields | `internal/oc/llmsession.go`, `llm/sessions.go` |
| Number of requests: `<DataDir>/run/llm-counts/<container>.txt` | gateway under `/run/ocbox-llm/counts` | `ocbox status` through `docker exec ocbox-llm /ocbox-llm usage`, `ocbox` only deletes | `llm/limits.go`, `internal/oc/sessions.go` |
| Reason for a rejection: response header `X-Ocbox-Llm` | gateway | `ocbox doctor` (script in `doctor.go`) | `llm/main.go` |
| Modes of the binary `/ocbox-llm`: without an argument gateway, `ports`, `probe`, `usage` | `ocbox forward` (`forward.go`), `ocbox doctor` (`hostProbe`), `ocbox status` | `llm/main.go` | `llm/ports.go`, `probe.go`, `limits.go` |

## Wrapper and sandbox image

| What | Written by | Read by | Defined in |
|---|---|---|---|
| Arguments of `docker run`: mounts, limits, proxy variables, user | `BuildRunArgs` | `image/entrypoint.sh`, OpenCode | `internal/oc/sandbox.go` |
| Token as `OCBOX_LLM_API_KEY`: `<DataDir>/run/llm-tokens/<container>.env`, after the user's env file | `llmSession` | provider in `image/opencode/managed.jsonc` | `internal/oc/llmsession.go` |
| Config of the user and of the session: `opencode.jsonc`, `OPENCODE_CONFIG_CONTENT` | `ocbox` | OpenCode, the managed config under `/etc/opencode` wins | `internal/oc/sandbox.go` |
| Models and provider | `ocbox build` checks `models.jsonc` and `build.conf` | `image/opencode/set-models.sh` inserts them at build time | `internal/oc/settings.go`, tests in `models_test.go` read `image/Dockerfile` |
| Commands and variants that the AI knows | `ocCommands` without `checkoutCommands`, `Variants` | `image/opencode/skills/*/SKILL.md` | `internal/oc/skills_test.go` keeps both the same |
| Project: `.sandbox/config`, `Dockerfile`, `allowlist.txt`, `draft/` | user, in `draft/` the agent | `ocbox` at the start and with `ocbox project apply` | `internal/oc/project.go`, `draft.go`, templates in `config/` |

## Build and CI

| What | Is in |
|---|---|
| Names of the build settings | `build.conf.example`, `BuildConfKeys` and `GatewayConfKeys` (`internal/oc/settings.go`), `ARG` in the Dockerfiles, variables in `ci/` |
| Tags of the images | `imageTag`, `sideTag` (`internal/oc/settings.go`), `ocbox build`, `ci/` |
| Recorded image IDs: `<DataDir>/images.json` | `recordImage` and `checkImages` (`internal/oc/images.go`), `scripts/test-isolation.sh --no-build` writes the file itself |
| Tool images | `tools/Dockerfile`, read by `Makefile`, `install.cmd`, CI and the pre-commit hook |
| Placeholder `__OCBOX_DOWNLOAD_URL__` | `install.sh`, `install.cmd`, replaced by `make installers` |
| Names of the release files `ocbox-<os>-<arch>`, `SHA256SUMS` | `Makefile` (`dist`), `install.sh`, `install.cmd`, `internal/oc/selfupdate.go` |
