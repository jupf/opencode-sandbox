# Approval on the host

The fetcher can be reached from the sandbox at `http://ocbox-fetch:8000/mcp`, otherwise OpenCode could not use it.
A question only in OpenCode would therefore protect nothing: the shell tool (or a `postinstall` script) could call the endpoint directly with `curl`.
That is why the fetcher itself asks, and it asks the human on the host:

![How a web approval works: The fetcher first asks on the host, then it resolves the name and gets the page.](../images/web-approval.svg)

The picture shows a single page.
For a search, the search term is in the dialog, and the same session then reads its results for a while without a new question, see [Fewer questions](#fewer-questions).

## How an approval works

Before every fetch, even **before the DNS resolution**, the fetcher sends the URL to `ocbox` on the host (for a search, the search term).
The DNS resolution comes after that on purpose, otherwise a mere lookup of `<data>.attacker.example` could give data away.

The way there: `ocbox` starts `docker exec -i ocbox-fetch python -I /app/approve_bridge.py` (`-I`: no modules from the current folder or from `PYTHON*` variables).
The script connects stdin/stdout with a Unix socket in the `/tmp` of the fetcher container.
Only someone who may use Docker on the host can do this.
The sandbox has neither the Docker socket nor access to this `/tmp`.

## Redirects

If a page redirects to another origin (another host, port or scheme, so also https → http), the fetcher asks again.
Only http → https on the same host passes without a new question.

## Waiting instead of denying

This works like the questions in OpenCode itself: a request waits until somebody answers.
This also applies if no `ocbox` is running at the moment (it then waits until one starts), and behind a question that is already open (there is only one dialog at a time).
If you are away for a moment, the dialog is there when you come back, and the agent has not given up in the meantime.

Only after 11 hours (just below the 12-hour tool timeout of OpenCode, `APPROVE_TIMEOUT` in the fetcher) does the fetcher give up and close the dialog.
The agent then gets a separate message: `NO_ANSWER` ("the user was not there, not a denial, try again later or ask").
A click on "Deny", in contrast, gives `DENIED` ("do not try again"), and URLs that are not permitted give `BLOCKED`.

## Fewer questions

Research is one search and a handful of pages.
One dialog per page gets you used to clicking "Allow" without reading.
Therefore:

- **Results of an approved search** are read by the same session for 5 minutes without a new question (`RESULT_TTL`).
    The search dialog announces this ("Includes: reading the pages this search returns").
    The reason: these URLs come from the search provider, not from the AI, so they cannot carry data from the project.
    It applies only to exactly the URLs returned.
    Excluded are URLs with a query string and URLs whose host was already in the search term, also as a parent domain or subdomain (then the AI would have chosen the destination).
    A redirect to another origin still asks.
    What remains: the AI chooses which of the results it reads, and the operator of the page sees the fetch.
    `OCBOX_FETCH_SEARCH_RESULTS=0` in `settings` turns this off (takes effect after `ocbox down` and `ocbox up`), then every fetch asks.
- **Combined dialog:** If several fetches of the same session are waiting, the dialog of the first names up to 5 more with their full URL ("Also waiting", `APPROVE_BATCH`) and gets a third button "Allow all N".
    For each further one it also says whether its host is new.
    "Allow" applies only to the first URL, and so does "Deny", the others then ask one by one.
    Searches never get into a combined dialog.
    In `ocbox approvals` it is the answer `a`.
- **New host:** Above the host it says whether the session has been allowed to read from there before ("new in this session", "allowed 3 times before in this session").
    A new host deserves the closer look.
- **Over with the session:** Both the free results and the count apply only to the session that asked.
    The fetcher does not recognize it by the address alone, because Docker gives the address of an ended session to the next one.
    So it also remembers the number of the network interface that a request came through: every session has its own network, and the kernel does not assign a number twice.
    If the interface is gone, it forgets everything that belongs to it.

## Order of requests

Every session has its own queue.
The fetcher stays with a session as long as it has further requests, but at most 3 in a row (`APPROVE_STREAK`), then it is the turn of the next session with waiting requests.
So you stay in the same context, and no session can push the others aside for good.
At most 10 requests wait per session (`APPROVE_MAX_WAITING`), further ones get `BLOCKED` at once.

## The dialog on Linux

`ocbox` shows a **zenity dialog** (in WSL through WSLg, `sudo apt install zenity`).
The layout corresponds to the Windows dialog: at the top, in large type, is the kind of request with the project ("Read a web page?  –  shop" in blue, "Search the web?  –  shop" in purple), below it, indented, the host, URL and project path or the search term.
At the bottom, small and gray, it says how many requests are still waiting ("2 more from this project, 1 from other projects waiting").
The window title (also in the taskbar) names the kind and the project.
Values from the sandbox are escaped for the Pango markup, so they cannot format anything themselves.
`ocbox` determines the project from the IP of the asking sandbox (label `ocbox-sandbox-project` on the session container).

The dialog takes no keyboard input: it appears while the user is typing in the TUI, and an Enter for the prompt would otherwise deny the request.
zenity has no switch for this.
`ocbox` therefore remembers which window had the keyboard focus before the dialog and gives it back there as soon as the dialog gets it.
If no window had it (under WSLg the keyboard is with a Windows program, on an X server without a window manager it follows the mouse pointer), `ocbox` sets the focus to "none" as long as the dialog is open: X then discards the keys.
The root window does not work for this, because X passes its keys on to the window under the mouse pointer.
It looks every 100 ms, and in between a key press can get through.
A click on the buttons works without focus.

This needs `xdotool` and X11 mode.
If one of them is missing (no `xdotool`, no X11 server, `OCBOX_DIALOG_POSITION=0`), the dialog is an ordinary window: Enter and Esc deny, Tab and Enter allow.
`ocbox doctor` marks this case with `(!)` and names what is missing.
With `OCBOX_DIALOG_KEYBOARD=1`, the focus stays with the dialog, and the default button is "Deny".

Because the dialog does not get the focus, nothing brings it to the front either: `ocbox` therefore raises it above the other windows every second (with a newer `xdotool` also as "always on top") and sets the urgency hint for the taskbar.
If a request has waited for 30 seconds, the session rings the terminal bell once (`OCBOX_DIALOG_BELL=0` turns this off).

With `xdotool` (`sudo apt install xdotool`), the dialog opens where you last moved it.
`ocbox` then starts it through X11 (XWayland, included with WSLg) and remembers the position in `~/.local/share/opencode-sandbox/run/dialog-position`.
If no part of it is on the screen anymore (monitor unplugged), the window manager places it.
If it sticks out almost completely, `ocbox` moves it back far enough that the title bar, a third of the width and a third of the height are visible.
If it is half moved out, it stays where it is.
X11 does not know the Windows taskbar under WSLg, so the dialog can be partly behind it at the bottom.
Under pure Wayland, an app may neither read nor set its window position, so without `xdotool` WSLg places the dialog.

Tested with 125 % Windows scaling under WSLg: sharp.
From 200 %, X11 windows can look blurry (XWayland is scaled up, not tested).
Then `GDK_SCALE=2` in the shell environment helps, or you turn the mode off with `OCBOX_DIALOG_POSITION=0` in `settings`.

On Linux/WSL, no Windows processes (PowerShell or the like) are started.
On native Windows, `ocbox.exe` shows the dialog itself, see [Differences on Windows](windows.md).

## Without a dialog

Without a dialog (no zenity, no WSLg) you approve in a second terminal with `ocbox approvals`.
If several `ocbox` processes are running, the fetcher asks the one that connected last, so `ocbox approvals` takes over as long as it runs.

## Cancellation and log

If OpenCode cancels the call, the dialog disappears, too.
Every decision is in the log (`ocbox fetchlog`), and `ocbox doctor` shows how requests are approved.
URLs are there without query values and fragment (`?token=…`), with a short hash of the full URL, search terms only as length and hash: query strings often carry tokens.
The proxy also logs without the query (`strip_query_terms`), with HTTPS only host and port anyway.
The logs of the proxy and the fetcher are limited to 3 × 10 MB.

In OpenCode itself, the web tools do not ask again (`allow` in the managed config), so that you do not confirm twice.
