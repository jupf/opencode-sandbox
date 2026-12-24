# Known limits and open points

What the sandbox does not cover or cannot do.
The protection of git and the editor has its own page: [What the host runs later](git-and-editor.md).

## `--auto`

`--auto` cannot be turned off as a flag.
For the way to the web this does not matter: the web tools of the fetcher are approved on the host, `webfetch`/`websearch` are off.

## Search providers

`research_search` knows Tavily, Brave, Exa and Kagi.
Every further provider needs a small adapter in the fetcher (`SEARCH_URLS`, `SEARCH_REQUEST`, `SEARCH_RESULTS` in `fetch/providers.py`).
The endpoints are fixed, a self-hosted search (for example SearXNG in the internal network) does not work, because the fetcher blocks private IPs.

## Limiting models

In OpenCode, models cannot be limited by policy, only providers.
The limit has to be set at the LLM server or at a gateway (see [Managed config and policies](managed-config.md)).

## Package registries

Package registries (npm, NuGet, PyPI, Maven Central) are not reachable by default in any session.
If you allow them for a project, they are a way in both directions there, without an approval in the single case: anyone can publish on npm and PyPI, so the agent can load any program as a package.
And `npm publish` goes to the same host as `npm install`: if a prompt injection brings a token of the attacker, the agent can upload code as a package.
With HTTPS, the proxy sees only host and port, it cannot tell reading from writing.
It is better to route the registries through proxy repos of a repository manager (Nexus, Artifactory, …).
Then only this host is on the list, it allows only downloads, and supply chain rules can be enforced centrally.

