# Image variants

`base`, `node`, `java` (JDK 21, Maven, Gradle through the wrapper), `dotnet` (.NET 10), `full` (Node, Java and .NET) and `browser` (Node with Chromium and Playwright MCP, see [Browser variant](#browser-variant)).
Every variant also contains Python, `psql` and `sqlcmd`.

**Python** is in all variants: Python 3.13 from Debian, `python`/`python3`, `pip`, `venv`, [`uv`](https://docs.astral.sh/uv/), plus `build-essential` and `python3-dev` for native packages.
Like all package registries, PyPI is not allowed by default, see [Allowing hosts](allowlist.md).

- Projects best use a venv or `uv` (`uv venv`, `uv pip install`, `uv run`).
- A plain `pip install x` does not fail because of PEP 668 but installs to `~/.local` in the persistent home of the project (`PIP_BREAK_SYSTEM_PACKAGES=1`).
    The system Python stays unchanged, the root file system is read-only anyway.
- `uv` does not download its own Python interpreters (`UV_PYTHON_DOWNLOADS=never`), because GitHub would have to be on the allowlist for that.
    Other Python versions therefore need a [custom image](project-image.md).

This is how `ocbox` chooses the variant:

- **Default**: `OCBOX_DEFAULT_VARIANT` in `settings`
- **Per project**: the file `.sandbox/config` with the line `variant=java` (`ocbox project init java` creates it)
- **Once**: `ocbox --variant node` or the environment variable `OCBOX_VARIANT=node`.
    Both take precedence over the variant of the project.
    In `settings`, `OCBOX_VARIANT` therefore has no effect: `ocbox` skips the line with a hint to `OCBOX_DEFAULT_VARIANT`.

Publishing ports to the host (`-p`) does not work: the network of the session is internal, and Docker publishes no ports there.
So start a dev server on the host, see [Known limits](../security/limits.md#publishing-ports-to-the-host).

## Browser variant

With `browser`, the AI tests web apps itself in a headless Chromium, including dev servers that it starts on localhost in the sandbox.
For this it gets the tools of the [Playwright MCP](https://playwright.dev/mcp/introduction) (`browser_navigate`, `browser_snapshot`, `browser_click`, `browser_type`, screenshots, console, network).
The skill `sandbox-browser` explains the procedure to it.

- **Snapshots instead of images:** The AI reads the page as an accessibility tree (text).
    This works with every model, screenshots help only models that understand images.
- **Network:** Chromium runs in the sandbox and has the same network as `curl`: localhost directly, everything else only through the allowlist.
    If the app includes external scripts, fonts or APIs, `ocbox blocked` shows the missing hosts.
- **Videos:** The AI can record workflows as WebM, with chapter cards and visible clicks, for example for training.
    Just ask it to ("record the order process as a video").
    Screenshots and videos go to `.playwright-mcp/` in the project, which belongs in the `.gitignore`.
- **The project's own Playwright tests** run with the Chromium of the image if their Playwright version fits the one of the image.
    For another version, `ocbox project init browser` creates a project Dockerfile with a commented-out block: set `PLAYWRIGHT_VERSION` (the version of `@playwright/test` from the lockfile) and uncomment the lines.
    Then the Chromium of this version is added from the official Playwright image, and the one of the image stays for the browser tools.
    The AI can also write this as a draft.
- Only Chromium, no Firefox or WebKit.
    The image is about 500 MB larger than `node`.
