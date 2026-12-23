# Windows (Docker Desktop)

`ocbox` also runs natively on Windows, without a WSL distribution of your own.
The containers run in Docker Desktop, and `ocbox.exe` calls its `docker.exe`.
What Docker Desktop uses internally for its Linux VM (WSL2 or Hyper-V), it manages itself.

## Prerequisites

| What | What for |
|---|---|
| Docker Desktop | Required, in "Linux containers" mode (the default). Companies with 250 or more employees or at least $10 million in annual revenue need a paid license |
| Git for Windows | Recommended. Without git, `ocbox` protects only a `.git` directly in the start folder |

## Installing

1. Download `install.cmd` from the same place as `install.sh` and double-click it (or run it in a terminal).
    With the built-in `curl.exe`, it downloads the matching `ocbox-windows-<arch>.exe`, checks the SHA256 checksum with `certutil` and calls [`ocbox setup`](installation.md#what-ocbox-setup-does), just like `install.sh` on Linux.
    `install.cmd --no-pull` skips pulling the images.
    Without such a place, build it yourself, see below.
2. Alternatively, use `ocbox-windows-amd64.exe` (or `-arm64.exe`) directly: double-click it or run `ocbox-windows-amd64.exe setup`.
    At the first start of a file downloaded in the browser, Windows SmartScreen warns ("Unknown publisher"): then "More info" → "Run anyway".
3. `ocbox setup` copies itself to `%LOCALAPPDATA%\Programs\opencode-sandbox\ocbox.exe`, adds this folder to the **user's PATH**, creates the **context menu entry**, creates the config and pulls the images.
    All of it only for your own user (HKCU), without admin rights and without PowerShell.
4. `ocbox setup` asks for the API key of the LLM server, offers the web search and checks the installation with `ocbox doctor` if it has pulled the images from the registry.
    Then open a **new** terminal and start `ocbox` in the project folder.
    The keys are in `%APPDATA%\opencode-sandbox\env`.

## Building from the repo yourself

Without a download location and a registry, in this order:

1. Clone the repo **on Windows** (`git clone …`).
    `.gitattributes` takes care of the right line endings (shell scripts LF, `.cmd` CRLF).
2. Put the company CA as `*.crt` (PEM) into `image\certs\` if you need one.
    `ocbox build` copies it for the fetcher, too.
3. Run `install.cmd` in the repo folder (double-click or in a terminal).
    It builds `bin\ocbox.exe`, with Go for Windows or otherwise in a `golang` container of Docker Desktop, and then calls `bin\ocbox.exe setup`.
4. Nothing has to be adjusted before that: setup creates the config only if it is missing and overwrites nothing.
    From the checkout, it pulls no images but remembers the checkout for `ocbox build`.
5. In the repo, copy `build.conf.example` to `build.conf` and enter the LLM URL (for the Anthropic API or LiteLLM's `/v1/messages` also `LLM_API=anthropic`, so that prompt caching works), and copy `image\opencode\models.example.jsonc` to `models.jsonc` and adjust the models (see [Build configuration](../development/build.md)).
    Then open a new terminal and enter the `OCBOX_LLM_API_KEY` in `%APPDATA%\opencode-sandbox\env`.
6. Build the images in the repo folder: `ocbox build` (default variant) or `ocbox build java node`.
7. `ocbox doctor`, then `ocbox` in the project folder, or right-click "Open OpenCode sandbox here".

If the CA, `build.conf` or `models.jsonc` change later, run `ocbox build` again.
`ocbox` restarts the proxy, the fetcher and the LLM gateway with the new images by itself at the next start.
After a `git pull`, also run `install.cmd`, because `ocbox build` builds only the images, not `ocbox.exe`.
Then restart running sessions and `ocbox approvals`: the approval dialog is shown by the `ocbox.exe` that started the session.

## Context menu

Right-click a folder or the inside of a folder → "Open OpenCode sandbox here".
On Windows 11, the entry is under "Show more options" (or Shift+F10).
A terminal opens with the session.
If there is an error, the window stays open until you press Enter.

## Update

`ocbox update`, as on Linux (see [Installation](installation.md)).
Running `install.cmd` again or a new `ocbox-windows-*.exe` with `setup` works, too.
Both replace `ocbox.exe` even while a session is running, and pull the images of the new version.
For your own build from the repo, see [Building from the repo yourself](#building-from-the-repo-yourself): `git pull`, `ocbox build`, `install.cmd`.

## Uninstalling

`ocbox uninstall` removes the context menu and the PATH entry and stops the proxy, the fetcher and the LLM gateway if no session is running.
Delete the folder `%LOCALAPPDATA%\Programs\opencode-sandbox` by hand afterwards, because a running program cannot delete itself.
Config, data and the home volumes of the projects (`ocbox homes`) stay.
After asking, `ocbox uninstall --all` removes them, too, along with containers and images.

## Where to put the project

The location determines speed and protection.
We recommend the WSL distribution:

| Location | Speed in the container | Protection of git and `.sandbox` | What to do |
|---|---|---|---|
| WSL distribution (`\\wsl.localhost\Ubuntu\home\…`) | fast | complete | In Docker Desktop, turn the distribution on under Settings → Resources → **WSL integration** |
| Folder created with `ocbox casedir` on a Windows drive | slow | complete | Once per project: create the folder, clone the project into it. Programs need the exact spelling there |
| normal folder on a Windows drive | slow | with gaps, `ocbox` warns at every start | nothing |

The details and the other differences from Linux/WSL:

- **Paths:** `C:\Users\me\proj` is `/c/Users/me/proj` in the container.
    `ocbox` refuses drive roots, the user profile itself, `AppData`, `.ssh` and the like ([list](../security/session.md#blocked-working-folders)), the system folders (`%SystemRoot%`, `%ProgramFiles%`, `%ProgramFiles(x86)%`, `%ProgramData%`, without these variables their default locations under `C:\`) and network paths.
- **Folders with many git repos** (about 40 or more): containers named `ocbox-…-mounts-1` appear in Docker Desktop for a few seconds at the start.
    They carry the protection of the repos, because Windows limits the length of a command, and `ocbox` removes them itself.
    Background under [Many repos on Windows](../security/git-and-editor.md#many-repos-on-windows).
- <a id="projects-under-c"></a>**Projects under `C:\`:** Windows ignores letter case.
    There the sandbox also reaches `.git/config` as `.GIT/config` and so gets around the protection of git and the project image, which is why `ocbox` warns at the start.
    The remedy, once per project: `ocbox casedir C:\dev\project` creates an empty case-sensitive folder (an NTFS flag that Windows sets only on empty folders and that all folders created inside inherit).
    Clone the project into it (`git clone <url> C:\dev\project`) or copy it, do not move it: a moved folder keeps its old behavior.
    A clone contains only what is checked in.
    Copy files that git ignores (`.env`, local settings) by hand afterwards, and install dependencies such as `node_modules` again.
    The warning at the start suggests `<project>-cs` as the folder.
    Programs must then address files in this folder in the exact spelling.
    Projects in a WSL distribution do not need this.
    Background under [Letter case and short names](../security/git-and-editor.md#letter-case-and-short-names).
- **Config** is in `%APPDATA%\opencode-sandbox\`, data in `%LOCALAPPDATA%\opencode-sandbox\`.
    The **sandbox home** of each project (OpenCode sessions and database, caches) is in a Docker volume `ocbox-home-<project>-<hash>`, not in a Windows folder: SQLite's locking does not work over the file sharing of Docker Desktop, and simultaneous sessions would destroy the database ("database disk image is malformed").
    Look at it with `ocbox shell`, list the homes with `ocbox homes`, reset one with `ocbox homes rm <name>` (sessions of the project ended).
- **Performance:** folders under `C:\` are slower in the container than a Linux file system, noticeable with `npm install` or large builds.
- **Projects in a WSL distribution** (`\\wsl.localhost\Ubuntu\home\…`, for example through the context menu in Explorer): Docker Desktop cannot mount such folders from Windows.
    `ocbox.exe` therefore starts the session through `wsl.exe -d <distro> --exec docker …` with the Linux path.
    Prerequisite: in Docker Desktop, this distribution is turned on under Settings → Resources → **WSL integration**.
    The distribution needs no `ocbox` of its own.
    Such projects are much faster in the container than folders under `C:\`, and the path in the container is the same as with the Linux version.
- **From a WSL shell**, `alias ocbox=ocbox.exe` in `~/.bashrc` is enough, a second installation is not needed.
    This works under `/mnt/c/…` and in the WSL file system.
    Environment variables such as `OCBOX_VARIANT` arrive only with `WSLENV`, for example `export WSLENV=OCBOX_VARIANT`.
