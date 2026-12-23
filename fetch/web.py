"""Which URLs the fetcher takes, and how it reaches them.

A URL is checked before anyone is asked (parse_url), its name is resolved
once and the request goes to that address (resolve_target, pinned_request),
through the egress container when there is one (EgressBackend). What comes
back is limited in size and in how it is decoded (_read_limited, body_text)."""
from __future__ import annotations

import codecs
import http.client
import ipaddress
import json
import os
import re
import socket
import ssl
from dataclasses import dataclass
from urllib.parse import quote, urlencode, urlsplit

import httpcore
import httpx

from base import Blocked

MAX_BYTES = int(os.environ.get("FETCH_MAX_BYTES", 3 * 1024 * 1024))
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
    if literal is not None and literal.version == 6:
        raise Blocked(f"{host} is an IPv6 address, the web tools connect only over IPv4")  # see egress.py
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
    host_header = t.host if parts.port is None else f"{t.host}:{t.port}"
    headers = {"Host": host_header, **kwargs.pop("headers", {})}
    return client.build_request(method, pinned, headers=headers,
                                extensions={"sni_hostname": t.host}, **kwargs)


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
