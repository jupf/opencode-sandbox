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

import asyncio
import codecs
import collections
import ctypes
import fcntl
import hashlib
import http.client
import ipaddress
import json
import logging
import os
import re
import socket
import ssl
import struct
import sys
import unicodedata
from dataclasses import dataclass
from typing import NamedTuple
from urllib.parse import quote, urlencode, urljoin, urlsplit

import httpcore
import httpx
import uvicorn
from mcp.server.fastmcp import Context, FastMCP
from uvicorn.protocols.http.h11_impl import H11Protocol

MAX_BYTES = int(os.environ.get("FETCH_MAX_BYTES", 3 * 1024 * 1024))
MAX_REDIRECTS = 5
MAX_URL_LEN = 2048
TIMEOUT = httpx.Timeout(20.0, connect=10.0)


def tls_verify(environ=os.environ):
    """What httpx checks server certificates against: the certificate store
    of the image (SSL_CERT_FILE, it holds the root certificates from
    fetch/certs). httpx reads that variable only with trust_env, which would
    also bring in proxy variables and .netrc; without it httpx uses the
    bundle of certifi, which knows no certificates of our own."""
    cafile = environ.get("SSL_CERT_FILE", "")
    if cafile and os.path.isfile(cafile):
        return ssl.create_default_context(cafile=cafile)
    return True


TLS_VERIFY = tls_verify()
USER_AGENT = "opencode-sandbox-research/0.2 (+docs lookup)"
DEFAULT_MAX_CHARS = 20_000
APPROVE_SOCKET = os.environ.get("APPROVE_SOCKET", "/tmp/ocbox-approve.sock")
APPROVE_TIMEOUT = float(os.environ.get("APPROVE_TIMEOUT", 11 * 3600))  # seconds, 0 = no limit
APPROVE_STREAK = max(1, int(os.environ.get("APPROVE_STREAK", 3)))  # questions in a row from one session
APPROVE_MAX_WAITING = max(1, int(os.environ.get("APPROVE_MAX_WAITING", 10)))  # per session
STATUS_FILE = os.environ.get("APPROVE_STATUS_FILE", "/tmp/approvals-status.json")
APPROVE_BATCH = max(0, int(os.environ.get("APPROVE_BATCH", 5)))  # other waiting fetches listed in one question
APPROVE_SEARCH_RESULTS = os.environ.get("APPROVE_SEARCH_RESULTS", "1") not in ("0", "false")
APPROVE_GATHER = float(os.environ.get("APPROVE_GATHER", 0.2))  # seconds to wait for fetches of the same step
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
SEARCH_URLS = {  # OCBOX_SEARCH_PROVIDER -> endpoint; adapters: SEARCH_REQUEST, SEARCH_RESULTS
    "tavily": "https://api.tavily.com/search",
    "brave": "https://api.search.brave.com/res/v1/web/search",
    "exa": "https://api.exa.ai/search",
    "kagi": "https://kagi.com/api/v1/search",
}
MAX_QUERY_LEN = 400
EXIT_NO_ISOLATION = 3  # exit code of extract_worker.py: no seccomp filter, nothing parsed
# the HTML parser runs in a process of its own, see extract_markdown
EXTRACT_WORKER = os.path.join(os.path.dirname(os.path.abspath(__file__)), "extract_worker.py")
EXTRACT_TIMEOUT = float(os.environ.get("EXTRACT_TIMEOUT", 30))  # seconds per page
EXTRACT_MAX_OUT = 2 * MAX_BYTES  # bytes of text read from a worker
EXTRACT_PARALLEL = 4  # workers at a time; more pages wait

logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
log = logging.getLogger("ocbox-fetch")
logging.getLogger("httpx").setLevel(logging.WARNING)  # would log the pinned IP URL; we log ourselves


def log_url(url: str) -> str:
    """A URL for the log: scheme, host, port and path, query values replaced
    by "…", no fragment, plus a short hash of the full URL (to tell requests
    apart). Query strings often carry tokens or signed parameters."""
    digest = hashlib.sha256(url.encode("utf-8", "replace")).hexdigest()[:8]
    try:
        parts = urlsplit(url)
    except ValueError:
        return f"<unparsable URL> #{digest}"
    out = f"{parts.scheme}://{parts.netloc.rpartition('@')[2]}{parts.path}"
    if parts.query:
        # keep parameter names ("token=…"), drop values and bare values ("?abc")
        items = [p.partition("=") for p in parts.query.split("&")[:20]]
        out += "?" + "&".join(f"{k[:40]}=…" if sep else "…" for k, sep, _ in items)
    # a refused URL is logged as the agent wrote it: nothing in it reaches
    # the terminal of whoever reads the log as a control sequence
    out = "".join(c if (0x20 <= ord(c) < 0x7F and c != "\\") or c == "…" else c.encode("unicode_escape").decode("ascii")
                  for c in out)
    return f"{out} #{digest}"


