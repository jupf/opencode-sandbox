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


def q(url, host, client=""):
    return {"kind": "fetch", "url": url, "host": host, "client": client}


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
        server.approvals = self.ap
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
        self.assertFalse(pending.done(), "must wait while no `oc` is running")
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
        old = server.APPROVE_TIMEOUT
        server.APPROVE_TIMEOUT = 0.2
        try:
            with self.assertRaises(server.NoAnswer) as cm:
                await server._approve(server._fetch_question(server.parse_url("https://a.example/"), ""))
            self.assertIn("not a denial", str(cm.exception))
            await asyncio.sleep(0.05)
            self.assertEqual(seen[-1], {"id": seen[0]["id"], "cancel": True})
        finally:
            server.APPROVE_TIMEOUT = old
            w.close(); task.cancel()

    async def test_client_ip_is_forwarded(self):
        seen = []
        w, task = await self.bridge(True, seen)
        await server._approve(server._fetch_question(server.parse_url("https://a.example/"), "172.18.0.5"))
        self.assertEqual(seen[0]["client"], "172.18.0.5")
        w.close(); task.cancel()

    async def test_fetch_tool_sends_caller_ip(self):
        """End to end through the tool function: caller IP reaches the host,
        approval comes before any DNS lookup."""
        from types import SimpleNamespace
        seen = []
        w, task = await self.bridge(True, seen)
        ctx = SimpleNamespace(request_context=SimpleNamespace(
            request=SimpleNamespace(client=SimpleNamespace(host="172.18.0.7"))))
        orig = server.resolve_target

        def no_dns(p, resolve=None):
            self.assertEqual(len(seen), 1, "DNS lookup before the approval")
            raise server.Blocked("no DNS in tests")
        server.resolve_target = no_dns
        try:
            out = await server.fetch("https://docs.example.com/x", ctx)
        finally:
            server.resolve_target = orig
        self.assertEqual(out, "BLOCKED: no DNS in tests")
        self.assertEqual(seen[0]["client"], "172.18.0.7")
        w.close(); task.cancel()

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
        old = server.APPROVE_STREAK
        server.APPROVE_STREAK = 2
        try:
            tasks = [asyncio.create_task(self.ap.ask(q(f"https://a{i}.example/", f"a{i}.example", "A"))) for i in range(4)]
            await asyncio.sleep(0.05)
            tasks += [asyncio.create_task(self.ap.ask(q(f"https://b{i}.example/", f"b{i}.example", "B"))) for i in range(2)]
            for _ in range(6):
                await asyncio.sleep(0.05)
                await self.answer_all(w, seen)
            await asyncio.wait_for(asyncio.gather(*tasks), 2)
            order = [m["host"][0].upper() for m in seen if "url" in m]
            self.assertEqual("".join(order), "AABBAA")
            asked = [m for m in seen if "url" in m]
            # second A: two more A and both B waiting; first B: one more B, two A
            self.assertEqual((asked[1]["waiting_same"], asked[1]["waiting_other"]), (2, 2))
            self.assertEqual((asked[2]["waiting_same"], asked[2]["waiting_other"]), (1, 2))
        finally:
            server.APPROVE_STREAK = old
            w.close(); task.cancel()

    async def test_too_many_waiting_from_one_session(self):
        seen = []
        w, task = await self.bridge(None, seen)
        old = server.APPROVE_MAX_WAITING
        server.APPROVE_MAX_WAITING = 2
        try:
            tasks = [asyncio.create_task(self.ap.ask(q(f"https://a{i}.example/", "a.example", "A"))) for i in range(3)]
            await asyncio.sleep(0.05)  # 1 asked, 2 waiting
            with self.assertRaises(server.Blocked):
                await self.ap.ask(q("https://a9.example/", "a.example", "A"))
            other = asyncio.create_task(self.ap.ask(q("https://b.example/", "b.example", "B")))
            await asyncio.sleep(0.05)
            self.assertFalse(other.done(), "another session may still queue")
            for _ in range(4):
                await self.answer_all(w, seen)
                await asyncio.sleep(0.05)
            await asyncio.wait_for(asyncio.gather(*tasks, other), 2)
        finally:
            server.APPROVE_MAX_WAITING = old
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

    async def test_denied_prefix(self):
        w, task = await self.bridge(False)
        with self.assertRaises(server.Denied) as cm:
            await server._approve(server._fetch_question(server.parse_url("https://a.example/"), ""))
        self.assertEqual(cm.exception.prefix, "DENIED")
        w.close(); task.cancel()


