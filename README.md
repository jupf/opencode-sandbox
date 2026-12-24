# opencode-sandbox

[OpenCode](https://opencode.ai) 2 in a Docker container.
Only the current project folder is mounted, and the network is reachable only through an allowlist proxy.
Made for teams that use OpenCode with a **self-hosted LLM** (vLLM, SGLang, Ollama, llama.cpp, LiteLLM, …) but do not want to give the agent free access to the file system and the network.

**Using it:** If your team has already set up the sandbox, begin with the [quick start](#quick-start) and then read [Your first session](docs/getting-started/first-session.md).
**Setting it up for a team:** Enter the LLM server, build and publish the images, see [Development](docs/development/index.md).

What the sandbox promises and what it does not is summarized in [Guarantees and non-guarantees](docs/security/guarantees.md).

Status: prototype.
Tested on Linux with Docker 29 and on Windows 11 with Docker Desktop, see [What is tested](docs/development/tested.md).

```
WSL2 / Linux / Windows (Docker Desktop)
 └─ ocbox  (wrapper, Go binary)
     └─ docker run opencode-sandbox:<variant>           network: an internal network per session (no route out)
          ├─ <project>        ← only $PWD, read-write (same path as on the host)
          │   ├─ .git/hooks   ← read-only
          │   ├─ .git/config  ← read-only (also .git/commondir)
          │   └─ .sandbox/    ← read-only (only .sandbox/draft/ is writable)
          ├─ /home/dev        ← persistent home per project (OpenCode state, npm/m2/nuget caches)
          └─ /etc/opencode    ← managed config and skills (cannot be overridden)

 ocbox-proxy  (Squid)   session networks + ocbox-egress   allowlist: hosts of the team, more per project
 ocbox-llm    (gateway) session networks + ocbox-egress   passes LLM requests on to the LLM server and inserts the API key
 ocbox-fetch  (MCP)     session networks + ocbox-fetch-net  research (fetch + web search), every request with an approval on the host
 ocbox-fetch-egress     ocbox-fetch-net + ocbox-egress    the fetcher's only way out, only to public addresses
```

## Features

**Isolation**

- Only the project is mounted, `.git/hooks`, `.git/config` and `.git/commondir` read-only, on request also `.vscode/` and `.idea/`.
  The container runs with your own UID, `--cap-drop ALL` and a read-only root file system ([Architecture](docs/security/index.md))
- An internal network per session, without a route out and without an IP on the host: sessions do not see each other ([One network per session](docs/security/network.md#one-network-per-session))
- A home per project, so that OpenCode histories, configs and caches are not shared between projects, managed with `ocbox homes` ([One home per project](docs/security/home-and-data.md#one-home-per-project))
- Managed config with a fixed LLM provider and policies that user config and project config cannot override ([Managed config](docs/security/managed-config.md))

**Network and research**

- Squid proxy with an allowlist: global, per project (`ocbox allow`, `-g` for all) and as a proposal from the repo (`.sandbox/allowlist.txt`, applied only after a question).
  Ports other than 80 and 443 must be named explicitly.
  `ocbox blocked` shows what was denied for the project, and at the end of every session `ocbox` sums it up along with the matching `ocbox allow` lines ([Allowlist per project](docs/guides/allowlist.md))
- Single ports of your computer's `localhost` in the sandbox, per project (`ocbox forward <port>`): the dev version of an app or a tunnel is there under the same address ([Host ports](docs/security/ports.md))
- Web tools `research_fetch` and `research_search` instead of `webfetch`/`websearch`, with a choice of search providers: Tavily, Brave, Exa or Kagi.
  The API key is only in the fetcher ([Network design](docs/security/network.md))
- Fetches and searches are approved on the host: a dialog with the type of the request, the project and the queue (zenity on Linux/WSL, TaskDialog on Windows) that remembers its position.
  The results of an approved search need no further question, several waiting pages come in one dialog, and new hosts are marked.
  The dialog is answered only with the mouse, so that an Enter meant for OpenCode does not deny anything.
  Without a dialog, `ocbox approvals` works in the terminal ([Approval on the host](docs/security/web-approval.md))
- A queue per session, requests wait instead of expiring, logs without query strings

**Images**

- Variants `base`, `node`, `java`, `dotnet`, `full`, all with Python, `uv`, `psql` and `sqlcmd` ([Variants](docs/guides/variants.md))
- Variant `browser`: Chromium with Playwright MCP, so that the AI tests web apps in the browser by itself, also dev servers on localhost in the sandbox, and records flows as a video ([Browser variant](docs/guides/variants.md#browser-variant))
- A custom image per project through `.sandbox/Dockerfile`, created with `ocbox project init`.
  It is built only after you have approved its content, and a Dockerfile does not change the policies of the base image by accident ([A custom image per project](docs/guides/project-image.md))
- The AI knows the sandbox: skills in the image explain the network, the limits and all `ocbox` commands.
  It writes a project image as a draft to `.sandbox/draft/`, `ocbox project apply` applies it after a question and builds ([Creating it with the AI](docs/guides/project-image.md#creating-it-with-the-ai))
- The API key of the LLM server is not in the sandbox: a gateway container inserts it and passes on only the LLM endpoints ([LLM gateway](docs/security/llm-gateway.md))
- LLM server and models are set at build time (`build.conf`, `models.jsonc`), downloads in the image are checked against pinned SHA-256 hashes ([Build configuration](docs/development/build.md))

**Installation and platforms**

- Linux, WSL and native Windows with Docker Desktop (`ocbox.exe`, without a WSL distribution and without PowerShell, context menu in Explorer) ([Windows](docs/getting-started/windows.md))
- `install.sh` or `install.cmd` download `ocbox` with a checksum and call `ocbox setup`, `ocbox uninstall` undoes it ([What `ocbox setup` does](docs/getting-started/installation.md#what-ocbox-setup-does))
- `ocbox doctor` checks the isolation, the proxy's TLS name check, the LLM server and the key and ends with a clear verdict.
  `ocbox` asks at most once a day whether newer images should be pulled, and restarts the proxy, the fetcher and the LLM gateway by itself when settings or images have changed ([Updating images](docs/guides/updating-images.md), [When settings take effect](docs/reference/configuration.md#when-settings-take-effect))
- One fixed rule on the command line: everything before `--` belongs to `ocbox`, only what is after `--` goes to OpenCode (`ocbox -- -c`).
  `ocbox help <command>` explains every command with examples ([What goes to OpenCode](docs/reference/commands.md#what-goes-to-opencode))
- Templates for publishing with CI (GitHub Actions, GitLab, Jenkins) ([Publishing with CI](docs/development/ci.md))

## Quick start

Requirements on Linux or in WSL: Docker and `sudo apt install curl zenity xdotool` (details under [Installation](docs/getting-started/installation.md)).
On **Windows** it also works without a WSL distribution, with Docker Desktop: download `install.cmd` and double-click it, see [Windows](docs/getting-started/windows.md).

```bash
curl -fsSL https://files.example.internal/opencode-sandbox/install.sh | bash
```

The installer asks for the API key of the LLM server, offers the web search and at the end checks the isolation, the LLM server and the key.
If it says `all good`:

```bash
cd ~/projects/my-project && ocbox
```

If a build in the sandbox hangs because of the network, `ocbox blocked` shows the denied host along with the matching `ocbox allow`.
More under [Troubleshooting](docs/guides/troubleshooting.md).

The address of the installer depends on where your team publishes it, see [Publishing with CI](docs/development/ci.md).

## Documentation

As a website with search: **<https://jupf.github.io/opencode-sandbox/>**.
The same pages are in the repo as Markdown under [`docs/`](docs/index.md):

| Section | Content |
|---|---|
| Getting started | [Installation](docs/getting-started/installation.md), [Windows](docs/getting-started/windows.md), [Your first session](docs/getting-started/first-session.md), [Terms](docs/getting-started/terms.md) |
| Guides | [Allowing hosts](docs/guides/allowlist.md), [Approval dialog](docs/guides/approval-dialog.md), [Image variants](docs/guides/variants.md), [Custom image](docs/guides/project-image.md), [Troubleshooting](docs/guides/troubleshooting.md) |
| Reference | [Commands](docs/reference/commands.md), [Configuration](docs/reference/configuration.md), [Messages](docs/reference/messages.md) |
| Security | [Architecture overview](docs/security/index.md), [Guarantees and non-guarantees](docs/security/guarantees.md), [Known limits](docs/security/limits.md) |
| Development | [Repo checkout](docs/development/index.md), [Build configuration](docs/development/build.md), [Publishing with CI](docs/development/ci.md), [Decisions](docs/development/decisions.md), [Interfaces](docs/development/interfaces.md), [What is tested](docs/development/tested.md), [Ideas](docs/development/ideas.md) |

## Security

Please report vulnerabilities privately, as described in [SECURITY.md](SECURITY.md), not as a public issue.

## License

[MIT](LICENSE)
