# Installation

For Linux and WSL.
On Windows without a WSL distribution of your own, use [Docker Desktop](windows.md).

One person (or CI) builds the images and the binary with the team's settings (LLM URL, company CA, allowlist) and publishes them, see [Publishing with CI](../development/ci.md).
Everyone else installs with one command.

## Prerequisites

| What | What for | Installation (Debian/Ubuntu, also WSL) |
|---|---|---|
| Docker | Required. Docker Engine on Linux, or Docker Desktop with WSL integration turned on, and then **in WSL** | – |
| `curl` | Required for the installer | `sudo apt install curl` |
| `zenity` | Recommended: the approval dialog for the web tools (fetching pages and web search). Without zenity you approve with `ocbox approvals` in a second terminal | `sudo apt install zenity` |
| `xdotool` | Recommended: the dialog opens where you last moved it and takes no keyboard input, see [The approval dialog](../guides/approval-dialog.md) | `sudo apt install xdotool` |
| WSLg | For the dialog in WSL. Included by default with WSL2 on Windows 11 or with the WSL from the Store, test: `echo $WAYLAND_DISPLAY` | `wsl --update` |
| Go ≥ 1.26 | Only for building from the repo, which also works with Docker (`make docker-build`) | – |

In short: `sudo apt install curl zenity xdotool`.
The packages have the same names on Arch (`sudo pacman -S curl zenity xdotool`) and Fedora (`sudo dnf install curl zenity xdotool`).

## Installing

```bash
curl -fsSL https://files.example.internal/opencode-sandbox/install.sh | bash
```

The script downloads `ocbox` for your CPU architecture, checks the SHA256 checksum and then calls [`ocbox setup`](#what-ocbox-setup-does), just like on Windows.
The checksum is in the same place as the program: it detects a corrupted download, not a tampered one.
From a repo checkout, the script builds `ocbox` itself instead.
`--no-pull` skips pulling the images (`curl … | bash -s -- --no-pull`), `OCBOX_INSTALL_DIR` changes the target folder.

`ocbox setup` asks in the terminal for the API key of the LLM server and then offers the web search: choose a provider, then enter its key (keys stay invisible, Enter skips any question).
If it has pulled the images from the registry, it checks the installation at the end with `ocbox doctor`.
If that says `all good`, start `ocbox` in your project.
What happens then is described under [Your first session](first-session.md).
If you skip the question, enter the key later in `~/.config/opencode-sandbox/env` (see [Configuration](../reference/configuration.md)) and run `ocbox doctor` yourself.

If you do not want to run scripts unread:

```bash
curl -fsSLO https://files.example.internal/opencode-sandbox/install.sh
```

```bash
less install.sh && bash install.sh
```

The script starts only once it has been downloaded completely.
If the connection breaks, no partial script is run.

## What `ocbox setup` does

`ocbox setup` is the same step on all platforms.
The installers (`install.sh`, `install.cmd`, a double-click on `ocbox.exe`) only get the binary and call it.
Everything happens for your own user, without admin rights, and running it again with a newer `ocbox` updates the installation:

1. `ocbox` copies itself to `~/.local/bin/ocbox` (Windows: `%LOCALAPPDATA%\Programs\opencode-sandbox\ocbox.exe`).
    This works even while a session is running.
2. On Linux, `ocbox` checks whether this folder is in the `PATH` and otherwise says what to do.
    On Windows, it adds the folder to the user's PATH and creates the context menu entry "Open OpenCode sandbox here".
3. Missing config files are created from templates, nothing is overwritten.
    On Linux, [tab completion](../reference/commands.md#tab-completion) for bash and fish is added.
4. If `ocbox` runs from a repo checkout (`<repo>/bin/ocbox`), it remembers the checkout as `OCBOX_REPO` in `settings`, so that `ocbox build` finds it.
    A `setup` from another checkout replaces the entry.
5. If a registry is built in and `ocbox` does not come from a checkout, it pulls the images (`--no-pull` skips this).
    From a checkout, you build them with `ocbox build`.
6. It checks Docker and the approval dialog (Linux: `zenity`, `xdotool`) and names what is missing, with the install command of the distribution.
7. If `env` has no API key for the LLM server yet, it asks for it in the terminal and enters it.
    If the web search is not set up yet (provider or key empty), it asks for the provider (`tavily`, `brave`, `exa` or `kagi`, as a name or number) and its key and enters both.
    Keys stay invisible while you type, Enter skips any question, and the search then stays off.
    Without a terminal it does not ask.
8. If it has pulled the images, `ocbox doctor` runs.
    Finally it names the steps that are still missing.
    With images from the team registry, that is usually just starting `ocbox`.
    If a build of your own has no LLM URL in `build.conf` yet, it names this step.
    If `image/opencode/models.jsonc` is missing, it names this step, too.
    If there is no certificate in `image/certs/`, it reminds you that your own root certificates (company CA) belong there.
    Then come `ocbox build` and `ocbox doctor`.
    At the end it points to `ocbox help`, on Windows also to the line for tab completion in PowerShell.

## Updates

`ocbox update` gets the newest release from the same place as the installer, checks the SHA256 checksum and calls its `ocbox setup`.
That replaces the installed `ocbox` (on Windows even during a session) and pulls the images of the new version (`--no-pull`: not now).
`ocbox update --check` only asks the registry whether there is a newer release.
`ocbox` also does this by itself at the start, at most once a day (`newer ocbox release`).
Running the same installer command again works, too.
An `ocbox` built from a checkout has no such place: update the checkout and build again.
A release of `ocbox` starts only the images published with it: a new OpenCode version or a rebuilt image therefore comes with the next `ocbox`, see [Updating images](../guides/updating-images.md).

## Uninstalling

`ocbox uninstall` deletes `~/.local/bin/ocbox` and stops the proxy, the fetcher and the LLM gateway, along with the copies of the keys they were given.
If a session is still running, they stay, and `ocbox` names the command for later.
Config (with the keys in `env`), data and the homes of the projects (`ocbox homes`) stay.
`ocbox uninstall --all` removes them, too, and also the networks and images of the sandbox: it first shows what it would delete and asks once.
In folders named by `OCBOX_CONFIG_DIR` or `OCBOX_DATA_DIR`, it deletes only what comes from `ocbox`.
It does not touch the projects themselves.