def log_query(query: str) -> str:
    """A search query for the log: length and hash only (it may hold
    whatever the agent put in; the user saw it in the dialog)."""
    return f"<{len(query)} chars #{hashlib.sha256(query.encode('utf-8', 'replace')).hexdigest()[:8]}>"

class Blocked(Exception):
    """Not fetched. The prefix tells the agent why (shown as "<PREFIX>: <reason>")."""
    prefix = "BLOCKED"


class Denied(Blocked):
    prefix = "DENIED"


class NoAnswer(Blocked):
    prefix = "NO_ANSWER"


# --- host approval -------------------------------------------------------------


@dataclass
class _Waiting:
    """A request waiting for its turn. decided: answered together with an
    earlier question of the same session ("allow_also")."""
    question: dict
    turn: asyncio.Future
    decided: bool | None = None


class Approvals:
    """Approval requests to the host via bridges connected to a Unix socket.

    One question at a time. Waiting requests are queued per session (client
    IP); see the module docstring for the order."""

    def __init__(self) -> None:
        self._bridges: list[_Bridge] = []
        self._changed = asyncio.Condition()
        self._next_id = 0
        # client -> requests waiting for their turn; dict order = turn order
        self._queues: dict[str, collections.deque[_Waiting]] = {}
        self._busy = False
        self._open: collections.Counter[str] = collections.Counter()
        self._current: str | None = None
        self._streak = 0

    async def handle_bridge(self, reader: asyncio.StreamReader, writer: asyncio.StreamWriter) -> None:
        bridge = _Bridge(reader, writer)
        async with self._changed:
            self._bridges.append(bridge)
            self._changed.notify_all()
        log.info("approval bridge connected (%d active)", len(self._bridges))
        try:
            await bridge.read_loop()
        finally:
            self._bridges.remove(bridge)
            bridge.close()
            log.info("approval bridge disconnected (%d active)", len(self._bridges))

    async def _newest_bridge(self) -> _Bridge:
        async with self._changed:
            if not self._bridges:
                log.info("waiting for an approval bridge (start `ocbox` or `ocbox approvals` on the host)")
            await self._changed.wait_for(lambda: bool(self._bridges))
            return self._bridges[-1]  # newest: e.g. `ocbox approvals` started after the session

    def waiting(self, client: str) -> tuple[int, int]:
        """Requests waiting for their turn: (from this client, from others)."""
        same = len(self._queues.get(client, ()))
        return same, sum(len(q) for c, q in self._queues.items() if c != client)

    def _pick(self) -> str | None:
        """The client whose request is asked next (see the module docstring)."""
        ready = [c for c, q in self._queues.items() if q]
        if not ready:
            return None
        if self._current in ready and (self._streak < APPROVE_STREAK or len(ready) == 1):
            return self._current
        order = list(self._queues)
        if self._current in order:  # the next one after the current client
            i = order.index(self._current)
            order = order[i + 1:] + order[:i + 1]
        return next(c for c in order if c in ready and (c != self._current or len(ready) == 1))

    def _dispatch(self) -> None:
        while not self._busy:
            client = self._pick()
            if client is None:
                return
            turn = self._queues[client].popleft().turn
            if turn.done():
                # cancelled, but its task has not run its cleanup yet (a
                # session ends: all its requests are cancelled at once)
                continue
            if client == self._current:
                self._streak += 1
            else:
                self._current, self._streak = client, 1
            self._busy = True
            turn.set_result(None)

    def _release(self) -> None:
        self._busy = False
        for c in [c for c, q in self._queues.items() if not q and c != self._current]:
            del self._queues[c]  # keeps the dict small; order of the rest stays
        self._dispatch()

    async def ask(self, question: dict) -> bool:
        """Ask the host and wait – without a time limit of its own (see
        APPROVE_TIMEOUT). Raises Blocked if this session already has
        APPROVE_MAX_WAITING requests waiting."""
        client = question.get("client") or ""
        queue = self._queues.setdefault(client, collections.deque())
        if len(queue) >= APPROVE_MAX_WAITING:
            raise Blocked(f"{len(queue)} approval requests of this session are already waiting for the user. "
                          "Wait for their answers before asking for more.")
        self._count(client, 1)
        try:
            return await self._ask(client, queue, question)
        finally:
            self._count(client, -1)

    def _count(self, client: str, by: int) -> None:
        """Keeps STATUS_FILE: how many requests of each client have no answer
        yet (`ocbox status` on the host shows it per session)."""
        self._open[client] += by
        if self._open[client] <= 0:
            del self._open[client]
        try:
            tmp = STATUS_FILE + ".new"
            with open(tmp, "w") as f:
                json.dump(dict(self._open), f)
            os.replace(tmp, STATUS_FILE)
        except OSError:
            pass

    async def _ask(self, client: str, queue: collections.deque[_Waiting], question: dict) -> bool:
        turn: asyncio.Future[None] = asyncio.get_running_loop().create_future()
        entry = _Waiting(question, turn)
        queue.append(entry)
        if self._busy:
            log.info("queued (%d waiting from this session): %s", len(queue), question.get("log", "?"))
        self._dispatch()
        try:
            await turn
        except asyncio.CancelledError:
            if entry.decided is not None:
                pass  # answered with an earlier question: it never held the turn
            elif turn.done() and not turn.cancelled():
                self._release()  # got the turn just as it was cancelled
            elif entry in queue:
                queue.remove(entry)
            raise
        if entry.decided is not None:
            return entry.decided
        try:
            same, other = self.waiting(client)
            msg = {k: v for k, v in question.items() if k != "log"}
            msg.update(waiting_same=same, waiting_other=other)
            also: list[_Waiting] = []
            if question.get("kind") == "fetch" and APPROVE_BATCH:
                # an agent asks for several pages in one step: give the
                # others a moment to arrive before the question goes out
                await asyncio.sleep(APPROVE_GATHER)
                same, other = self.waiting(client)
                msg.update(waiting_same=same, waiting_other=other)
                # other fetches of this session that wait: one answer can allow them too
                also = [e for e in self._queues.get(client, ()) if e.question.get("kind") == "fetch"][:APPROVE_BATCH]
                if also:
                    msg["also"] = [{k: e.question[k] for k in ("url", "host", "host_seen") if k in e.question}
                                   for e in also]
            while True:
                bridge = await self._newest_bridge()
                self._next_id += 1
                try:
                    allow, allow_also = await bridge.request(self._next_id, msg)
                except ConnectionError:
                    log.info("approval bridge went away, asking the next one")
                    continue
                if allow and allow_also:
                    for e in also:  # only those the user saw; later ones ask again
                        if e in self._queues.get(client, ()) and not e.turn.done():
                            self._queues[client].remove(e)
                            e.decided = True
                            e.turn.set_result(None)
                            log.info("approved together with the question before: %s", e.question.get("log", "?"))
                return allow
        finally:
            self._release()


