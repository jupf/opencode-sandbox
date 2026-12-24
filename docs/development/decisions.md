# Decisions

What is listed here is deliberately the way it is.
Every row names the decision, its technical reason and the place where it is implemented or described.
Whoever wants to change one of them changes this page first, in the same pull request, and gives the reason there.
A new decision of this kind gets a row here.

## Structure

| Decision | Reason | Where |
|---|---|---|
| `ocbox` and the LLM gateway use only the Go standard library | Both stand between the agent and the computer or the key. Every third-party module would be code in this place that has to be checked and kept current | `go.mod`, `llm/go.mod` |
| `ocbox` calls the `docker` CLI, not the API of the engine | Contexts, `DOCKER_HOST`, Docker Desktop and registry logins apply just as they do for the user, without a separate client | `internal/oc/docker.go` |
| Linux (also WSL2) and Windows with Docker Desktop, not macOS | The checks of the working folder, the mounts and the dialog are written and tested per platform. Without this work, the guarantees would not exist there | `internal/oc/platform_*.go` |
| Linux and Windows behave the same | Dialog, installation and commands are the same, differences are listed one by one in the documentation | [Windows](../security/windows.md) |
| On Windows, `ocbox` starts no PowerShell and no helper processes | Script hosts that another program starts attract the attention of virus scanners and EDR. Dialog, registry and PATH are handled in the process through system calls | `internal/oc/dialog_windows.go`, `taskdialog_windows.go`, `setup_windows.go` |
| On Windows, the sandbox home is in a Docker volume, on Linux in a folder | SQLite databases (OpenCode) get corrupted on bind mounts through the file sharing of Docker Desktop | `internal/oc/platform_windows.go`, `home.go` |
| No backward compatibility | The status is prototype. Old names, aliases and migration aids would be code and documentation without benefit | [Start page](../index.md) |

## Network

