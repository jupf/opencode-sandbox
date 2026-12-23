"""Unit tests for the research fetcher (no network needed).

    pip install --require-hashes -r fetch/requirements.txt && python -m unittest discover -s fetch
"""

import asyncio
import codecs
import collections
import gzip
import json
import os
import shutil
import socket
import subprocess
import sys
import tempfile
import unittest
from types import SimpleNamespace
from unittest import mock

import httpx
import uvicorn

import approval
import base
import extract
import providers
import server
import web


approval.APPROVE_GATHER = 0  # the tests of the queue order send one request at a time


def q(url, host, client=""):
    return {"kind": "fetch", "url": url, "host": host, "client": client}


def fake_resolve(mapping):
    return lambda host, port: mapping[host]


def context(ip, local="127.0.0.1"):
    """What a tool gets for a request from ip that arrived at the address
    local of this container."""
    return SimpleNamespace(request_context=SimpleNamespace(request=SimpleNamespace(
        client=SimpleNamespace(host=ip), scope={"server": (local, 8000)})))


ME = server.Caller("172.18.0.9", socket.if_nametoindex("lo"))  # who context("172.18.0.9") is


class CheckURL(unittest.TestCase):
    def test_public_ok_and_pinned(self):
        t = web.check_url("https://docs.example.com/a?b=1", fake_resolve({"docs.example.com": ["93.184.216.34"]}))
        self.assertEqual((t.host, t.ip, t.port), ("docs.example.com", "93.184.216.34", 443))

    def test_private_blocked(self):
        for ip in ["10.0.0.1", "127.0.0.1", "169.254.169.254", "192.168.1.1", "::1", "fd00::1"]:
            with self.assertRaises(base.Blocked, msg=ip):
                web.check_url("http://evil.example/", fake_resolve({"evil.example": ["93.184.216.34", ip]}))

    def test_bad_urls(self):
        r = fake_resolve({"x.example": ["93.184.216.34"]})
        for url in ["ftp://x.example/", "http://u:p@x.example/", "http://x.example/a b",
                    "http://x.example/\x00", "http://x.example/" + "a" * 3000, "http:///nohost",
                    "http://x.example:0/", "http://x.example:99999/", "http://x.example:abc/"]:
            with self.assertRaises(base.Blocked, msg=url):
                web.check_url(url, r)

    def test_llm_host_blocked(self):
        # the LLM server only through the gateway: refused before any
        # approval or lookup, on every port, also as a redirect target
        orig = web.LLM_HOST
        try:
            web.LLM_HOST = "LLM.Company.example."
            for url in ["https://llm.company.example/v1/models", "http://llm.company.example:8443/",
                        "https://LLM.COMPANY.EXAMPLE./"]:
                with self.assertRaises(base.Blocked, msg=url) as e:
                    web.parse_url(url)
                self.assertIn("LLM server", str(e.exception))
            for url in ["https://company.example/", "https://docs.llm.company.example/",
                        "https://llm.company.example.org/"]:
                self.assertTrue(web.parse_url(url).host, url)
            web.LLM_HOST = "[2606:4700::1]"
            with self.assertRaises(base.Blocked):
                web.parse_url("https://[2606:4700:0::1]/")
            web.LLM_HOST = "93.184.216.34"
            with self.assertRaises(base.Blocked):
                web.parse_url("http://93.184.216.34:8080/")
            web.LLM_HOST = ""
            self.assertEqual(web.parse_url("https://llm.company.example/").host, "llm.company.example")
        finally:
            web.LLM_HOST = orig

    def test_parse_does_no_dns(self):
        # parse_url runs before the approval and must not resolve anything
        import socket as s
        orig = s.getaddrinfo
        s.getaddrinfo = lambda *a, **k: self.fail("DNS lookup before approval")
        try:
            p = web.parse_url("https://secret-data.attacker.example/")
            self.assertEqual(p.host, "secret-data.attacker.example")
            with self.assertRaises(base.Blocked):
                web.parse_url("http://169.254.169.254/latest/meta-data")
        finally:
            s.getaddrinfo = orig

    def test_only_what_the_user_can_read(self):
        # The URL in the dialog is the URL that is sent. A character outside
        # printable ASCII would go out percent-encoded, and some of them show
        # as nothing: 17 tag characters after a short path carry a key.
        r = fake_resolve({"docs.example.com": ["93.184.216.34"], "xn--bcher-kva.example": ["93.184.216.34"]})
        tags = "".join(chr(0xE0000 + ord(c)) for c in "API_KEY=sk-123456")
        for url in ["https://docs.example.com/guide" + tags, "https://docs.example.com/a\u200bb",
                    "https://docs.example.com/\u202egpj", "https://docs.example.com/?q=\u00ad",
                    "https://docs.example.com/x\ufe0f", "https://docs.example.com/\x85",
                    "https://docs.example.com/K\u00f6ln", "https://b\u00fccher.example/"]:
            with self.assertRaises(base.Blocked, msg=ascii(url)):
                web.check_url(url, r)
        # written out, the same pages are fine and shown as sent
        self.assertEqual(web.check_url("https://docs.example.com/K%C3%B6ln", r).url,
                         "https://docs.example.com/K%C3%B6ln")
        self.assertEqual(web.check_url("https://xn--bcher-kva.example/", r).host, "xn--bcher-kva.example")

    def test_host_name_characters(self):
        # the host is the line of the dialog that counts
        for url in ["https://trusted.example.com\\.evil.example/x", "https://a%2eb.example/",
                    "https://a_b.example/", "https://a!b.example/", "https://a$b.example/",
                    "https://a'b.example/", "https://a..b.example/", "https://.example/"]:
            with self.assertRaises(base.Blocked, msg=url):
                web.parse_url(url)
        for url, host in [("https://Docs.Example.com/", "docs.example.com"),
                          ("http://a-b.example.:8080/", "a-b.example."), ("https://1.1.1.1/", "1.1.1.1")]:
            self.assertEqual(web.parse_url(url).host, host)

    def test_ipv6_address_before_the_dialog(self):
        # the way out is IPv4 only (egress.py): no question on the host for a
        # page that could not be fetched anyway
        for url in ["https://[2606:4700::1111]/", "http://[2606:2800::1]:8080/x", "http://[::ffff:93.184.216.34]/"]:
            with self.assertRaises(base.Blocked, msg=url) as cm:
                web.parse_url(url)
            self.assertIn("only over IPv4", str(cm.exception))

    def test_local_names_before_the_dialog(self):
        # never a public page, so no question on the host: localhost in the
        # fetcher is not the sandbox's localhost (where ocbox forward puts ports)
        for url in ["http://localhost:3000/", "http://LOCALHOST/", "http://localhost.:8080/",
                    "http://app.localhost/", "http://printer.local/", "http://nas.home.arpa/",
                    "http://host.docker.internal:3000/", "https://wiki.corp.internal/"]:
            with self.assertRaises(base.Blocked, msg=url) as cm:
                web.parse_url(url)
            self.assertIn("local name", str(cm.exception))
        # only whole labels count
        for url, host in [("https://localhost.example.com/", "localhost.example.com"),
                          ("https://mylocalhost.example/", "mylocalhost.example"),
                          ("https://internal.example.org/", "internal.example.org"),
                          ("https://example.locales/", "example.locales")]:
            self.assertEqual(web.parse_url(url).host, host)

    def test_url_from_a_server_in_ascii(self):
        # a search result or a redirect target: converted, then held to the
        # same rule as a URL of the agent
        for url, want in [
            ("https://docs.example.com/a?b=1#c", "https://docs.example.com/a?b=1#c"),
            ("https://de.example.org/wiki/K\u00f6ln?q=\u00fc#\u00e4", "https://de.example.org/wiki/K%C3%B6ln?q=%C3%BC#%C3%A4"),
            ("https://b\u00fccher.example:8443/x", "https://xn--bcher-kva.example:8443/x"),
            ("https://docs.example.com/a%20b/\u200b", "https://docs.example.com/a%20b/%E2%80%8B"),
        ]:
            self.assertEqual(web.ascii_url(url), want)
            self.assertEqual(web.parse_url(web.ascii_url(url)).url, want)


class Pinning(unittest.TestCase):
    def test_request_goes_to_checked_ip(self):
        client = httpx.AsyncClient()
        t = web.Target(url="https://docs.example.com/p?q=1", host="docs.example.com", port=443, ip="93.184.216.34")
        req = web.pinned_request(client, t)
        self.assertEqual(str(req.url), "https://93.184.216.34/p?q=1")
        self.assertEqual(req.headers["host"], "docs.example.com")
        self.assertEqual(req.extensions["sni_hostname"], "docs.example.com")

    def test_ipv6_and_port(self):
        client = httpx.AsyncClient()
        t = web.Target(url="http://docs.example.com:8080/", host="docs.example.com", port=8080, ip="2606:2800::1")
        req = web.pinned_request(client, t)
        self.assertEqual(str(req.url), "http://[2606:2800::1]:8080/")
        self.assertEqual(req.headers["host"], "docs.example.com:8080")