@dataclass
class _Bridge:
    reader: asyncio.StreamReader
    writer: asyncio.StreamWriter

    def __post_init__(self) -> None:
        self._pending: dict[int, asyncio.Future[tuple[bool, bool]]] = {}

    def _send(self, msg: dict) -> None:
        self.writer.write((json.dumps(msg) + "\n").encode())

    async def request(self, rid: int, question: dict) -> tuple[bool, bool]:
        """Returns (allow, allow_also): the answer, and whether it also
        allows the requests listed under "also"."""
        fut: asyncio.Future[tuple[bool, bool]] = asyncio.get_running_loop().create_future()
        self._pending[rid] = fut
        try:
            self._send({**question, "id": rid})
            await self.writer.drain()
            return await fut
        except asyncio.CancelledError:
            # MCP client gave up or APPROVE_TIMEOUT: close the dialog on the host
            try:
                self._send({"id": rid, "cancel": True})
            except (ConnectionError, RuntimeError):
                pass
            raise
        except OSError as e:
            raise ConnectionError(str(e)) from e
        finally:
            self._pending.pop(rid, None)

    async def read_loop(self) -> None:
        try:
            while line := await self.reader.readline():
                try:
                    msg = json.loads(line)
                    rid, allow = int(msg["id"]), msg.get("allow") is True
                    allow_also = allow and msg.get("allow_also") is True
                except (ValueError, KeyError, TypeError):
                    log.warning("approval bridge: bad message %r", line[:200])
                    continue
                fut = self._pending.get(rid)
                if fut and not fut.done():
                    fut.set_result((allow, allow_also))
        except OSError:
            pass
        for fut in self._pending.values():
            if not fut.done():
                fut.set_exception(ConnectionError("bridge closed"))

    def close(self) -> None:
        self.writer.close()


approvals = Approvals()


# --- fetching --------------------------------------------------------------------


@dataclass
class Parsed:
    url: str          # as requested (shown to the user)
    host: str         # hostname (IDNA/punycode) or IP literal
    port: int


@dataclass
class Target(Parsed):
    ip: str           # checked public IP we connect to


