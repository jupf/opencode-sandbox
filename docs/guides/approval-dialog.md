# The approval dialog

The web tools ask with a dialog on your own screen, outside the terminal: at the top the kind of request and the project, below it the host and the full URL or the search term, at the bottom how many requests are still waiting.

- **Read, then click.**
    The URL itself (path, query) could carry data from the project out.
    "Allow" fetches the page, "Deny" tells the AI not to try it again.
- **A search, then its results.**
    If you approve a web search, you also approve reading the pages that this search returns.
    The search dialog says so ("Includes: …").
    For all other pages, it asks one by one.
    `OCBOX_FETCH_SEARCH_RESULTS=0` turns this off.
- **Several at once.**
    If several pages of the same project are waiting, the dialog shows them together ("Also waiting"), with a button "Allow all N".
    "Allow" applies only to the topmost URL.
- **New host?**
    Above the host it says whether the project has already read from there in this session ("new in this session"), with several pages also for each further one.
    Look more closely at a new host.
- **Mouse only.**
    The dialog appears while you type.
    So that an Enter meant for OpenCode does not deny a request, it takes no keyboard input.
    On Windows, this applies to Enter, Space, Esc and Alt+F4.
    On Linux, `ocbox` gives the keyboard focus back to the previous window, which needs `xdotool` and X11 mode (`OCBOX_DIALOG_POSITION` not set to 0).
    Without `xdotool` and in the simple message window on Windows, the keyboard still works.
    `OCBOX_DIALOG_KEYBOARD=1` turns the keyboard on deliberately, "Deny" is then the default button.
- **It waits.**
    A request does not expire.
    If you are away for a moment, the dialog is there when you come back.
- **In the foreground.**
    The dialog stays above the other windows (Linux: with `xdotool`).
    If a request has waited for 30 seconds, `ocbox` rings the bell once in the terminal the session runs in.
    Many terminals then mark the tab.
    `OCBOX_DIALOG_BELL=0` turns this off.
    `ocbox status` shows in which session requests are waiting.
- **No dialog?**
    `ocbox approvals` in a second terminal answers the requests there.
    `ocbox approvals test` shows a sample dialog, and `ocbox doctor` names the kind of dialog.

The details (search results, queue, redirects, logs) are under [Approval on the host](../security/web-approval.md).