class Approval(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.path = os.path.join(self.dir.name, "a.sock")
        self.ap = approval.Approvals()
        approval.approvals = self.ap
        self.addCleanup(setattr, approval, "STATUS_FILE", approval.STATUS_FILE)
        approval.STATUS_FILE = os.path.join(self.dir.name, "status.json")
        self.srv = await asyncio.start_unix_server(self.ap.handle_bridge, path=self.path)

    async def asyncTearDown(self):
        self.srv.close()
        self.dir.cleanup()

    async def bridge(self, answer, seen=None):
        """A fake host: answers every request with `answer` (None = never).
        Every message received is appended to `seen`."""
        reader, writer = await asyncio.open_unix_connection(self.path)

        async def loop():
            while line := await reader.readline():
                msg = json.loads(line)
                if seen is not None:
                    seen.append(msg)
                if answer is not None and "url" in msg:
                    writer.write((json.dumps({"id": msg["id"], "allow": answer}) + "\n").encode())
                    await writer.drain()
        task = asyncio.create_task(loop())
        await asyncio.sleep(0.05)
        return writer, task

    async def test_allow_and_deny(self):
        w, task = await self.bridge(True)
        self.assertTrue(await self.ap.ask(q("https://x.example/", "x.example")))
        w.close(); task.cancel()
        await asyncio.sleep(0.05)
        w, task = await self.bridge(False)
        self.assertFalse(await self.ap.ask(q("https://x.example/", "x.example")))
        w.close(); task.cancel()

    async def test_waits_for_a_bridge(self):
        pending = asyncio.create_task(self.ap.ask(q("https://x.example/", "x.example")))
        await asyncio.sleep(0.2)
        self.assertFalse(pending.done(), "must wait while no `ocbox` is running")
        w, task = await self.bridge(True)
        self.assertTrue(await asyncio.wait_for(pending, 2))
        w.close(); task.cancel()

    async def test_second_request_queues(self):
        seen = []
        w, task = await self.bridge(None, seen)  # never answers by itself
        first = asyncio.create_task(self.ap.ask(q("https://a.example/", "a.example")))
        second = asyncio.create_task(self.ap.ask(q("https://b.example/", "b.example")))
        await asyncio.sleep(0.1)
        self.assertEqual([m["host"] for m in seen], ["a.example"], "only one question at a time")
        w.write((json.dumps({"id": seen[0]["id"], "allow": True}) + "\n").encode())
        self.assertTrue(await asyncio.wait_for(first, 2))
        await asyncio.sleep(0.1)
        self.assertEqual([m["host"] for m in seen], ["a.example", "b.example"])
        w.write((json.dumps({"id": seen[1]["id"], "allow": False}) + "\n").encode())
        self.assertFalse(await asyncio.wait_for(second, 2))
        w.close(); task.cancel()

    async def test_bridge_goes_away_next_one_is_asked(self):
        w1, t1 = await self.bridge(None)
        pending = asyncio.create_task(self.ap.ask(q("https://a.example/", "a.example")))
        await asyncio.sleep(0.05)
        w1.close(); t1.cancel()
        await asyncio.sleep(0.1)
        self.assertFalse(pending.done(), "a vanished bridge is not an answer")
        w2, t2 = await self.bridge(True)
        self.assertTrue(await asyncio.wait_for(pending, 2))
        w2.close(); t2.cancel()

    async def test_timeout_gives_no_answer_and_closes_dialog(self):
        seen = []
        w, task = await self.bridge(None, seen)
        old = approval.APPROVE_TIMEOUT
        approval.APPROVE_TIMEOUT = 0.2
        try:
            with self.assertRaises(base.NoAnswer) as cm:
                await approval._approve(server._fetch_question(web.parse_url("https://a.example/"), server.Caller()))
            self.assertIn("not a denial", str(cm.exception))
            await asyncio.sleep(0.05)
            self.assertEqual(seen[-1], {"id": seen[0]["id"], "cancel": True})
        finally:
            approval.APPROVE_TIMEOUT = old
            w.close(); task.cancel()

    async def test_client_ip_is_forwarded(self):
        seen = []
        w, task = await self.bridge(True, seen)
        await approval._approve(server._fetch_question(web.parse_url("https://a.example/"), server.Caller("172.18.0.5")))
        self.assertEqual(seen[0]["client"], "172.18.0.5")
        w.close(); task.cancel()

    async def test_fetch_tool_sends_caller_ip(self):
        """End to end through the tool function: caller IP reaches the host,
        approval comes before any DNS lookup."""
        seen = []
        w, task = await self.bridge(True, seen)
        ctx = context("172.18.0.7")
        orig = server.resolve_target

        def no_dns(p, resolve=None):
            self.assertEqual(len(seen), 1, "DNS lookup before the approval")
            raise base.Blocked("no DNS in tests")
        server.resolve_target = no_dns
        try:
            out = await server.fetch("https://docs.example.com/x", ctx)
        finally:
            server.resolve_target = orig
        self.assertEqual(out, "BLOCKED: no DNS in tests")
        self.assertEqual(seen[0]["client"], "172.18.0.7")
        w.close(); task.cancel()

    async def answer_until_done(self, w, seen, tasks):
        """Answer the questions as they come until every task has its answer.
        A fixed number of rounds needs each next question within one round,
        which a busy machine does not manage."""
        done = asyncio.gather(*tasks)
        deadline = asyncio.get_running_loop().time() + 20
        while not done.done() and asyncio.get_running_loop().time() < deadline:
            await self.answer_all(w, seen)
            await asyncio.sleep(0.05)
        await asyncio.wait_for(done, 2)

    async def answer_all(self, w, seen, allow=True):
        """Answer every question seen so far that has no answer yet."""
        for m in seen:
            if "url" in m and not m.get("_answered"):
                m["_answered"] = True
                w.write((json.dumps({"id": m["id"], "allow": allow}) + "\n").encode())
        await w.drain()

    async def test_stays_with_one_session_then_switches(self):
        """Up to APPROVE_STREAK questions in a row from one session, then the
        next session with waiting requests."""
        seen = []
        w, task = await self.bridge(None, seen)
        old = approval.APPROVE_STREAK
        approval.APPROVE_STREAK = 2
        try:
            tasks = [asyncio.create_task(self.ap.ask(q(f"https://a{i}.example/", f"a{i}.example", "A"))) for i in range(4)]
            await asyncio.sleep(0.05)
            tasks += [asyncio.create_task(self.ap.ask(q(f"https://b{i}.example/", f"b{i}.example", "B"))) for i in range(2)]
            await self.answer_until_done(w, seen, tasks)
            order = [m["host"][0].upper() for m in seen if "url" in m]
            self.assertEqual("".join(order), "AABBAA")
            asked = [m for m in seen if "url" in m]
            # second A: two more A and both B waiting; first B: one more B, two A
            self.assertEqual((asked[1]["waiting_same"], asked[1]["waiting_other"]), (2, 2))
            self.assertEqual((asked[2]["waiting_same"], asked[2]["waiting_other"]), (1, 2))
        finally:
            approval.APPROVE_STREAK = old
            w.close(); task.cancel()

    async def test_too_many_waiting_from_one_session(self):
        seen = []
        w, task = await self.bridge(None, seen)
        old = approval.APPROVE_MAX_WAITING
        approval.APPROVE_MAX_WAITING = 2
        try:
            tasks = [asyncio.create_task(self.ap.ask(q(f"https://a{i}.example/", "a.example", "A"))) for i in range(3)]
            await asyncio.sleep(0.05)  # 1 asked, 2 waiting
            with self.assertRaises(base.Blocked):
                await self.ap.ask(q("https://a9.example/", "a.example", "A"))
            other = asyncio.create_task(self.ap.ask(q("https://b.example/", "b.example", "B")))
            await asyncio.sleep(0.05)
            self.assertFalse(other.done(), "another session may still queue")
            await self.answer_until_done(w, seen, tasks + [other])
        finally:
            approval.APPROVE_MAX_WAITING = old
            w.close(); task.cancel()

    async def test_cancelled_while_waiting_frees_the_slot(self):
        seen = []
        w, task = await self.bridge(None, seen)
        first = asyncio.create_task(self.ap.ask(q("https://a.example/", "a.example", "A")))
        second = asyncio.create_task(self.ap.ask(q("https://b.example/", "b.example", "B")))
        await asyncio.sleep(0.05)
        second.cancel()
        await asyncio.sleep(0.05)
        self.assertEqual(self.ap.waiting("A"), (0, 0))
        await self.answer_all(w, seen)
        self.assertTrue(await asyncio.wait_for(first, 2))
        third = asyncio.create_task(self.ap.ask(q("https://c.example/", "c.example", "C")))
        await asyncio.sleep(0.05)
        await self.answer_all(w, seen)
        self.assertTrue(await asyncio.wait_for(third, 2))
        self.assertEqual([m["host"] for m in seen if "url" in m], ["a.example", "c.example"])
        w.close(); task.cancel()

    async def test_session_ends_with_requests_waiting(self):
        # all requests of a session are cancelled at once when it ends: the
        # waiting ones must not keep the fetcher busy for everybody else
        seen = []
        w, task = await self.bridge(None, seen)
        first = asyncio.create_task(self.ap.ask(q("https://a.example/", "a.example", "A")))
        await asyncio.sleep(0.05)
        second = asyncio.create_task(self.ap.ask(q("https://b.example/", "b.example", "A")))
        await asyncio.sleep(0.05)
        first.cancel()
        second.cancel()
        await asyncio.gather(first, second, return_exceptions=True)
        third = asyncio.create_task(self.ap.ask(q("https://c.example/", "c.example", "C")))
        await asyncio.sleep(0.05)
        await self.answer_all(w, seen)
        self.assertTrue(await asyncio.wait_for(third, 2))
        self.assertEqual([m["host"] for m in seen if "url" in m], ["a.example", "c.example"])
        w.close(); task.cancel()

    async def test_status_file_counts_open_requests(self):
        """`ocbox status` reads it: requests without an answer, per client."""
        def status():
            with open(approval.STATUS_FILE) as f:
                return json.load(f)
        seen = []
        w, task = await self.bridge(None, seen)
        a = {**q("https://x.example/1", "x.example"), "client": "172.19.0.4"}
        b = {**q("https://x.example/2", "x.example"), "client": "172.19.0.4"}
        c = {**q("https://y.example/", "y.example"), "client": "172.20.0.4"}
        tasks = [asyncio.create_task(self.ap.ask(x)) for x in (a, b, c)]
        await asyncio.sleep(0.1)
        self.assertEqual(status(), {"172.19.0.4": 2, "172.20.0.4": 1})  # the one being asked counts too
        tasks[2].cancel()
        await asyncio.sleep(0.05)
        self.assertEqual(status(), {"172.19.0.4": 2})
        for t in tasks[:2]:
            t.cancel()
        await asyncio.gather(*tasks, return_exceptions=True)
        self.assertEqual(status(), {})
        w.close(); task.cancel()

    async def test_outcome_lines_name_the_client(self):
        """ocbox sums up denied requests per session from "(from <ip>)"."""
        w, task = await self.bridge(False)
        question = {**server._fetch_question(web.parse_url("https://a.example/"), server.Caller()), "client": "172.19.0.4"}
        with self.assertLogs(base.log, "INFO") as logs:
            with self.assertRaises(base.Denied):
                await approval._approve(question)
        self.assertTrue(any(":denied: " in l and l.endswith(" (from 172.19.0.4)") for l in logs.output), logs.output)
        w.close(); task.cancel()

    async def test_denied_prefix(self):
        w, task = await self.bridge(False)
        with self.assertRaises(base.Denied) as cm:
            await approval._approve(server._fetch_question(web.parse_url("https://a.example/"), server.Caller()))
        self.assertEqual(cm.exception.prefix, "DENIED")
        w.close(); task.cancel()


    async def test_one_answer_for_the_listed_fetches(self):
        approval.APPROVE_GATHER = 0.05
        self.addCleanup(setattr, approval, "APPROVE_GATHER", 0)
        seen = []
        reader, writer = await asyncio.open_unix_connection(self.path)
        await asyncio.sleep(0.05)
        tasks = [asyncio.create_task(self.ap.ask(q(f"https://x.example/{i}", "x.example"))) for i in range(3)]
        tasks.append(asyncio.create_task(self.ap.ask(
            {"kind": "search", "url": "", "host": "s.example", "query": "x", "client": ""})))
        # the first question lists the two other fetches, not the search
        first = json.loads(await asyncio.wait_for(reader.readline(), 2))
        seen.append(first)
        self.assertEqual([a["url"] for a in first["also"]], ["https://x.example/1", "https://x.example/2"])
        self.assertEqual(first["waiting_same"], 3)
        writer.write((json.dumps({"id": first["id"], "allow": True, "allow_also": True}) + "\n").encode())
        await writer.drain()
        self.assertEqual(await asyncio.wait_for(asyncio.gather(*tasks[:3]), 2), [True, True, True])
        # the search still asks by itself
        nxt = json.loads(await asyncio.wait_for(reader.readline(), 2))
        self.assertEqual(nxt["kind"], "search")
        self.assertNotIn("also", nxt)
        writer.write((json.dumps({"id": nxt["id"], "allow": False, "allow_also": True}) + "\n").encode())
        await writer.drain()
        self.assertFalse(await asyncio.wait_for(tasks[3], 2))
        writer.close()

    async def test_listed_fetches_say_whether_their_host_is_new(self):
        approval.APPROVE_GATHER = 0.05
        self.addCleanup(setattr, approval, "APPROVE_GATHER", 0)
        server._host_seen.clear()
        server._host_seen[ME] = collections.Counter({"b.example": 2})
        seen = []
        w, task = await self.bridge(True, seen)
        await asyncio.gather(*(server._approve_fetch(web.parse_url(f"https://{h}.example/"), ME) for h in "abc"))
        self.assertEqual((seen[0]["host"], seen[0]["host_seen"]), ("a.example", 0))
        self.assertEqual(seen[0]["also"], [{"url": "https://b.example/", "host": "b.example", "host_seen": 2},
                                           {"url": "https://c.example/", "host": "c.example", "host_seen": 0}])
        w.close(); task.cancel()

    async def test_plain_allow_answers_only_the_question(self):
        approval.APPROVE_GATHER = 0.05
        self.addCleanup(setattr, approval, "APPROVE_GATHER", 0)
        reader, writer = await asyncio.open_unix_connection(self.path)
        await asyncio.sleep(0.05)
        tasks = [asyncio.create_task(self.ap.ask(q(f"https://x.example/{i}", "x.example"))) for i in range(2)]
        first = json.loads(await asyncio.wait_for(reader.readline(), 2))
        self.assertEqual(len(first["also"]), 1)
        writer.write((json.dumps({"id": first["id"], "allow": True}) + "\n").encode())
        await writer.drain()
        self.assertTrue(await asyncio.wait_for(tasks[0], 2))
        second = json.loads(await asyncio.wait_for(reader.readline(), 2))
        self.assertEqual(second["url"], "https://x.example/1")
        self.assertFalse(tasks[1].done())
        # a deny with allow_also set allows nothing
        writer.write((json.dumps({"id": second["id"], "allow": False, "allow_also": True}) + "\n").encode())
        await writer.drain()
        self.assertFalse(await asyncio.wait_for(tasks[1], 2))
        writer.close()

class Certificates(unittest.TestCase):
    """Root certificates of our own reach httpx (it ignores SSL_CERT_FILE without trust_env)."""

    def test_store_of_the_image_is_used(self):
        import ssl
        cafile = __import__("certifi").where()
        ctx = web.tls_verify({"SSL_CERT_FILE": cafile})
        self.assertIsInstance(ctx, ssl.SSLContext)
        self.assertEqual(ctx.verify_mode, ssl.CERT_REQUIRED)
        self.assertTrue(ctx.check_hostname)
        self.assertGreater(len(ctx.get_ca_certs()), 0)

    def test_without_a_store_httpx_keeps_its_default(self):
        self.assertIs(web.tls_verify({}), True)
        self.assertIs(web.tls_verify({"SSL_CERT_FILE": "/nonexistent/ca.crt"}), True)


class Redirects(unittest.TestCase):
    def test_same_origin(self):
        a = server.origin(web.parse_url("https://docs.example.com/a"))
        same = lambda u: server.same_origin(a, web.parse_url(u))
        self.assertTrue(same("https://docs.example.com/b?x=1"))
        self.assertTrue(same("https://docs.example.com:443/b"))
        self.assertFalse(same("https://docs.example.com:8443/b"), "other port")
        self.assertFalse(same("http://docs.example.com/b"), "downgrade to http")
        self.assertFalse(same("https://other.example.com/b"))
        h = server.origin(web.parse_url("http://docs.example.com/a"))
        self.assertTrue(server.same_origin(h, web.parse_url("https://docs.example.com/a")), "upgrade to https")
        self.assertFalse(server.same_origin(h, web.parse_url("https://docs.example.com:8443/a")))


class Charsets(unittest.TestCase):
    def text(self, ctype, body):
        return web.body_text(httpx.Response(200, headers={"content-type": ctype}, content=body))

    def test_names_of_the_list_are_those_of_python(self):
        for name in web.CHARSETS:
            self.assertEqual(codecs.lookup(name).name, name)

    def test_charset_of_the_page(self):
        for ctype, body, want in [
            ("text/plain", "ü".encode(), "ü"),
            ("text/plain; charset=latin1", b"\xfc", "ü"),
            ("text/plain;charset='Shift_JIS'", "日本".encode("shift_jis"), "日本"),
            ('text/plain; format=flowed; CHARSET = "utf-16"', "ü".encode("utf-16"), "ü"),
            ("text/plain; charset=utf-8", b"a\xffb", "a\ufffdb"),
            ("text/plain; charset=", "ü".encode(), "ü"),
        ]:
            self.assertEqual(self.text(ctype, body), want, ctype)

    def test_other_codecs_of_python_are_not_used(self):
        for name in ["punycode", "idna", "zlib", "bz2_codec", "base64", "rot13", "unicode_escape", "raw_unicode_escape",
                     "utf-7", "undefined", "mbcs", "aliases", "no-such-charset", "x" * 5000]:
            for ctype in [f"text/plain; charset={name}", f"text/plain; charset*={name}''utf-8",
                          f"text/plain; charset*=utf-8''{name}"]:
                self.assertEqual(self.text(ctype, b"a-\\n+AGE-"), "a-\\n+AGE-", ctype[:60])


class Interfaces(unittest.TestCase):
    def test_number_of_an_address(self):
        self.assertEqual(server._interfaces()["127.0.0.1"], socket.if_nametoindex("lo"))


class LogRedaction(unittest.TestCase):
    def test_query_values_and_fragment_hidden(self):
        out = base.log_url("https://x.example/p/a?token=SECRET&x=1#frag")
        self.assertTrue(out.startswith("https://x.example/p/a?token=…&x=… #"), out)
        self.assertNotIn("SECRET", out)
        self.assertNotIn("frag", out)
        self.assertNotEqual(out, base.log_url("https://x.example/p/a?token=OTHER&x=1"))
        self.assertTrue(base.log_url("https://x.example/").startswith("https://x.example/ #"))
        self.assertNotIn("SECRET", base.log_url("https://x.example/?SECRET"))
        self.assertNotIn("secret", base.log_query("my secret"))

    def test_logged_url_cannot_steer_a_terminal(self):
        # a refused URL is logged as the agent wrote it
        out = base.log_url("https://x.example/a\x1b[2J\u202e\x9b0m\\b?k\x07=1")
        self.assertTrue(out.startswith("https://x.example/a\\x1b[2J\\u202e\\x9b0m\\\\b?k\\x07=… #"), out)
        self.assertTrue(all(0x20 <= ord(c) < 0x7F or c == "…" for c in out), ascii(out))


class Search(unittest.IsolatedAsyncioTestCase):
    """research_search end to end against a local fake search API."""

    async def asyncSetUp(self):
        import http.server
        import threading
        self.requests = []
        test = self

        class H(http.server.BaseHTTPRequestHandler):
            def answer(self, body):
                test.requests.append((dict(self.headers), self.path, body))
                out = json.dumps(test.response).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(out)))
                self.end_headers()
                self.wfile.write(out)

            def do_POST(self):
                self.answer(json.loads(self.rfile.read(int(self.headers["Content-Length"]))))

            def do_GET(self):
                self.answer(None)

            def log_message(self, *a):
                pass
        self.httpd = http.server.HTTPServer(("127.0.0.1", 0), H)
        port = self.httpd.server_address[1]
        threading.Thread(target=self.httpd.serve_forever, daemon=True).start()
        self.response = {"results": [{"title": "Docs", "url": "https://docs.example.com/x", "content": "snippet"}]}
        self.saved = (dict(providers.SEARCH_URLS), server._target, approval.approvals,
                      {k: os.environ.get(k) for k in ("OCBOX_SEARCH_API_KEY", "OCBOX_SEARCH_PROVIDER")})
        for name in providers.SEARCH_URLS:
            providers.SEARCH_URLS[name] = f"http://search.test:{port}/{name}"
        os.environ["OCBOX_SEARCH_PROVIDER"] = "tavily"

        async def local_target(p):
            return web.Target(url=p.url, host=p.host, port=p.port, ip="127.0.0.1")
        server._target = local_target
        os.environ["OCBOX_SEARCH_API_KEY"] = "tvly-test"
        self.questions = []
        test_questions = self.questions

        class FakeApprovals:
            answer = True

            async def ask(self, question):
                test_questions.append(question)
                return FakeApprovals.answer
        approval.approvals = FakeApprovals()
        self.fake = FakeApprovals
        self.ctx = context("172.18.0.9")

    async def asyncTearDown(self):
        self.httpd.shutdown()
        urls, server._target, approval.approvals, env = self.saved
        providers.SEARCH_URLS.update(urls)
        for k, v in env.items():
            if v is None:
                os.environ.pop(k, None)
            else:
                os.environ[k] = v

    async def test_search_asks_then_calls_api(self):
        out = await server.search("python  asyncio\ntimeout", self.ctx, max_results=50)
        self.assertEqual(self.questions[0]["kind"], "search")
        self.assertEqual(self.questions[0]["query"], "python asyncio timeout")
        self.assertEqual(self.questions[0]["client"], "172.18.0.9")
        headers, path, body = self.requests[0]
        self.assertEqual(path, "/tavily")
        self.assertEqual(headers["Authorization"], "Bearer tvly-test")
        self.assertTrue(headers["Host"].startswith("search.test"))
        self.assertEqual(body["max_results"], 10)
        self.assertIn("https://docs.example.com/x", out)

    async def test_providers(self):
        cases = {
            "brave": ({"web": {"results": [{"title": "<strong>Docs</strong>", "url": "https://b.example/x",
                                            "description": "a <strong>hit</strong>"}]}},
                      "X-Subscription-Token", "tvly-test"),
            "exa": ({"results": [{"title": "Docs", "url": "https://e.example/x", "highlights": ["one", "two"]}]},
                    "x-api-key", "tvly-test"),
            "kagi": ({"data": {"search": [{"title": "Docs", "url": "https://k.example/x", "snippet": "hit"}],
                               "related_search": [{"list": ["x"]}]}},
                     "Authorization", "Bearer tvly-test"),
        }
        for name, (response, header, value) in cases.items():
            with self.subTest(name):
                self.requests.clear()
                self.response = response
                os.environ["OCBOX_SEARCH_PROVIDER"] = name.upper()
                out = await server.search("python asyncio", self.ctx, max_results=3)
                headers, path, body = self.requests[0]
                self.assertTrue(path.startswith("/" + name), path)
                self.assertEqual(headers[header], value)
                self.assertIn(".example/x", out)
                self.assertIn("1. Docs", out)
                self.assertNotIn("<strong>", out)
                self.assertNotIn("2. ", out)
        self.assertEqual(self.requests[0][2]["limit"], 3)
        self.response = cases["brave"][0]
        os.environ["OCBOX_SEARCH_PROVIDER"] = "brave"
        await server.search("python asyncio", self.ctx, max_results=3)
        self.assertEqual(self.requests[-1][1], "/brave?q=python+asyncio&count=3")
        self.assertIsNone(self.requests[-1][2])

    async def test_unknown_provider(self):
        os.environ["OCBOX_SEARCH_PROVIDER"] = "bing"
        out = await server.search("x", self.ctx)
        self.assertTrue(out.startswith("UNAVAILABLE:"), out)
        self.assertEqual(self.questions, [])

    async def test_odd_answer_is_no_results(self):
        self.response = {"results": "nope"}
        out = await server.search("x", self.ctx)
        self.assertTrue(out.startswith("No results"), out)

    async def test_denied_search_does_not_call_api(self):
        self.fake.answer = False
        out = await server.search("secret stuff", self.ctx)
        self.assertTrue(out.startswith("DENIED:"))
        self.assertEqual(self.requests, [])

    async def test_huge_answer_is_blocked(self):
        saved = web.MAX_BYTES
        web.MAX_BYTES = 1000
        try:
            self.response = {"results": [{"title": "x" * 2000, "url": "https://a.example/", "content": ""}]}
            out = await server.search("python", self.ctx)
        finally:
            web.MAX_BYTES = saved
        self.assertEqual(out, "BLOCKED: response larger than 1000 bytes")

    async def test_no_key(self):
        os.environ["OCBOX_SEARCH_API_KEY"] = ""
        out = await server.search("x", self.ctx)
        self.assertTrue(out.startswith("UNAVAILABLE:"))
        self.assertEqual(self.questions, [])

    async def test_tool_only_offered_with_provider(self):
        async def offered():
            srv = server.build_server()
            return sorted(t.name for t in await srv.list_tools()), srv.instructions

        tools, text = await offered()
        self.assertEqual(tools, ["fetch", "search"])
        self.assertIn("search the web", text)
        # no default provider: a key alone does not turn the search on
        for key, provider in [("", ""), ("  ", "brave"), ("tvly-test", "bing"), ("tvly-test", ""), ("tvly-test", " ")]:
            with self.subTest(key=key, provider=provider):
                os.environ["OCBOX_SEARCH_API_KEY"] = key
                os.environ["OCBOX_SEARCH_PROVIDER"] = provider
                with self.assertLogs("ocbox-fetch", "INFO") as logs:
                    tools, text = await offered()
                self.assertEqual(tools, ["fetch"])
                self.assertNotIn("search", text)
                self.assertIn("search tool off", logs.output[0])

    async def test_bad_query(self):
        # empty, too long, or with characters the user would not see in the
        # dialog (they would reach the search provider all the same)
        for bad in ["", "   ", "a" * 500, "go generics\u200b", "x\U000e0041\U000e0042", "soft\u00adhyphen",
                    "a\ufe0fb", "rtl \u202e", "join\u200d", "private \ue000", "filler \u3164"]:
            out = await server.search(bad, self.ctx)
            self.assertTrue(out.startswith("BLOCKED:"), ascii(bad) + ": " + out)
        self.assertEqual(self.questions, [])
        self.assertIn("U+200B", await server.search("go generics\u200b", self.ctx))
        # visible writing of any script stays, odd spaces become plain ones
        self.assertEqual(providers.check_query("Gr\u00fc\u00dfe \u65e5\u672c\u8a9e na\u00efve \u0645\u0631\u062d\u0628\u0627"),
                         "Gr\u00fc\u00dfe \u65e5\u672c\u8a9e na\u00efve \u0645\u0631\u062d\u0628\u0627")
        self.assertEqual(providers.check_query("a\u00a0b\u2003c\u3000d"), "a b c d")

    async def test_result_urls_are_shown_as_they_are_sent(self):
        server._results.clear()
        self.response = {"results": [{"title": "K\u00f6ln", "url": "https://de.example.org/wiki/K\u00f6ln", "content": "x"}]}
        out = await server.search("cathedral", self.ctx)
        self.assertIn("https://de.example.org/wiki/K%C3%B6ln", out)
        self.assertNotIn("wiki/K\u00f6ln", out)
        # ... and that form is the one that is free
        self.assertTrue(server.is_result(ME, web.parse_url("https://de.example.org/wiki/K%C3%B6ln")))