In addition, npm and PyPI are at CDNs that also serve other customers under the same addresses.
The proxy does check the name in the TLS handshake (see [Name in the TLS handshake](proxy.md#name-in-the-tls-handshake)), but not what is then encrypted in the tunnel.
A CDN that delivers a request by its `Host` header although another name is in the handshake, or a handshake with an encrypted name (ECH), where the proxy sees only the outer name, could therefore still lead to someone else's service at the same CDN (not reproduced).
This could be checked only by breaking up TLS.
A repository manager in your own network closes this, too.

## Secrets in the sandbox

The sandbox does not have the key of the LLM server, only the token for the [LLM gateway](llm-gateway.md).
The agent can still use the server through it.
A key that is valid only for the models you need and has a spending limit is therefore still a good idea.

From the host's git configuration (system and user, as `git config --list` shows it), the sandbox gets only a fixed list of harmless settings: `user.name` and `user.email` for commits, line endings and file system (`core.autocrlf`, `core.eol`, `core.safecrlf`, `core.filemode`, `core.ignorecase`, ...) and habits such as `init.defaultBranch`, `pull.rebase` or `push.default`.
So git in the sandbox behaves as on the host, and a `git status` there does not show every file as changed.
It does not get the whole file: tokens (`url.*.insteadOf`, `http.extraHeader`), credential helpers, aliases and internal host names are often in there.
`ocbox` leaves out values with unusual characters.
`OCBOX_GITCONFIG=full` passes on everything that `git config --list` shows on the host for system and user (also what `include` brings in), `none` nothing at all.
Every session gets its settings in a file of its own (`run/git-configs/` in the data folder), which `ocbox` writes at the start and deletes at the end of the session.
So `full` for one start applies to the session of that start, not to one that runs next to it in another project.
The configuration of the repo itself is in the project folder and applies in both cases.

## Persistent home

What the agent puts in `/home/dev` (shell rc files, OpenCode plugins and config in `~/.config/opencode`, caches) takes effect in all later sessions of the same project.
That is the price of one home per project.
It does not reach other projects.
If you do not trust it, reset it with `ocbox homes rm`.

## One fetcher for all sessions

All sandboxes talk to the same fetcher.
Open MCP sessions are limited to 200 (`MCP_MAX_SESSIONS`), it closes unused ones after 30 minutes (`MCP_SESSION_IDLE`).
A request may be at most 16 KB, a session may hold at most 64 connections open, all together 512 (`MAX_REQUEST`, `MAX_CONNS_CLIENT` and `MAX_CONNS` in `fetch/server.py`).
So a sandbox that opens many sessions can block the research of other projects for a while (answer 503), but it cannot fill the memory of the container.

## One proxy for all sessions

All sandboxes share the proxy, too.
A session may hold at most 256 connections open there at the same time (`client_ip_max_connections` in `proxy/squid.conf`, counted per address, and every session has its own network).
Above that, its new connections fail until it closes some.
The other sessions keep theirs.
The proxy does not limit bandwidth and requests over time.

## URLs in the fetcher

Something can still be exfiltrated through the URL itself (path, query string).
The only help against this is really reading the URL in the dialog, so it is shown in full (at most 2048 characters).

So that what you read is also what is sent, the fetcher accepts only printable ASCII characters in a URL and only letters, digits, hyphen and dot in the host name.
Everything else would go over the wire percent-encoded, and some characters are not displayed by any font (zero-width characters, tag characters): otherwise a URL that looks short could carry a long message (reproduced before the rule existed).
So the agent writes umlauts as `%C3%B6` and a host name with such characters in the `xn--` form.
URLs that a server names (search results, redirects) are converted into this form by the fetcher and shown that way.
A search term may be in any script but must contain no invisible characters.
The dialog on the host deletes nothing: what you would not see (also in the project name), it shows as `\u200b` or `\x1b`.

## Terminal

During a session, the terminal is attached to the container, and every character of the agent arrives there, also control sequences.
What `ocbox` reports after the session (new git repos, an unfinished rebase, denied hosts) must not depend on that.
After the end of the container and before its first own line, `ocbox` therefore resets the terminal: colors and attributes, the second screen, the scroll region, the character set, mouse and paste mode, the color palette and a string that the session has left open.
The screen is not cleared.
It discards waiting input: a terminal answers some sequences by "typing" the answer, and that must not be read as the user's Enter.

`ocbox` cannot prevent what happens during the session.
This includes OSC 52, with which a program in the terminal sets the clipboard: the agent could put a command there that you later paste somewhere.
If you want to rule this out, turn OSC 52 off in the terminal (many terminals ask or have it off by default).
`ocbox log` and `ocbox fetchlog` do not print log lines raw, control characters and invisible characters appear there as `\x1b` or `\u202e`.

## Disk space

The project folder and the sandbox home are on the host's disk (bind mounts), and Docker has no limit for them.
So the agent can fill the disk, on purpose or through a mistake (an endless log, a large download from an allowed registry).
No data leave the computer this way, but other programs on the host fail until the file is deleted.
Only `/tmp` and `/var/tmp` are limited (`OCBOX_TMP_SIZE`, in memory), the root file system is read-only.
If you want to rule this out, put the project on a separate file system or set a quota for your user.
`ocbox homes` shows how large the homes are.
What the session prints to the terminal is not recorded by Docker (`--log-driver none`), so it takes up no space and stays nowhere.

## Publishing ports to the host

Publishing ports to the host (`-p` in `OCBOX_DOCKER_ARGS`) does not work: Docker publishes no ports on internal networks, and the bridge has no host IP on purpose.
A dev server that you want to see in the browser yourself therefore runs on the host, see [Ideas](../development/ideas.md).
In the variant `browser`, the AI can test it in the sandbox.

## Browser variant

Chromium runs in the sandbox container without Chromium's own sandbox (`--no-sandbox`), because with `--cap-drop ALL` there are no namespaces for it.
The boundary is the container.
The browser has no more network than `curl`, not through the JavaScript of a page either.
The Playwright MCP tools can click and submit forms, but only on localhost and hosts on the allowlist, which the shell tool reaches anyway.
Chromium (from the Playwright image) and the MCP server (npm) are updated separately.
If their versions do not fit together, the build warns and links the existing Chromium under the expected name.
CI checks whether both together open a page.

## Upstream proxy

The proxy, the LLM gateway and the fetcher's container `ocbox-fetch-egress` go directly to the network.
They do not know a company proxy that all traffic has to go through (no `cache_peer` in Squid, the fetcher and the gateway ignore `HTTPS_PROXY`).
In such networks they work only with an exception for the computer.

## Docker version

Docker 29 is tested.
`ocbox doctor` checks whether the isolation holds on your own computer (no direct way out, no external DNS, host not reachable through the session network, name in the TLS handshake checked) and otherwise ends with an error.

## Paths with a colon

Docker cannot mount paths with `:` (`-v source:target` splits at the colon).
`ocbox` refuses such folders with a message.

## Gradle wrapper

The Gradle wrapper downloads the distribution through a redirect from GitHub.
Either allow it with `ocbox allow` or point `distributionUrl` to an internal mirror.

## LSP servers

OpenCode 2 does accept the config key `lsp`, but starts no language servers, offers no LSP tools and delivers no LSP diagnostics.
This is what the v1→v2 migration guide says.
Verified in the container: with `"lsp": true` or an explicit server entry there is neither an `lsp` tool nor diagnostics after an edit.
Building it into the image therefore gains nothing.
Instead, the agent uses the compilers, linters and type checkers of the project (`tsc`, `eslint`, `mvn compile`, `gradle build`, `dotnet build`), which are present in the image variants.

## Downloads in the image

OpenCode and `sqlcmd` are checked against SHA256 hashes written in the Dockerfile.
The base images are pinned by digest (`tag@sha256:…`), so a tag that is moved or overwritten upstream does not change the build.
The Python packages of the fetcher come from a lock file with hashes, the indirect ones included: a package with other content aborts the build.
Dependabot suggests new digests and versions as pull requests, see [Dependencies](../development/dependencies.md).
This does not prevent a compromised upstream image or package, it only makes the change visible and delays it.

## Windows

**Windows paths** (`/mnt/c/...` in WSL, `C:\...` with `ocbox.exe`) work but are slow in the container.
In WSL, projects should be in the WSL file system.

**Native Windows** is tested by hand on Windows 11 with Docker Desktop (see [What is tested](../development/tested.md)), in CI only unit tests run for it on a Windows runner.
For projects in the WSL file system, `ocbox.exe` assumes that the distribution mounts Windows drives under `/mnt` (the default).

Companies with 250 or more employees or at least $10 million in annual revenue need a paid license for Docker Desktop.
An alternative: Docker Engine directly in WSL.