# a host name: labels of letters, digits and "-", separated by dots (an
# IPv4 address has this form too; an IPv6 address is checked as an address)
_HOST_NAME = re.compile(r"[a-z0-9-]+(\.[a-z0-9-]+)*\.?")
# every printable ASCII character: ascii_url leaves these as they are
_ASCII_PRINTABLE = "".join(chr(c) for c in range(0x21, 0x7F))


def ascii_url(url: str) -> str:
    """A URL that a server named (a search result, a redirect target) in the
    form parse_url accepts: the host in its xn-- form, every other character
    outside printable ASCII percent-encoded as UTF-8. This is what would go
    over the wire anyway, and what the user is shown. A URL the agent writes
    is not converted: it has to arrive in this form (parse_url)."""
    if url.isascii():
        return url
    try:
        parts = urlsplit(url)
        netloc = parts.netloc if parts.netloc.isascii() else parts.netloc.encode("idna").decode("ascii")
    except (ValueError, UnicodeError):
        return url  # parse_url refuses it
    return parts._replace(netloc=netloc, path=quote(parts.path, safe=_ASCII_PRINTABLE),
                          query=quote(parts.query, safe=_ASCII_PRINTABLE),
                          fragment=quote(parts.fragment, safe=_ASCII_PRINTABLE)).geturl()


# The LLM server of the gateway image (its host name or address, without
# port), set by ocbox. The sandbox reaches it only through the LLM gateway,
# which forwards a few paths and adds the key. A fetch would be another way
# to it, so research_fetch refuses it before the approval, on every port.
# Only this name: another name for the same server is not recognised.
LLM_HOST = os.environ.get("OCBOX_LLM_HOST", "").strip()


def is_llm_host(host: str) -> bool:
    """Whether host (as parse_url has it: lower case, xn-- form) names the
    LLM server of LLM_HOST."""
    want = LLM_HOST.strip("[]").lower().rstrip(".")
    if not want:
        return False
    host = host.rstrip(".")
    try:
        return ipaddress.ip_address(host) == ipaddress.ip_address(want)
    except ValueError:
        pass
    try:
        want = want.encode("idna").decode("ascii")
    except UnicodeError:
        pass
    return host == want


# Names that never belong to a public page: localhost (RFC 6761) and the
# names reserved for local networks (.local for mDNS, .home.arpa, .internal,
# which also holds host.docker.internal). They are refused before the
# dialog: an approval could only end with "non-public address" anyway, and
# localhost in the fetcher is not the localhost of the sandbox.
_LOCAL_SUFFIXES = ("localhost", "local", "home.arpa", "internal")


def _local_name(host: str) -> bool:
    name = host.rstrip(".")
    return any(name == s or name.endswith("." + s) for s in _LOCAL_SUFFIXES)


def parse_url(url: str) -> Parsed:
    """Validate a URL WITHOUT any DNS lookup.

    No lookup before the approval: a lookup of <secret>.attacker.example
    would already leak data to the attacker's DNS server.
    """
    if len(url) > MAX_URL_LEN:
        raise Blocked(f"URL longer than {MAX_URL_LEN} characters")
    if any(ord(c) < 0x21 or ord(c) == 0x7F for c in url):
        raise Blocked("whitespace or control characters in URL")
    # The user approves the URL they read, so it must be what is sent. Other
    # characters would go out percent-encoded, and some of them show as
    # nothing at all (zero-width and tag characters): a URL that looks short
    # could carry a long message.
    if not url.isascii():
        raise Blocked("only printable ASCII in a URL: percent-encode other characters (ö is %C3%B6) "
                      "and write a host name with such characters in its xn-- form")
    parts = urlsplit(url)
    if parts.scheme not in ("http", "https"):
        raise Blocked(f"scheme {parts.scheme!r} not allowed")
    if parts.username or parts.password:
        raise Blocked("credentials in URL not allowed")
    host = parts.hostname
    if not host:
        raise Blocked("missing host")
    try:
        host = host.encode("idna").decode("ascii")  # checks the length of the labels
    except UnicodeError as e:
        raise Blocked(f"invalid host name: {e}") from e
    # the host is the line of the dialog that counts: nothing in it that
    # could read as the end of the name (a backslash, %, quotes)
    if ":" not in host and not _HOST_NAME.fullmatch(host):
        raise Blocked("invalid host name: only letters, digits, '-' and '.'")
    if _local_name(host):
        raise Blocked(f"{host} is a local name, never a public page")
    try:
        port = parts.port
    except ValueError as e:
        raise Blocked(f"invalid port: {e}") from e
    if port is None:
        port = 443 if parts.scheme == "https" else 80
    elif port == 0:  # would silently become the default port
        raise Blocked("invalid port: 0")
    try:
        literal = ipaddress.ip_address(host)
    except ValueError:
        literal = None
    if is_llm_host(host):
        raise Blocked(f"{host} is the LLM server: the model is reached only through the LLM gateway, "
                      "research_fetch does not read from it")
    if literal is not None and not literal.is_global:
        raise Blocked(f"non-public address {host}")
    if literal is None and ":" in host:
        raise Blocked("invalid host name")
    return Parsed(url=url, host=host, port=port)