class FetchEndToEnd(unittest.IsolatedAsyncioTestCase):
    """The fetch tool against a local HTTP server: redirects, approvals per
    origin, limits and content types (DNS is replaced: every host -> 127.0.0.1)."""

    async def asyncSetUp(self):
        import http.server
        import threading
        self.requests = []
        test = self

        class H(http.server.BaseHTTPRequestHandler):
            def reply(self, status, ctype, body, headers=()):
                self.send_response(status)
                self.send_header("Content-Type", ctype)
                self.send_header("Content-Length", str(len(body)))
                for k, v in headers:
                    self.send_header(k, v)
                self.end_headers()
                self.wfile.write(body)

            def do_GET(self):
                test.requests.append((self.command, self.headers.get("Host"), self.path, dict(self.headers)))
                port = test.port
                routes = {
                    "/page": (200, "text/html; charset=utf-8", b"<html><head><title>T</title></head><body><article>"
                              + b"<h1>Install guide</h1>" + b"<p>Run the installer with care and patience.</p>" * 20
                              + b"</article></body></html>"),
                    "/text": (200, "text/plain", b"x" * 5000),
                    "/json": (200, "application/json", b'{"a": 1}'),
                    "/bin": (200, "application/octet-stream", b"\x00\x01" * 10),
                    "/big": (200, "text/plain", b"y" * 5000),
                    "/latin1": (200, "text/plain; charset=ISO-8859-1", "für".encode("latin-1")),
                    "/latin1.html": (200, 'text/html; Charset="windows-1252"', PAGE.replace("care", "Größe").encode("cp1252")),
                    # many minutes of work for the codec "punycode"
                    "/slow": (200, "text/plain; charset=punycode", b"a-" + b"b9" * 1_500_000),
                    "/gzip": (200, "text/plain", gzip.compress(b"z" * 5000), [("Content-Encoding", "gzip")]),
                    "/gzip2": (200, "text/plain", gzip.compress(gzip.compress(b"z" * 5000)),
                               [("Content-Encoding", "gzip, gzip")]),
                    "/gzip2b": (200, "text/plain", gzip.compress(gzip.compress(b"z" * 5000)),
                                [("Content-Encoding", "GZIP"), ("Content-Encoding", "deflate")]),
                }
                redirects = {
                    "/same": "/page",
                    "/other": f"http://other.test:{port}/page",
                    "/private": "http://127.0.0.1/admin",
                    "/meta": "http://169.254.169.254/latest/meta-data",
                    "/loop": "/loop",
                    "/ftp": "ftp://docs.test/file",
                    "/umlaut": "/p\u00e4ge",
                }
                routes["/p%C3%A4ge"] = (200, "text/plain", b"umlaut page")
                if self.path in redirects:
                    self.reply(302, "text/plain", b"", [("Location", redirects[self.path])])
                elif self.path in routes:
                    self.reply(*routes[self.path])
                else:
                    self.reply(404, "text/plain", b"not found")

            def log_message(self, *a):
                pass

        self.httpd = http.server.ThreadingHTTPServer(("127.0.0.1", 0), H)
        self.port = self.httpd.server_address[1]
        threading.Thread(target=self.httpd.serve_forever, daemon=True).start()
        self.saved = (server._target, approval.approvals, web.MAX_BYTES)

        async def local_target(p):
            return web.Target(url=p.url, host=p.host, port=p.port, ip="127.0.0.1")
        server._target = local_target
        self.questions = []
        self.deny_hosts = set()
        questions, deny = self.questions, self.deny_hosts

        class FakeApprovals:
            async def ask(self, question):
                questions.append(question)
                return question["host"] not in deny
        approval.approvals = FakeApprovals()
        self.ctx = context("172.18.0.9")

    async def asyncTearDown(self):
        self.httpd.shutdown()
        self.httpd.server_close()
        server._target, approval.approvals, web.MAX_BYTES = self.saved

    def url(self, path, host="docs.test"):
        return f"http://{host}:{self.port}{path}"

    async def test_html_page_is_extracted(self):
        out = await server.fetch(self.url("/page"), self.ctx)
        self.assertTrue(out.startswith(f"URL: {self.url('/page')}\nStatus: 200\nContent-Type: text/html\n"), out[:200])
        self.assertIn("Install guide", out)
        self.assertNotIn("<article>", out)
        self.assertEqual([q["host"] for q in self.questions], ["docs.test"])
        self.assertEqual(self.questions[0]["client"], "172.18.0.9")
        method, host, path, headers = self.requests[0]
        self.assertEqual((method, host, path), ("GET", f"docs.test:{self.port}", "/page"))
        self.assertEqual(headers["User-Agent"], server.USER_AGENT)
        self.assertNotIn("Cookie", headers)

    async def test_same_origin_redirect_needs_no_second_approval(self):
        out = await server.fetch(self.url("/same"), self.ctx)
        self.assertIn(f"URL: {self.url('/page')}\n", out)
        self.assertEqual(len(self.questions), 1)
        self.assertEqual([r[2] for r in self.requests], ["/same", "/page"])

    async def test_redirect_to_another_host_is_asked_again(self):
        out = await server.fetch(self.url("/other"), self.ctx)
        self.assertIn(f"URL: {self.url('/page', 'other.test')}\n", out)
        self.assertEqual([q["host"] for q in self.questions], ["docs.test", "other.test"])
        self.assertEqual(self.requests[1][1], f"other.test:{self.port}")

    async def test_redirect_target_outside_ascii(self):
        # a server may name a target with other characters; it is requested
        # and shown percent-encoded
        out = await server.fetch(self.url("/umlaut"), self.ctx)
        self.assertIn(f"URL: {self.url('/p%C3%A4ge')}\n", out)
        self.assertIn("umlaut page", out)
        self.assertEqual([r[2] for r in self.requests], ["/umlaut", "/p%C3%A4ge"])

    async def test_redirect_to_another_host_denied(self):
        self.deny_hosts.add("other.test")
        out = await server.fetch(self.url("/other"), self.ctx)
        self.assertTrue(out.startswith("DENIED:"), out)
        self.assertEqual([r[2] for r in self.requests], ["/other"])  # the target was never requested

    async def test_redirect_to_private_or_odd_targets_blocked(self):
        for path in ["/private", "/meta", "/ftp"]:
            self.questions.clear()
            out = await server.fetch(self.url(path), self.ctx)
            self.assertTrue(out.startswith("BLOCKED:"), f"{path}: {out}")
            self.assertEqual(len(self.questions), 1, path)  # nothing more to approve

    async def test_redirect_loop(self):
        out = await server.fetch(self.url("/loop"), self.ctx)
        self.assertEqual(out, "BLOCKED: too many redirects")
        self.assertEqual(len(self.requests), server.MAX_REDIRECTS + 1)

    async def test_size_limit(self):
        web.MAX_BYTES = 1000
        out = await server.fetch(self.url("/big"), self.ctx)
        self.assertEqual(out, "BLOCKED: response larger than 1000 bytes")

    async def test_content_types_and_truncation(self):
        out = await server.fetch(self.url("/bin"), self.ctx)
        self.assertTrue(out.startswith("Unsupported content type 'application/octet-stream' (20 bytes)"), out)
        out = await server.fetch(self.url("/json"), self.ctx)
        self.assertTrue(out.endswith('\n{"a": 1}'), out)
        out = await server.fetch(self.url("/text"), self.ctx, max_chars=10)  # at least 1000
        self.assertIn("(truncated to 1000 characters)\n", out)
        self.assertTrue(out.endswith("\n" + "x" * 1000), out[-50:])

    async def test_charset_of_the_server(self):
        self.assertTrue((await server.fetch(self.url("/latin1"), self.ctx)).endswith("\nfür"))
        self.assertIn("with Größe and patience", await server.fetch(self.url("/latin1.html"), self.ctx))

    async def test_slow_charset_does_not_stop_the_fetcher(self):
        out = await server.fetch(self.url("/slow"), self.ctx, max_chars=1000)
        self.assertIn("\na-b9b9b9", out)  # read as UTF-8

    async def test_only_one_compression(self):
        # a few hundred bytes compressed twice can be gigabytes, unpacked
        # before their size is known
        self.assertTrue((await server.fetch(self.url("/gzip"), self.ctx)).endswith("\n" + "z" * 5000))
        for path in ("/gzip2", "/gzip2b"):
            out = await server.fetch(self.url(path), self.ctx)
            self.assertEqual(out, "BLOCKED: response compressed more than once", path)

    async def test_http_error_status_is_returned(self):
        out = await server.fetch(self.url("/missing"), self.ctx)
        self.assertIn("Status: 404\n", out)

    async def test_denied_page_is_never_requested(self):
        self.deny_hosts.add("docs.test")
        out = await server.fetch(self.url("/page"), self.ctx)
        self.assertTrue(out.startswith("DENIED:"), out)
        self.assertEqual(self.requests, [])


    async def test_results_of_an_approved_search_need_no_question(self):
        server._results.clear()
        server._host_seen.clear()
        n = server.remember_results(ME, "install guide other.test", [
            self.url("/page"), self.url("/text?token=abc"), self.url("/json", host="other.test"),
            self.url("/other"), "ftp://docs.test/x", {"not": "a url"}])
        self.assertEqual(n, 2)  # /page and /other: no query string, host not named in the query
        out = await server.fetch(self.url("/page"), self.ctx)
        self.assertIn("Install guide", out)
        self.assertEqual(self.questions, [])
        # another session (IP) has no results
        self.assertFalse(server.is_result(ME._replace(ip="172.18.0.10"), web.parse_url(self.url("/page"))))
        # with a query string, or on the host the query named: asks
        await server.fetch(self.url("/text?token=abc"), self.ctx)
        await server.fetch(self.url("/json", host="other.test"), self.ctx)
        self.assertEqual([q["url"] for q in self.questions],
                         [self.url("/text?token=abc"), self.url("/json", host="other.test")])
        # the label for the dialog: how often this session read from the host
        # (answers of the user only: the result read without a question is none)
        self.assertEqual([q["host_seen"] for q in self.questions], [0, 0])
        await server.fetch(self.url("/text?token=abc"), self.ctx)
        self.assertEqual(self.questions[-1]["host_seen"], 1)
        del self.questions[2:]
        # a result that redirects to another origin asks for that origin
        self.questions.clear()
        await server.fetch(self.url("/other"), self.ctx)
        self.assertEqual([q["host"] for q in self.questions], ["other.test"])
        # after RESULT_TTL the page asks again
        self.questions.clear()
        for u in server._results[ME]:
            server._results[ME][u] = 0.0
        await server.fetch(self.url("/page"), self.ctx)
        self.assertEqual(len(self.questions), 1)

    async def test_next_session_with_the_same_address(self):
        # Docker gives the address of a session that ended to the next one:
        # same addresses on both sides, but another interface
        server._results.clear()
        server._host_seen.clear()
        self.addCleanup(setattr, server, "_interfaces", server._interfaces)
        ctx = context("172.18.0.9", local="172.18.0.3")
        server._interfaces = lambda: {"127.0.0.1": 1, "172.18.0.3": 7}
        await server.fetch(self.url("/text"), ctx)
        await server.fetch(self.url("/text"), ctx)
        self.assertEqual([q["host_seen"] for q in self.questions], [0, 1])
        self.assertEqual(server.remember_results(server._caller(ctx), "install guide", [self.url("/page")]), 1)
        await server.fetch(self.url("/page"), ctx)
        self.assertEqual(len(self.questions), 2)
        # the next session
        server._interfaces = lambda: {"127.0.0.1": 1, "172.18.0.3": 8}
        await server.fetch(self.url("/page"), ctx)
        self.assertEqual([(q["url"], q["host_seen"], q["client"]) for q in self.questions[2:]],
                         [(self.url("/page"), 0, "172.18.0.9")])
        # nothing is kept of the one that ended
        self.assertEqual({c.net for c in [*server._results, *server._host_seen]}, {8})

    async def test_unknown_interface_remembers_nothing(self):
        server._results.clear()
        server._host_seen.clear()
        ctx = context("172.18.0.9", local="192.0.2.1")
        self.assertEqual(server._caller(ctx), server.Caller("172.18.0.9", 0))
        self.assertEqual(server.remember_results(server._caller(ctx), "install guide", [self.url("/page")]), 0)
        for _ in range(2):
            await server.fetch(self.url("/page"), ctx)
        self.assertEqual([("host_seen" in q) for q in self.questions], [False, False])  # the dialog claims nothing
        self.assertEqual((server._results, server._host_seen), ({}, {}))

    async def test_session_of_a_real_request(self):
        """The web server names the address a request arrived at: without it
        no session would be told apart."""
        server._host_seen.clear()
        web, serving, port = await start_web()
        url = "http://127.0.0.1:%d/mcp" % port
        headers = {"Accept": "application/json, text/event-stream"}

        def rpc(method, params, **more):
            return {"jsonrpc": "2.0", "method": method, "params": params, **more}
        try:
            async with httpx.AsyncClient(trust_env=False, headers=headers) as client:
                r = await client.post(url, json=rpc("initialize", {
                    "protocolVersion": "2025-03-26", "capabilities": {}, "clientInfo": {"name": "t", "version": "1"}}, id=1))
                client.headers["mcp-session-id"] = r.headers["mcp-session-id"]
                await client.post(url, json=rpc("notifications/initialized", {}))
                r = await client.post(url, json=rpc("tools/call", {
                    "name": "fetch", "arguments": {"url": self.url("/text")}}, id=2))
            self.assertIn("Status: 200", r.text)
        finally:
            web.should_exit = True
            await serving
        self.assertEqual(list(server._host_seen), [server.Caller("127.0.0.1", socket.if_nametoindex("lo"))])

    async def test_host_named_in_the_query_is_not_free(self):
        for query, url in [
            ("see https://evil.test/x for details", "https://evil.test/secret"),
            ("site:EVIL.test notes", "https://evil.test/a"),
            ("evil.test", "https://data.evil.test/a"),      # a subdomain of the named host
            ("data.evil.test", "https://evil.test/a"),      # and its parent
            ("bücher.test katalog", "https://xn--bcher-kva.test/a"),
        ]:
            server._results.clear()
            self.assertEqual(server.remember_results(ME, query, [url]), 0, query)
        server._results.clear()
        self.assertEqual(server.remember_results(ME, "node.js fetch api v1.2", ["https://docs.test/fetch"]), 1)

    async def test_search_results_switch(self):
        server._results.clear()
        saved, server.APPROVE_SEARCH_RESULTS = server.APPROVE_SEARCH_RESULTS, False
        try:
            self.assertEqual(server.remember_results(ME, "x", [self.url("/page")]), 0)
            await server.fetch(self.url("/page"), self.ctx)
            self.assertEqual(len(self.questions), 1)
        finally:
            server.APPROVE_SEARCH_RESULTS = saved


