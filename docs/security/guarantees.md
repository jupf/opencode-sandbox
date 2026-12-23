# Guarantees and non-guarantees

What the sandbox promises and what it expressly does not, on one page.
Every row links to the section with the reasons and details.
How the parts fit together is shown in the [Architecture overview](index.md).

All guarantees hold under the assumptions of the [threat model](threat-model.md): the Docker daemon and the kernel hold as the boundary of the container, the images come from a trusted registry, and `OCBOX_DOCKER_ARGS` takes nothing away from the sandbox (otherwise the start warns, see [What applies to a session](session.md#what-applies-to-a-session)).
`ocbox doctor` checks whether the isolation holds on your own computer.

## Guarantees

| Guarantee | Restriction | Details |
|---|---|---|
| Programs in the sandbox reach the network only through the proxy, and only hosts on the allowlist (global or for the project). The network of the session has no route to the outside and no external DNS. | An entry without a port applies to 80 and 443, any other port must be entered explicitly. | [Network design](network.md) |
| A denied name is not resolved, so a DNS query gives nothing away. | | [Network design](network.md) |
| Only TLS runs over `CONNECT`, and the name in the TLS handshake must be allowed, too. | The proxy does not see what is then encrypted in the tunnel. | [Name in the TLS handshake](proxy.md#name-in-the-tls-handshake) |
| The proxy never connects to loopback, link-local, the networks of the sessions or the computer under its container names (`host.docker.internal` and so on), even if such a destination is on the list. | An allowed name still reaches other private addresses (LAN, repository manager). | [Where the proxy never connects](proxy.md#where-the-proxy-never-connects) |
| `localhost` of your computer is reachable only through `ocbox forward`, per project and per port, and it can be set up only from the host. | | [Host ports](ports.md) |
| Sessions do not see each other, and the bridge of the session network has no address on the host. | | [One network per session](network.md#one-network-per-session) |
| The agent cannot change the allowlist. Hosts from `.sandbox/allowlist.txt` apply only after a "y" in the terminal. | An allowed host does not expire. | [Allowlist per project](proxy.md#allowlist-per-project) |
| The agent reaches the web only through the fetcher, and every fetch and every search is approved on the host, even before the DNS resolution. The built-in web tools of OpenCode are off. | The same session reads results of an approved search for 5 minutes without a new question (`OCBOX_FETCH_SEARCH_RESULTS=0` turns this off). | [Approval on the host](web-approval.md), [Fewer questions](web-approval.md#fewer-questions) |
| The fetcher does not fetch private addresses. It has no way to the network itself, its only way out allows only public IPv4 addresses. | | [The fetcher's way out](fetcher.md#the-fetchers-way-out) |
| The key of the LLM server is not in the sandbox. There is only a token there, valid only for this session and only from its network. | | [LLM gateway](llm-gateway.md) |
| The gateway passes only the LLM endpoints through, no admin or key management of the server. It rejects requests that make the server itself fetch something (server-side tools, URLs instead of data, models with built-in search). | Does not apply with `LLM_SERVER_TOOLS=1`. The check knows the fields of the OpenAI and Anthropic APIs and of some providers, not every function of every server. It recognizes a model with built-in search only by known names. | [LLM gateway](llm-gateway.md), [No server-side tools](llm-gateway.md#no-server-side-tools) |
| If the file of a session names limits, the gateway passes nothing through after the deadline, and no further request to the model after the number of requests. Server-side tools are off with `server-tools=0`, even with `LLM_SERVER_TOOLS=1`. | Requests are counted, not tokens. The number survives a restart of the gateway. | [Limits of a session](llm-gateway.md#limits-of-a-session) |
| A session cannot bring the gateway down for the others with large or many requests: size, simultaneous requests, memory and connections are limited per session or address and in total. | Several sessions together can use up the limits for all, then others get 429, too. | [Size and volume limits](llm-gateway.md#size-and-volume-limits) |
| The sandbox does not reach the LLM server past the gateway: `ocbox allow` and `.sandbox/allowlist.txt` do not accept its host, and `research_fetch` rejects it without a dialog, on every port. | Only the name (or the address) from the gateway's URL is recognized, no other name of the same server. `ocbox` does not check an allowlist inside a proxy image that was pulled ready-made. | [LLM gateway](llm-gateway.md) |
| The key of the search provider is only in the fetcher, the API hosts are not on the allowlist. | | [Network design](network.md) |
| Only the current folder is mounted. Folders such as `/`, your own home, `.ssh` or the Docker socket are refused, and so are the config and data folders of `ocbox` and, in WSL, the Windows profile. | A fixed list of folders is recognized, in WSL only on drives under `/mnt/<letter>`. | [Blocked working folders](session.md#blocked-working-folders) |
| The sandbox runs with your own UID, without capabilities, with `no-new-privileges` and a read-only root file system. | With `sudo ocbox` or as root in WSL, the UID is 0, and the start warns. | [What applies to a session](session.md#what-applies-to-a-session) |
| The files that git on the host reads as config or runs as a hook are read-only in the sandbox: `config`, `hooks`, `commondir`, `config.worktree`, the folder from `core.hooksPath` if it is in the project, included config files and `.git` files of submodules and worktrees. `.git` cannot be moved aside and replaced. | Applies to repos that are below the folder at the start. On drives that ignore letter case only in an `ocbox casedir` folder. | [What the host runs later](git-and-editor.md) |
| Only images that `ocbox` built or pulled itself start, or that you confirmed. If another image gets the name of one of them, for example through `docker compose build` in a project, the start notices it before anything runs. | Does not hold against programs that control Docker or your files. | [Images](images.md) |
| `.sandbox/` is read-only in the session, only `.sandbox/draft/` is writable. A project image is built only after its content has been approved, and exactly from the bytes shown. | | [Project images](project-images.md) |
| Every project has its own home. History, OpenCode config and caches of one project cannot be reached from another. | | [One home per project](home-and-data.md#one-home-per-project) |
| From the host's git configuration, the sandbox gets only a fixed list of harmless settings, no tokens, credential helpers or aliases. | Not with `OCBOX_GITCONFIG=full`. | [Secrets in the sandbox](limits.md#secrets-in-the-sandbox) |
| The LLM provider and URL are fixed in the managed config, no user or project config can change them. | Binds only the OpenCode process that `ocbox` starts, see below. | [Managed config and policies](managed-config.md) |

## Not prevented, but reported

| What | When `ocbox` reports it | Details |
|---|---|---|
| Additional Docker arguments, protective settings from the environment, folders of `ocbox` that the environment moves, started as root | at every start | [What applies to a session](session.md#what-applies-to-a-session) |
| New git repos that the agent created in the session | at the end of the session and at the next start | [What the host runs later](git-and-editor.md#new-repos-during-the-session) |
| An unfinished rebase, cherry-pick or revert (including `exec` lines) | at the end of the session, or at the next start after a session that ended without its checks | [What the host runs later](git-and-editor.md#an-unfinished-rebase), [What applies to a session](session.md#what-applies-to-a-session) |
| New or changed files in `~/.config/opencode` of the sandbox home | at the end of the session and at the next start | [One home per project](home-and-data.md#one-home-per-project) |
| A `.vscode/` or `.idea/` created in the session (with `OCBOX_EDITOR_READONLY=1`) | at the end of the session, or at the next start after a session that ended without its checks | [Editor settings](git-and-editor.md#editor-settings), [What applies to a session](session.md#what-applies-to-a-session) |
| A protected git name that can also be reached under another spelling on the drive | at every start | [What the host runs later](git-and-editor.md#letter-case-and-short-names) |

## Non-guarantees

| What is not covered | Why, or what helps | Details |
|---|---|---|
| Leaks through permitted channels: path and query of an approved URL, hosts on the allowlist, prompts to the LLM server. | The content of a permitted connection is not checked. Read the URLs in the dialog, allow only hosts you know. | [Threat model](threat-model.md), [URLs in the fetcher](limits.md#urls-in-the-fetcher) |
| Package registries, once allowed, are a way in both directions: load any package, publish with someone else's token (`npm publish`). | With HTTPS, the proxy sees only host and port. A repository manager that allows only downloads is better. | [Package registries](limits.md#package-registries) |
| Other services at the same CDN under the same address (delivery by `Host` header, encrypted name through ECH). | Could be checked only by breaking up TLS. | [Package registries](limits.md#package-registries) |
| Files in the project that the host runs later: `Makefile`, `package.json` scripts, `.envrc`, `.husky/`, `.devcontainer/`, `opencode.json` and `.opencode/`, programs that a git config names (filters, `textconv`, merge drivers, `!` aliases). | Only a review helps before you run them on the host. | [What the host runs later](git-and-editor.md) |
| Editor settings in `.vscode/` and `.idea/` (tasks, launch configurations, program paths). | Writable by default. `OCBOX_EDITOR_READONLY=1` mounts them read-only, only in the start folder. | [Editor settings](git-and-editor.md#editor-settings) |
| The content of the project folder, including `.env` files in it: the agent reads and changes everything. | This is intended, it is supposed to work on the project. | [Threat model](threat-model.md) |
| The git history: objects, refs, `HEAD` and the index are writable, local commits can be lost. | Git has to work in the sandbox. Push, or back up `.git` elsewhere. | [What the host runs later](git-and-editor.md) |
| Repos that the agent creates during the session, and a rebase with an `exec` line that it leaves unfinished. | It is reported (see above), not prevented. Before using git on the host, look at `config` and `hooks`, or run `git rebase --abort`. | [What the host runs later](git-and-editor.md) |
| What stays in the home of a project (shell rc, plugins, skills, `AGENTS.md`) keeps working in later sessions of the same project. | It is reported for `~/.config/opencode`. `ocbox homes rm` resets the home. | [One home per project](home-and-data.md#one-home-per-project), [Persistent home](limits.md#persistent-home) |
| Policies in OpenCode are no boundary against the shell. The agent can start its own client. Models cannot be limited by policy. | The boundary is the network, the mounts and the gateway. Models are limited by the LLM server, or by a key only for the models you need. | [Managed config and policies](managed-config.md) |
| Amount and cost of LLM use: interactive sessions have no limit, and the gateway counts tokens and cost in no session. | A budget on the key of the LLM server. | [LLM gateway](llm-gateway.md), [Limits of a session](llm-gateway.md#limits-of-a-session) |
| An LLM server that fetches something in another way (an unknown field, a model with built-in search whose name does not reveal it) is a way to the web without approval. | `LLM_STRICT=1` rules out unknown keys and block types, not a model that searches on its own. | [LLM gateway](llm-gateway.md), [Only what is known](llm-gateway.md#llm-strict) |
| The content of fetched pages: text can contain instructions to the agent (prompt injection). | The boundary for that is the sandbox around the agent. | [Threat model of the fetcher](fetcher.md#threat-model-of-the-fetcher) |
| A compromised fetcher reaches the public network without approval, reads the requests of all projects and reaches the ports of the sandboxes. | It is the only container with input from the sandbox and content from the web. That is why the parser and the egress are separate. | [Threat model of the fetcher](fetcher.md#threat-model-of-the-fetcher) |
| A port through `ocbox forward` is as powerful as the service behind it, also past the allowlist and the approval. | Restrict the service itself, for example with an internal Docker network for the dev stack. | [Host ports](ports.md) |
| The build of a project image runs with full network on the host, and a Dockerfile can get around the policies of the base image. | Read every Dockerfile before you approve it. | [Project images](project-images.md) |
| An escape through a hole in Docker or in the kernel. | Docker and the kernel are the trusted boundary. | [Threat model](threat-model.md) |
| Whoever can write to the registry or to the download location of the installer controls the sandbox, the proxy, the fetcher and the gateway. The checksum detects a corrupted download, not a tampered one. | The registry and the download location are trusted. | [Threat model](threat-model.md) |
| Symlinks in the project that point outside: a program on the host that follows them (editor, `cp -L`, a build, an AI tool) reads or writes the real file. | The sandbox itself does not get out through them. Look at new links before such steps (`find . -type l`). | [Symlinks in the project](git-and-editor.md#symlinks-in-the-project) |
| Disk space: the project folder and the home have no limit, the agent can fill up the host's disk. A session can load the shared proxy up to its limit of 256 connections. | Only the availability is affected, no data. A separate file system or a quota for the project helps. | [Disk space](limits.md#disk-space) |
| What happens in the terminal during the session, for example the clipboard through OSC 52. | Turn off OSC 52 in the terminal. | [Terminal](limits.md#terminal) |
| Everything you start on the host from the project. | Outside the sandbox. | [Threat model](threat-model.md) |

Which data stay where and for how long after a session is described under [What stays behind](home-and-data.md#what-stays-behind).
