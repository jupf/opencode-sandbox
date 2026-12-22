"""Research fetcher MCP server for the OpenCode sandbox.

Two tools (in OpenCode: research_fetch, research_search; search only if a
search provider is configured, see build_server):
  * ``fetch``: GET a public http(s) URL and return readable text
  * ``search``: web search via the API of a search provider (OCBOX_SEARCH_PROVIDER:
    tavily, brave, exa or kagi). The API key lives only in this container
    (OCBOX_SEARCH_API_KEY), never in the sandbox, so the agent cannot call the
    search API (most can also fetch arbitrary URLs) behind our back.

Restrictions (the point of this container):
  * every URL is approved by the human ON THE HOST before it is fetched (see
    "Host approval" below) – the sandbox cannot get around it, not even with
    curl from the shell tool
  * GET only, no request body, no caller-controlled headers or cookies
  * only public IP addresses (no RFC1918, loopback, link-local, ...), checked
    for the initial URL and every redirect -> no access to internal/private
    networks; the checked IP is the one we connect to (no DNS rebinding)
  * size, time and redirect limits; a page cannot choose a decoder that is
    slow or unpacks without a limit (CHARSETS, _read_limited)
  * the HTML of a page is never parsed in this process: each page goes to a
    process of its own without network, environment or a way to the approval
    socket (extract_worker.py, see extract_markdown)
  * a URL is printable ASCII and nothing else, a host name letters, digits,
    "-" and ".": what the human reads in the dialog is what is sent. Other
    characters would go out percent-encoded, and some show as nothing
    (zero-width and tag characters). A search query may be in any script,
    but without characters that have no visible form
  * every request and every decision is logged to stdout (docker logs ocbox-fetch),
    URLs without query values and fragment (log_url) – they may hold tokens

Host approval
-------------
The MCP endpoint (ocbox-fetch:8000) is reachable from the sandbox, so a
permission prompt inside OpenCode alone is no barrier: the agent could call
the endpoint directly. The approval therefore happens here, in the fetcher:

  * The fetcher listens on a Unix socket in its own /tmp (APPROVE_SOCKET). It
    is not shared with any other container.
  * `ocbox` on the host runs `docker exec -i ocbox-fetch python approve_bridge.py`,
    which connects stdin/stdout to that socket. Only someone with access to the
    Docker daemon – the host user, not the sandbox – can do that.
  * Before each fetch/search the server sends {"id": n, "kind": "fetch"|"search",
    "url": ..., "host": ..., "query": ..., "client": <IP of the calling sandbox>}
    to the newest bridge (`ocbox` maps the IP to the session container and shows
    its project) and waits for {"id": n, "allow": true|false}. `ocbox` shows a
    dialog on the host (or a prompt in `ocbox approvals`). If the request is
    cancelled (MCP client gave up), the server sends {"id": n, "cancel": true}
    and `ocbox` closes the dialog.
  * Like OpenCode's own permission prompts, a request simply waits: for the
    human, for a bridge (no `ocbox` running yet) and behind earlier requests. Only
    after APPROVE_TIMEOUT (default 11 h, just below OpenCode's 12 h tool
    timeout) the agent gets NO_ANSWER – which, unlike DENIED, tells it the
    user was away, not against it.
  * One question at a time, but each session (client IP) has a queue of its
    own: the human stays with one session for up to APPROVE_STREAK questions
    in a row while it has more, then the next session with waiting requests
    gets its turn. A session can have at most APPROVE_MAX_WAITING requests
    waiting; more are BLOCKED at once, so one session cannot bury the others.
    The question tells the host how many requests wait behind it.
  * A redirect to another origin (scheme, host or port) needs a new approval;
    only http -> https on the same host (default ports) passes.

Fewer questions, without giving the agent a free URL
----------------------------------------------------
A research task is one search and a handful of pages. One dialog per page
trains the user to click "Allow" without reading, which is worse than
fewer questions that are read:

  * Pages a search returned (APPROVE_SEARCH_RESULTS, default on): the URLs
    in the results of an approved search come from the search provider, not
    from the agent, so they cannot carry data out of the sandbox. Exactly
    these URLs can be fetched by the same session without a new question for
    RESULT_TTL. Not covered: URLs with a query string, and URLs whose host
    was named in the query (the agent would have chosen the destination). A
    redirect to another origin still asks. The search question says so
    ("results_free").
  * Several fetches of one session waiting: the question for the first one
    lists up to APPROVE_BATCH others ("also"), and the host may answer
    {"allow": true, "allow_also": true} to allow all listed ones at once.
    Every URL is still shown in full.
  * "host_seen" tells the host how often the user already allowed this
    session to read from the host of the URL: a new host deserves a closer
    look. Pages read without a question (search results) do not count. The
    fetches listed under "also" carry it too.

What a session was allowed ends with the session, although Docker gives its
address to the next one: see Caller.
"""