PAGE = ("<html><head><title>T</title></head><body><article><h1>Install guide</h1>"
        + "<p>Run the installer with care and patience.</p>" * 20 + "</article></body></html>")


class ParserIsolation(unittest.IsolatedAsyncioTestCase):
    """The HTML parser runs in a process of its own (extract_worker.py) that
    has given up network, other processes and files before it reads a page."""

    def setUp(self):
        self.saved = (extract.EXTRACT_WORKER, extract.EXTRACT_TIMEOUT, extract.EXTRACT_MAX_OUT)

    def tearDown(self):
        extract.EXTRACT_WORKER, extract.EXTRACT_TIMEOUT, extract.EXTRACT_MAX_OUT = self.saved

    def worker(self, code):
        """A stand-in worker: a script with this code."""
        d = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, d)
        path = os.path.join(d, "worker.py")
        with open(path, "w") as f:
            f.write(code)
        extract.EXTRACT_WORKER = path

    def probe(self, code):
        """Run code in a process that called isolate() first; its output."""
        script = ("import sys\nsys.path.insert(0, sys.argv[1])\nimport extract_worker\n"
                  "extract_worker.isolate()\n" + code)
        res = subprocess.run([sys.executable, "-I", "-c", script, os.path.dirname(os.path.abspath(server.__file__))],
                             capture_output=True, text=True, timeout=60)
        return res.stdout + res.stderr

    async def test_page_is_extracted_by_the_worker(self):
        out = await extract.extract_markdown(PAGE, "https://docs.test/guide")
        self.assertIn("Install guide", out)
        self.assertNotIn("<article>", out)

    async def test_nothing_readable_is_none(self):
        self.assertIsNone(await extract.extract_markdown("", "https://docs.test/"))

    async def test_worker_sees_no_environment(self):
        os.environ["OCBOX_SEARCH_API_KEY"] = "search-test-key"
        self.addCleanup(os.environ.pop, "OCBOX_SEARCH_API_KEY")
        self.worker("import os, sys\nsys.stdin.buffer.read()\nprint(sorted(os.environ))\n")
        out = await extract.extract_markdown(PAGE, "https://docs.test/")
        self.assertNotIn("OCBOX_SEARCH_API_KEY", out)
        self.assertNotIn("PATH", out)

    def test_no_sockets_after_isolate(self):
        out = self.probe(
            "import socket\n"
            "for family in (socket.AF_INET, socket.AF_INET6, socket.AF_UNIX):\n"
            "    try:\n"
            "        socket.socket(family)\n"
            "        print('OPEN', family)\n"
            "    except PermissionError:\n"
            "        print('refused')\n")
        self.assertEqual(out.split(), ["refused"] * 3, out)

    def test_no_programs_signals_or_file_changes_after_isolate(self):
        d = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, d)
        victim = os.path.join(d, "socket")
        open(victim, "w").close()
        out = self.probe(
            "import os, subprocess\n"
            f"victim = {victim!r}\n"
            "def attempt(name, f):\n"
            "    try:\n"
            "        f()\n"
            "        print(name, 'DONE')\n"
            "    except OSError as e:\n"
            "        print(name, 'refused')\n"
            "attempt('exec', lambda: subprocess.run(['/bin/true']))\n"
            "attempt('kill', lambda: os.kill(os.getppid(), 0))\n"
            "import ctypes, signal\n"
            "libc = ctypes.CDLL(None, use_errno=True)\n"
            "def queue():\n"
            "    class V(ctypes.Union):\n"
            "        _fields_ = [('i', ctypes.c_int), ('p', ctypes.c_void_p)]\n"
            "    libc.sigqueue.argtypes = [ctypes.c_int, ctypes.c_int, V]\n"
            "    if libc.sigqueue(os.getppid(), 0, V(i=0)) != 0:\n"
            "        raise OSError(ctypes.get_errno(), 'sigqueue')\n"
            "attempt('sigqueue', queue)\n"
            "attempt('unlink', lambda: os.unlink(victim))\n"
            "attempt('rename', lambda: os.rename(victim, victim + '2'))\n"
            "def write():\n"
            "    with open(victim + '.new', 'w') as f:\n"
            "        f.write('x')\n"
            "attempt('write', write)\n")
        self.assertEqual(out.splitlines(), ["exec refused", "kill refused", "sigqueue refused", "unlink refused",
                                            "rename refused", "write refused"], out)
        self.assertTrue(os.path.exists(victim))

    def test_filter_for_both_image_architectures(self):
        import extract_worker
        for machine in ("x86_64", "aarch64"):
            prog = extract_worker.seccomp_program(machine)
            self.assertEqual(len(prog) % 8, 0)
            calls = extract_worker.SYSCALLS[machine][1]
            for name in ("socket", "connect", "execve", "ptrace", "kill", "rt_sigqueueinfo", "rt_tgsigqueueinfo",
                         "unlinkat", "io_uring_setup"):
                self.assertIn(name, calls, machine)
        with self.assertRaises(KeyError):
            extract_worker.seccomp_program("riscv64")

    async def test_without_isolation_nothing_is_parsed(self):
        self.worker("import sys\nsys.exit(3)\n")
        with self.assertLogs(base.log, "WARNING") as logs:
            self.assertIsNone(await extract.extract_markdown(PAGE, "https://docs.test/guide?token=abc"))
        self.assertIn("isolation not available", logs.output[0])
        self.assertNotIn("abc", logs.output[0])

    async def test_crashed_worker_is_none(self):
        self.worker("import os, signal\nos.kill(os.getpid(), signal.SIGSEGV)\n")
        with self.assertLogs(base.log, "WARNING"):
            self.assertIsNone(await extract.extract_markdown(PAGE, "https://docs.test/"))

    async def test_worker_that_does_not_read_its_input(self):
        self.worker("import sys\nsys.exit(1)\n")
        with self.assertLogs(base.log, "WARNING"):
            self.assertIsNone(await extract.extract_markdown("x" * 2_000_000, "https://docs.test/"))

    async def test_hanging_worker_is_stopped(self):
        d = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, d)
        pidfile = os.path.join(d, "pid")
        self.worker(f"import os, time\nopen({pidfile!r}, 'w').write(str(os.getpid()))\ntime.sleep(600)\n")
        extract.EXTRACT_TIMEOUT = 1.0
        with self.assertLogs(base.log, "WARNING") as logs:
            self.assertIsNone(await extract.extract_markdown(PAGE, "https://docs.test/"))
        self.assertIn("took longer", logs.output[0])
        with open(pidfile) as f:
            pid = int(f.read())
        with self.assertRaises(ProcessLookupError):
            os.kill(pid, 0)

    async def test_endless_output_is_stopped(self):
        self.worker("import sys\nwhile True:\n    sys.stdout.write('x' * 65536)\n")
        extract.EXTRACT_MAX_OUT = 200_000
        with self.assertLogs(base.log, "WARNING") as logs:
            self.assertIsNone(await extract.extract_markdown(PAGE, "https://docs.test/"))
        self.assertIn("parser stopped", logs.output[0])

    async def test_the_fetcher_itself_has_no_parser(self):
        self.assertFalse(hasattr(server, "trafilatura"))  # the fetcher itself has no parser
        self.worker("import sys\nsys.exit(1)\n")
        with self.assertLogs(base.log, "WARNING"):
            self.assertIsNone(await extract.extract_markdown(PAGE, "https://docs.test/"))

    def test_fetcher_process_is_closed_to_its_workers(self):
        # a process of the same user cannot read the environment of one that
        # called hide_process (root can read everything: nothing to see then)
        if os.geteuid() == 0:
            self.skipTest("root reads every process")
        code = ("import os, sys, time\nsys.path.insert(0, sys.argv[1])\nimport server\n"
                "os.environ['X'] = '1'\nserver.hide_process()\nprint('ready', flush=True)\ntime.sleep(60)\n")
        proc = subprocess.Popen([sys.executable, "-c", code, os.path.dirname(os.path.abspath(server.__file__))],
                                stdout=subprocess.PIPE, env={**os.environ, "OCBOX_SEARCH_API_KEY": "search-test-key"})
        try:
            self.assertEqual(proc.stdout.readline().strip(), b"ready")
            with self.assertRaises(PermissionError):
                open(f"/proc/{proc.pid}/environ", "rb").read()
        finally:
            proc.kill()
            proc.wait()
            proc.stdout.close()


