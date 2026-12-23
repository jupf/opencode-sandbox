# Architecture overview

Every session runs in its own container on its own internal network.
This network has no route to the outside.
Everything the sandbox reaches outside goes through one of three containers, and each of them checks something different.

![Network layout: The sandbox is attached to an internal network. Only the LLM gateway, the proxy and the fetcher lead outside.](../images/network.svg)

| Way | What for | What it checks | Details |
|---|---|---|---|
| LLM gateway | Requests to the model | Endpoint, token of the session and content. Only the gateway inserts the key. | [LLM gateway](llm-gateway.md) |
| Proxy | Programs such as `npm`, `pip` or `curl` | Host and port against the allowlist, also the name in the TLS handshake | [Proxy and allowlist](proxy.md) |
| Fetcher | Reading web pages and searching the web | Approval on the host, after that only public addresses | [Approval on the host](web-approval.md), [The fetcher](fetcher.md) |

The proxy, the fetcher and the gateway run once per computer and are attached to the networks of all running sessions.
The sessions themselves do not see each other.
`ocbox` starts all of them only from images that it built or pulled itself, or that you confirmed, see [Images](images.md).

Not in the picture is the only way to `localhost` of your computer: with `ocbox forward <port>` you bring single ports into the sandbox, see [Host ports](ports.md).

## What is in the sandbox

- **The start folder**, writable.
    Read-only in it are the places that git runs on the host, and `.sandbox/` except for the draft folder, see [What the host runs later](git-and-editor.md) and [Project images](project-images.md).
- **The sandbox home** of the project with history and caches, separate from other projects, see [Home and data](home-and-data.md).
- **A token for the LLM gateway** that is valid only in this session.
    The keys of the LLM server and of the search provider are not there.

## Further reading

- [Guarantees and non-guarantees](guarantees.md): the guarantees and their limits as a table
- [Threat model](threat-model.md): what the sandbox protects against and what it relies on
- [Network design](network.md): why there are three ways
- [Known limits and open points](limits.md): what it does not cover or cannot do
- [Decisions](../development/decisions.md): what is deliberately the way it is, and why
- [Interfaces between the parts](../development/interfaces.md): what the wrapper, proxy, fetcher, gateway and image agree on with each other
