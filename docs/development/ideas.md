# Ideas and next steps

Not implemented yet.
What is not possible today is described under [Known limits](../security/limits.md).

## Image digests in the release

`ocbox` records the ID of an image when it pulls it, and notices every later change (see [Images](../security/images.md)).
What comes with the first pull it cannot judge: whoever can write to the registry can put another image behind the tag of a release.

- **Idea:** CI pushes the images first and then writes their digests into the binary.
    The examples for GitHub and GitLab already have this order, the one for Jenkins builds the binary before the push.
    `ocbox pull` gets `<name>@sha256:…` instead of the tag, and a start without a pull compares with the digest, too.
    The registry then only delivers and does not decide what runs.
- **Price:** The images of a release cannot be rebuilt under the same version, for example for a new base image.
    That becomes a release of its own.
- The digests belong to a release build with a built-in registry.
    Every other build stays with the recorded IDs.
- **Effort:** the three examples in `ci/`, a build variable, `ocbox pull` and the daily check for newer images.

## Signed releases

`ocbox update` and the installers get the program and the SHA256 checksum from the same download location.
The checksum detects a corrupted download, not a tampered one.

- **Idea:** Sign `SHA256SUMS` (minisign or cosign), the public key is in the binary.
    `ocbox update` checks the signature before replacing, and so do the installers.