# The way out. In the container the fetcher has no route to the outside and
# no DNS: its networks are internal. OCBOX_FETCH_EGRESS ("host:port") names
# the egress container (egress.py), which resolves names for it and tunnels
# to public addresses only. The checks in this file stay as they are; the
# egress repeats the one for the address, outside this process. Without the
# variable (unit tests, a run by hand) the fetcher resolves and connects
# itself.
EGRESS = os.environ.get("OCBOX_FETCH_EGRESS", "").strip()


def _egress_addr(egress: str) -> tuple[str, int]:
    host, _, port = egress.rpartition(":")
    return host, int(port)


def _resolve(host: str, port: int) -> list[str]:
    if EGRESS:
        return _resolve_egress(EGRESS, host, port)
    infos = socket.getaddrinfo(host, port, type=socket.SOCK_STREAM)
    return [info[4][0] for info in infos]


def _resolve_egress(egress: str, host: str, port: int) -> list[str]:
    """The addresses of a name, asked from the egress container."""
    conn = http.client.HTTPConnection(*_egress_addr(egress), timeout=15)
    try:
        conn.request("GET", "/resolve?" + urlencode({"host": host, "port": port}))
        resp = conn.getresponse()
        answer = json.loads(resp.read(65536))
        ips = [ip for ip in answer.get("addresses", []) if isinstance(ip, str)]
    except (OSError, http.client.HTTPException, ValueError, AttributeError) as e:
        raise socket.gaierror(f"the fetcher egress did not answer ({e})") from e
    finally:
        conn.close()
    if not ips:
        raise socket.gaierror(str(answer.get("error") or "no address"))
    return ips


class EgressBackend(httpcore.AsyncNetworkBackend):
    """Connections of httpx through the egress container: instead of a TCP
    connection to an address, a tunnel to it (CONNECT). For http and https
    alike, so the egress only ever sees an address and a port."""

    def __init__(self, egress: str, inner: httpcore.AsyncNetworkBackend | None = None):
        self.egress = _egress_addr(egress)
        self.inner = inner or httpcore.AnyIOBackend()

    async def connect_tcp(self, host, port, timeout=None, local_address=None, socket_options=None):
        stream = await self.inner.connect_tcp(*self.egress, timeout=timeout, socket_options=socket_options)
        try:
            target = f"[{host}]:{port}" if ":" in host else f"{host}:{port}"
            await stream.write(f"CONNECT {target} HTTP/1.1\r\nHost: {target}\r\n\r\n".encode(), timeout=timeout)
            answer = b""
            while b"\r\n\r\n" not in answer:
                chunk = await stream.read(4096, timeout=timeout)
                if not chunk or len(answer) > 8192:
                    raise httpcore.ConnectError("the fetcher egress closed the connection")
                answer += chunk
            head, _, rest = answer.partition(b"\r\n\r\n")
            status = head.split(b"\r\n", 1)[0].split(b" ")
            if len(status) > 1 and status[1] == b"200" and not rest:
                return stream
            while len(rest) < 4096 and (chunk := await stream.read(4096, timeout=timeout)):
                rest += chunk
            try:
                reason = str(json.loads(rest)["error"])
            except (ValueError, KeyError, TypeError):
                reason = head.split(b"\r\n", 1)[0].decode("latin-1")
            if len(status) > 1 and status[1] == b"403":
                raise Blocked(reason)
            raise httpcore.ConnectError(f"fetcher egress: {reason}")
        except BaseException:
            await stream.aclose()
            raise

    async def sleep(self, seconds: float) -> None:
        await self.inner.sleep(seconds)


def http_client(egress: str | None = None, **kwargs) -> httpx.AsyncClient:
    """The client for pages and the search API: no redirects on its own, no
    proxy or .netrc from the environment, the certificate store of the image
    and, in the container, every connection through the egress."""
    transport = httpx.AsyncHTTPTransport(verify=TLS_VERIFY, trust_env=False)
    egress = EGRESS if egress is None else egress
    if egress:
        # httpx has no parameter for the network backend: replace its pool by
        # one that has ours (test_server.Egress fails if httpx changes here)
        transport._pool = httpcore.AsyncConnectionPool(  # noqa: SLF001
            ssl_context=transport._pool._ssl_context,  # noqa: SLF001
            max_connections=10, max_keepalive_connections=0,
            http1=True, http2=False, network_backend=EgressBackend(egress))
    return httpx.AsyncClient(timeout=TIMEOUT, follow_redirects=False, trust_env=False, transport=transport, **kwargs)


