---
name: sandbox
description: How this OpenCode sandbox works (network, proxy allowlist, web tools with approval on the host, per-project home, limits) and how the user operates it with the `ocbox` command line tool on the host. Load it when the user asks how to use the sandbox or `ocbox`, when a download or command fails because of the network (403, timeouts, a TLS handshake that breaks off), when a web tool says DENIED, NO_ANSWER or BLOCKED, or before suggesting anything that needs Docker, ports or other network access.
---

# The OpenCode sandbox and `ocbox`

You run in a Docker container that the user starts on their computer with `ocbox`. `ocbox` runs **on the host**, not in your container: you cannot run `ocbox` commands yourself. Tell the user the right command and the folder to run it in (usually the project folder). This skill is in English, but answer in the language the user writes in.

## What you have in the sandbox

- **Files:** Only the folder `ocbox` was started in is mounted. On Linux, it has the same path in the container as on the host. With `ocbox.exe` on Windows, `C:\x\y` becomes the path `/c/x/y`. The project is the git root, otherwise the start folder.
- **Write protection:** The root file system is read-only. You can write to the project folder, `/home/dev` (your home) and `/tmp` (lost at the end of the session). `.git/hooks`, `.git/config`, `.git/commondir`, the folder from `core.hooksPath` (e.g. `.husky/_`) and `.sandbox/` are read-only, and `.git` cannot be renamed or replaced (nor in subfolders and submodules). The `.git` file in the checkout of a submodule or worktree is read-only, and folders that contain a repo or a submodule cannot be renamed or deleted ("Device or resource busy"): ask the user to do that on the host. If the git configuration includes a file in the project folder (`include.path`, e.g. a `.gitconfig` in the repo), this file is read-only, too, and a branch switch that would change it fails. Do not leave a rebase, cherry-pick or revert unfinished, otherwise `ocbox` warns the user at the end of the session. If you create a new git repo, `ocbox` warns the user about it at the end of the session: tell them beforehand that you created it and why. Only `.sandbox/draft/` is writable, see the skill `sandbox-image`. If the user has set `OCBOX_EDITOR_READONLY=1`, `.vscode/` and `.idea/` in the project folder are read-only, too: then show the user the change they should make there themselves. If you create one of these folders, `ocbox` warns the user at the end of the session.
- **Home per project:** `/home/dev` is kept between the sessions, but separately for each project: caches, `~/.local`, the OpenCode database. A package that another project has already downloaded is not here.
- **Tools:** git, ripgrep, fd, jq, make, build-essential, Python 3 with pip, venv and `uv`, `psql`, `sqlcmd`. That is the variant `base`. Depending on the variant, there is also `node` (Node.js LTS, npm, pnpm, yarn), `java` (JDK 21, Maven, Gradle through the wrapper), `dotnet` (.NET SDK), `full` (Node, Java and .NET) or `browser` (Node.js, Chromium and the browser tools `browser_*`, see the skill `sandbox-browser`). Check with `command -v` what is there.
- **Python:** Use a venv or `uv`. A plain `pip install` installs to `~/.local`. `uv` does not download Python interpreters. Another Python version needs a project image.
- **No Docker, no ports:** The sandbox has no Docker socket and no privileges (`--cap-drop ALL`, no sudo, no apt-get). Ports of the sandbox cannot be published to the host. The user's browser cannot reach a dev server in the sandbox. You can test it yourself in the variant `browser` (skill `sandbox-browser`).
- The environment variable `SANDBOX=opencode` shows that you are in the sandbox.

## Network

