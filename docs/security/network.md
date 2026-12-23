# Network design

Blocking the network and still allowing research takes three steps:

1. **Fixed allowlist** in the proxy image (`proxy/allowlist.d/`), maintained centrally in the repo.
    It is there for **programs** in the container and is empty in the repo: a team build enters, for example, its repository manager there.
    The LLM server is not on it, only the [LLM gateway](llm-gateway.md) talks to it.
    Package registries are not on it, each project asks in its `.sandbox/allowlist.txt` for the ones it needs (see [Allowing hosts](../guides/allowlist.md)).
    Documentation sites are not on it either, the agent reads them through the fetcher.
2. **Allowing hosts at run time** with `ocbox allow <host>`: by default only for the current project, with `-g` for all.
    A human does this on the host.
    The agent cannot change the allowlist, it is read-only in the proxy, see [Allowing hosts](../guides/allowlist.md).
3. **Research as a tool instead of network access**: The MCP server `ocbox-fetch` is the agent's only way to the web.
    The built-in tools `webfetch` and `websearch` are turned off by policy.
    - The fetcher offers the web tools `research_fetch` (reads any *public* page) and `research_search` (web search through the API of a search provider: Tavily, Brave, Exa or Kagi, chosen with `OCBOX_SEARCH_PROVIDER`).
        If no API key is entered, the fetcher registers only `research_fetch`, and the search then appears neither as a tool nor in the server's instructions.
        Provider and API key are only in the fetcher container (`ocbox` splits the env file), the API hosts are not on the proxy allowlist.
        So the agent cannot use the search API past the fetcher.
        This matters because such APIs usually also fetch any URL (for example the Extract endpoint of Tavily or the Contents API of Exa).
    - Only GET, no custom headers or bodies, no private IPs (no internal networks, no metadata endpoints), with limits on size and time.
        It connects to exactly the IP that was checked (no DNS rebinding).
    - The block on private addresses is not only in the fetcher: it has no way to the network itself and connects through a separate container that allows only public addresses, see [The fetcher's way out](fetcher.md#the-fetchers-way-out).
    - The HTML of a page is not read by the fetcher itself but by a separate process for each page, see [Parser in the fetcher](fetcher.md#parser-in-the-fetcher).
    - Every fetch and every search must be approved **on the host**, see [Approval on the host](web-approval.md).
        The check sits in the fetcher itself, not in OpenCode.
        This also applies to hosts on the proxy allowlist: the fetcher does not go through the proxy and would not know its port rules.
        Without a further question, a session reads only the pages that one of its approved searches has returned, see [Fewer questions](web-approval.md#fewer-questions).
    - So the agent can read API documentation, but with `curl` it can neither send code to arbitrary hosts nor get binaries from there.
        This does not apply to the hosts on the allowlist: it can use what is allowed there, see package registries under [Known limits](limits.md#package-registries).

## One network per session

Every session gets its own internal network (`<container>-net`, `--internal`).
The proxy, the fetcher and the LLM gateway are attached to this network at the start of the session and detached at the end.
So the sessions do not see each other: a dev server, a debugger (`--inspect`, JDWP) or a database in project A cannot be reached from project B.
This also holds through the proxy, which is attached to both networks: it does not connect to any address from these networks, see [Where the proxy never connects](proxy.md#where-the-proxy-never-connects).

The network is created with `com.docker.network.bridge.inhibit_ipv4=true`, so the bridge has no IP on the host.
Without that, the gateway address (for example `172.18.0.1`) would be the host itself, and every service that listens there on `0.0.0.0` could be reached from the sandbox (reproduced with Docker 29).
The option applies only to IPv4.
So that a daemon that gives new networks IPv6 by default (`default-network-opts`) does not give the network an IPv6 address on the host, `ocbox` creates it with `--ipv6=false`.
`ocbox doctor` still checks only IPv4.

Older Docker versions do not know the option.
`ocbox doctor` therefore checks it itself: a helper container in the host's network (`--network host`, from the image of the LLM gateway in `probe` mode) listens on all addresses for a moment, the sandbox tries the bridge addresses of its network, and if a connection arrives, `ocbox doctor` ends with an error.
The helper container sits where the bridges are, even if Docker runs in a VM (Docker Desktop) or on another computer.
A listener in the `ocbox` process would sit somewhere else there, and the check would report "not reachable", which is always true.
If the gateway image does not know the mode yet, it says `not tested (!)` there.
`ocbox doctor` also ends with an error if the sandbox can resolve external names.

Which addresses the proxy, the fetcher and the LLM gateway have in the network of a session is in the file of the session, which the proxy loads.
`ocbox` rewrites these addresses for all running sessions at every start: Docker restarts one of these containers itself after a crash, and it can get another address then.
Networks of sessions that ended without cleaning up are removed by the next `ocbox`.

Without a configured [address range](#address-range-of-the-networks), Docker limits the number of simultaneous sessions: its default ranges are enough for about 30 bridge networks.

## IPv6 for the way out

Docker gives a new network only IPv4.
In such a network, the LLM gateway and the proxy do not reach a server that your computer reaches only over IPv6, for example in a network without IPv4 or through a remote access that carries nothing else (DirectAccess).
With Docker Desktop, `ocbox` therefore creates `ocbox-egress`, the network with the way out, with IPv4 and IPv6.

- **The sandbox has no IPv6:** The networks of the sessions and `ocbox-fetch-net` stay without it.
    The proxy does not connect to its own IPv6 networks either, see [Where the proxy never connects](proxy.md#where-the-proxy-never-connects), and the web tools use only IPv4, see [The fetcher's way out](fetcher.md#the-fetchers-way-out).
- **Only with Docker Desktop:** With the first IPv6 network, Docker turns on IPv6 forwarding in the kernel.
    A Linux computer then ignores router advertisements by default and can lose the IPv6 route that it has from them.
    With Docker Desktop, this happens in a VM that is there for Docker alone.
- **Elsewhere, the configuration of Docker decides:** With `"default-network-opts": {"bridge": {"com.docker.network.enable_ipv6": "true"}}` in `daemon.json`, new networks get IPv6.
    `ocbox` keeps an `ocbox-egress` that has it.
    An existing one gets it with `ocbox down`, `docker network rm ocbox-egress` and `ocbox up`.
- **An existing `ocbox-egress` without IPv6:** With Docker Desktop, the next start without a running session creates it again.
    It stays if a container that does not belong to `ocbox` is attached to it.
- **If Docker refuses IPv6** (an older version, or it is turned off), the network has only IPv4, and everything else works.
    `ocbox` asks again after `ocbox restart` or `ocbox down`.
- **Recognizing it:** If the LLM gateway does not reach the LLM server at an IPv6 address and `ocbox-egress` has only IPv4, `ocbox doctor` says so under `LLM server, cause:` and names what to do.

## Address range of the networks

For new networks, Docker takes its own ranges, often `172.18.0.0/16` and the following.
If a server of your own network is in one of them, the proxy and the LLM gateway do not reach it: they look for it in the Docker network (`no route to host`).
`NETWORK_POOL` at build time ([Build configuration](../development/build.md#network-pool)) or `OCBOX_NETWORK_POOL` in the settings therefore sets another range.

- `ocbox` creates all its networks in it: `ocbox-egress`, `ocbox-fetch-net` and the network of each session.
    Each is a `/28`.
    So a `/24` holds 14 sessions at the same time, a `/16` about 4000.
    `ocbox` leaves out networks that Docker already knows.
- If the range changes, the next start recreates `ocbox-egress` and `ocbox-fetch-net`.
    If a session is still running, the old networks stay until `ocbox restart`, and `ocbox` says so.
    The network of a running session stays until it ends.
- Only private ranges are permitted: the fetcher connects to any public address, and a session network must not be among them.
- **Recognizing it:** If the LLM gateway does not reach the LLM server, `ocbox doctor` shows the error from the gateway's log under `LLM server, cause:` and compares the address in it with all Docker networks.
    If one covers it, it names this network and what to do.
    It compares only if the error names an IPv4 address, for an IPv6 address see [IPv6 for the way out](#ipv6-for-the-way-out).
    For internal hosts on the allowlist there is no such check, and `ocbox` does not see networks that Docker does not list (the VM network of Docker Desktop, a VPN).
- **What remains:** Docker's own network `bridge` (often `172.17.0.0/16`) and the networks of other projects are not created by `ocbox`, and it does not change them.
    They, too, can cover addresses of your own network.
    For them, `bip` and `default-address-pools` in the configuration of Docker decide (Docker Desktop: Settings → Docker Engine).
