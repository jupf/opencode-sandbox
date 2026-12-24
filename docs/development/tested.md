# What is tested

What has been checked with real containers, with unit tests or by hand, by topic.
Every item says at the beginning how.
What is missing is at the end under [Not tested yet](#not-tested-yet).

## Isolation and network

- Direct access and external DNS resolution from the sandbox are blocked.
    Through the proxy, only allowlist hosts can be reached.
- `curl https://example.com` in the shell tool results in `CONNECT tunnel failed, response 403`.
- Isolation with real containers, `scripts/test-isolation.sh`, runs in CI (job `isolation`): The script builds the proxy, the fetcher, the LLM gateway and the image `base`, runs `ocbox doctor` and starts real sessions with `ocbox shell -c`.
    From the session, there is no direct way out and no external DNS.
    The proxy lets an allowlist host through and denies other hosts, IP addresses and other ports.
    It ends a tunnel to the allowlist host with another name in the TLS handshake or without TLS.
    The session runs without capabilities, with `no-new-privileges` and a read-only root, sees only the project folder (`.sandbox/` in it read-only except for `draft/`) and the home of its project, not that of another, and neither the search key nor the LLM key: as the LLM key, it has the token of the gateway.
    The gateway answers only with this token, does not accept the real key, does not pass on other paths of the server, and the LLM server itself is not reachable from the session.
    What arrives at the server is the key from the `env` file, never the token.
    `.git`, `.git/hooks`, `.git/commondir` and a `core.hooksPath` folder cannot be renamed or written to, neither can `config`, `hooks` and the hooks folder in a repo in the subfolder, nor the hooks folder when started in a linked worktree; a commit from the sandbox still arrives, and git on the host works normally with the `commondir` of `ocbox`.
    An unfinished rebase with an `exec` line is reported at the end of the session.
    A session in a terminal that is closed leaves no container, also when the program in its foreground is stopped, and the next start in the folder runs its end checks and shows the rebase that it left.
    A session keeps the harmless part of the git configuration while another one is started with `OCBOX_GITCONFIG=full`, and that one gets all of it.
    With a `.git/hooks` as a symlink, `ocbox` does not start.
    A repo that comes into being in the session is reported at the end and at the next start.
    A second session does not reach the port of the first.
    An MCP call of the fetcher returns the page only after "y" in `ocbox approvals`, not after "n", and a private address is rejected without a question.
    Finally, OpenCode itself runs in a session (`opencode run`, without `--auto`), with `scripts/mock-llm.py` as the model, which calls `websearch`, `webfetch` for an allowlist host and `research_fetch`: `websearch` is not offered to the model and a call is denied, `webfetch` fails because of the policy of the managed config (without the policy line, the fetch went through, checked by hand), `research_fetch` asks on the host and returns the page after "y".
    An `opencode.json` in the repo names a different address for the LLM server here, a service in the sandbox: OpenCode reads the file, but still asks the gateway (without the address in the managed config, the request went to the service, checked by hand).
    For this, the mock runs on the computer itself, the gateway image of the test names it as the LLM server (`host.docker.internal`).
- One network per session (Docker 29, with placeholder containers for proxy and fetcher): A session reaches `ocbox-proxy` and `ocbox-fetch` by name, a second session neither by IP nor by name.
    A service on the host (`0.0.0.0`) is not reachable through the gateway address (with `inhibit_ipv4`, without it, it was).
    After a restart of the fetcher, it is attached to the running session networks again, `ProjectForIP` finds the project through the session networks.
    Unit tests: order of the approvals (stay with one session, switch after `APPROVE_STREAK`), limit of waiting requests per session, redirect check by origin, log without query values, home per project.
- IDs of the images (unit tests with a fake Docker, `internal/oc/images_test.go`): `ocbox build` and `ocbox pull` record them, and what starts is the ID.
    With a different or an unknown ID there is one question for all images, and without a "y" or without a terminal there is no container, no network and no restart.
    A gateway or proxy container from an unknown image is replaced, under a running session no new one starts.
    A project image that `ocbox` did not build is built again, and one whose base changed during the build is not used.
    `scripts/test-isolation.sh` gives the name of the LLM gateway to another image: the session does not start, and the running gateway stays.
    Checked by hand with Docker 29.10.1, with small placeholder images and with both image stores of Docker (containerd and the classic one): `docker compose build` with the name of the gateway, `docker tag` over the image of the session and over a project image, and a gateway container started by hand.
    In both stores, a container that was started by its ID names this ID as its image.
    Not tested: Docker Desktop.
- Address range of the networks (unit tests with a fake Docker, `internal/oc/netpool_test.go`): range from the image and from the settings, public ranges and ranges that are too small are rejected, the next free network also when another one gets in between, existing networks are recreated on a change, but not under a running session.
    Checked by hand with Docker 29.10.1: if `ocbox-egress` is in `172.18.0.0/16`, a container in it does not reach a server at `172.18.5.20` (`Host is unreachable`), with a range from the gateway image it does.
    Two simultaneous starts get different networks.
    `ocbox doctor` names the network that covers the address of the LLM server in this case, checked with `ocbox-egress` (`no route to host`) and the network of another project (`i/o timeout` after 30 seconds).
    Not tested: Docker Desktop.
- IPv6 for the way out (unit tests with a fake Docker, `internal/oc/netipv6_test.go`): `ocbox` asks for it only with Docker Desktop, creates `ocbox-egress` without it if Docker refuses, creates an existing one without it again, but not under a running session and not with somebody else's container in it, and `ocbox doctor` names the missing IPv6 as the cause.
    With real containers, `scripts/test-isolation.sh --ipv6` (CI job `isolation-ipv6`): all checks of the script also pass when `ocbox-egress` has IPv6, the session still has no IPv6 address, the proxy has the IPv6 network on its list of blocked targets, the fetcher gets no tunnel to an IPv6 address, and the gateway reaches an LLM server that has only an IPv6 address.
    Checked by hand with Docker 29.1.3 on Linux, where only the answer of `docker info` was replaced by that of Docker Desktop: the next `ocbox up` creates the network again with IPv6, the first one turns on IPv6 forwarding in the kernel, and `ocbox doctor` reaches a server that has only an IPv6 address and, while the network has only IPv4, names that as the cause.
    With Docker Desktop itself, only this was checked: with a network that was created by hand with IPv6, the gateway reaches a server that the computer reaches only over IPv6.
- Ports of the computer (`ocbox forward`): unit tests for the forwarding program (`llm/ports_test.go`: data in both directions, also after one side has finished sending, port in use, no service behind the port) and with a fake Docker for the calls of `ocbox`.
    Checked by hand with real containers (Docker 29 directly on the computer): a service that listens only on `127.0.0.1` arrives on `localhost` in a container on the internal session network, another port of the computer does not.
    A port that is in use in the sandbox is reported at the end, the next start clears away the remains of an aborted session.
    `scripts/test-isolation.sh` checks the same with a real session, and also that another project does not get the port.
    Not checked: the way through `host.docker.internal` with Docker Desktop.
    There, it is only reproduced that the outer helper container on Docker's default network reaches a service of the computer under this name.
- `ocbox doctor` (unit test with a fake Docker, the probe itself with Docker 29 by hand): The container runs with the hardening of a session.
    Without `inhibit_ipv4`, the connection of the sandbox arrives at the host, with the option it does not.
- `ocbox doctor`, name in the TLS handshake: unit tests with the log lines of a real Squid (passed through, ended, no reading along, entry not loaded).
    The request itself is made by `scripts/test-proxy.sh` against a real Squid: the tunnel to an allowed name that does not exist is ended with another name in the handshake, without a DNS query, and the log has the line that `ocbox doctor` reads.
    `scripts/test-isolation.sh` checks the line of `ocbox doctor` with real containers.

## Proxy and allowlist

- Proxy with a real Squid (with OpenSSL, on Debian/Ubuntu the package `squid-openssl`) and local DNS, `sudo scripts/test-proxy.sh`, also runs in CI, there with the Squid version of the Ubuntu runner, not with the one from the proxy's Alpine image: names of the global allowlist and of the project allowlist get through, others do not.
    A URL with an IP address is denied, even if its reverse DNS entry names an allowlist host (without `dstdomain -n`, it got through).
    IP, IP:port and project IP entries get through.
    A denied name (HTTP, `CONNECT`, on the port of an IP:port entry) triggers no DNS query, the query log of dnsmasq checks that (before, every denied name was in it).
    A denied `CONNECT` gets a 403 (also on another port of an allowed host), no "200" with a certificate of the proxy.
    Name in the TLS handshake, against a web server that answers to every name like a CDN and records which one it was asked for: TLS to names of the global allowlist and of the project allowlist, to a host:port entry and to an IP entry (with any name and without a name) gets through.
    A handshake without a name to a name on the list is ended and does not reach the web server (without `tls_named` in the rules, it got through).
    A `CONNECT` to an allowed host with another name in the handshake is ended, even if the name is allowed only on another port.
    The web server never sees the name, and it is not resolved.
    A tunnel without TLS is ended.
    Without the rule `ssl_bump terminate` or without the certificate on the port, these connections got through (checked by hand).
    Targets to which the proxy never connects: the web servers of the test run on addresses from `198.51.100.0/24`, which the script attaches to the loopback device.
    An allowed name (global, with a port, in the project) that points to a loopback address, a link-local address or into a network of the computer gets a 403 or an ended handshake, and so does such an address that is on the list itself, and a name with one good and one such address.
    The services there see no request (with the proxy files from before the change, all of them got through).
    The same with IPv6, where the kernel has it: a name that has only an IPv6 address gets through, a name that points to `::1`, to a metadata endpoint or into an IPv6 network of the computer does not.
    A DNS server that names the address of the web server the first time and a loopback address after that, each with a lifetime of 0, is asked once per name, and the requests go to the web server.
    Checked by hand with a cache time of 2 seconds: after that, Squid asks again and denies the changed answer.
    The computer itself: `host.docker.internal` and a name under an allowed `.containers.internal` get a 403 (also as `CONNECT`), although they are on the list and point to the good web server in the test, and trigger no DNS query.
    Another allowed name that points to the address behind `host.docker.internal`, and this address itself, do not get through.
    A new entry applies after loading while Squid is running.
    A configuration that Squid cannot read is not loaded, and the proxy continues to serve.
- Allowlist entries (unit tests): What consists of digits and dots and is not an IPv4 address is not an entry, and `reload-allowlist` leaves out such lines (reproduced with Squid 6.14: `10.0.0.0/99` in the list ends Squid when it reads the configuration).
    `ocbox allow` does not accept `localhost`, loopback, link-local, the containers of `ocbox` and the names of the computer in containers (`host.docker.internal`, `.docker.internal`), and it asks for a top-level domain, a network larger than /16 and a name without a dot; without a terminal, it does not enter them.
    From `.sandbox/allowlist.txt`, such entries never get into the question.
    Checked by hand with the Busybox of Alpine 3.25: in a container on two networks, the script reads both networks from the routes.
    Also by hand, in the same image: if `host.docker.internal` and `gateway.docker.internal` point to addresses in the container (reproduced with `--add-host`), both are in `blocked-dst.txt`, a second run does not ask again, and without the names nothing is added.
    Not checked: the query under Docker Desktop itself.
    `scripts/test-isolation.sh` checks with real containers that the proxy connects neither to another session nor to the computer (gateway of `ocbox-egress`) nor to the fetcher when their addresses or names are on the list of the project, and that it denies `host.docker.internal` itself when the line is in the list.

## Web tools and fetcher

- Approval on the host (Linux, Docker 29, without OpenCode): A direct MCP call with `curl` from the sandbox does not get through without an approval.
    Without a running `ocbox`, the request waits and is answered as soon as `ocbox approvals` starts.
    "n" and "y" are implemented correctly, an input typed beforehand approves nothing.
    Without an answer, `NO_ANSWER` comes after `APPROVE_TIMEOUT` (6 s in the test), and the zenity dialog (Xvfb) or the terminal question is closed.
    The dialog denies with Enter and approves with "Allow", the exit code of the session gets through.
    Unit tests for the fetcher check, among other things, that no DNS lookup happens before the approval and that the connection goes to the checked IP with the correct TLS host name.
- `research_search` (without a real search provider): The search appears in the dialog with search term and project, after "y" the call goes to the API (in the test against a local fake server, for all four providers with their key header, request format and response format according to the API documentation and with a capped number of results), after "n" not at all.
    Without a key or with an unknown provider, the fetcher does not register the tool at all (unit test through `list_tools`), a call would still only get as far as `UNAVAILABLE`.
    The env file is split so that the search key and the provider do not end up in the sandbox (unit test).
- The fetcher blocks `10.0.0.1`, `169.254.169.254` and `localhost`.
    Public pages come back as Markdown.
- Fewer web dialogs (unit tests in the fetcher and in `ocbox`): The results of an approved search need no question, other URLs, URLs with a query string and other sessions do.
    An "Allow all" answers exactly the fetches named in the dialog, an "Allow" only the first.
    Every named URL says whether its host is new in this session.
    If a new session gets the address of the previous one, it starts without free results and with "new in this session" (the hint was also checked with real containers under Docker 29, in CI with `scripts/test-isolation.sh`).
    Not tested: the third button in the Windows dialog.
- URLs in the fetcher (unit tests): A URL with characters outside printable ASCII or with other characters in the host name is rejected without a question.
    Search results and redirects arrive in the dialog in ASCII form, and exactly this form is fetched.
    A search term with invisible characters is rejected.
    The log of the fetcher encodes everything outside printable ASCII.
    `scripts/test-isolation.sh` sends a URL with a zero-width character to the real fetcher.
- The fetcher's way out (unit tests against `fetch/egress.py` and a local server): A tunnel to a private address, to the computer itself, to an IPv6 address or to a name is rejected, the fetcher reports that as `BLOCKED`.
    Of a name with IPv4 and IPv6 addresses, the container names only the IPv4 ones.
    The fetcher resolves names through the container, HTTP runs through the tunnel.
    Checked with real containers (Docker 29) by hand and in `scripts/test-isolation.sh`: from the fetcher container, there is no direct connection to a public address or to the host and no DNS, through `ocbox-fetch-egress` no tunnel to a metadata endpoint, the host, a private address or a name.
    The page of `example.com` arrives there through the tunnel.
- Parser in the fetcher (unit tests, run in CI without a container and as a user without privileges): After `isolate()`, sockets (IPv4, IPv6, Unix), the start of a program, a signal to the parent process, deleting, renaming and writing to a file fail.
    Checked by hand in the fetcher container (Docker 29, user 65534, without capabilities): an isolated process reaches neither the approval socket nor `/proc/1/environ` and `/proc/1/mem` of the fetcher.
    The parser process sees no environment variables, `/proc/<pid>/environ` of the fetcher is not readable for a process of the same user.
    A parser that crashes, hangs, writes endlessly or does not read its input is ended, the page comes back unparsed.
    `scripts/test-isolation.sh` checks with the real fetcher image that a page arrives as text.
- Responses that are meant to hold up the fetcher (unit tests against a local server): A page with 3 MB and the character set `punycode`, for which Python would need many minutes, comes back immediately as UTF-8, and so it does with other codecs that are not a character set of the web.
    A response that is compressed twice is rejected before it is unpacked.
- Memory of the fetcher (unit tests on the web server as the program starts it): A request over 16 KB gets a 413, the 65th connection of an address is closed, another address still gets through, and the same goes for the limit for all of them together.
    Measured by hand in a container with 512 MB (Docker 29.9.3): 512 half-sent requests from eight addresses needed 68 MB, 200 open sessions with a first request of 16 KB each 157 MB.

## Approval dialog

- Approval dialog without the keyboard (Linux, zenity 4.0.1 under Xvfb without a window manager, `ocbox approvals test`): Enter, space and Esc do not answer the dialog, not even when the mouse pointer is over it, a mouse click on "Allow" results in `allow`, on "Allow all 2" in `allow all`, on "Deny" in `deny`.
    After that, the keyboard has its previous focus again.
    With `OCBOX_DIALOG_KEYBOARD=1`, Enter denies.
    Not tested: WSLg, a desktop with a window manager and the Windows dialog (there, `ocbox.exe` itself discards clicks from the keyboard).
- Dialog in the foreground (Linux, zenity under Xvfb with openbox, `xdotool` 3.20160805): A window that places itself over the dialog is below it again after one second at most, the urgency hint is set, the buttons still react to the mouse.
    Not tested: WSLg.
- Approval diff, approval dialog and `ocbox log`/`ocbox fetchlog` (unit tests): Control characters, Unicode direction characters and characters without a visible width from files, paths, URLs and log lines appear as `\x1b`, `\u202e` or `\u200b`, nothing is deleted in the dialog.

## LLM gateway

- Check of the requests in the LLM gateway (unit tests in `llm/body_test.go`): Server-side tools, settings of single providers and addresses are rejected, also addresses in places where the APIs expect no block (an image by address in a document made of blocks, `file_id` and `file_data` with a URL, a block as an object instead of in a list, under another key of the message or of the request).
    What the model passed to a tool, a tool description and a JSON schema with a property `url` get through.
    The exception for tool calls does not apply at the top level.
    Also rejected are: the keys through which LiteLLM takes target and account from the client, also in `metadata` and `fallbacks` (names from the source code of LiteLLM 1.114.2), the same keys in other spellings, and models that search on their own.
    The fields from the lists of LiteLLM are rejected one by one, at the top level and, unless they are labels there, in `metadata` (`TestLiteLLMSettings` goes through `llm/litellm-fields.txt`).
    A `GET` with a body reaches the server without it, with a length in the header and sent in chunks.
    By hand with a real LiteLLM 1.115.0 with its default settings, in a network without a way out, and a recording mock as the model server behind it: sent to LiteLLM directly, a key in `extra_headers`, `headers` or `provider_specific_header` and AWS keys of the client reach the model server in place of those of the deployment, `aws_region_name` and `organization` pick another region and organization with the key of the deployment, `litellm_credential_name` brings the key of a stored credential to a deployment that has none, and `custom_llm_provider` makes LiteLLM call the address of another provider for a deployment without one of its own.
    Through the gateway, each of these requests gets a 403, and the mock sees none of them.
    The gateway image, read-only and without capabilities, has the list in it: in front of a recording mock it gives the same answers, and a `GET` with a body arrives without it.
    A JSON schema with properties named `base_url`, `host` or `api_key` and models with similar names get through.
    With `LLM_STRICT=1`, unknown keys and block types are rejected, and the answer names them.
    Trial run with a real OpenCode 2.5.0 by hand, without containers (repeated with 2.6.6 without variant, `body` entry and image: the same keys, everything got through): `opencode run` through the gateway with `LLM_STRICT=1` to a recording mock, with the OpenAI API and the Anthropic API, with a model variant (`chat_template_kwargs`), a `body` entry (`temperature`), an attached image and a tool call.
    All requests got through.
    OpenCode sends `model`, `messages`, `tools`, `stream`, `stream_options`, `max_completion_tokens` or `max_tokens`, `system` and `thinking`, and the image as a `data:` URL or as a Base64 source.
    Not checked: whether a certain server really fetches the rejected forms, and clients other than OpenCode.
- Limits of a session in the LLM gateway (unit tests in `llm/limits_test.go`): Fields of the session file, an unknown or unreadable field blocks the session, number of requests to the model (the model list does not count, neither does a rejected request), deadline (after it, no model list either, a running answer ends at the deadline), `server-tools=0` against `LLM_SERVER_TOOLS=1`, counters disappear with the file, a new gateway continues counting, a new session with the same name begins at 0, without a writable folder a session with a limit is blocked, several answers per request are rejected, mode `usage`.
    `ocbox status` with a fake Docker in `internal/oc/status_test.go`.
    By hand with a real OpenCode 2.6.6 without containers (`opencode run --auto --format json` through the gateway to a mock): with 402, the run ends immediately with exit 1 and `provider.quota`, with 403 with `provider.auth`, with 400 with `provider.invalid-request`.
    OpenCode repeats 429, 409, 503 and a refused connection for around 90 seconds.
    The gateway program in an image without a base, read-only and without capabilities: `docker exec … /ocbox-llm usage` returns the numbers.
    `scripts/test-isolation.sh` checks the limit, 402, the end of OpenCode, `ocbox status`, a request with `"n": 100` and the limit after `ocbox restart` with a real session.
- Memory of the LLM gateway (unit tests in `llm/buffer_test.go`): Limits per session and in total, the memory is free again after sending, a rejection and an abort, a used-up limit is answered before the body, number of connections.
    Measured by hand with the gateway program in a container with 512 MB (Docker 29.9.3): two sessions with 12 to 24 simultaneous requests of 15 to 31 MB each, also with almost 500,000 values, plus 448 open connections with half-sent headers of 60 KB.
    The container needed at most 390 MB and kept running.
    5000 connections from one address: 64 stay open, 16 MB.
    After `docker kill` and a start, the limit still applies.
    Not measured: Docker Desktop.

## Git and project folder

- Write access to `.git/hooks` and `.git/config` fails, `git commit` still works.
    `.git` and a Husky folder cannot be renamed in the sandbox ("Device or resource busy", Docker 29, UID 1000, `--cap-drop ALL`), writing in `.git` (index, objects) still works.
    A `.git/hooks` as a symlink keeps `ocbox` from starting.
- Git repos in the project (unit tests, the attacks themselves reproduced with Docker 29 and git 2.43): Repos in subfolders and submodules get the same mounts as the project's own `.git`.
    The hooks path is checked with a real git for repos in subfolders, submodules, linked worktrees and bare repos.
    `ocbox` reports a repo that comes into being during the session at the end and at the next start.
    `ProjectRoot` does not follow a `core.worktree` out of the start folder.
- Included git configuration (unit tests with a real git, the initial situation reproduced by hand with git 2.43: a `core.fsmonitor` from a file in the project folder included through `include.path` ran on `git status`): Included files in the folder get a read-only mount, also over several levels, with `includeIf`, from the user's git configuration and from the repo above a subfolder in which it was started.
    Files outside the folder stay untouched.
    A missing file, a symlink on the way and a missing git prevent the start.
    `scripts/test-isolation.sh` checks with a real session that the included file can be neither written to nor renamed.
- Files that are too large (unit tests with a real git): `ocbox` reads a file of the project only as a regular file and only up to its limit, also one of 64 MiB, and a FIFO does not block it.
    A `.git` file, a config and a `commondir` above 8 MiB prevent the start, and so does a config of 104 KiB that git lists as 39 MiB; a large file named `.git` that is no `.git` file does not.
    `.sandbox/config` and `.sandbox/allowlist.txt` as a symlink or above 256 KiB prevent the start, and no line of the file behind the symlink is shown.
    A folder named `config` in the build context still counts as no settings file.
    The user's own git configuration is still read through a symlink.
    A test reads the source and allows `os.ReadFile` only in the functions it names with the place of their files.
    Measured by hand (git 2.43, the git protection alone): a `.git` file with a hole of 1 GB took 2062 MB before and takes 28 MB now, a config of 552 KB that git lists as 2 GB took 6070 MB and takes 78 MB.
- Git configuration of a session (unit tests with a fake Docker, the initial situation reproduced with Docker 29: a start with `OCBOX_GITCONFIG=full` in one project put the whole configuration of the host into the running session of another): Every session mounts a file of its own.
    It holds what its start was given, is readable only for your own user and is gone after the session, also after one that was ended from outside.
    Files of sessions that are gone are removed at the next start.
- Editor folders (unit tests with a fake Docker): With `OCBOX_EDITOR_READONLY=1`, an existing `.idea/` gets a read-only mount, without the setting it does not.
    A missing folder is not created, one that came into being in the session is reported at the end, a symlink prevents the start.
    `scripts/test-isolation.sh` checks with a real session that `.vscode/` can be neither written to nor renamed.

## OpenCode and images

- OpenCode 2.5.0 talks through the proxy to an OpenAI-compatible mock server.
    The API key comes from the env file, the TUI starts.
- With `LLM_API=anthropic`, OpenCode 2.6.6 sends `POST <LLM_BASE_URL>/messages` to a mock of the Messages API with `x-api-key` from `OCBOX_LLM_API_KEY` and sets `cache_control` (`ephemeral`) on the system prompt, the last tool definition and the last message.
- OpenCode 2.6.6 with the managed config and a mock LLM: The skills `sandbox` and `sandbox-image` from `/etc/opencode/skills` are in the skill list that goes to the model, with their description.
    The text from `/etc/opencode/AGENTS.md` is in the system prompt (`"instructions"` of the managed config), `scripts/test-isolation.sh` checks that, too.
    With the user config from the template (question for folders outside the project) and without `--auto`, the model writes and reads a file under `/tmp/opencode` without a question, a file in another folder outside the project is still denied (without the rule in the managed config, both are).
- Under `full`, Node 24, npm, JDK 21, Maven (download through the proxy), .NET 10 (`dotnet new` and `build`), `psql` and `sqlcmd` run.
- Browser, `scripts/test-browser.sh`, runs in CI (job `images (browser)`): The script starts the image with the limits of a session and without a network, the MCP server runs with the call from the managed config.
    A page from a web server in the container loads, a click runs its script, a screenshot is in the project afterwards.
- Browser by hand (Playwright MCP 0.0.87 with Chromium 160 from the Playwright image 1.66.0, without a network, `--cap-drop ALL`, UID 1000, with the arguments from the managed config, controlled by an MCP client over stdio): A dev server on `127.0.0.1` loads, snapshot, click and evaluation work, an external request fails at the proxy (Chromium takes the proxy from `HTTPS_PROXY`, localhost goes directly).
    A video with a chapter card and a displayed click is created as WebM in 1280×720, screenshots end up in the project.
    A project image made from the template of `ocbox project init browser` with `PLAYWRIGHT_VERSION=1.60.0` puts Chromium 148 next to 160, the project's tests with `@playwright/test` 1.60.0 run with it.
    `link-browsers.sh` links if a revision is missing and warns.
- The image that reads a project Dockerfile (unit tests): the line `# syntax=…` is found after a byte order mark, a `#!` line and other directives, written with `//` or as the key of a JSON file, and not after a comment, an empty line, an unknown directive or a space in front.
    Checked by hand with Docker 29.10 and buildx 0.39: in exactly these cases the builder asks the registry for the image.
    The note with the image comes after the diff and before the question, without the advice when the image has a digest, and the diff marks `# syntax=`, `# escape=` and `# check=` like instructions.
- CI builds the variants `node`, `java`, `dotnet`, `full` and `browser` in every pull request (job `images`).
    Their Dockerfile stages call the tools once, `browser` also opens a page (see above).

## Start, commands and messages

- What applies to a session (unit tests with a fake Docker, `internal/oc/status_test.go`): Risky Docker options are recognized in long and short form, also combined (`-itv`), the value of another option is not.
    Checked by hand with Docker 29.9.3: `--log-driver none` leaves the terminal as it is and keeps the log empty (otherwise 52 MB with 20 MB of output), and `--memory-swap` in the amount of `--memory` takes away the swap.
    `LoadSettings` names only settings that come from the environment and differ from the file, and relocated folders.
    A folder counts as relocated when it is not where the user account has it without the environment: the variables behind the standard places (`XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `HOME`) are named like `OCBOX_CONFIG_DIR`, an empty `HOME` gives the folders of the account, and a relative folder is taken with its full path, so that a start in the folder that holds it is refused.
    Checked by hand with real containers (Docker 29 on Linux, with a settings file and an allowlist in a folder of the project): a start with `XDG_CONFIG_HOME` pointing there names the variable, a start with an empty `HOME` uses the folders of the account and names `HOME`, and a start with a relative `XDG_CONFIG_HOME` for a folder in the start folder is refused.
    Without the comparison with the account, all three take the settings and the allowlist of the project without a word.
    The confirmed warnings are recorded with the user account when the environment moves the data folder (unit tests).
    Checked by hand with real containers: a start with `XDG_DATA_HOME` pointing to a folder that already holds the record for its warnings waits for Enter, the next one does not, and a start in the data folder of the account is refused.
    The start prints the status line and warns about risky arguments, settings from the environment and root, but not about harmless arguments.
    An entry of a session without an end whose container is no longer running leads to the end checks once at the next start; a running one, one that ended cleanly, one from another folder and one without a folder do not.
    A signal that ends a session from outside (`internal/oc/run_test.go`, on Linux also with the real `SIGHUP` and `SIGTERM`) removes the container, once more while `docker` is still there, and also when `docker` ended before `ocbox` saw the signal.
    The end checks do not run then, the record stays without their note, and the next start catches up on them.
    Checked by hand with real containers (Docker 29 on Linux, in a pseudo-terminal): after `SIGTERM` the terminal is back in its normal mode, and a session without a terminal ends the same way.
    `ocbox down` names running sessions.
    `ocbox doctor` starts the helper container in the network of the host, gives its port and the additional arguments to the check container, rates a connection that arrived as an error and an image without the mode as `not tested (!)`.
    The line `requests to the model:` follows the build settings in the image of the gateway.
    The mode `probe` itself has a test in `llm/probe_test.go`.
    Checked by hand with real containers (Docker 29 directly on the computer, the gateway program in an image without a base): from an internal network whose bridge has an address on the host, the connection arrives at the helper container and is counted, from a network with `inhibit_ipv4` it does not.
    An image without the mode ends immediately, the message comes after 0.2 seconds, and nothing keeps listening.
    `scripts/test-isolation.sh` checks the status line, warnings and the lines of `ocbox doctor` with real sessions, also a start with a home folder that the environment moves.
    Not checked: the host check under Docker Desktop and the line about the dialog on a Wayland desktop (only the texts).
- Command line and flows (unit tests with a fake Docker): An unknown first word never starts a session, whether it is a typo, an OpenCode command or a path.
    `--help` after every command shows its help and does not call Docker.
    `ocbox blocked` shows only its own project, even if Docker later gave a subnet to another project, `ocbox allow` without a host offers only its hosts and allows nothing on Enter.
    The summary at the end of the session names denied hosts, denied web requests and a waiting draft and is silent otherwise.
    Proxy and fetcher are replaced when settings or images have changed, but not under a running session.
    `ocbox build` does not take the current folder, a relative path or an environment variable as the repo checkout, and without a checkout it is in no help, completion or advice.
    `ocbox setup` enters the key and does not ask without a terminal, `ocbox uninstall --all` deletes only after a "y", not under a running session and only what `ocbox` itself creates in its two folders (a test compares the list with the code), `ocbox uninstall` ends the proxy, the fetcher and the LLM gateway and deletes the copies of the keys.
    Not tested on a real desktop: terminal bell in the TUI, hidden input on Windows.
- Operation (unit tests with a fake Docker): A typo in a command starts no session, `ocbox blocked` names the `ocbox allow` lines, `ocbox pull` gets only existing variants and restarts proxy and fetcher only without a running session, the check for newer images asks at most once a day and never without a terminal, a release build names a newer release from the label of the proxy image (an image for one or several platforms, versions compared as numbers), other builds do not ask for it, a release build starts only the images of its version, another registry than the built-in one is an error, `ocbox update` (against a local HTTPS server) installs only a newer release with a matching checksum, rejects a wrong or missing checksum, a missing file, an address without https and a redirect to http, and names `TMPDIR` if the downloaded program is not allowed to start (`install.sh` checked by hand with a temp folder on `noexec`), project image and host request come in one question.
    The LLM check in `ocbox doctor` and the query of the registry (`docker buildx imagetools inspect`) are not tested against a real server or a real registry.
- Terminal after the session: The unit test checks only that the sequence goes to a terminal and neither clears the screen nor moves the cursor.
    Checked by hand, in a pseudo-terminal on Linux: an input that was left over during the session is gone after the reset.
    Against the terminal emulator xterm.js (without a window): after an alternate screen, text in the background color, hidden text, a scroll region of one line, the line drawing character set, an open OSC or DCS sequence and a control sequence that was begun, the next line of `ocbox` is readable on the normal screen, without the reset it is not.
    On an unchanged terminal, the sequence does not move the cursor.
    Not checked: other terminal emulators and the Windows console (only compiled there).
- Unit tests with a fake `docker` (the test binary plays the Docker CLI and logs every call, also runs on the Windows runner): `ocbox up` (network, proxy mounts, fetcher with its own env file), session networks including the cleanup, registration of the session with the proxy (if the proxy does not load the file, the session does not start, and the file is gone again), a complete session start (`docker run` arguments, exit code, cleanup), project images (build only after an approval, build context, final stage, old tags gone), `ocbox project apply` (diff, one question, hosts allowed, image approved, `build.log` also on errors, draft emptied, no reading, writing or deleting through symlinks in the draft, hint about files that are not shown completely), `allow`/`disallow`, `homes`, `build`/`pull` and the approval bridge.
    The step in `image/Dockerfile` that fills the managed config runs in the test with the values from `build.conf`.
    The fetcher runs in tests against a local HTTP server: redirects (same origin without, another host with a new approval, private targets blocked), size limit and redirect limit, content types.
- End-to-end tests of the wrapper: `setup`, `build` (finds the repo also from outside), `doctor`, `allow`/`disallow`/`blocked`, `run`, blocks, git protection, rejection of `$HOME`, TUI.
    In addition, there are unit tests (`make test`) and the installer.
    The one-liner `curl … | bash` ran against a replica of a download location (HTTP server) plus a local registry with an empty home: download, checksum, `setup`, `pull`, second run as an update, after that `ocbox doctor` with the registry images.
    From a checkout, the installer builds the binary with Docker.

## Windows

- Windows 11 with Docker Desktop (by hand, with OpenCode in the TUI): `ocbox setup` by double-click and from the repo build, context menu, projects under `C:\` and in a WSL distribution, home volumes with two simultaneous sessions in the same folder (no corrupted database), approval dialog as a task dialog (Allow, Deny, Close, cancellation by the agent closes it), its position and bringing it back from a missing monitor.

- Paths for a project in a WSL distribution (unit tests): the project folder, the home, the config, the env files with the token of the session, the git config and the git mounts reach docker in the distribution as Linux paths.
    A test reads the source and wants each of them named before they are rewritten.

- Many repos in one folder (real Docker 29 on Linux, with the length limit of Windows set by hand): with 99 repos, three helper containers carry the 595 protection mounts.
    A container with these mounts can neither write to `config`, `hooks`, `commondir` and `config.worktree` of a repo nor rename its `.git` or the folder above, everything else stays writable, and the helpers are gone while the session still runs, without a change to the protection.
    Unit tests with a fake `docker` check a complete start, the cleanup and the message for a call that is still too long.

## Not tested yet

- A closed terminal window with `ocbox.exe`: that the session container is gone and that the next start catches up on the end checks (on Windows only the unit tests run).
- A relocated folder with `ocbox.exe`: that a start names `APPDATA`, `LOCALAPPDATA` or `USERPROFILE` when one of them is set to another folder, and none of them on a computer where the folders are redirected to a network share (the unit tests ask the Windows of the CI runner).
- Many repos in one folder with `ocbox.exe` and Docker Desktop (helper containers for the mounts), also with a project in a WSL distribution.
- A session with `ocbox.exe` for a project in a WSL distribution: that docker there finds the token file of the session (on Windows only the unit tests run).
- The protection against other spellings for `ocbox` in WSL under `/mnt/c` (with `ocbox.exe` and a project in an `ocbox casedir` folder it is checked on Windows 11, also for a repo in a subfolder).
- The browser with OpenCode and a real model.
- `install.cmd` (download and build) on Windows.
- The Linux version in WSL with OpenCode in the TUI (approval, queue, session networks, home per project; zenity through WSLg only tried with 125 % scaling).
- A real web search (with none of the four providers).
- A real company CA with TLS inspection.
- A real LLM server.
- The CI examples in real pipelines (only linted).
- macOS.
