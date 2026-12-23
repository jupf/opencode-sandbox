# Session rules

What applies at the start of a session, what `ocbox` shows about it and which folders it never mounts.

## What applies to a session

The rules of a sandbox can be changed from outside: with additional Docker arguments, with settings from the environment, with the user who starts `ocbox`.
`ocbox` does not forbid this but shows it at every start.

- **Status line:** The last line before the handover to OpenCode names the project, the image, the number of hosts of the project, the ports of the computer and the way of the web approvals, and only where they apply the Docker arguments, the settings from the environment and running as root (`internal/oc/status.go`).
    It stays in the terminal after the session.
    Names from the file system are shown there without control characters.
- **Additional Docker arguments** (`OCBOX_DOCKER_ARGS`) are appended by `ocbox` after its own.
    `--privileged`, `--cap-add`, `--security-opt`, `-v`, `--mount`, `--use-api-socket`, `--network`, `--pid`, `--device`, `--user`, `--add-host`, `--publish`, `--label`, `--name`, `--tmpfs`, `--entrypoint`, `--detach` and related ones take a part of the sandbox away: privileges, namespaces, files and devices of the computer, access to Docker itself, ways past the proxy, parts of the image such as the managed config, the labels and the name by which `ocbox` recognizes a session, the end of the session that `ocbox` waits for.
    If one of them is in the arguments, the start warns.
    The value is not judged, `--network none` is named just like `--network host`.
    Combined short options (`-itv /:/host`) are read letter by letter.
- **Settings from the environment** win over the file `settings`.
    A variable can come from a file of the project: the terminal settings of an editor (`terminal.integrated.env` in `.vscode/settings.json`) set it for every terminal that the editor opens.
    If a setting that protects the computer or decides which images run comes from the environment and differs from the file, the start warns and names it with its value: `OCBOX_DOCKER_ARGS`, `OCBOX_GIT_SCAN`, `OCBOX_CASE_SENSITIVE`, `OCBOX_EDITOR_READONLY`, `OCBOX_GITCONFIG`, `OCBOX_DIALOG_KEYBOARD`, `OCBOX_FETCH_SEARCH_RESULTS`, `OCBOX_REGISTRY`, and also `OCBOX_CONFIG_DIR` and `OCBOX_DATA_DIR`, which decide where `settings`, lists and keys are.
    The standard places of these two folders follow `XDG_CONFIG_HOME`, `XDG_DATA_HOME` and `HOME`, on Windows `APPDATA` and `LOCALAPPDATA`, and the home folder (`HOME`, on Windows `USERPROFILE`) decides which folders a start refuses and whose git configuration a session gets.
    `ocbox` compares the three folders with those that the system has for your user account without the environment, and the start names the variable that puts one of them elsewhere.
    On Linux, the system is asked through `/etc/passwd`: for an account from a directory service, `HOME` counts as it is.
    On Windows, the profile folder comes from the logon that the process runs under and the two others from the folders that Windows keeps for the account, also when they are redirected to a network share.
    Without `HOME` (on Windows without `APPDATA` or `LOCALAPPDATA`), the folders are those of the account.
- **Started as root:** On Linux, the sandbox runs with the user ID of the caller.
    With `sudo ocbox` or in a WSL distribution whose default user is root, that is 0.
    The process still has no capabilities, but an escape through a hole in the kernel or the runtime would land on the computer as root.
    The start warns.
- **Waiting for Enter:** The three warnings go the same way as the others before the start.
    If a folder shows them for the first time or they change, the start waits for Enter.
    What you confirmed is recorded in the data folder, and if the environment moves that, in the data folder of your user account: a record in a folder that the environment chose does not count.
- **`ocbox doctor`** starts its check container with the same additional arguments as a session, names them and marks the risky ones with `(!)`.
    It also names the settings from the environment and running as root.
    The line `requests to the model:` says which requests the LLM gateway passes on.
    This depends on two settings at the build of its image (`LLM_SERVER_TOOLS`, `LLM_STRICT`) that cannot be seen anywhere else.
- **Closed terminal:** If you close the terminal of a session, `ocbox` removes the session container at once (`docker rm -f`), and so it does when it is told to end (`SIGTERM`, on Windows also at logoff and shutdown).
    The programs in the session end with it, without a signal that they could handle.
    `ocbox` does not pass the signal on and wait: a program in the session that is stopped reacts to no signal, and the session would keep working without a terminal.
    Nobody could read the checks at the end of the session then, so `ocbox` leaves them to the next start in the same folder.
- **Session without a final check:** If `ocbox` itself ends abruptly (`kill -9`, computer off), the container keeps running, and the checks at the end of the session never take place: unfinished rebase, folders that ignore letter case, newly created editor folders.
    At the start, `ocbox` therefore writes into the record of the session (`session-history/<container>.json` in the data folder) what these checks need, and at the end that they have run.
    The next start in the same folder finds a record without this note whose container is no longer running, catches up on the checks and says so in one line.
    This is also how the checks of a session with a closed terminal take place.
    New git repos are reported by every start anyway.
    What the proxy denied in that session is shown by `ocbox blocked`.
    A record younger than 30 seconds counts as a session that is just starting in another terminal.
- **`ocbox down`** stops the proxy, the fetcher and the LLM gateway even while sessions are running, and then says how many of them are now without network and model.

## Blocked working folders

`ocbox` mounts only the current folder (symlinks resolved) and refuses folders that never belong in a sandbox: `/`, `/home`, `/root`, `/mnt`, `/tmp`, `/var`, `/opt`, `/srv`, `/media` themselves (subfolders such as `/srv/repo` work), and system folders with everything below them: `/run` and `/var/run` (`docker.sock` is there, whoever has it controls Docker and is outside), `/proc`, `/sys`, `/dev`, `/boot`, `/etc`, `/usr`, `/bin`, `/sbin`, `/lib*`, `/var/lib/docker`, `/var/lib/containerd`, `/mnt/wsl`, `/mnt/wslg`.

Also your own home, the folders above it, and in it the folders with keys, settings and programs, even if `$HOME` is a symlink: `.ssh`, `.config`, `.gnupg`, `.docker`, `.kube`, `.aws`, `.azure`, `.password-store`, `.m2`, `.mozilla`, `.local/share/keyrings` and `.local/bin` (`ocbox` itself is there).
The folders above them are blocked, too, for example `~/.local`.

In WSL, the same blocks as for `ocbox.exe` apply to the Windows drives under `/mnt/<letter>`: `C:\Users`, every user profile itself, the same folders and `AppData` in it, and the system folders (`Windows`, `Program Files`, `Program Files (x86)`, `ProgramData`).
A WSL shell started with `wsl` in a Windows console is in the user profile.
Projects in a subfolder of the profile work.
If the drives are mounted elsewhere (`[automount] root` in `/etc/wsl.conf`), `ocbox` does not recognize them as Windows drives.

On all platforms, `ocbox` also blocks its config and data folders, what is below them and what contains them, even if the environment puts them elsewhere: allowlists, the approvals of the project images and the homes of all projects are there.
A folder that the environment names with a relative path counts from the start folder and is blocked like any other.
If the environment moves the data folder, the data folder of your user account is blocked, too.
For Windows paths see [Windows](../getting-started/windows.md).