class Egress(unittest.IsolatedAsyncioTestCase):
    """The fetcher's way out (egress.py) and the fetcher's side of it: names
    are resolved there, tunnels go to public addresses only."""

    async def asyncSetUp(self):
        import http.server
        import threading

        import egress
        self.egress = egress

        class H(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                body = f"origin saw {self.headers.get('Host')} {self.path}".encode()
                self.send_response(200)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *a):
                pass

        self.httpd = http.server.ThreadingHTTPServer(("127.0.0.1", 0), H)
        self.origin = self.httpd.server_address[1]
        threading.Thread(target=self.httpd.serve_forever, daemon=True).start()
        self.server = await egress.serve("127.0.0.1", 0)
        self.addr = "127.0.0.1:%d" % self.server.sockets[0].getsockname()[1]
        self.public = egress.public

    async def asyncTearDown(self):
        self.egress.public = self.public
        self.server.close()
        self.httpd.shutdown()
        self.httpd.server_close()

    async def raw(self, request: bytes) -> bytes:
        host, port = self.addr.split(":")
        reader, writer = await asyncio.open_connection(host, int(port))
        writer.write(request)
        data = await asyncio.wait_for(reader.read(65536), 5)
        writer.close()
        return data

    def test_public_addresses(self):
        for ip in ("93.184.216.34", "1.1.1.1", "2606:4700:4700::1111"):
            self.assertTrue(self.public(ip), ip)
        for ip in ("127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1",
                   "0.0.0.0", "224.0.0.1", "::1", "fe80::1", "fd00::1", "::ffff:10.0.0.1", "::ffff:127.0.0.1",
                   "64:ff9b::a00:1", "2002:a00:1::1", "docs.example.com", "",
                   # an IPv4 address written the old ways, site-local, Teredo with a private client
                   "::10.0.0.1", "::127.0.0.1", "::ffff:0:10.0.0.1", "fec0::1", "2001:0:4136:e378:8000:63bf:f5ff:fffe",
                   # protocol assignments and the retired 6to4 relays
                   "192.0.0.9", "192.0.0.10", "192.88.99.1", "::"):
            self.assertFalse(self.public(ip), ip)

    def test_only_addresses_as_targets(self):
        self.assertEqual(self.egress.parse_target("93.184.216.34:443"), ("93.184.216.34", 443))
        self.assertEqual(self.egress.parse_target("[2606:4700::1]:8443"), ("2606:4700::1", 8443))
        for target in ("docs.example.com:443", "93.184.216.34", "93.184.216.34:0", "93.184.216.34:70000",
                       "93.184.216.34:x", "localhost:80", ":80"):
            with self.assertRaises(ValueError, msg=target):
                self.egress.parse_target(target)

    async def test_tunnel_to_a_private_address_is_refused(self):
        for target in (f"127.0.0.1:{self.origin}", "169.254.169.254:80", "10.0.0.1:443", "[::1]:80",
                       "[::ffff:127.0.0.1]:80"):
            answer = await self.raw(f"CONNECT {target} HTTP/1.1\r\n\r\n".encode())
            self.assertTrue(answer.startswith(b"HTTP/1.1 403"), (target, answer))
            self.assertIn(b"non-public address", answer)

    async def test_tunnel_over_ipv6_is_refused(self):
        """Also to an address of the public range: a host of the local
        network can have one, by itself or through NAT64."""
        for target in ("[2606:4700::1]:443", "[2a00:1:2:7777::10.1.2.3]:443"):
            answer = await self.raw(f"CONNECT {target} HTTP/1.1\r\n\r\n".encode())
            self.assertTrue(answer.startswith(b"HTTP/1.1 403"), (target, answer))
            self.assertIn(b"only tunnels over IPv4", answer)

    async def test_tunnel_to_a_port_that_is_not_the_web_is_refused(self):
        self.egress.public = lambda ip: True
        for port in (22, 25, 53, 465, 587, 3306, 3389):
            answer = await self.raw(f"CONNECT 93.184.216.34:{port} HTTP/1.1\r\n\r\n".encode())
            self.assertTrue(answer.startswith(b"HTTP/1.1 403"), (port, answer))
            self.assertIn(b"not a port for the web", answer)
        for port in (80, 443, 8080, 8443, 3000):
            self.assertNotIn(port, self.egress.NOT_WEB_PORTS)
        # the fetcher reports it like a blocked address
        sock = __import__("socket").socket()
        async with web.http_client(egress=self.addr) as client:
            t = web.Target(url="http://docs.test:25/", host="docs.test", port=25, ip="93.184.216.34")
            with self.assertRaises(base.Blocked) as cm:
                await client.send(web.pinned_request(client, t))
            self.assertIn("port 25", str(cm.exception))
        sock.close()

    async def test_tunnel_to_a_name_is_refused(self):
        answer = await self.raw(b"CONNECT localhost:80 HTTP/1.1\r\n\r\n")
        self.assertTrue(answer.startswith(b"HTTP/1.1 403"), answer)

    async def test_nothing_but_connect_and_resolve(self):
        self.assertTrue((await self.raw(b"POST /resolve HTTP/1.1\r\n\r\n")).startswith(b"HTTP/1.1 405"))
        self.assertTrue((await self.raw(b"GET http://127.0.0.1/ HTTP/1.1\r\n\r\n")).startswith(b"HTTP/1.1 400"))
        self.assertTrue((await self.raw(b"GET /resolve?host=x&port=0 HTTP/1.1\r\n\r\n")).startswith(b"HTTP/1.1 400"))
        self.assertTrue((await self.raw(b"\xff\xfe nonsense\r\n\r\n")).startswith(b"HTTP/1.1 400"))

    async def test_fetcher_resolves_through_the_egress(self):
        names = {"docs.test": ["2606:4700::1", "93.184.216.34", "93.184.216.35"], "v6.test": ["2606:4700::1"]}
        real = self.egress._resolve
        self.addCleanup(setattr, self.egress, "_resolve", real)
        self.egress._resolve = lambda host, port: names[host] if host in names else real(host, port)
        ips = await asyncio.to_thread(web._resolve_egress, self.addr, "docs.test", 80)
        self.assertEqual(ips, ["93.184.216.34", "93.184.216.35"])
        with self.assertRaises(OSError) as cm:
            await asyncio.to_thread(web._resolve_egress, self.addr, "v6.test", 80)
        self.assertIn("no IPv4 address", str(cm.exception))
        with self.assertRaises(OSError):
            await asyncio.to_thread(web._resolve_egress, self.addr, "no-such-host.invalid", 80)

    async def test_resolve_names_no_private_address(self):
        """A name of the local network gets no address back, also not next
        to a public one: the egress is no lookup service for it."""
        names = {"intranet.test": ["10.1.2.3"], "mixed.test": ["93.184.216.34", "192.168.1.7"], "v6.test": ["fd00::7"],
                 "mixed-v6.test": ["93.184.216.34", "fd00::7"]}
        real = self.egress._resolve
        self.egress._resolve = lambda host, port: names[host] if host in names else real(host, port)
        self.addCleanup(setattr, self.egress, "_resolve", real)
        for name in (*names, "localhost"):
            answer = await self.raw(f"GET /resolve?host={name}&port=443 HTTP/1.1\r\n\r\n".encode())
            self.assertTrue(answer.startswith(b"HTTP/1.1 200"), answer)
            body = json.loads(answer.split(b"\r\n\r\n", 1)[1])
            self.assertEqual(body["addresses"], [], name)
            self.assertIn("non-public", body["error"])
            for ip in ("10.1.2.3", "192.168.1.7", "fd00::7", "127.0.0.1", "93.184.216.34"):
                self.assertNotIn(ip.encode(), answer, name)
            with self.assertRaises(OSError) as cm:
                await asyncio.to_thread(web._resolve_egress, self.addr, name, 443)
            self.assertIn("non-public", str(cm.exception))

    async def test_fetcher_is_blocked_by_the_egress(self):
        # the fetcher's own check is skipped here (a pinned request straight
        # to 127.0.0.1): the egress refuses on its own
        async with web.http_client(egress=self.addr) as client:
            t = web.Target(url=f"http://docs.test:{self.origin}/x", host="docs.test", port=self.origin, ip="127.0.0.1")
            with self.assertRaises(base.Blocked) as cm:
                await client.send(web.pinned_request(client, t))
            self.assertIn("non-public address 127.0.0.1", str(cm.exception))

    async def test_fetcher_connects_through_the_egress(self):
        self.egress.public = lambda ip: True  # the origin of this test is local
        async with web.http_client(egress=self.addr) as client:
            t = web.Target(url=f"http://docs.test:{self.origin}/x", host="docs.test", port=self.origin, ip="127.0.0.1")
            resp = await client.send(web.pinned_request(client, t))
            self.assertEqual(resp.text, f"origin saw docs.test:{self.origin} /x")

    async def test_origin_that_does_not_answer(self):
        self.egress.public = lambda ip: True
        sock = __import__("socket").socket()
        sock.bind(("127.0.0.1", 0))
        closed = sock.getsockname()[1]
        sock.close()
        async with web.http_client(egress=self.addr) as client:
            t = web.Target(url=f"http://docs.test:{closed}/", host="docs.test", port=closed, ip="127.0.0.1")
            with self.assertRaises(httpx.ConnectError):
                await client.send(web.pinned_request(client, t))