from __future__ import annotations

import os
import sys

# -I (see the Dockerfile) keeps the folder of this script off the module path
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import asyncio
import collections
import ctypes
import fcntl
import re
import socket
import struct
from typing import NamedTuple
from urllib.parse import urljoin, urlsplit

import httpx
import uvicorn
from mcp.server.fastmcp import Context, FastMCP
from uvicorn.protocols.http.h11_impl import H11Protocol

from approval import _approve, approvals
from base import Blocked, _duration, log, log_query, log_url
from extract import extract_markdown
from providers import (SEARCH_REQUEST, SEARCH_RESULTS, SEARCH_URLS, _text, check_query,
                       search_provider, search_unavailable)
from web import (Parsed, Target, _read_limited, ascii_url, body_text, http_client, parse_url,
                 pinned_request, resolve_target)

MAX_REDIRECTS = 5
USER_AGENT = "opencode-sandbox-research/0.2 (+docs lookup)"
DEFAULT_MAX_CHARS = 20_000
APPROVE_SOCKET = os.environ.get("APPROVE_SOCKET", "/tmp/ocbox-approve.sock")
APPROVE_SEARCH_RESULTS = os.environ.get("APPROVE_SEARCH_RESULTS", "1") not in ("0", "false")
RESULT_TTL = float(os.environ.get("RESULT_TTL", 5 * 60))  # seconds a search result stays readable without a question
RESULT_MAX = 200  # result URLs remembered per session
MCP_MAX_SESSIONS = max(1, int(os.environ.get("MCP_MAX_SESSIONS", 200)))  # open MCP sessions, all sandboxes
MCP_SESSION_IDLE = max(60.0, float(os.environ.get("MCP_SESSION_IDLE", 30 * 60)))  # seconds


# A sandbox can open many connections and send a part of a request on each:
# what the fetcher then holds in memory is at most MAX_CONNS * MAX_REQUEST.
# An open MCP session keeps its first request as Python objects (many times
# the bytes), so MCP_MAX_SESSIONS counts too.
MAX_REQUEST = 16 * 1024  # bytes of an MCP request; a real one holds a URL (MAX_URL_LEN) or a query
MAX_CONNS = 512  # open connections, all sandboxes
MAX_CONNS_CLIENT = 64  # and from one address (every session has its own)


class Caller(NamedTuple):
    """The session a request comes from.

    Its address alone does not name it: when a session ends, Docker gives
    the address to the next one. But every session has a network of its own,
    this container an interface in each, and the kernel does not use the
    number of an interface again. The number of the interface the request
    came in on therefore tells two sessions with one address apart."""
    ip: str = ""  # the sandbox, for the host (it finds the project with it)
    net: int = 0  # number of the interface, 0: unknown, nothing is remembered


# What a session was allowed before.
_results: dict[Caller, dict[str, float]] = {}   # result URL -> readable until (monotonic)
_host_seen: dict[Caller, collections.Counter] = {}  # host -> approved fetches


def _interfaces() -> dict[str, int]:
    """The network interfaces of this container: IPv4 address -> number."""
    found = {}
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as s:
        for number, name in socket.if_nameindex():
            try:
                ifreq = fcntl.ioctl(s.fileno(), 0x8915, struct.pack("256s", name.encode()))  # SIOCGIFADDR
            except OSError:
                continue  # no IPv4 address, or just removed
            found[socket.inet_ntoa(ifreq[20:24])] = number
    return found