class Redirects(unittest.TestCase):
    def test_same_origin(self):
        a = server.origin(server.parse_url("https://docs.example.com/a"))
        same = lambda u: server.same_origin(a, server.parse_url(u))
        self.assertTrue(same("https://docs.example.com/b?x=1"))
        self.assertTrue(same("https://docs.example.com:443/b"))
        self.assertFalse(same("https://docs.example.com:8443/b"), "other port")
        self.assertFalse(same("http://docs.example.com/b"), "downgrade to http")
        self.assertFalse(same("https://other.example.com/b"))
        h = server.origin(server.parse_url("http://docs.example.com/a"))
        self.assertTrue(server.same_origin(h, server.parse_url("https://docs.example.com/a")), "upgrade to https")
        self.assertFalse(server.same_origin(h, server.parse_url("https://docs.example.com:8443/a")))


class LogRedaction(unittest.TestCase):
    def test_query_values_and_fragment_hidden(self):
        out = server.log_url("https://x.example/p/a?token=SECRET&x=1#frag")
        self.assertTrue(out.startswith("https://x.example/p/a?token=…&x=… #"), out)
        self.assertNotIn("SECRET", out)
        self.assertNotIn("frag", out)
        self.assertNotEqual(out, server.log_url("https://x.example/p/a?token=OTHER&x=1"))
        self.assertTrue(server.log_url("https://x.example/").startswith("https://x.example/ #"))
        self.assertNotIn("SECRET", server.log_url("https://x.example/?SECRET"))
        self.assertNotIn("secret", server.log_query("my secret"))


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
        self.saved = (dict(server.SEARCH_URLS), server._target, server.approvals,
                      {k: os.environ.get(k) for k in ("OC_SEARCH_API_KEY", "OC_SEARCH_PROVIDER")})
        for name in server.SEARCH_URLS:
            server.SEARCH_URLS[name] = f"http://search.test:{port}/{name}"
        os.environ.pop("OC_SEARCH_PROVIDER", None)

        async def local_target(p):
            return server.Target(url=p.url, host=p.host, port=p.port, ip="127.0.0.1")
        server._target = local_target
        os.environ["OC_SEARCH_API_KEY"] = "tvly-test"
        self.questions = []
        test_questions = self.questions

        class FakeApprovals:
            answer = True

            async def ask(self, question):
                test_questions.append(question)
                return FakeApprovals.answer
        server.approvals = FakeApprovals()
        self.fake = FakeApprovals
        from types import SimpleNamespace
        self.ctx = SimpleNamespace(request_context=SimpleNamespace(
            request=SimpleNamespace(client=SimpleNamespace(host="172.18.0.9"))))

    async def asyncTearDown(self):
        self.httpd.shutdown()
        urls, server._target, server.approvals, env = self.saved
        server.SEARCH_URLS.update(urls)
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
                os.environ["OC_SEARCH_PROVIDER"] = name.upper()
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
        os.environ["OC_SEARCH_PROVIDER"] = "brave"
        await server.search("python asyncio", self.ctx, max_results=3)
        self.assertEqual(self.requests[-1][1], "/brave?q=python+asyncio&count=3")
        self.assertIsNone(self.requests[-1][2])

    async def test_unknown_provider(self):
        os.environ["OC_SEARCH_PROVIDER"] = "bing"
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

    async def test_no_key(self):
        os.environ["OC_SEARCH_API_KEY"] = ""
        out = await server.search("x", self.ctx)
        self.assertTrue(out.startswith("UNAVAILABLE:"))
        self.assertEqual(self.questions, [])

    async def test_bad_query(self):
        for bad in ["", "   ", "a" * 500]:
            out = await server.search(bad, self.ctx)
            self.assertTrue(out.startswith("BLOCKED:"), out)
        self.assertEqual(self.questions, [])


if __name__ == "__main__":
    unittest.main()
