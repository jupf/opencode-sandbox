#!/usr/bin/env python3
"""The fetcher's only way out (container ocbox-fetch-egress).

The fetcher (server.py) refuses non-public addresses itself. That check is
code in the process that reads pages from the whole web: whoever takes the
fetcher over is past it and would reach the local network, the host and
metadata endpoints. So the fetcher has no route out at all (its networks are
internal) and no DNS. It asks this small program, which runs in a container
of its own and holds nothing: no search key, no approval socket, no session
network.

Two things it does, nothing else:

  GET /resolve?host=<name>&port=<port>
      the IPv4 addresses of a name, as JSON {"addresses": [...]}. The fetcher
      has no DNS of its own. A name with an address that is not public gets
      no addresses, only an error: what a name of the local network resolves
      to is nothing the fetcher has to know.

  CONNECT <ip>:<port>
      a TCP tunnel to an address, never to a name. The address is the one the
      fetcher checked and pinned; it is checked here again, at the moment of
      connecting, and refused unless it is public. A name is refused: between
      a check and the connect it could resolve to something else. Ports of
      services that are not the web (mail, SSH, DNS, ...) are refused too.

IPv4 only, although the network of this container can have IPv6 (for the LLM
gateway and the proxy). An IPv6 address does not show whether it leads into
the local network: hosts there usually have addresses of the public range
too, and NAT64 gives a private IPv4 address one with any prefix.

Standard library only. Environment:
  EGRESS_PORT          8001
  EGRESS_MAX_TUNNELS   open tunnels at a time (64)
  EGRESS_IDLE          seconds a tunnel may be silent (120)
"""
from __future__ import annotations

import asyncio
import ipaddress
import json
import logging
import os
import socket
from urllib.parse import parse_qs, urlsplit

PORT = int(os.environ.get("EGRESS_PORT", 8001))
MAX_TUNNELS = max(1, int(os.environ.get("EGRESS_MAX_TUNNELS", 64)))
IDLE = float(os.environ.get("EGRESS_IDLE", 120))
HEAD_MAX = 4096  # request line and headers
HEAD_TIMEOUT = 10.0
CONNECT_TIMEOUT = 10.0

# Ports of services that are not the web. The fetcher asks for http and https
# on whatever port a URL names; a fetcher that was taken over would use the
# tunnel for anything. Mail, remote shells, name service, file sharing and
# databases get no tunnel.
NOT_WEB_PORTS = frozenset({
    7, 9, 13, 19, 20, 21, 22, 23, 25, 37, 43, 53, 69, 79, 110, 111, 113, 119, 123, 135, 137, 138, 139, 143, 161, 179,
    389, 445, 465, 512, 513, 514, 515, 587, 636, 853, 873, 993, 995, 1433, 1521, 2049, 3306, 3389, 5432, 5900, 6379,
    6667, 6697, 11211, 27017,
})

log = logging.getLogger("egress")
_tunnels = 0


# Public IPv6 addresses are all in here. What Python calls "global" outside
# of it is an old way to write an IPv4 address (::10.0.0.1, ::ffff:0:10.0.0.1)
# or a retired range (site-local fec0::/10).
_V6_UNICAST = ipaddress.ip_network("2000::/3")
_NAT64 = ipaddress.ip_network("64:ff9b::/96")
# "Global" for Python, but no web server lives there: protocol assignments
# (192.0.0.9, 192.0.0.10) and the retired 6to4 relays.
_V4_SPECIAL = (ipaddress.ip_network("192.0.0.0/24"), ipaddress.ip_network("192.88.99.0/24"))


def public(ip: str) -> bool:
    """Whether an address is one of the public internet. An IPv4 address
    wrapped in IPv6 (::ffff:10.0.0.1, 64:ff9b::/96, 6to4, Teredo) counts as
    the IPv4 address inside: the connection would end up there."""
    try:
        addr = ipaddress.ip_address(ip)
    except ValueError:
        return False
    if isinstance(addr, ipaddress.IPv6Address):
        inner = addr.ipv4_mapped or addr.sixtofour or (addr.teredo[1] if addr.teredo else None)
        if inner is None and addr in _NAT64:
            inner = ipaddress.IPv4Address(int(addr) & 0xFFFFFFFF)
        if inner is None and addr not in _V6_UNICAST:
            return False
        if inner is not None:
            addr = inner
    if isinstance(addr, ipaddress.IPv4Address) and any(addr in net for net in _V4_SPECIAL):
        return False
    # multicast counts as "global" for Python; there is nothing to fetch there
    return addr.is_global and not addr.is_multicast


def parse_target(target: str) -> tuple[str, int]:
    """'1.2.3.4:443' or '[2001:db8::1]:443' -> (ip, port). ValueError for a
    name, a bad address or a bad port."""
    host, sep, port = target.rpartition(":")
    if not sep or not port.isascii() or not port.isdigit():
        raise ValueError("no port")
    if host.startswith("[") and host.endswith("]"):
        host = host[1:-1]
    ip = str(ipaddress.ip_address(host))  # ValueError for a name
    if not 0 < int(port) < 65536:
        raise ValueError("bad port")
    return ip, int(port)


def _resolve(host: str, port: int) -> list[str]:
    infos = socket.getaddrinfo(host, port, type=socket.SOCK_STREAM)
    return list(dict.fromkeys(info[4][0] for info in infos))