- With the [image digests in the release](#image-digests-in-the-release), this one signature also covers the images: the signed binary names them.
    A separate signature for every image is then not needed.
- The key belongs to CI, not to a developer's computer.

## Whole repo from a subfolder

If you start `ocbox` in `repo/src`, only this folder is mounted, without `.git`.
Whoever works in the subfolder on purpose and still needs git has to change to the git root.

- **Idea:** `ocbox --root` mounts the git root and sets the working directory in the sandbox to the subfolder.
- That mounts more than the current folder and so changes a principle.
    Therefore only as an explicit option, never by itself.

## Hiding files from the AI

The AI reads everything in the mounted folder, also `.env` files.

- **Idea:** A line `hide=.env,secrets/` in `.sandbox/config`.
    The named files are empty in the sandbox, and so are the folders.
- An automatic detection of secrets is deliberately not planned: by file names you find only a part (not `appsettings.Development.json`, nothing in the code or in the git history) and report a lot that is harmless (`.env` with `PORT=3000`, `.env.example`).
    A message that does not appear then reads like an all-clear.
- To be clarified: tests and dev servers in the sandbox often need the hidden files, and the git history contains whatever was once checked in.

## Publishing ports to the host

A dev server in the sandbox is not reachable from the host (see [Known limits](../security/limits.md#publishing-ports-to-the-host)).

- **Idea:** `ocbox port <port>` starts a small forwarding container (for example `socat`) for the running session, which is attached to the session network and to a normal network and publishes the port only on `127.0.0.1` of the host.
    It ends with the session.
- Important: only in the direction host → sandbox, and only explicitly approved ports, otherwise this would be a way out of the internal network.

## Docker stack of the project (`ocbox stack`)

If the app itself starts through Docker (for example `compose.yaml` with database, backend, frontend), the agent cannot start it in the sandbox: there is no Docker socket there.
Passing the socket in would in effect be root on the host and would defeat the isolation.

- **Idea:** `ocbox stack up` starts the project's Compose file **on the host**, with an override file that `ocbox` creates.
    All services are attached to the network of the session.
    The agent reaches them by service name (`http://web:3000`) with `curl`, the browser (variant `browser`) and the project's tests.
    The stack ends with the session.
- **No free internet for the services:** The code in them comes from the agent.
    That is why the services are attached only to internal networks and go through the proxy with its allowlist, like the sandbox.
    Pulling and building images happens on the host beforehand, as with the project image.
- **Rules for the Compose file**, enforced in the override file or by rejecting it:
    - no `ports` (the sandbox reaches the services anyway, the host does not need them),
    - no `privileged`, `cap_add`, `devices`, `network_mode: host`, `pid`/`ipc: host`, no Docker socket,
    - bind mounts only within the project folder, `.git` and `.sandbox` only read-only,
    - memory and CPU limit as for the session.
- **Approval:** Before the first start and after every change to the Compose file or Dockerfiles, `ocbox` shows the diff and asks once, as with the project image.
- **Control by the agent:** After a code change, the agent must be able to restart the stack.
    For this there are tools that run on the host through the bridge, like the web tools: `stack_restart [service]` and `stack_logs [service]` without a question, `stack_rebuild` only with an approval on the host if the Compose file or Dockerfiles have changed.
- **Not planned:** Docker in the sandbox itself (for example Testcontainers).
    That would need Docker-in-Docker with privileges or Sysbox on the host.
- **Until then:** What runs without Docker (`npm run dev`, `python -m …`), the agent starts directly in the sandbox and tests it there.
- **Effort:** Read and check the Compose file (`docker compose config`), create the override, start and clean up per session, bridge tools in the fetcher, approval, skill, tests with the fake `docker`.

## Windows: signature and a nicer context menu

- **Code signature:** Sign `ocbox-windows-*.exe` in CI with the company certificate (`signtool` or `osslsigncode`).
    That removes the SmartScreen warning on download and lowers the risk that AV/EDR or AppLocker/WDAC block the unknown program.
- **Icon and version info** in the binary (a `.syso` resource), so that the context menu and the taskbar show an `ocbox` icon.
- **Windows 11 short menu:** At the very top of the new context menu, only entries of apps with a package identity appear (signed MSIX with `IExplorerCommand`).
    Makes sense only once it is signed anyway.

## Rendered pages (`research_render`)

`research_fetch` gets only the HTML.
Pages that build their content only with JavaScript therefore come back empty or almost empty.

- **Idea:** a separate tool, `research_render`, that loads a URL in a headless Chromium (Playwright), waits for the rendering and returns the text of the finished page.
    Optionally a screenshot is added, but it helps only with models that understand images.
- **Not in the sandbox image:** The sandbox reaches only the proxy allowlist.
    So a browser there would see only these pages, and free network access for the sandbox would open `curl`, too.
- **No ready-made browser tools** (Playwright MCP, Puppeteer MCP, Browserless) for this way: they can click, type and submit forms.
    A submitted form is a POST, with it the agent could send data away.
    The variant `browser` has Playwright MCP only because its Chromium stays in the sandbox network and reaches no more than `curl`.
- **Structure:** The tool is in the fetcher, asks on the host before loading, like `research_fetch`, and then calls a separate renderer container.
    All traffic of that container goes through a small filter proxy with the same IP check as the fetcher.
- **Security:**
    - Approval before loading.
        If the page itself navigates to another host, there is another question or it is aborted.
    - What the page loads afterwards (scripts, CDN, APIs) is determined by the page, not by the agent.
        Data of the agent is only in the approved URL, so there is no single approval per subrequest.
        Still, only GET is allowed.
    - No private IPs and no metadata endpoints, also not from the JavaScript of the page.
        The check is in the filter proxy, not only in Playwright routes.
    - Chromium is a large attack surface.
        That is why the renderer runs in its own throwaway container without secrets (not in the fetcher with the search key), without a Docker socket, as non-root, with a memory and time limit.
    - A fresh profile per call: no cookies, no logins, no downloads, no extensions, no `file:`, `chrome:` or `data:`.
    - Prompt injection remains, as with every fetch, also in screenshots.
- **Image:** Chromium brings about 400 MB.
    That is why the renderer gets its own optional image.
- **Effort:** Renderer container with Playwright, filter proxy, tool and approval in the fetcher, connection to `ocbox` (start, `ocbox doctor`), tests.

## A separate clone for the agent

- **Problem:** The protection of git on the host is a list of single files (`config`, `hooks`, `commondir`, `config.worktree`, hooks path, see [What the host runs later](../security/git-and-editor.md)).
    If another way is found by which git runs something from the git directory, it is open until `ocbox` knows it.
- **Idea:** The agent works on its own clone in the sandbox home.
    The host never uses this git directory as a repo, but gets the commits with `git fetch` (for example `ocbox fetch`).
    So the block list becomes an allow list: only objects and refs come from the agent, no configuration.
- **Price:** The working folder on the host shows the agent's changes only after they were fetched, the editor and the sandbox no longer see the same files.

## Windows: a separate WSL distribution with gVisor

- **Starting point:** On Windows, the containers run in the Linux VM of Docker Desktop (WSL2, Hyper-V).
    So there is already a VM boundary between the container and the Windows kernel.
    Within the VM, however, all containers and all WSL distributions share one Linux kernel.
    Whoever breaks out to there reaches the other distributions and, through `/mnt/c`, the files of the Windows user.
- **Idea:** `ocbox setup` creates a separate WSL distribution (`wsl --import`, without admin rights), in which a Docker Engine with gVisor (`runsc`) as the runtime runs.
    The sandbox container starts with `--runtime runsc` and then talks to the gVisor kernel in user space instead of directly to the shared Linux kernel.
    Proxy, fetcher and LLM gateway run with the normal runtime.
    `ocbox.exe` calls Docker through `wsl.exe -d <distro> --exec docker`, as with projects in WSL folders.
- **Price:**
    - a second Docker Engine with its own images, which has to be kept current along with the distribution and gVisor,
    - projects under `C:\` only through `/mnt/c`, plus the slower file access of gVisor,
    - projects in other WSL distributions are not directly reachable from the separate distribution,
    - company policies can forbid additional distributions.
- **To be clarified:** whether OpenCode, Playwright and the file access work under gVisor in WSL2.
    Before any conversion, an attempt by hand.
- **Assessment:** Postponed.
    The gain is small as long as the VM boundary of Docker Desktop is enough as the second layer.