def resolve_target(p: Parsed, resolve=_resolve) -> Target:
    """Resolve the host to ONE checked public IP (the one we connect to)."""
    try:
        ips = resolve(p.host, p.port)
    except socket.gaierror as e:
        raise Blocked(f"cannot resolve {p.host}: {e}") from e
    if not ips:
        raise Blocked(f"cannot resolve {p.host}")
    for ip in ips:
        if not ipaddress.ip_address(ip.split("%")[0]).is_global:
            raise Blocked(f"{p.host} resolves to non-public address {ip}")
    return Target(url=p.url, host=p.host, port=p.port, ip=ips[0])


def check_url(url: str, resolve=_resolve) -> Target:
    return resolve_target(parse_url(url), resolve)


def pinned_request(client: httpx.AsyncClient, t: Target, method: str = "GET", **kwargs) -> httpx.Request:
    """A request to the checked IP; Host header and TLS SNI/certificate check use the name."""
    parts = urlsplit(t.url)
    ip = f"[{t.ip}]" if ":" in t.ip else t.ip
    netloc = ip if parts.port is None else f"{ip}:{t.port}"
    pinned = parts._replace(netloc=netloc).geturl()
    name = f"[{t.host}]" if ":" in t.host else t.host  # an IPv6 literal needs its brackets (RFC 9110)
    host_header = name if parts.port is None else f"{name}:{t.port}"
    headers = {"Host": host_header, **kwargs.pop("headers", {})}
    return client.build_request(method, pinned, headers=headers,
                                extensions={"sni_hostname": t.host}, **kwargs)


def _duration(seconds: float) -> str:
    if seconds >= 3600:
        return f"{seconds / 3600:g} h"
    if seconds >= 60:
        return f"{seconds / 60:g} min"
    return f"{seconds:g} s"


async def _approve(question: dict) -> None:
    what = log_url(question["url"]) if question.get("url") else f"search {log_query(question.get('query', ''))}"
    question = {**question, "log": what}
    client = question.get("client") or "?"
    log.info("asking the host: %s (from %s)", what, client)
    try:
        allowed = await asyncio.wait_for(approvals.ask(question), APPROVE_TIMEOUT or None)
    except asyncio.TimeoutError:
        # "(from ...)" at the end: ocbox sums up denied and unanswered
        # requests per session from these lines
        log.info("no answer: %s (from %s)", what, client)
        raise NoAnswer(f"the user did not answer the approval request on the host within {_duration(APPROVE_TIMEOUT)} "
                       "(probably away from the computer). This is not a denial: you may retry the "
                       "same request later or ask the user.") from None
    except asyncio.CancelledError:
        log.info("cancelled while waiting for approval: %s (from %s)", what, client)
        raise
    log.info("%s: %s (from %s)", "approved" if allowed else "denied", what, client)
    if not allowed:
        raise Denied("the user denied this request on the host. Do not retry it; continue without it "
                     "or ask the user what to use instead.")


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


async def _read_limited(resp: httpx.Response) -> None:
    """Read a streamed response body, at most MAX_BYTES (Blocked beyond).

    The size is checked after each piece is unpacked. One compression makes
    at most about 1000 times as much of a piece, a second one on top 1000
    times that: a few hundred bytes would fill the memory of this container."""
    packed = [e for e in resp.headers.get_list("content-encoding", split_commas=True)
              if e.strip().lower() not in ("", "identity")]
    if len(packed) > 1:
        raise Blocked("response compressed more than once")
    body = bytearray()
    async for chunk in resp.aiter_bytes():
        body.extend(chunk)
        if len(body) > MAX_BYTES:
            raise Blocked(f"response larger than {MAX_BYTES} bytes")
    resp._content = bytes(body)  # noqa: SLF001 - keep decoded access (.text, .json())


