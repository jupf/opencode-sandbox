# Commands

| Command | Purpose |
|---|---|
| `ocbox` | OpenCode in the current directory |
| `ocbox -- <arguments>` | The same, everything after `--` goes to OpenCode: `ocbox -- -c`, `ocbox -- run "…"`, `ocbox -- run -m <model> "…"`, `ocbox -- --help` (the help of OpenCode). See [What goes to OpenCode](#what-goes-to-opencode) |
| `ocbox --variant <variant>` | Another image variant for this one start, in front of all other arguments: `ocbox --variant node -- -c` |
| `ocbox help <command>` / `ocbox <command> --help` | One command in detail, with examples. `ocbox help` is the overview, `ocbox help warnings` explains the warnings. All pages fit into a terminal with 80 columns |
| `ocbox shell` | Bash in the same sandbox (debugging, trying out builds) |
| `ocbox open <folder> [-- <arguments>]` | Start OpenCode in another folder (used by the context menu on Windows). What comes after `--` goes to OpenCode |
| `ocbox allow` | Without a host: shows the hosts the proxy denied for the project in the last 2 hours as a numbered list and asks which of them to allow. Enter allows none |
| `ocbox allow <host>[:port]` | Allow a host for the current project (`.example.com` = including subdomains, IP/CIDR works, too). Without a port it applies only to 80 and 443, with a port (`host:4000`) only to this port. A URL works, too, its port is used. With `-g` for all projects, see [Allowing hosts](../guides/allowlist.md). Below the entry it says how often the proxy denied it in the last 2 hours (`blocked in the last 2h (14)`). If an entry opens more than one host (`.com`, a network larger than /16, a name without a dot), `ocbox` asks first. It does not accept `localhost`, `host.docker.internal`, loopback and link-local addresses: the proxy never connects there, for a port of your computer there is `ocbox forward` |
| `ocbox disallow [-g] <host>` | Remove an allowed host again (project or global) |
| `ocbox blocked [-a] [2h]` | Which hosts (with port and last time) has the proxy denied for the current project? The first place to look if, for example, a build hangs. Below them are the matching `ocbox allow` lines to copy. `-a` shows all projects, grouped by project |
| `ocbox allowlist` | Show the global allowlist and the one of the current project. Each of your own entries shows the day it was added (`# added 2026-12-10`) |
| `ocbox forward <port>...` | Bring ports of `localhost` of this computer into the sandbox of the current project, see [Host ports in the sandbox](../guides/ports.md). Without a port: show the list |
| `ocbox unforward <port>...` | Remove such ports again |
| `ocbox log [10m]` / `ocbox fetchlog [1h]` | Follow the log of the proxy or of the web tools live, starting that far back |
| `ocbox approvals` | Approve requests of the web tools in this terminal (instead of in the dialog, see [Approval on the host](../security/web-approval.md)) |
| `ocbox approvals test` | Shows a sample approval dialog and prints the answer and the kind of dialog. Nothing is fetched |
| `ocbox project` | Show variant, allowlist and image of the current project (own image built? approved? is a draft waiting?) |
| `ocbox project init [variant]` | Create `.sandbox/` with a prepared `Dockerfile`, `config` and `allowlist.txt` (with the package registries as comments), see [A custom image per project](../guides/project-image.md) |
| `ocbox project apply` | Apply the AI's draft from `.sandbox/draft/`: shows the changes, asks once, allows hosts and builds the image, see [Creating it with the AI](../guides/project-image.md#creating-it-with-the-ai) |
| `ocbox project build` | Rebuild the image of the project, without the Docker cache (for example for fresh package versions) |
| `ocbox pull [variant]` | Get the proxy, the fetcher, the LLM gateway and all image variants you have locally (or a particular one) from the registry, see [Updating images](../guides/updating-images.md) |
| `ocbox homes` / `ocbox homes rm <name>` / `ocbox homes rm <folder>` | List the sandbox homes of the projects with their size (with a note if the project no longer exists) or delete one. `ocbox homes rm --gone` deletes all whose project no longer exists |
| `ocbox casedir <folder>` | Windows drives: create an empty case-sensitive folder for a project, see [Projects under `C:\`](../getting-started/windows.md#projects-under-c) |
| `ocbox doctor` | Checks the isolation (direct access, DNS, the host through the session network, the name in the TLS handshake), proxy, fetcher, LLM gateway, LLM server and key, images and dialog. The checks run with the additional Docker arguments from `OCBOX_DOCKER_ARGS`. It names them, the settings from the environment and which requests the LLM gateway passes on. The last line sums up: `all good` or the number of lines with `(!)`. It ends with an error only if the sandbox reaches something it must not reach |
| `ocbox version` | Version of `ocbox`, plus the OpenCode version and the age of the image of the default variant. It starts no sandbox |
| `ocbox status` | Are the proxy, the fetcher (with its container `ocbox-fetch-egress` for the way out) and the LLM gateway running? Below them each running session with its project folder, image, the number of its requests to the model (with limits, also the maximum and the deadline) and the number of web requests waiting for an answer |
| `ocbox up` / `ocbox down` / `ocbox restart` | Start, stop, restart the proxy, the fetcher and the LLM gateway. After `ocbox down`, open sessions keep running but have no network, no model and no web tools until `ocbox up` (or the next start of `ocbox`) starts them again. You rarely need this by hand, see [When settings take effect](configuration.md#when-settings-take-effect) |
| `ocbox setup [--no-pull]` | Install `ocbox` for the user, create the config, ask for the API keys, pull images, check, see [What `ocbox setup` does](../getting-started/installation.md#what-ocbox-setup-does) |
| `ocbox uninstall [--all]` | Undo the installation: on Linux it deletes `~/.local/bin/ocbox` and the completion, on Windows it removes the PATH entry and the context menu. The proxy, the fetcher and the LLM gateway end if no session is running. After asking, `--all` also removes networks, images, the sandbox homes of all projects, config and data |
| `ocbox completion <shell>` | Print the script for tab completion (`bash`, `zsh`, `fish` or `powershell`), see [Tab completion](#tab-completion) |

**Only with a repo checkout:** `ocbox build` builds the images of `ocbox` itself and is meant for work on the repo.
The overview, the help topics and the tab completion name it only if `ocbox` knows a checkout, see [The repo checkout](../development/build.md#the-repo-checkout).

**Redirecting output:** What you asked a command for goes to standard output, for example the lines and the verdict of `ocbox doctor` or the list of `ocbox blocked`.
Notices, warnings, questions and errors go to standard error.
So `ocbox doctor > doctor.txt` writes everything the check has found into the file.

## What goes to OpenCode

The rule is fixed and does not depend on which words and options `ocbox` currently knows:

- **Everything before `--` belongs to `ocbox`.**
    If `ocbox` does not know a word or an option, that is an error, and no session starts.
    This holds for typos (`ocbox statsu`), for commands and options of OpenCode (`ocbox run`, `ocbox -c`) and for paths.
    The error message names the call with `--`.
    One word too many after a command is an error, too (`ocbox doctor --fix`, `ocbox up extra`): the command does not run then, and the message shows how to call it.
- **Everything after `--` goes to OpenCode:** `ocbox -- -c`, `ocbox -- run "…"`, `ocbox -- run -m selfhosted/<key> "…"`, `ocbox -- models`, `ocbox -- --help`.

A folder other than the current one works only with `ocbox open <folder>`.

## Tab completion

`ocbox` completes its own commands, subcommands (`ocbox project init`, `ocbox homes rm`), variants and options, including `--variant` and the variant after it (`ocbox --variant node shell`).
After `--`, the shell offers file names.

- **fish:** `ocbox setup` creates `~/.config/fish/completions/ocbox.fish`, which calls `ocbox completion fish`.
    Without `ocbox setup`: `ocbox completion fish | source` in `~/.config/fish/config.fish`.
- **bash:** `ocbox setup` writes `~/.local/share/bash-completion/completions/ocbox`, and the package `bash-completion` loads it at the first Tab.
    Without the package: `eval "$(ocbox completion bash)"` in `~/.bashrc`.
- **zsh:** `source <(ocbox completion zsh)` in `~/.zshrc`, after `compinit`.
- **PowerShell** (Windows PowerShell 5.1 and PowerShell 7): write the line `ocbox completion powershell | Out-String | Invoke-Expression` into the profile (`notepad $PROFILE`, create the file if needed) and open a new terminal.
    `ocbox setup` does not change the profile, it names the line at the end of its output.
    If scripts are blocked by policy on the computer, PowerShell does not load the profile.
    You can then enter the line by hand in a running PowerShell, and it applies to this one window.
    Tab goes through the suggestions, `Ctrl+Space` shows them with a description.
    Windows PowerShell 5.1 does not complete a `-` you have started, there press Tab before typing the option.

If there is already a file in these places that does not come from `ocbox`, `ocbox setup` leaves it alone and says so.
