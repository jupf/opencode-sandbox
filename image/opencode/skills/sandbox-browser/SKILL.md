---
name: sandbox-browser
description: Test web apps in a headless Chromium inside this sandbox with the Playwright MCP tools (browser_navigate, browser_snapshot, browser_click, ...), including dev servers you start on localhost, run the project's own Playwright end-to-end tests, and record videos of a workflow (e.g. for training). Load it before testing a bug fix or feature in the browser, when the user asks for a screenshot or a video, or when Playwright tests fail because a browser is missing.
---

# Testing in the browser and recording videos

The basics about the sandbox are in the skill `sandbox`. This skill is in English, but answer in the language the user writes in.

## Is the browser there?

Only the variant **`browser`** has the browser (Node.js, Chromium, Playwright MCP). You then have the tools `browser_*` of the MCP server `playwright`. If they are missing, another variant is running. Then tell the user to enter `variant=browser` in `.sandbox/config` (as a draft with the skill `sandbox-image`) or to start `OCBOX_VARIANT=browser ocbox` once. That applies from the next start on.

## What the browser can reach

- Chromium runs **in the sandbox**, headless, with a fresh profile for each session (no cookies, no logins from before).
- It reaches **localhost** directly: dev servers that you start in the sandbox (`npm run dev`, `vite`, `python -m http.server`, …).
- If the user has brought in a port of their computer (`ocbox forward <port>`, see the skill `sandbox`), `http://localhost:<port>` is the app that runs there, for example their dev version. It behaves as in their own browser, because the address is the same.
- Everything else goes through the proxy with the allowlist, as with `curl`. Pages outside the allowlist do not load (`ERR_TUNNEL_CONNECTION_FAILED` or 403). If the app includes external scripts, fonts or APIs, they are missing in the test until the user allows the hosts (`ocbox blocked`, `ocbox allow <host>`). The browser is not a way to do research on the web, `research_fetch` is there for that.
- The user does not see the browser and cannot reach your dev server from their computer. Show them results as a screenshot or a video.

## Checking a change in the browser

1. Start the dev server **in the background**, with its log in a file, otherwise it blocks the shell tool: `nohup npm run dev > /tmp/dev.log 2>&1 &`. Read the port from the log. Servers that listen only on `127.0.0.1` or `localhost` are fine.
2. `browser_navigate` to `http://localhost:<port>/…`.
3. `browser_snapshot` returns the page as an accessibility tree with references (`ref=e12`). Use them to click (`browser_click`), type (`browser_type`, `browser_fill_form`) and select. The snapshot is text and works with every model, screenshots help only models that understand images.
4. Check: text in the next snapshot, `browser_console_messages` for JavaScript errors, `browser_network_requests` for failed requests.
5. At the end, `browser_close` and stop the dev server (`kill %1` or by PID).

## Screenshots and videos

- Output without a name of your own goes to **`.playwright-mcp/`** in the project. Relative file names start at the project root. Suggest to the user to add `.playwright-mcp/` to the `.gitignore`.
- **Video of a workflow** (e.g. for training):
  1. `browser_start_video` with `filename: ".playwright-mcp/videos/<workflow>.webm"` and `size: {"width": 1280, "height": 720}`.
  2. Navigate to the start page, **then** `browser_video_show_actions` (needs an open page). The video then shows for every click what happens, with a mouse pointer.
  3. Before every section, `browser_video_chapter` with a short `title` and `description`, in the user's language. That shows a chapter card.
  4. Click through the workflow. Time to think passes between your steps, and the video shows it as a still image. So plan the steps beforehand and click them quickly one after the other.
  5. `browser_stop_video`. Tell the user the path of the WebM file.

## The project's own Playwright tests

- Chromium is in `PLAYWRIGHT_BROWSERS_PATH=/ms-playwright`. Downloads of browsers are turned off (`PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1`). You do not need `npx playwright install`, and it would fail at the proxy anyway.
- Every Playwright version needs its own Chromium build. The image has the build of its MCP server (`ls /ms-playwright`). If the project uses another version of `@playwright/test` and Playwright reports a missing browser, a project image with this version is needed: read the version from the lockfile and write a draft as described in the skill `sandbox-image` (section "Playwright version").
- Only Chromium is there. Projects that also test Firefox or WebKit run in the sandbox with `--project=chromium`.
