"""Research fetcher MCP server for the OpenCode sandbox.

One tool, ``fetch``: GET a public http(s) URL and return readable text.

Restrictions (the point of this container):
  * GET only, no request body, no caller-controlled headers or cookies
  * only public IP addresses (no RFC1918, loopback, link-local, ...), checked
    for the initial URL and every redirect -> no access to internal/private networks
  * size, time and redirect limits
  * every request is logged to stdout (docker logs oc-fetch)

Known gap (prototype): DNS is resolved for the check and again by httpx, so a
DNS-rebinding attacker could race it. Pinning the resolved IP closes that.
"""

from __future__ import annotations

import ipaddress
import logging
import os
import socket
from urllib.parse import urljoin, urlsplit

import httpx
import trafilatura
from mcp.server.fastmcp import FastMCP

MAX_BYTES = int(os.environ.get("FETCH_MAX_BYTES", 3 * 1024 * 1024))
MAX_REDIRECTS = 5
TIMEOUT = httpx.Timeout(20.0, connect=10.0)
USER_AGENT = "opencode-sandbox-research/0.1 (+docs lookup)"
DEFAULT_MAX_CHARS = 20_000

logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
log = logging.getLogger("oc-fetch")

mcp = FastMCP(
    "research",
    instructions=(
        "Fetch public documentation/API pages that are not reachable from the "
        "sandbox network. GET only. Use it for reading docs, never for sending data."
    ),
    host="0.0.0.0",
    port=8000,
)


class Blocked(Exception):
    pass


def _check_url(url: str) -> None:
    parts = urlsplit(url)
    if parts.scheme not in ("http", "https"):
        raise Blocked(f"scheme {parts.scheme!r} not allowed")
    if parts.username or parts.password:
        raise Blocked("credentials in URL not allowed")
    host = parts.hostname
    if not host:
        raise Blocked("missing host")
    port = parts.port or (443 if parts.scheme == "https" else 80)
    try:
        infos = socket.getaddrinfo(host, port, type=socket.SOCK_STREAM)
    except socket.gaierror as e:
        raise Blocked(f"cannot resolve {host}: {e}") from e
    for info in infos:
        ip = ipaddress.ip_address(info[4][0])
        if not ip.is_global:
            raise Blocked(f"{host} resolves to non-public address {ip}")


def _get(url: str) -> httpx.Response:
    with httpx.Client(timeout=TIMEOUT, follow_redirects=False,
                      headers={"User-Agent": USER_AGENT, "Accept": "text/html,text/plain,application/json,*/*;q=0.5"}) as client:
        for _ in range(MAX_REDIRECTS + 1):
            _check_url(url)
            with client.stream("GET", url) as resp:
                if resp.is_redirect:
                    url = urljoin(url, resp.headers.get("location", ""))
                    log.info("redirect -> %s", url)
                    continue
                body = bytearray()
                for chunk in resp.iter_bytes():
                    body.extend(chunk)
                    if len(body) > MAX_BYTES:
                        raise Blocked(f"response larger than {MAX_BYTES} bytes")
                resp._content = bytes(body)  # noqa: SLF001 - keep decoded access
                return resp
        raise Blocked("too many redirects")


@mcp.tool()
def fetch(url: str, max_chars: int = DEFAULT_MAX_CHARS) -> str:
    """Fetch a public web page (GET) and return it as markdown or plain text.

    Args:
        url: http(s) URL of a public page (documentation, API reference, ...).
        max_chars: truncate the returned text to this many characters.
    """
    log.info("fetch %s", url)
    try:
        resp = _get(url)
    except Blocked as e:
        log.warning("blocked %s: %s", url, e)
        return f"BLOCKED: {e}"
    except httpx.HTTPError as e:
        log.warning("error %s: %s", url, e)
        return f"ERROR: {e}"

    ctype = resp.headers.get("content-type", "").split(";")[0].strip().lower()
    text = resp.text
    if ctype in ("text/html", "application/xhtml+xml"):
        extracted = trafilatura.extract(text, output_format="markdown", include_links=True,
                                        include_tables=True, url=str(resp.url))
        text = extracted or text
    elif not (ctype.startswith("text/") or ctype in ("application/json", "application/xml", "application/yaml")):
        return f"Unsupported content type {ctype!r} ({len(resp.content)} bytes) from {resp.url}"

    max_chars = max(1000, min(int(max_chars), 200_000))
    truncated = len(text) > max_chars
    text = text[:max_chars]
    header = f"URL: {resp.url}\nStatus: {resp.status_code}\nContent-Type: {ctype}\n"
    if truncated:
        header += f"(truncated to {max_chars} characters)\n"
    log.info("ok %s %s %d chars", resp.status_code, resp.url, len(text))
    return header + "\n" + text


if __name__ == "__main__":
    mcp.run(transport="streamable-http")