# The charsets a page may name, by their Python names: those of the web
# (WHATWG Encoding Standard). Python knows more, and not all of them are made
# for text of this size: decoding "punycode" takes time that grows with the
# square of the length, minutes for a page, and this process would answer
# nobody meanwhile.
CHARSETS = frozenset("""
    ascii utf-8 utf-8-sig utf-16 utf-16-le utf-16-be
    iso8859-1 iso8859-2 iso8859-3 iso8859-4 iso8859-5 iso8859-6 iso8859-7 iso8859-8 iso8859-9 iso8859-10
    iso8859-11 iso8859-13 iso8859-14 iso8859-15 iso8859-16
    cp1250 cp1251 cp1252 cp1253 cp1254 cp1255 cp1256 cp1257 cp1258 cp866 cp874 tis-620
    koi8-r koi8-u mac-roman mac-cyrillic
    gb2312 gbk gb18030 big5 big5hkscs euc_jp iso2022_jp shift_jis cp932 euc_kr cp949
""".split())
_CHARSET = re.compile(r";\s*charset\s*=\s*[\"']?([A-Za-z0-9._:-]{1,40})", re.IGNORECASE)


def body_text(resp: httpx.Response) -> str:
    """The body as text, in the charset its server names if that is one of
    CHARSETS, else as UTF-8. Bytes that do not fit become U+FFFD. Not
    resp.text: that takes any codec Python has."""
    name = "utf-8"
    if m := _CHARSET.search(resp.headers.get("content-type", "")):
        try:
            name = codecs.lookup(m[1]).name
        except LookupError:
            pass
    return resp.content.decode(name if name in CHARSETS else "utf-8", "replace")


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


_extract_slots: tuple[asyncio.AbstractEventLoop, asyncio.Semaphore] | None = None


def _extract_slot() -> asyncio.Semaphore:
    global _extract_slots
    loop = asyncio.get_running_loop()
    if _extract_slots is None or _extract_slots[0] is not loop:
        _extract_slots = (loop, asyncio.Semaphore(EXTRACT_PARALLEL))
    return _extract_slots[1]


async def _run_worker(proc: asyncio.subprocess.Process, payload: bytes) -> tuple[bytes, int]:
    """Write the page to the worker and read its text (at most
    EXTRACT_MAX_OUT bytes: the worker is not trusted to stop)."""
    async def feed() -> None:
        try:
            proc.stdin.write(payload)
            await proc.stdin.drain()
        except OSError:
            pass  # the worker died early; its exit code says so
        finally:
            proc.stdin.close()

    feeder = asyncio.create_task(feed())
    try:
        out = bytearray()
        while chunk := await proc.stdout.read(65536):
            out.extend(chunk)
            if len(out) > EXTRACT_MAX_OUT:
                raise ValueError(f"more than {EXTRACT_MAX_OUT} bytes of text")
        await feeder
        return bytes(out), await proc.wait()
    finally:
        feeder.cancel()


async def extract_markdown(html: str, url: str) -> str | None:
    """The readable text of an HTML page as markdown, or None if there is
    none or the parser failed.

    The parser (trafilatura, lxml) never runs in this process, which holds
    the search API key and the approval socket: each page goes to a new
    process that has given up network, other processes and writing to files
    before it reads the page (extract_worker.py). A page that breaks its
    parser therefore breaks that one process; the caller then returns the
    page unparsed. The worker gets an empty environment and no stderr (it
    could write lines into our log, which ocbox reads)."""
    payload = (" ".join(url.split()) + "\n").encode("utf-8", "replace") + html.encode("utf-8", "replace")
    async with _extract_slot():
        try:
            proc = await asyncio.create_subprocess_exec(
                sys.executable, "-I", "-B", EXTRACT_WORKER, env={},
                stdin=asyncio.subprocess.PIPE, stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.DEVNULL)
        except OSError as e:
            log.warning("parser not started (%s): page returned unparsed: %s", e, log_url(url))
            return None
        try:
            out, code = await asyncio.wait_for(_run_worker(proc, payload), EXTRACT_TIMEOUT)
        except asyncio.TimeoutError:
            log.warning("parser took longer than %s: page returned unparsed: %s", _duration(EXTRACT_TIMEOUT), log_url(url))
            return None
        except ValueError as e:
            log.warning("parser stopped (%s): page returned unparsed: %s", e, log_url(url))
            return None
        finally:
            if proc.returncode is None:
                try:
                    proc.kill()
                except ProcessLookupError:
                    pass
                await proc.wait()
    if code == EXIT_NO_ISOLATION:
        log.warning("parser isolation not available on this system: page returned unparsed: %s", log_url(url))
        return None
    if code != 0:
        log.warning("parser failed (exit %s): page returned unparsed: %s", code, log_url(url))
        return None
    return out.decode("utf-8", "replace") or None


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


# characters without a visible form that are not in the categories below:
# combining grapheme joiner, Hangul and Khmer fillers, Mongolian variation
# selectors, the blank Braille pattern
_INVISIBLE = frozenset([0x034F, 0x115F, 0x1160, 0x17B4, 0x17B5, 0x180B, 0x180C, 0x180D, 0x180F,
                        0x2800, 0x3164, 0xFFA0])