| Decision | Reason | Where |
|---|---|---|
| Every session has its own internal network | A session reaches no other session, and it does not reach the host over the network | [One network per session](../security/network.md#one-network-per-session), `internal/oc/network.go` |
| The built-in allowlist of the proxy is empty, also without package registries | What a session installs into the system is gone with the container and would have to be fetched again at every start. Tools and packages therefore belong in the project image (`.sandbox/Dockerfile`), which the host builds without the agent taking part. A registry on the allowlist is the exception, for tools that change often: someone allows it per project and sees it there, because it is also a way out. That is why `ocbox project init` names the registries only as comments | `proxy/allowlist.d/00-base.txt`, [Project images](../security/project-images.md), `internal/oc/registries.go` |
| An entry without a port applies only to 80 and 443 | A host name should not open every service on this host. Other ports are written out | `internal/oc/allowlist.go`, `proxy/squid.conf` |
| The proxy never connects to loopback, link-local and its own networks | A name on the allowlist must not be able to point to the host or the infrastructure | `blocked_dst` in `proxy/squid.conf` |
| Only the network with the way out can have IPv6, and `ocbox` asks for it only with Docker Desktop | Servers that the computer reaches only over IPv6 need it. The first IPv6 network of Docker turns on IPv6 forwarding, which can cost a Linux computer its own IPv6 route | [IPv6 for the way out](../security/network.md#ipv6-for-the-way-out), `internal/oc/netipv6.go` |
| The sandbox reaches the host only through `ocbox forward`, port by port | Only `ocbox` on the host writes the list, nothing in the project folder can add a port | [Host ports](../security/ports.md), `internal/oc/forward.go` |
| The LLM server is not on the allowlist | Past the gateway, the sandbox would have a way to the server without the gateway's checks | [LLM gateway](../security/llm-gateway.md), `internal/oc/llmhost.go` |

## Web tools

| Decision | Reason | Where |
|---|---|---|
| The approval happens in the fetcher and on the host, not in OpenCode | The MCP endpoint is reachable from the sandbox. A question in the client could be bypassed with `curl` | [Approval on the host](../security/web-approval.md), `fetch/approval.py` |
| The built-in tools `webfetch` and `websearch` of OpenCode are blocked | The fetcher is the only way to the web, otherwise there would be a second one without approval | `image/opencode/managed.jsonc` |
| The web tools connect only over IPv4 | An IPv6 address does not show whether it leads into the local network, and only public addresses are to be reached | [The fetcher's way out](../security/fetcher.md#the-fetchers-way-out), `fetch/egress.py` |
| Hosts on the allowlist need an approval in the fetcher, too | The fetcher fetches with other rules than the proxy. An exception would be a second standard | `fetch/server.py` |
| The key of the search provider is only in the fetcher, the key of the LLM server only in the gateway | With the key in the sandbox, the agent could call the API itself, with search providers also fetch any page | `splitEnvFiles` in `internal/oc/llmenv.go` |
| With several sessions, the dialog stays with one session for up to three questions, no round robin | Whoever answers stays in the context of one piece of research and does not decide blindly in alternation | `APPROVE_STREAK` in `fetch/approval.py` |
| Without further settings, the dialog can be operated only with the mouse | A key press that was meant for another window must not approve anything | `OCBOX_DIALOG_KEYBOARD`, `internal/oc/approvals.go` |
| A request waits instead of being denied after a short time | Like the questions in OpenCode. A denial after some time would train people to click quickly | [Approval on the host](../security/web-approval.md) |

## Build and distribution

| Decision | Reason | Where |
|---|---|---|
| What is fixed at build time is in `build.conf` and in the image, not in the settings | Whoever pulls images needs no LLM URL and no models. And the settings of a user cannot redirect the way to the server | [Build configuration](build.md) |
| The version of the images cannot be set, it depends on the binary | An image of another version would have a different managed config, different skills or a different contract with the gateway | `imageTag` in `internal/oc/settings.go` |
| A binary with a built-in registry takes no other | The images are the boundary of the sandbox. A variable in the environment must not replace them | `checkRegistry` in `internal/oc/settings.go` |
| `ocbox` records the IDs of its images instead of signing them | The ID is already the hash of the content. A key that `ocbox build` signs with would be on the same computer as the record: whoever can change the one can use the other. A signature is worth something only where another computer makes it, at a release (see [Ideas](ideas.md#signed-releases)) | [Images](../security/images.md), `internal/oc/images.go` |
| An unknown image is a question, not an error | `docker load` is a normal way to hand over images. Without a terminal, nobody can answer, and nothing starts | `confirmImages` in `internal/oc/images.go` |
| `ocbox build` takes its checkout only from the settings file or from where the program lies, not from the current folder or the environment | Both can come from a project. What is built enforces the allowlist and holds the key of the LLM server | [The repo checkout](build.md#the-repo-checkout), `checkout` in `internal/oc/build.go` |
| `ocbox build` is not in help, completion and skill without a repo checkout | It is for work on the repo. Whoever uses `ocbox` with ready-made images would take it for a step they need | `checkoutCommands` in `internal/oc/app.go` |
| Settings are parsed, never executed | A file that a shell reads would be a way to start code on the host | `ParseSettings` in `internal/oc/settings.go` |
| Everything from outside is pinned, updates come with a delay of three days and are merged by hand | A compromised release is mostly noticed in the first days. An automatic merge would bring it into the image unseen | [Dependencies and Dependabot](dependencies.md) |
| For an image of a registry other than Docker Hub, the three days count from the run of the workflow `update-pins` that first saw the digest | These registries name no date of publication. Dependabot proposes such an image at once, and a script gets no date from them either, so it keeps its own | [Images of other registries](dependencies.md#images-of-other-registries) |
| The fetcher installs only ready-made wheels from a lock file with hashes | No setup script of a package runs during the build, and a replaced package aborts the build | `fetch/Dockerfile`, `fetch/requirements.txt` |
| This repo itself publishes nothing, `ci/` contains only examples | Registry, download location and team settings differ per deployment and do not belong in a general repo | `ci/` |

## Project

| Decision | Reason | Where |
|---|---|---|
| The agent writes changes to `.sandbox/` only as a draft to `.sandbox/draft/` | From `.sandbox/`, the host builds an image and reads approvals. It is applied only after a look at the diff | `internal/oc/draft.go`, [Project images](../security/project-images.md) |
| No support for dev containers | Their features run as root with network access during the build, and an editor that attaches to the container passes through credentials and ports. Both undo guarantees | [What the protection does not cover](../security/git-and-editor.md#what-the-protection-does-not-cover) |