def _caller(ctx: Context) -> Caller:
    """The session that called us. Forgets what sessions were allowed whose
    network is gone."""
    try:
        req = ctx.request_context.request
        ip = req.client.host if req is not None and req.client else ""
        local = (req.scope.get("server") or ("",))[0] if req is not None else ""
    except (AttributeError, ValueError):
        return Caller()
    try:
        interfaces = _interfaces()
    except OSError as e:
        log.warning("network interfaces not readable, nothing is remembered for this session: %s", e)
        interfaces = {}
    for known in (_results, _host_seen):
        for c in [c for c in known if c.net not in interfaces.values()]:
            del known[c]
    return Caller(ip, interfaces.get(local, 0))


def _hosts_named(query: str) -> set[str]:
    """Everything in a search query that could be a host name, lower case and
    in its ASCII (IDNA) form too, so that a host written with non-ASCII
    letters is found again in the punycode host of a result."""
    hosts = set()
    for tok in re.findall(r"[^\s/@:?#\"'()<>\[\],;=&|\\]+\.[^\s/@:?#\"'()<>\[\],;=&|\\]+", query.lower()):
        tok = tok.strip(".")
        hosts.add(tok)
        try:
            hosts.add(tok.encode("idna").decode("ascii"))
        except UnicodeError:
            pass
    hosts.discard("")
    return hosts


def remember_results(caller: Caller, query: str, urls: list) -> int:
    """Remember the URLs of an approved search: the session may fetch exactly
    these without another question (see the module docstring)."""
    if not APPROVE_SEARCH_RESULTS or not caller.net:
        return 0
    now = asyncio.get_running_loop().time()
    known = _results.setdefault(caller, {})
    for u in [u for u, until in known.items() if until < now]:
        del known[u]
    named, n = _hosts_named(query), 0
    for url in urls:
        try:
            p = parse_url(_text(url))
        except Blocked:
            continue
        host = p.host.lower()
        if urlsplit(p.url).query or any(host == h or host.endswith("." + h) or h.endswith("." + host) for h in named):
            continue  # could carry data, or the agent named the destination itself
        if len(known) >= RESULT_MAX and p.url not in known:
            break
        known[p.url] = now + RESULT_TTL
        n += 1
    return n


def is_result(caller: Caller, p: Parsed) -> bool:
    until = _results.get(caller, {}).get(p.url)
    return until is not None and until >= asyncio.get_running_loop().time()


def _fetch_question(p: Parsed, caller: Caller) -> dict:
    question = {"kind": "fetch", "url": p.url, "host": p.host, "client": caller.ip}
    if caller.net:
        question["host_seen"] = _host_seen.get(caller, {}).get(p.host, 0)
    return question


async def _approve_fetch(p: Parsed, caller: Caller, first: bool = False) -> None:
    """Approval for one URL. The first URL of a call (not a redirect target)
    passes without a question if an approved search of this session returned it."""
    if first and is_result(caller, p):
        log.info("approved as a result of an approved search: %s", log_url(p.url))
        return  # no answer of the user: the dialog must not count it as one
    await _approve(_fetch_question(p, caller))
    if caller.net:
        _host_seen.setdefault(caller, collections.Counter())[p.host] += 1


def origin(p: Parsed) -> tuple[str, str, int]:
    return urlsplit(p.url).scheme, p.host, p.port


def same_origin(approved: tuple[str, str, int], p: Parsed) -> bool:
    """A redirect target needs no new approval: same scheme, host and port,
    or the upgrade http://host -> https://host (default ports)."""
    new = origin(p)
    return new == approved or (approved == ("http", p.host, 80) and new == ("https", p.host, 443))


async def _target(p: Parsed) -> Target:
    return await asyncio.to_thread(resolve_target, p)


async def _get(url: str, caller: Caller = Caller()) -> tuple[httpx.Response, str]:
    async with http_client(headers={"User-Agent": USER_AGENT,
                                    "Accept": "text/html,text/plain,application/json,*/*;q=0.5"}) as client:
        p = parse_url(url)
        await _approve_fetch(p, caller, first=True)  # before any DNS lookup
        approved = origin(p)
        t = await _target(p)
        for _ in range(MAX_REDIRECTS + 1):
            resp = await client.send(pinned_request(client, t), stream=True)
            try:
                if resp.is_redirect:
                    url = ascii_url(urljoin(url, resp.headers.get("location", "")))
                    log.info("redirect -> %s", log_url(url))
                    p = parse_url(url)
                    if not same_origin(approved, p):  # another host, port or scheme: ask again
                        await _approve_fetch(p, caller)
                        approved = origin(p)
                    t = await _target(p)
                    continue
                await _read_limited(resp)
                return resp, url
            finally:
                await resp.aclose()
        raise Blocked("too many redirects")


