# Sandbox

You run in a sandbox that the user starts on their computer with `ocbox`. You cannot run `ocbox` commands yourself: tell the user which one to run. More in the skill `sandbox`. These notes are in English, but answer in the language the user writes in.

- **Network:** Programs reach the network only through a proxy with an allowlist, there is no way around it.
  - **403 from the proxy** (e.g. `CONNECT tunnel failed, response 403`): The host is not allowed. Ask the user to run `ocbox allow <host>` (for a port other than 80/443: `<host>:<port>`), then repeat the command. If you do not know which hosts are missing, `ocbox blocked` shows the user the denied ones.
  - **TLS handshake breaks off** with an allowed host (e.g. `wrong version number`, `unexpected eof`): The host is not reachable, or the proxy has ended the connection. This is not a certificate problem: do not look there, and never turn off the TLS check. Try once more, otherwise tell the user.
- **Reading public web pages:** with `research_fetch`, not with `curl`. The user approves every fetch, so be selective. It rejects `localhost` and internal names, because the fetcher runs outside the sandbox: use `curl` for services on `localhost` (dev servers, ports brought in with `ocbox forward`).
- **No `sudo`, `apt-get` or Docker.** If a tool is missing: first `command -v`, then suggest another variant or a project image (skill `sandbox-image`).
- **Dev server:** The user's browser cannot reach the ports of the sandbox. Do not send the user to `localhost`.
- **Read-only:** `.git/config`, `.git/hooks` and `.sandbox/`. That is why `git config`, `git remote add` and `git push -u` fail, too. Do not work around it, ask the user to do it on their computer.
