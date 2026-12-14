#!/usr/bin/env python3
"""A stand-in for the LLM server in tests (OpenAI chat completions API).

It plays a model that asks for tool calls and writes down what OpenCode
sends: which tools it offers to the model and what comes back from a call.

    mock-llm.py <port> <log file> <tool calls as JSON> [<address to listen on>]

<tool calls> is a list like [{"name": "webfetch", "arguments": {"url": "..."}}].
The first request that offers tools is answered with these calls (also with
tools that were not offered), every later one with the text "done". The log
file gets one line per request with the offered tools ("tools: a b c"), one
per instruction file OpenCode put into the system prompt ("instructions:
<path>"), one per tool result in it ("result call_0: ...", call_<n> = n-th call), and
one with the key every request came with ("key GET: Bearer ...").
"""
import json
import re
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT, LOG, CALLS = int(sys.argv[1]), sys.argv[2], json.loads(sys.argv[3])
ADDR = sys.argv[4] if len(sys.argv) > 4 else "127.0.0.1"


def answer(body: dict) -> dict:
    """The assistant message for a request."""
    asked = any(m.get("role") == "tool" for m in body.get("messages", []))
    if not body.get("tools") or asked:
        return {"role": "assistant", "content": "done"}
    return {"role": "assistant", "content": None, "tool_calls": [
        {"index": i, "id": f"call_{i}", "type": "function",
         "function": {"name": c["name"], "arguments": json.dumps(c.get("arguments", {}))}}
        for i, c in enumerate(CALLS)]}


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args) -> None:
        pass

    def _send(self, status: int, ctype: str, data: bytes) -> None:
        self.send_response(status)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def _key(self) -> None:
        with open(LOG, "a", encoding="utf-8") as f:
            f.write(f"key {self.command}: {self.headers.get('Authorization') or self.headers.get('x-api-key')}\n")

    def do_GET(self) -> None:
        self._key()
        self._send(200, "application/json", json.dumps(
            {"object": "list", "data": [{"id": "mock", "object": "model"}]}).encode())

    def do_POST(self) -> None:
        self._key()
        raw = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        try:
            body = json.loads(raw)
        except ValueError:
            self._send(400, "application/json", b'{"error": "not JSON"}')
            return
        with open(LOG, "a", encoding="utf-8") as f:
            names = [t.get("function", {}).get("name", "?") for t in body.get("tools") or []]
            f.write("tools: " + " ".join(names) + "\n")
            for m in body.get("messages", []):
                if m.get("role") == "system":
                    text = m.get("content")
                    if not isinstance(text, str):
                        text = json.dumps(text)
                    for path in re.findall(r"Instructions from: (\S+)", text):
                        f.write(f"instructions: {path}\n")
                if m.get("role") == "tool":
                    text = m.get("content")
                    if not isinstance(text, str):
                        text = json.dumps(text)
                    f.write(f"result {m.get('tool_call_id')}: " + " ".join(text.split()) + "\n")
        msg = answer(body)
        finish = "tool_calls" if msg.get("tool_calls") else "stop"
        base = {"id": "chatcmpl-mock", "created": int(time.time()), "model": body.get("model", "mock")}
        usage = {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2}
        if not body.get("stream"):
            self._send(200, "application/json", json.dumps(
                {**base, "object": "chat.completion", "usage": usage,
                 "choices": [{"index": 0, "message": msg, "finish_reason": finish}]}).encode())
            return
        chunks = [
            {**base, "object": "chat.completion.chunk",
             "choices": [{"index": 0, "delta": msg, "finish_reason": None}]},
            {**base, "object": "chat.completion.chunk",
             "choices": [{"index": 0, "delta": {}, "finish_reason": finish}]},
            {**base, "object": "chat.completion.chunk", "choices": [], "usage": usage},
        ]
        data = "".join(f"data: {json.dumps(c)}\n\n" for c in chunks) + "data: [DONE]\n\n"
        self._send(200, "text/event-stream", data.encode())


if __name__ == "__main__":
    ThreadingHTTPServer((ADDR, PORT), Handler).serve_forever()