async def fetch(url: str, ctx: Context, max_chars: int = DEFAULT_MAX_CHARS) -> str:
    """Fetch a public web page (GET) and return it as markdown or plain text.

    The user confirms every URL on the host, so a call can take a while (it
    waits until the user answers). Only a URL that an approved search of this
    session returned is fetched without a question. Ask for several pages at
    once rather than one after another: the user can then allow them together. Results starting with DENIED: the user said
    no, do not retry. NO_ANSWER: the user was away, not a denial. BLOCKED: the
    URL is not allowed (private address, bad URL, too large, ...).

    Args:
        url: http(s) URL of a public page (documentation, API reference, ...),
            in printable ASCII: percent-encode other characters (ö is %C3%B6).
        max_chars: truncate the returned text to this many characters.
    """
    caller = _caller(ctx)
    log.info("fetch %s (from %s)", log_url(url), caller.ip or "?")
    try:
        resp, final_url = await _get(url, caller)
    except Blocked as e:
        log.warning("blocked %s: %s", log_url(url), e)
        return f"{e.prefix}: {e}"
    except httpx.HTTPError as e:
        log.warning("error %s: %s", log_url(url), e)
        return f"ERROR: {e}"

    ctype = resp.headers.get("content-type", "").split(";")[0].strip().lower()
    text = body_text(resp)
    if ctype in ("text/html", "application/xhtml+xml"):
        text = await extract_markdown(text, final_url) or text
    elif not (ctype.startswith("text/") or ctype in ("application/json", "application/xml", "application/yaml")):
        return f"Unsupported content type {ctype!r} ({len(resp.content)} bytes) from {final_url}"

    max_chars = max(1000, min(int(max_chars), 200_000))
    truncated = len(text) > max_chars
    text = text[:max_chars]
    header = f"URL: {final_url}\nStatus: {resp.status_code}\nContent-Type: {ctype}\n"
    if truncated:
        header += f"(truncated to {max_chars} characters)\n"
    log.info("ok %s %s %d chars", resp.status_code, log_url(final_url), len(text))
    return header + "\n" + text


def format_results(results: list, query: str, free: int = 0) -> str:
    if not results:
        return f"No results for: {query}"
    lines = [f"Search results for: {query}", ""]
    for i, (title, url, snippet) in enumerate(results, 1):
        lines.append(f"{i}. {_text(title) or '(no title)'}\n   {_text(url)}\n   {_text(snippet)[:600]}")
    lines.append("")
    if free:
        lines.append("Read a result with the fetch tool (research_fetch). The user already agreed to these pages "
                     f"with the search: for the next {_duration(RESULT_TTL)} a result URL exactly as printed above "
                     "is fetched without another question (not URLs with a query string).")
    else:
        lines.append("Read a result with the fetch tool (research_fetch).")
    return "\n".join(lines)


async def search(query: str, ctx: Context, max_results: int = 5) -> str:
    """Search the web and return titles, URLs and snippets.

    The user confirms every search on the host (they see the query), so a call
    can take a while. Results starting with DENIED: the user said no, do not
    retry. NO_ANSWER: the user was away, not a denial. BLOCKED/UNAVAILABLE: not
    possible (bad query, no search API key configured).

    Args:
        query: what to search for (plain words, max 400 characters).
        max_results: number of results, 1-10.
    """
    caller = _caller(ctx)
    # normally not reached (no provider -> the tool is not offered), but the
    # environment is checked again on every call
    if reason := search_unavailable():
        return f"UNAVAILABLE: {reason}."
    provider = search_provider()
    key = os.environ["OCBOX_SEARCH_API_KEY"].strip()
    try:
        query = check_query(query)
        p = parse_url(SEARCH_URLS[provider])
        await _approve({"kind": "search", "url": "", "host": p.host, "query": query, "client": caller.ip,
                        "results_free": APPROVE_SEARCH_RESULTS})
        t = await _target(p)
        req = SEARCH_REQUEST[provider](query, max(1, min(int(max_results), 10)), key)
        req["headers"] = {**req["headers"], "User-Agent": USER_AGENT}
        async with http_client() as client:
            resp = await client.send(pinned_request(client, t, **req), stream=True)
            try:
                await _read_limited(resp)  # the same size limit as for pages
            finally:
                await resp.aclose()
        if resp.status_code != 200:
            log.warning("search error %s %s: %s", provider, resp.status_code, body_text(resp)[:200])
            return f"ERROR: search API ({provider}) answered HTTP {resp.status_code}"
        results = [(title, ascii_url(_text(url)), snippet)
                   for title, url, snippet in SEARCH_RESULTS[provider](resp.json())[:10]]
        free = remember_results(caller, query, [r[1] for r in results])
        log.info("search ok: %s (%d results, %d readable without a question)", log_query(query), len(results), free)
        return format_results(results, query, free)
    except Blocked as e:
        log.warning("search blocked %s: %s", log_query(query), e)
        return f"{e.prefix}: {e}"
    except (httpx.HTTPError, ValueError) as e:
        log.warning("search error %s: %s", log_query(query), e)
        return f"ERROR: {e}"


