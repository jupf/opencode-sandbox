# Configuration

Everything is under `~/.config/opencode-sandbox/` (Windows: `%APPDATA%\opencode-sandbox\`).
`ocbox setup` (the installer calls it, too) creates missing files from templates and overwrites nothing.
For a fresh file, rename the old one and run `ocbox setup` again.

- `env`: `OCBOX_LLM_API_KEY`, the API key of the LLM server.
    It ends up only in the LLM gateway, not in the sandbox, see [LLM gateway](../security/llm-gateway.md).
    Optionally also the web search for `research_search`: `OCBOX_SEARCH_PROVIDER` (`tavily`, `brave`, `exa` or `kagi`) and `OCBOX_SEARCH_API_KEY`, the API key of this provider.
    Both are empty in the template, `ocbox setup` asks for them.
    Both end up only in the fetcher container, not in the sandbox.
    If one of them is missing (or the provider is unknown), the fetcher does not offer `research_search` at all, and the tool is then not in the agent's context.
    `ocbox doctor` shows whether the search is on.
    A change takes effect at the next start of `ocbox`, see [When settings take effect](#when-settings-take-effect).
- `settings` (format `KEY=value`, environment variables `OCBOX_*` take precedence, except for `OCBOX_REPO`).
    The keys:
    - `OCBOX_DEFAULT_VARIANT`: image variant, see [Image variants](../guides/variants.md)
    - `OCBOX_MEMORY`, `OCBOX_CPUS`, `OCBOX_PIDS`: resources of the sandbox.
        It gets no swap on top of `OCBOX_MEMORY`.
        `OCBOX_PIDS` is the maximum number of processes and threads (default `4096`)
    - `OCBOX_TMP_SIZE`: size of `/tmp` and of `/var/tmp` in the sandbox (default `4g` for each folder).
        Both are kept in memory and count towards `OCBOX_MEMORY`
    - `OCBOX_NETWORK_POOL`: address range of the Docker networks of `ocbox`, for example `10.213.0.0/16`, instead of the range from the images.
        `docker` leaves the choice to Docker.
        See [Address range of the networks](../security/network.md#address-range-of-the-networks)
    - `OCBOX_DOCKER_ARGS`: additional `docker run` arguments, for example environment variables (`-e FOO=bar`).
        Put values with spaces in quotes: `OCBOX_DOCKER_ARGS='-e "FOO=a b"'`.
        The arguments are in the status line at every start.
        If they take a part of the sandbox away (`--privileged`, `--cap-add`, `-v`, `--network`, `--security-opt` and similar), `ocbox` warns at the start, and `ocbox doctor` checks with them
    - `OCBOX_GITCONFIG`: what the sandbox gets of the host's git configuration.
        `safe` (default) is name, email, line endings (`core.autocrlf`) and other harmless settings, `full` the whole system and user configuration, `none` nothing.
        The reason is under [Known limits](../security/limits.md#secrets-in-the-sandbox)
    - `OCBOX_GIT_SCAN=0`: protect only the project's own `.git` and do not look for further and new repos in the folder (for example with very large folders on slow drives)
    - `OCBOX_EDITOR_READONLY=1`: `.vscode/` and `.idea/` in the project folder are read-only in the sandbox, see [Editor settings](../security/git-and-editor.md#editor-settings)
    - `OCBOX_CASE_SENSITIVE=0`: on Windows drives, do not make (empty) folders case-sensitive at the start, see [Projects under `C:\`](../getting-started/windows.md#projects-under-c)
    - `OCBOX_DIALOG_POSITION=0`: do not open the dialog at its last position (Linux: not through X11)
    - `OCBOX_DIALOG_BELL=0`: no terminal bell when a web request has waited 30 seconds for an answer
    - `OCBOX_DIALOG_KEYBOARD=1`: the dialog can also be answered with the keyboard, "Deny" is the default button.
        Without the setting it works only with the mouse, see [The approval dialog](../guides/approval-dialog.md)
    - `OCBOX_FETCH_SEARCH_RESULTS=0`: ask one by one for the results of an approved search, too, see [The approval dialog](../guides/approval-dialog.md)
    - `OCBOX_UPDATE_CHECK=0`: do not ask for newer images at the start, see [Updating images](../guides/updating-images.md)
    - `OCBOX_FETCH=0`: turn the web tools off (no fetcher, no dialog)
    - `OCBOX_REGISTRY`: empty for images built locally.
        Apart from that, an `ocbox` with a built-in registry accepts only this one, any other is an error.
        See [Image tags and registry](../development/wrapper.md#image-tags-and-registry)
    - `OCBOX_REPO`: the repo checkout from which `ocbox build` builds the images.
        `ocbox setup` enters it when it runs from a checkout.
        Only the file sets it, an environment variable of this name has no effect, see [The repo checkout](../development/build.md#the-repo-checkout)
- `opencode.jsonc`: only personal or team settings (agents, commands, permissions).
    Provider and models are fixed in the image, see [Managed config](../security/managed-config.md).

## Only in the environment

These variables have no effect in `settings`:

- `OCBOX_VARIANT`: image variant for a single start, see [Image variants](../guides/variants.md)
- `OCBOX_CONFIG_DIR` and `OCBOX_DATA_DIR`: another config or data folder.
    Without them, the folders are at their standard places, which follow `XDG_CONFIG_HOME` and `XDG_DATA_HOME` on Linux.
    The start names a variable that puts a folder elsewhere, see [What applies to a session](../security/session.md#what-applies-to-a-session)

## Models

The LLM URL and the models are part of the image (managed config), not of the settings.
Images from the team registry bring them along.
If you build yourself, enter the URL in `build.conf` and the models in `image/opencode/models.jsonc` in the repo, see [Build configuration](../development/build.md).
In a running OpenCode you switch the model with `/models`.
If the context of a model is not enough, a second entry with a larger limit helps, see [More context when needed](../development/build.md#more-context-when-needed).

## Checking with `ocbox doctor`

`ocbox doctor` shows whether everything is right: the isolation, whether the proxy checks the name in the TLS handshake, whether the LLM server is reachable through the LLM gateway and accepts the key, whether `OCBOX_LLM_API_KEY` is set, whether the registry has newer images and how web requests are approved.
It ends with an error only if the isolation does not hold.
It marks problems with the LLM server with `(!)` and says what to do, for example check the key in `env`.

## When settings take effect

- `ocbox` reads `settings` and `opencode.jsonc` at every start of a session.
- The keys in `env` (LLM server, web search), `OCBOX_FETCH_SEARCH_RESULTS` and new images concern the proxy, the fetcher and the LLM gateway, which run across sessions.
    At the start, `ocbox` notices that they run with an older state and restarts them itself if no session is running.
- `ocbox forward` and `ocbox unforward` take effect from the next session of the project on.
- If a session is running, the proxy, the fetcher and the LLM gateway keep running as they are, because a restart would break off the session's downloads and waiting web requests.
    `ocbox` says so in one line.
    Then run `ocbox restart` after the sessions, or just wait: the next start without a running session takes care of it.