def _answer(writer: asyncio.StreamWriter, status: str, body: dict) -> None:
    data = json.dumps(body).encode()
    writer.write(f"HTTP/1.1 {status}\r\nContent-Type: application/json\r\nContent-Length: {len(data)}\r\n"
                 "Connection: close\r\n\r\n".encode() + data)


async def _pipe(reader: asyncio.StreamReader, writer: asyncio.StreamWriter) -> None:
    try:
        while data := await asyncio.wait_for(reader.read(65536), IDLE):
            writer.write(data)
            await writer.drain()
    except (asyncio.TimeoutError, OSError):
        pass
    finally:
        try:
            writer.close()
        except OSError:
            pass


async def _tunnel(target: str, reader: asyncio.StreamReader, writer: asyncio.StreamWriter) -> None:
    global _tunnels
    try:
        ip, port = parse_target(target)
    except ValueError:
        log.info("refused %s: not an address", target[:80])
        return _answer(writer, "403 Forbidden", {"error": "only tunnels to an IP address and a port"})
    if not public(ip):
        log.info("refused %s port %d: non-public address", ip, port)
        return _answer(writer, "403 Forbidden", {"error": f"non-public address {ip}"})
    if ":" in ip:
        log.info("refused %s port %d: IPv6", ip, port)
        return _answer(writer, "403 Forbidden", {"error": "only tunnels over IPv4"})
    if port in NOT_WEB_PORTS:
        log.info("refused %s port %d: not a port for the web", ip, port)
        return _answer(writer, "403 Forbidden", {"error": f"port {port} is not a port for the web"})
    if _tunnels >= MAX_TUNNELS:
        log.info("refused %s port %d: %d tunnels open", ip, port, _tunnels)
        return _answer(writer, "503 Service Unavailable", {"error": "too many open tunnels"})
    _tunnels += 1
    try:
        try:
            up_reader, up_writer = await asyncio.wait_for(asyncio.open_connection(ip, port), CONNECT_TIMEOUT)
        except (OSError, asyncio.TimeoutError) as e:
            log.info("failed %s port %d: %s", ip, port, e or type(e).__name__)
            return _answer(writer, "502 Bad Gateway", {"error": f"cannot connect to {ip} port {port}"})
        log.info("tunnel %s port %d", ip, port)
        writer.write(b"HTTP/1.1 200 Connection established\r\n\r\n")
        await writer.drain()
        # both directions; when one ends, the other is closed as well
        tasks = [asyncio.create_task(_pipe(reader, up_writer)), asyncio.create_task(_pipe(up_reader, writer))]
        try:
            await asyncio.wait(tasks, return_when=asyncio.FIRST_COMPLETED)
        finally:
            for t in tasks:
                t.cancel()
            await asyncio.gather(*tasks, return_exceptions=True)
            up_writer.close()
    finally:
        _tunnels -= 1


async def _lookup(target: str, writer: asyncio.StreamWriter) -> None:
    parts = urlsplit(target)
    query = parse_qs(parts.query)
    host = (query.get("host") or [""])[0]
    port = (query.get("port") or ["443"])[0]
    if parts.path != "/resolve" or not host or len(host) > 253 or not port.isdigit() or not 0 < int(port) < 65536:
        return _answer(writer, "400 Bad Request", {"error": "GET /resolve?host=<name>&port=<port>"})
    try:
        ips = await asyncio.wait_for(asyncio.to_thread(_resolve, host, int(port)), CONNECT_TIMEOUT)
    except (OSError, UnicodeError, asyncio.TimeoutError) as e:
        return _answer(writer, "200 OK", {"addresses": [], "error": str(e) or type(e).__name__})
    if not all(public(ip.split("%")[0]) for ip in ips):
        log.info("resolve %s: non-public address", host[:80])
        return _answer(writer, "200 OK", {"addresses": [], "error": "the name has a non-public address"})
    ips = [ip for ip in ips if ":" not in ip]
    if not ips:
        return _answer(writer, "200 OK", {"addresses": [], "error": "the name has no IPv4 address"})
    _answer(writer, "200 OK", {"addresses": ips})


async def handle(reader: asyncio.StreamReader, writer: asyncio.StreamWriter) -> None:
    try:
        try:
            head = await asyncio.wait_for(reader.readuntil(b"\r\n\r\n"), HEAD_TIMEOUT)
        except (asyncio.IncompleteReadError, asyncio.LimitOverrunError, asyncio.TimeoutError, OSError):
            return
        try:
            method, target, _ = head.split(b"\r\n", 1)[0].decode("ascii").split(" ")
        except ValueError:  # also UnicodeDecodeError
            return _answer(writer, "400 Bad Request", {"error": "bad request line"})
        if method == "CONNECT":
            await _tunnel(target, reader, writer)
        elif method == "GET":
            await _lookup(target, writer)
        else:
            _answer(writer, "405 Method Not Allowed", {"error": "CONNECT or GET /resolve"})
    finally:
        try:
            await writer.drain()
            writer.close()
        except OSError:
            pass


async def serve(host: str = "0.0.0.0", port: int = PORT) -> asyncio.Server:
    return await asyncio.start_server(handle, host, port, limit=HEAD_MAX)


async def main() -> None:
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(message)s")
    server = await serve()
    log.info("fetcher egress on port %d", PORT)
    async with server:
        await server.serve_forever()


if __name__ == "__main__":
    asyncio.run(main())