def _invisible(c: str) -> bool:
    """A character a reader does not see: control and format characters
    (zero-width, direction overrides, tag characters, soft hyphen), private
    use, unassigned, separators and spaces other than U+0020, variation
    selectors."""
    o = ord(c)
    if c == " ":
        return False
    return (unicodedata.category(c) in ("Cc", "Cf", "Cs", "Co", "Cn", "Zs", "Zl", "Zp")
            or 0xFE00 <= o <= 0xFE0F or 0xE0100 <= o <= 0xE01EF or o in _INVISIBLE)


def check_query(query: str) -> str:
    query = " ".join(query.split())  # newlines/tabs -> spaces, shown as one line
    if not query:
        raise Blocked("empty search query")
    if len(query) > MAX_QUERY_LEN:
        raise Blocked(f"search query longer than {MAX_QUERY_LEN} characters")
    if any(ord(c) < 0x20 or ord(c) == 0x7F for c in query):
        raise Blocked("control characters in search query")
    # the user approves the query they read: nothing in it that shows as
    # nothing (it would reach the search provider all the same)
    hidden = sorted({f"U+{ord(c):04X}" for c in query if _invisible(c)})
    if hidden:
        raise Blocked(f"invisible characters in search query ({', '.join(hidden[:5])}): remove them")
    return query


# Search provider adapters. A request adapter returns the keyword arguments for
# pinned_request (method, json or params, headers); a result adapter turns the
# provider's JSON answer into (title, url, snippet) tuples.
SEARCH_REQUEST = {
    "tavily": lambda q, n, key: {"method": "POST", "headers": {"Authorization": f"Bearer {key}"}, "json": {
        "query": q, "max_results": n, "search_depth": "basic", "include_answer": False}},
    "brave": lambda q, n, key: {"method": "GET", "params": {"q": q, "count": n}, "headers": {
        "X-Subscription-Token": key, "Accept": "application/json"}},
    "exa": lambda q, n, key: {"method": "POST", "headers": {"x-api-key": key}, "json": {
        "query": q, "numResults": n, "type": "auto", "contents": {"highlights": True}}},
    "kagi": lambda q, n, key: {"method": "POST", "headers": {"Authorization": f"Bearer {key}"}, "json": {
        "query": q, "limit": n}},
}


def _items(value) -> list:
    return [r for r in value if isinstance(r, dict)] if isinstance(value, list) else []


def _sub(data, key):
    return data.get(key) if isinstance(data, dict) else None


def _exa_snippet(r: dict) -> str:
    highlights = [h for h in (r.get("highlights") or []) if isinstance(h, str)]
    return " … ".join(highlights) if highlights else (r.get("text") or r.get("summary") or "")


SEARCH_RESULTS = {
    "tavily": lambda d: [(r.get("title"), r.get("url"), r.get("content")) for r in _items(_sub(d, "results"))],
    "brave": lambda d: [(r.get("title"), r.get("url"), r.get("description"))
                        for r in _items(_sub(_sub(d, "web"), "results"))],
    "exa": lambda d: [(r.get("title"), r.get("url"), _exa_snippet(r)) for r in _items(_sub(d, "results"))],
    "kagi": lambda d: [(r.get("title"), r.get("url"), r.get("snippet"))
                       for r in _items(_sub(_sub(d, "data"), "search"))],
}

_TAG = re.compile(r"<[^>]{0,200}>")


def _text(value) -> str:
    """Plain one-line text from an API field (Brave marks hits with <strong>)."""
    if not isinstance(value, str):
        return ""
    return " ".join(_TAG.sub("", value).split())


def search_provider() -> str:
    return os.environ.get("OCBOX_SEARCH_PROVIDER", "").strip().lower()


def search_unavailable() -> str:
    """Why web search cannot work with the current environment ("" = it can)."""
    provider = search_provider()
    if not provider:
        return ("web search is not configured (OCBOX_SEARCH_PROVIDER and OCBOX_SEARCH_API_KEY in "
                "~/.config/opencode-sandbox/env on the host, or `ocbox setup`)")
    if provider not in SEARCH_URLS:
        return (f"unknown search provider {provider!r} (OCBOX_SEARCH_PROVIDER on the host: "
                f"{', '.join(SEARCH_URLS)})")
    if not os.environ.get("OCBOX_SEARCH_API_KEY", "").strip():
        return ("web search is not configured (OCBOX_SEARCH_API_KEY in "
                "~/.config/opencode-sandbox/env on the host, then `ocbox down && ocbox up`)")
    return ""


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