async def start_web():
    """The web server as main() runs it, on a free port of this computer."""
    config = server.web_config(server.build_server())
    config.host, config.port = "127.0.0.1", 0
    web = uvicorn.Server(config)
    serving = asyncio.create_task(web.serve())
    while not web.started:
        await asyncio.sleep(0.02)
    return web, serving, web.servers[0].sockets[0].getsockname()[1]


class Image(unittest.TestCase):
    def test_every_module_is_in_the_image(self):
        """The Dockerfile names the files it copies, so a new module that is
        not on that line is missing in the container only."""
        here = os.path.dirname(os.path.abspath(server.__file__))
        with open(os.path.join(here, "Dockerfile"), encoding="utf-8") as f:
            copied = [line.split()[1:-1] for line in f if line.startswith("COPY ") and line.rstrip().endswith(" /app/")]
        self.assertEqual(len(copied), 1, "one COPY line for the Python files")
        modules = sorted(name for name in os.listdir(here) if name.endswith(".py") and not name.startswith("test_"))
        self.assertEqual(sorted(copied[0]), modules)


class WebServerBounds(unittest.IsolatedAsyncioTestCase):
    """What one sandbox can make the fetcher hold in memory."""

    async def asyncSetUp(self):
        self.web, self.serving, self.port = await start_web()
        self.writers = []

    async def asyncTearDown(self):
        for w in self.writers:
            w.close()
        self.web.should_exit = True
        await self.serving

    async def connect(self, address):
        r, w = await asyncio.open_connection("127.0.0.1", self.port, local_addr=(address, 0))
        self.writers.append(w)
        return r, w

    async def served(self, address):
        """Whether a new connection from the address gets an answer."""
        try:
            r, w = await self.connect(address)
            w.write(b"GET / HTTP/1.1\r\nHost: t\r\n\r\n")
            return (await asyncio.wait_for(r.readline(), 5)).startswith(b"HTTP/1.1 404")
        except ConnectionError:
            return False

    async def test_size_of_a_request(self):
        async with httpx.AsyncClient(trust_env=False) as client:
            for size, want in ((server.MAX_REQUEST, 400), (server.MAX_REQUEST + 1, 413)):
                r = await client.post(f"http://127.0.0.1:{self.port}/mcp", content=b" " * size, headers={
                    "Accept": "application/json, text/event-stream", "Content-Type": "application/json"})
                self.assertEqual(r.status_code, want, size)

    async def test_connections_of_one_client(self):
        for _ in range(server.MAX_CONNS_CLIENT):
            await self.connect("127.0.0.2")
        await asyncio.sleep(0.1)
        self.assertFalse(await self.served("127.0.0.2"))
        self.assertTrue(await self.served("127.0.0.3"))
        self.writers[0].close()  # room for one again
        await asyncio.sleep(0.1)
        self.assertTrue(await self.served("127.0.0.2"))

    async def test_connections_of_all_clients(self):
        with mock.patch.object(server, "MAX_CONNS", 100):
            for i in range(100):
                await self.connect(f"127.0.1.{1 + i // server.MAX_CONNS_CLIENT}")
            await asyncio.sleep(0.1)
            self.assertFalse(await self.served("127.0.0.9"))


if __name__ == "__main__":
    unittest.main()
