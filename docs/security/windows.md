# Differences on Windows

On Windows, `ocbox.exe` runs natively and controls Docker Desktop.
The proxy, the fetcher, the networks and the sandbox itself are the same Linux containers as on Linux.
Only the parts on the host are different:

## Approval dialog

`ocbox.exe` itself shows a Windows task dialog (`TaskDialogIndirect` from `comctl32.dll` version 6, loaded through an activation context).
At the top, in large type, are the kind of request and the project, below them the URL or search term, at the bottom the queue.
Buttons: "Allow" and "Deny", and with further waiting fetches of the session also "Allow all N" (see [Fewer questions](web-approval.md#fewer-questions)).
If the task dialog is missing or cannot be opened, `ocbox.exe` uses a simple message window (`MessageBoxW`, "Yes"/"No", without a third button: "Yes" applies to the first URL).
The error is shown by `ocbox doctor` or `ocbox approvals test`.
The environment variable `OCBOX_DIALOG=messagebox` forces the message window.

The dialog opens at the position used last and remembers it when it closes (`OCBOX_DIALOG_POSITION=0`: centered).
If no part of it is on a connected monitor anymore, it stays centered.
If it sticks out of the screen almost completely, `ocbox` moves it back far enough that the title bar, a third of the width and a third of the height are visible (not counting the taskbar).
If it is half moved out, it stays where it is.
For this it starts **no further program**, not even PowerShell.
The bridge to the fetcher is the same as on Linux (`docker exec`).
Values from the sandbox are stripped of control characters and Unicode direction characters, so that a URL can neither hide nor reverse parts of itself.

The task dialog cannot be answered with the keyboard: `ocbox.exe` takes the focus from the buttons and discards a click during which Enter, Esc, Space or F4 is pressed or the mouse pointer is not over the dialog.
The dialog then stays open.
`OCBOX_DIALOG_KEYBOARD=1` permits the keyboard, denying is then the default button.
The simple message window always accepts the keyboard.
If the fetcher withdraws a request, `ocbox` closes the window.
The window is DPI-aware and stays sharp with scaling.

For troubleshooting, `ocbox.exe` records what happens with the bridge and the dialog (connection, requests, window events, answer), in `%LOCALAPPDATA%\opencode-sandbox\dialog.log`.
Above 256 KB, the file starts over.

## Projects in a WSL distribution

A `\\wsl.localhost\…` folder that `docker.exe` mounts is empty in the container (a known Docker Desktop problem).
`ocbox.exe` therefore starts only the session container through `wsl.exe -d <distro> --exec docker`, that is, with the Docker CLI of the WSL integration.
All host paths are translated for this (project → Linux path, `C:\…` → `/mnt/c/…`).
Before that, `ocbox` checks that this CLI talks to the same engine as Docker Desktop, otherwise the proxy and the networks are missing.

## Processes

`ocbox.exe` starts only `docker.exe`, for WSL projects also `wsl.exe`.
If you close the terminal window, `ocbox` removes the session container as on Linux, see [What applies to a session](session.md#what-applies-to-a-session).
Windows ends `ocbox` a few seconds after that.
What `ocbox` has not cleaned up by then (the network and the token of the session), the next start removes.

## User in the container

On Windows, there is no UID to pass through.
Docker Desktop shows Windows folders in the container as writable for everyone, so the sandbox runs as UID 1000 instead of as root.
In the image, this user is called `dev` (home `/home/dev`).
On Linux, the sandbox runs with your own UID of the host, which has a name only at 1000.
If necessary, `OCBOX_DOCKER_ARGS="--user 0:0"` overrides this.
The sandbox then runs as root: without capabilities, but files that it creates in the project belong to root on Linux, and an escape from the container would have root rights on the host.
This is not a permanent solution.

## Registry

Only `ocbox setup` and `ocbox uninstall` write, and only under `HKCU`: the user's PATH (`HKCU\Environment`) and the context menu entries (`HKCU\Software\Classes\Directory\shell\opencode-sandbox` and `…\Directory\Background\shell\opencode-sandbox`).
No autostart, no services, no admin rights.
It writes through the Windows API, not through `reg.exe`.

## AV/EDR assessment

The only risk worth mentioning is `ocbox.exe` itself, an **unsigned Go program** in the user folder.
Heuristic scanners occasionally flag Go programs by mistake, and companies with AppLocker or WDAC can block unknown programs in `%LOCALAPPDATA%` completely.
The remedy is a code signature of the company in CI (see [Ideas](../development/ideas.md)).
The context menu starts `ocbox.exe` only when you click it.
