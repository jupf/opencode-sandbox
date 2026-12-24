# Development

For everyone who works on the repo, builds their own images or sets up the distribution in a team.

If you change code or documentation, start with [AGENTS.md](https://github.com/jupf/opencode-sandbox/blob/main/AGENTS.md): commands for checking, checklists for new commands, settings and messages, rules for texts.
What the parts agree on with each other is in [Interfaces](interfaces.md), what is deliberately the way it is in [Decisions](decisions.md).

## Repo checkout

```bash
git clone <repo> ~/opencode-sandbox && ~/opencode-sandbox/install.sh
```

From a checkout, `install.sh` builds the binary itself, with a local Go or in a `golang` container, and calls `bin/ocbox setup`.
That enters `OCBOX_REPO` into the settings, so that `ocbox build` finds the checkout.
After that:

- copy `build.conf.example` to `build.conf` (git-ignored) and enter `LLM_BASE_URL` (for example `https://llm.example.internal/v1`), for an endpoint with the Anthropic API also `LLM_API=anthropic`, and copy `image/opencode/models.example.jsonc` to `models.jsonc` and adjust the models, see [Build configuration](build.md)
- `env` and `opencode.jsonc` as described under [Configuration](../reference/configuration.md)

```bash
ocbox build full
```

Company CA (needed only with TLS inspection by a firewall/proxy or with internal certificates): put the root CA as `*.crt` into `image/certs/` **before** you build.
`ocbox build` also copies it to `fetch/certs/`.

The `modelID` in `models.jsonc` must match what the server delivers under `/v1/models`.

Then start it in your project:

```bash
cd ~/projects/my-project && ocbox
```

## Repo structure

```
AGENTS.md                    entry point for work on the repo (AI agents and humans): commands for checking, checklists, rules; CLAUDE.md points to it
cmd/ocbox/                   wrapper (main)
internal/oc/                 wrapper logic + tests (platform_*.go = platform part, *_windows.go = Windows)
Makefile                     build / test / lint / dist (build, test and dist also with docker-*)
install.sh                   installer (curl | bash from the download location, or build from the checkout)
install.cmd                  installer for Windows (download from the download location, or build from the checkout)
image/                       sandbox image (variants as build targets)
  opencode/managed.jsonc     managed config → /etc/opencode/opencode.jsonc
  opencode/AGENTS.md         instructions for the AI in every session (network errors, language of the answers) → /etc/opencode/AGENTS.md
  opencode/skills/           skills for the AI (sandbox, sandbox-image, sandbox-browser) → /etc/opencode/skills
  browser/                   Playwright MCP (package.json + lock file) and link-browsers.sh for the variant browser
  java/                      JDK truststore + proxy, Maven settings.xml
  certs/                     company CA (*.crt, git-ignored)
proxy/                       Squid + allowlist
fetch/                       research MCP server (Python), separate container
  server.py                  the tools fetch and search, what was already approved for a session, the MCP server
  approval.py                approval on the host: queues per session, bridge, state
  web.py                     which URLs are permitted, resolving and pinning the address, limits for size and character set
  extract.py                 starts extract_worker.py per page (HTML parser as a separate process)
  providers.py               search providers: endpoint, request, results
  base.py                    log and rejections (Blocked, Denied, NoAnswer)
  approve_bridge.py          bridge for the approval on the host (docker exec)
  egress.py                  the fetcher's way out, separate container
  test_server.py             unit tests
llm/                         LLM gateway (separate Go module): inserts the key of the LLM server; in `ports` mode the forwarding of ports of the computer (`ports.go`), in `probe` mode the listener for the host check of `ocbox doctor` (`probe.go`), in `usage` mode the number of requests per session for `ocbox status` (`limits.go`); limits for memory and connections (`buffer.go`); unit tests
config/                      templates for ~/.config/opencode-sandbox/ and .sandbox/ (ocbox project init), embedded in the binary
ci/github-actions.example.yml  tests, images → ghcr.io, ocbox + installers → GitHub Release
ci/gitlab-ci.example.yml     tests, images → registry, ocbox + installers → download location (GitLab CI)
ci/Jenkinsfile.example       the same as a Jenkins pipeline (with a smoke test)
docs/                        this documentation, zensical.toml builds the website from it (docs/slides: overview slides, not on the website)
tools/docs/                  lock file of Zensical
tools/Dockerfile             pinned tool images (golang, gitleaks, ruff, docker), only for the updates, never built
ruff.toml                    rules for ruff (Python files in fetch/ and scripts/)
.github/dependabot.yml       updates of the pinned images of Docker Hub, actions and packages
.github/workflows/docs.yml   builds the website and publishes it on GitHub Pages
.github/workflows/update-pins.yml  a weekly pull request for the images of other registries, OpenCode, sqlcmd (with hashes), the Go version and the pins in ci/ (scripts/update-pins.sh)
LICENSE                      MIT
SECURITY.md                  report vulnerabilities privately
```