def build_server() -> FastMCP:
    """The MCP server. The search tool is only offered if a search provider
    is configured: without one, the tool and its description stay out of the
    agent's context (instead of answering UNAVAILABLE on every call). The
    environment is fixed for the container's life (`ocbox down && ocbox up`)."""
    reason = search_unavailable()
    tools = "Read public web pages (fetch) and search the web (search). These are the only ways" \
        if not reason else "Read public web pages (fetch). This is the only way"
    server = FastMCP(
        "research",
        instructions=(f"{tools} to the web: the sandbox network reaches only package registries. "
                      "The user confirms requests on the host. Use them for reading docs, never "
                      "for sending data."),
        # 0.0.0.0: reached as ocbox-fetch:8000 from the sandbox network (with the
        # default 127.0.0.1, FastMCP rejects that Host header)
        host="0.0.0.0",
        port=8000,
        # every sandbox reaches this one server: a cap on the open MCP
        # sessions (and their memory) for all of them, idle ones are closed
        # after MCP_SESSION_IDLE seconds. One sandbox that opens many can
        # still make the others wait (503) until those expire, but not
        # exhaust the container's memory.
        max_sessions=MCP_MAX_SESSIONS,
        session_idle_timeout=MCP_SESSION_IDLE,
        max_request_body_size=MAX_REQUEST,
    )
    server.add_tool(fetch)
    if reason:
        log.info("search tool off: %s", reason)
    else:
        server.add_tool(search)
        log.info("search tool on: provider %s", search_provider())
    return server


class BoundedHTTP(H11Protocol):
    """Closes a connection at once when its client or all clients together
    have too many open (MAX_CONNS_CLIENT, MAX_CONNS)."""

    def connection_made(self, transport: asyncio.Transport) -> None:
        super().connection_made(transport)
        host = self.client[0] if self.client else ""
        same = sum(1 for c in self.connections if (c.client[0] if c.client else "") == host)
        if len(self.connections) > MAX_CONNS or same > MAX_CONNS_CLIENT:
            transport.abort()


def web_config(server: FastMCP) -> uvicorn.Config:
    return uvicorn.Config(server.streamable_http_app(), host=server.settings.host, port=server.settings.port,
                          http=BoundedHTTP, log_level="warning")


def hide_process() -> None:
    """Make this process unreadable for other processes of its user: the
    parser workers run as the same user, and /proc/<pid>/environ (the search
    API key) and /proc/<pid>/mem of a normal process are open to them."""
    try:
        libc = ctypes.CDLL(None, use_errno=True)
        if libc.prctl(4, 0, 0, 0, 0) != 0:  # PR_SET_DUMPABLE
            raise OSError(ctypes.get_errno(), "prctl(PR_SET_DUMPABLE)")
    except (OSError, AttributeError) as e:
        log.warning("could not hide the fetcher process from its parser workers: %s", e)


async def main() -> None:
    hide_process()
    if os.path.exists(APPROVE_SOCKET):
        os.unlink(APPROVE_SOCKET)
    old = os.umask(0o077)  # socket only for our own uid (the bridge runs as the same user)
    try:
        sock_server = await asyncio.start_unix_server(approvals.handle_bridge, path=APPROVE_SOCKET)
    finally:
        os.umask(old)
    async with sock_server:
        await uvicorn.Server(web_config(build_server())).serve()


if __name__ == "__main__":
    asyncio.run(main())
