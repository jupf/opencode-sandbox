"""What every part of the fetcher uses: the log, and how a request is refused.

See server.py for what the fetcher is and what it must not do."""
from __future__ import annotations

import hashlib
import logging
from urllib.parse import urlsplit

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


def _duration(seconds: float) -> str:
    if seconds >= 3600:
        return f"{seconds / 3600:g} h"
    if seconds >= 60:
        return f"{seconds / 60:g} min"
    return f"{seconds:g} s"
