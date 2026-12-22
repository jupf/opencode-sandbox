"""Host approval: the question to the human on the host, before a fetch or a
search.

The fetcher listens on a Unix socket, `ocbox` on the host connects to it
through `docker exec` and answers. How that works and why it is here and not
in OpenCode, see "Host approval" in server.py."""
from __future__ import annotations

import asyncio
import collections
import json
import os
from dataclasses import dataclass

from base import Blocked, Denied, NoAnswer, _duration, log, log_query, log_url

APPROVE_TIMEOUT = float(os.environ.get("APPROVE_TIMEOUT", 11 * 3600))  # seconds, 0 = no limit
APPROVE_STREAK = max(1, int(os.environ.get("APPROVE_STREAK", 3)))  # questions in a row from one session
APPROVE_MAX_WAITING = max(1, int(os.environ.get("APPROVE_MAX_WAITING", 10)))  # per session
STATUS_FILE = os.environ.get("APPROVE_STATUS_FILE", "/tmp/approvals-status.json")
APPROVE_BATCH = max(0, int(os.environ.get("APPROVE_BATCH", 5)))  # other waiting fetches listed in one question
APPROVE_GATHER = float(os.environ.get("APPROVE_GATHER", 0.2))  # seconds to wait for fetches of the same step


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
