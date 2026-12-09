"""Unit tests for the research fetcher (no network needed).

    pip install -r fetch/requirements.txt && python -m unittest discover -s fetch
"""

import asyncio
import json
import os
import tempfile
import unittest

import httpx

import server


def fake_resolve(mapping):
    return lambda host, port: mapping[host]


class CheckURL(unittest.TestCase):
    def test_public_ok_and_pinned(self):
        t = server.check_url("https://docs.example.com/a?b=1", fake_resolve({"docs.example.com": ["93.184.216.34"]}))
        self.assertEqual((t.host, t.ip, t.port), ("docs.example.com", "93.184.216.34", 443))

    def test_private_blocked(self):
        for ip in ["10.0.0.1", "127.0.0.1", "169.254.169.254", "192.168.1.1", "::1", "fd00::1"]:
            with self.assertRaises(server.Blocked, msg=ip):
                server.check_url("http://evil.example/", fake_resolve({"evil.example": ["93.184.216.34", ip]}))

    def test_bad_urls(self):
        r = fake_resolve({"x.example": ["93.184.216.34"]})
        for url in ["ftp://x.example/", "http://u:p@x.example/", "http://x.example/a b",
                    "http://x.example/\x00", "http://x.example/" + "a" * 3000, "http:///nohost"]:
            with self.assertRaises(server.Blocked, msg=url):
                server.check_url(url, r)

    def test_parse_does_no_dns(self):
        # parse_url runs before the approval and must not resolve anything
        import socket as s
        orig = s.getaddrinfo
        s.getaddrinfo = lambda *a, **k: self.fail("DNS lookup before approval")
        try:
            p = server.parse_url("https://secret-data.attacker.example/")
            self.assertEqual(p.host, "secret-data.attacker.example")
            with self.assertRaises(server.Blocked):
                server.parse_url("http://169.254.169.254/latest/meta-data")
        finally:
            s.getaddrinfo = orig

    def test_idna_shown_as_punycode(self):
        t = server.check_url("https://bücher.example/", fake_resolve({"xn--bcher-kva.example": ["93.184.216.34"]}))
        self.assertEqual(t.host, "xn--bcher-kva.example")


class Pinning(unittest.TestCase):
    def test_request_goes_to_checked_ip(self):
        client = httpx.AsyncClient()
        t = server.Target(url="https://docs.example.com/p?q=1", host="docs.example.com", port=443, ip="93.184.216.34")
        req = server.pinned_request(client, t)
        self.assertEqual(str(req.url), "https://93.184.216.34/p?q=1")
        self.assertEqual(req.headers["host"], "docs.example.com")
        self.assertEqual(req.extensions["sni_hostname"], "docs.example.com")

    def test_ipv6_and_port(self):
        client = httpx.AsyncClient()
        t = server.Target(url="http://docs.example.com:8080/", host="docs.example.com", port=8080, ip="2606:2800::1")
        req = server.pinned_request(client, t)
        self.assertEqual(str(req.url), "http://[2606:2800::1]:8080/")
        self.assertEqual(req.headers["host"], "docs.example.com:8080")


class Approval(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.path = os.path.join(self.dir.name, "a.sock")
        self.ap = server.Approvals()
        self.srv = await asyncio.start_unix_server(self.ap.handle_bridge, path=self.path)

    async def asyncTearDown(self):
        self.srv.close()
        await self.srv.wait_closed()
        self.dir.cleanup()

    async def bridge(self, answer):
        """A fake host: answers every request with `answer` (None = never)."""
        reader, writer = await asyncio.open_unix_connection(self.path)

        async def loop():
            while line := await reader.readline():
                req = json.loads(line)
                if answer is not None:
                    writer.write((json.dumps({"id": req["id"], "allow": answer}) + "\n").encode())
                    await writer.drain()
        task = asyncio.create_task(loop())
        await asyncio.sleep(0.05)
        return writer, task

    async def test_no_bridge_denies(self):
        ok, reason = await self.ap.ask("https://x.example/", "x.example")
        self.assertFalse(ok)
        self.assertIn("no approval", reason)

    async def test_allow_and_deny(self):
        w, task = await self.bridge(True)
        self.assertEqual(await self.ap.ask("https://x.example/", "x.example"), (True, "approved on the host"))
        w.close(); task.cancel()
        await asyncio.sleep(0.05)
        w, task = await self.bridge(False)
        self.assertFalse((await self.ap.ask("https://x.example/", "x.example"))[0])
        w.close(); task.cancel()

    async def test_timeout_and_busy(self):
        old = server.APPROVE_TIMEOUT
        server.APPROVE_TIMEOUT = 0.3
        try:
            w, task = await self.bridge(None)
            first = asyncio.create_task(self.ap.ask("https://a.example/", "a.example"))
            await asyncio.sleep(0.05)
            ok, reason = await self.ap.ask("https://b.example/", "b.example")
            self.assertFalse(ok)
            self.assertIn("another URL", reason)
            ok, reason = await first
            self.assertFalse(ok)
            self.assertIn("in time", reason)
            w.close(); task.cancel()
        finally:
            server.APPROVE_TIMEOUT = old

    async def test_bridge_disconnect_denies(self):
        w, task = await self.bridge(None)
        pending = asyncio.create_task(self.ap.ask("https://a.example/", "a.example"))
        await asyncio.sleep(0.05)
        w.close(); task.cancel()
        ok, reason = await pending
        self.assertFalse(ok)
        self.assertIn("went away", reason)


if __name__ == "__main__":
    unittest.main()