- **Programs** (curl, pip, npm, mvn, dotnet, git) go through a proxy with an allowlist. Package registries such as PyPI, npm, Maven Central, Gradle and NuGet are also reachable only if the user has allowed them for the project (`.sandbox/allowlist.txt` or `ocbox allow <host>`). What is not on the list gets a **403** from the proxy. With HTTPS, the proxy also checks the name in the TLS handshake: if it does not match the list, if it is missing or if the tunnel is not TLS, the connection breaks off during the handshake (a TLS error instead of a 403). Programs that ignore the proxy do not get out at all, and there is no DNS to the outside either.
- An entry without a port applies only to 80 and 443. Other ports have to be allowed explicitly (`host:port`).
- **Ports of the user's computer:** If something runs on `localhost:<port>` of the user's computer (their dev version of the app, a tunnel, an MCP server), you can reach it only if they have brought the port in for the project: `ocbox forward <port>` on the host, which takes effect from the next session on. Then it is at the same address `localhost:<port>` in the sandbox, without the proxy. There is no other way: the proxy denies `host.docker.internal`, and `ocbox allow` does not accept the name either. Do not listen on this port in the sandbox yourself. If the connection is closed again at once (`curl`: "Empty reply from server"), the service is not running on their computer at the moment. If you get "connection refused", the port has not been brought in: ask the user (`ocbox forward` shows the list). You cannot reach any other ports of their computer.
- **If something fails because of the network:** Ask the user to run `ocbox blocked`. It shows the denied hosts with their ports. If you already know the host (it is in the error message), ask the user to run `ocbox allow <host>` right away. Only the user can allow a host, with `ocbox allow <host>` (this project only) or `ocbox allow -g <host>` (all projects). If the project needs certain hosts permanently, you can propose them as a draft in `.sandbox/draft/allowlist.txt` (skill `sandbox-image`).
- **Reading and searching the web** works only with the web tools `research_fetch` (one public page by GET) and `research_search` (web search, only there if the user has entered a search provider). The built-in tools `webfetch` and `websearch` are turned off. Every call waits until the user approves it **on the host**, in the dialog or with `ocbox approvals` in a second terminal. Private IPs, internal networks and local names (`localhost`, `*.localhost`, `*.local`, `*.home.arpa`, `*.internal`) are blocked, without a question to the user. The fetcher runs in its own container, its `localhost` is not the one of the sandbox: reach services on `localhost` (your own dev servers, ports brought in with `ocbox forward`) with `curl` or the browser of the sandbox, never with `research_fetch`. The answers:
  - `DENIED`: The user has denied it. Do not try again, ask the user instead.
  - `NO_ANSWER`: No answer came. That is not a denial, you can try again later or ask.
  - `BLOCKED`: The URL is not permitted (e.g. a private IP), or too many requests are waiting.
- A URL for `research_fetch` consists only of printable ASCII characters. Write other characters percent-encoded (`%C3%B6` for ö), and a host name with such characters in the `xn--` form. The user reads in the dialog exactly what is sent. A search term can be in any script but must not contain invisible characters.
- Ask sparingly and only for what you need: the user approves every search and every URL. Without a new question, you can read only the pages that an approved search has returned (exactly the URLs from the result, for 5 minutes, not with a query string). If you need several pages, fetch them together: the user then sees them in one dialog.
- **No `research_search`?** Then no web search is set up. Read known pages (official documentation, package registry, repository) directly with `research_fetch`, or ask the user to enter a search provider (see `env` below).

## `ocbox` commands (on the host)

| Command | Purpose |
|---|---|
| `ocbox` | Start OpenCode in the current folder |
| `ocbox -- <arguments>` | Everything after `--` goes to OpenCode: `ocbox -- -c` (continue), `ocbox -- run "…"`, `ocbox -- run -m selfhosted/<model> "…"`, `ocbox -- --help`. Everything before `--` belongs to `ocbox`: an unknown word or an unknown option (`ocbox -c`) is an error and starts no session |
| `ocbox --variant <variant>` | Another image variant for this one start, in front of all other arguments |
| `ocbox help <command>` | Explain one command in detail, also as `ocbox <command> --help`. `ocbox help warnings` explains the warnings of `ocbox` |
| `ocbox shell` | Bash in the same sandbox, e.g. to try something out |
| `ocbox open <folder>` | Start OpenCode in another folder (Windows: context menu "Open OpenCode sandbox here") |
| `ocbox allow [-g] <host>[:port]` | Allow a host for this project (with `-g` for all). Without a host, `ocbox allow` offers the hosts that were last denied for the project to choose from. `.example.com` includes subdomains, IPs and CIDR work, too. It does not accept `localhost`, `host.docker.internal` and loopback addresses (for a port of the computer there is only `ocbox forward`), and with `.com`, a large network or a name without a dot it asks the user separately: ask only for single hosts that the project needs |
| `ocbox disallow [-g] <host>` | Remove an allowed host again |
| `ocbox allowlist` | Show the global allowlist and the one of the project, the user's own entries with the day they were added |
| `ocbox forward <port>` | Bring a port of `localhost` of the computer into the sandbox of this project (there also `localhost:<port>`), from the next session on. Without a port: show the list |
| `ocbox unforward <port>` | Remove such a port again |
| `ocbox blocked [-a] [2h]` | Show the hosts the proxy has denied for this project (`-a`: all projects), below them the matching `ocbox allow` lines. The first place to look if a download hangs or gets a 403. At the end of the session, `ocbox` shows the same list by itself |
| `ocbox log` / `ocbox fetchlog` | Follow the log of the proxy or of the web tools live |
| `ocbox approvals` | Approve requests of the web tools in the terminal if no dialog appears |
| `ocbox approvals test` | Show a sample dialog, nothing is fetched |
| `ocbox project` | Show the variant, the allowlist, the image and a waiting draft of the project |
| `ocbox project init [variant]` | Create `.sandbox/` with templates for `Dockerfile`, `config` and `allowlist.txt` |
| `ocbox project apply` | Apply your draft from `.sandbox/draft/`: shows the changes, asks once, builds the image |
| `ocbox project build` | Rebuild the project image without the cache |
| `ocbox pull [variant]` | Get the sandbox images from the registry. Without a variant it gets the proxy, the fetcher, the LLM gateway and all variants that are there locally. At the start, `ocbox` itself asks at most once a day whether it should get newer images |
| `ocbox update [--check]` | Install the newest release of `ocbox` with its images (`--check`: only say whether there is one). A release starts only the images of its own version |
| `ocbox homes` / `ocbox homes rm <name>` | Show the homes of the projects with their size, or delete one (e.g. if caches are broken). `ocbox homes rm --gone` deletes the homes of projects that no longer exist |
| `ocbox casedir <folder>` | On Windows drives: create an empty case-sensitive folder to clone or copy the project into (then `.GIT` does not lead past the git protection) |
| `ocbox doctor` | Check whether the isolation, the proxy, the LLM server (reachable, key accepted) and the web tools work and whether there are newer images |
| `ocbox status` | Show the proxy, the fetcher, the LLM gateway and the running sessions with their project and waiting web requests |
| `ocbox up` / `ocbox down` / `ocbox restart` | Start, stop, restart the proxy, the fetcher and the LLM gateway. After changed settings or images, `ocbox` does this itself at the next start if no session is running |
| `ocbox setup` / `ocbox uninstall` | Install, create missing config and ask for the API keys (LLM server, web search), or remove the installation (`--all`: also images, homes, config and data, after asking) |
| `ocbox version` / `ocbox help` | The version of `ocbox` and of the images, or the overview |
| `ocbox completion bash\|zsh\|fish\|powershell` | Tab completion for the user's shell (on the host) |

