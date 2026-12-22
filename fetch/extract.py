"""Readable text from the HTML of a page, in a process of its own.

A parser reads what a stranger wrote. It therefore never runs in the
process that holds the search key and the approval socket: every page goes
to extract_worker.py, which has no network and no environment."""
from __future__ import annotations

import asyncio
import os
import sys

from base import _duration, log, log_url
from web import MAX_BYTES

EXIT_NO_ISOLATION = 3  # exit code of extract_worker.py: no seccomp filter, nothing parsed


# the HTML parser runs in a process of its own, see extract_markdown
EXTRACT_WORKER = os.path.join(os.path.dirname(os.path.abspath(__file__)), "extract_worker.py")
EXTRACT_TIMEOUT = float(os.environ.get("EXTRACT_TIMEOUT", 30))  # seconds per page
EXTRACT_MAX_OUT = 2 * MAX_BYTES  # bytes of text read from a worker
EXTRACT_PARALLEL = 4  # workers at a time; more pages wait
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