## The user's settings

They are in `~/.config/opencode-sandbox/` (Windows: `%APPDATA%\opencode-sandbox\`). You cannot see them.

- `env`: `OCBOX_LLM_API_KEY` (the key of the LLM server, it goes only to the LLM gateway: in the sandbox, this name holds a token that only the gateway accepts and that is valid only for this session), for the web search `OCBOX_SEARCH_PROVIDER` (`tavily`, `brave`, `exa`, `kagi`) and `OCBOX_SEARCH_API_KEY`. Without a provider and a key, the tool `research_search` does not exist at all. A change takes effect at the next start of `ocbox`. If sessions are running, it needs `ocbox restart`.
- `settings`: `OCBOX_DEFAULT_VARIANT`, `OCBOX_MEMORY`, `OCBOX_CPUS`, `OCBOX_DOCKER_ARGS` (e.g. `-e FOO=bar`), `OCBOX_GITCONFIG` (`safe`, `full`, `none`: of the user's git configuration you normally see only the name, the email, line endings such as `core.autocrlf` and similarly harmless settings), `OCBOX_GIT_SCAN`, `OCBOX_DIALOG_POSITION=0`, `OCBOX_DIALOG_KEYBOARD=1`, `OCBOX_DIALOG_BELL=0`, `OCBOX_UPDATE_CHECK=0`, `OCBOX_FETCH_SEARCH_RESULTS=0`, `OCBOX_REGISTRY`.
- `opencode.jsonc`: personal agents, commands, permissions. The provider, the models and the security rules are fixed in the image and cannot be changed there.
- **Choosing the variant:** per project `variant=java` in `.sandbox/config`, once `ocbox --variant node`, otherwise `OCBOX_DEFAULT_VARIANT`. A new variant applies only from the next start on.

## Typical answers

- "npm/pip/mvn hangs or gets a 403": `ocbox blocked`, then `ocbox allow <host>`. After that, just run the command again, a restart is not needed.
- "I need a tool that is not there": First check whether another variant is enough. Otherwise a project image (skill `sandbox-image`).
- "I see no dialog, but you are waiting": The dialog can be behind a window. `ocbox status` shows in which session requests are waiting. After 30 seconds, the terminal bell rings.
- "The dialog does not appear": `ocbox approvals` in a second terminal, `ocbox doctor` shows how requests are approved.
- "The dialog does not react to Enter": That is on purpose, it is answered with the mouse, so that an Enter meant for OpenCode does not deny anything. `OCBOX_DIALOG_KEYBOARD=1` in `settings` turns the keyboard on.
- "OpenCode does not reach the model": `ocbox doctor`, the line `LLM server:` names the reason and what to do (usually the key in `env` or `ocbox restart`).
- "Git does not work here": If `ocbox` was started in a subfolder of the repo, `.git` is not mounted. Start it in the git root.
- "What does this message of `ocbox` mean?": The first line says what is going on, the affected paths or hosts are indented below it, and the line `do:` says what to do. If `why: ocbox help warnings` is below that, this help page explains the reason.
- "images not built or pulled by `ocbox`": The name of an image of `ocbox` stands for another image than before. A "y" is right only if the user loaded or built it (`docker load`). Otherwise "n" and the command from the line `do:`. Then look whether a `compose.yaml` or a script in the project gives an image a name with `opencode-sandbox`.
- "Change the model": `/models` in OpenCode, for a single task `ocbox -- run -m selfhosted/<key> "…"`.
