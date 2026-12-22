"""The search providers: where a query goes, how it is sent, and what of the
answer is a result (OCBOX_SEARCH_PROVIDER). The search itself, with its
approval, is the tool `search` in server.py."""
from __future__ import annotations

import os
import re
import unicodedata

from base import Blocked

SEARCH_URLS = {  # OCBOX_SEARCH_PROVIDER -> endpoint; adapters: SEARCH_REQUEST, SEARCH_RESULTS
    "tavily": "https://api.tavily.com/search",
    "brave": "https://api.search.brave.com/res/v1/web/search",
    "exa": "https://api.exa.ai/search",
    "kagi": "https://kagi.com/api/v1/search",
}
MAX_QUERY_LEN = 400


# characters without a visible form that are not in the categories below:
# combining grapheme joiner, Hangul and Khmer fillers, Mongolian variation
# selectors, the blank Braille pattern
_INVISIBLE = frozenset([0x034F, 0x115F, 0x1160, 0x17B4, 0x17B5, 0x180B, 0x180C, 0x180D, 0x180F,
                        0x2800, 0x3164, 0xFFA0])


def _invisible(c: str) -> bool:
    """A character a reader does not see: control and format characters
    (zero-width, direction overrides, tag characters, soft hyphen), private
    use, unassigned, separators and spaces other than U+0020, variation
    selectors."""
    o = ord(c)
    if c == " ":
        return False
    return (unicodedata.category(c) in ("Cc", "Cf", "Cs", "Co", "Cn", "Zs", "Zl", "Zp")
            or 0xFE00 <= o <= 0xFE0F or 0xE0100 <= o <= 0xE01EF or o in _INVISIBLE)


def check_query(query: str) -> str:
    query = " ".join(query.split())  # newlines/tabs -> spaces, shown as one line
    if not query:
        raise Blocked("empty search query")
    if len(query) > MAX_QUERY_LEN:
        raise Blocked(f"search query longer than {MAX_QUERY_LEN} characters")
    if any(ord(c) < 0x20 or ord(c) == 0x7F for c in query):
        raise Blocked("control characters in search query")
    # the user approves the query they read: nothing in it that shows as
    # nothing (it would reach the search provider all the same)
    hidden = sorted({f"U+{ord(c):04X}" for c in query if _invisible(c)})
    if hidden:
        raise Blocked(f"invisible characters in search query ({', '.join(hidden[:5])}): remove them")
    return query


# Search provider adapters. A request adapter returns the keyword arguments for
# pinned_request (method, json or params, headers); a result adapter turns the
# provider's JSON answer into (title, url, snippet) tuples.
SEARCH_REQUEST = {
    "tavily": lambda q, n, key: {"method": "POST", "headers": {"Authorization": f"Bearer {key}"}, "json": {
        "query": q, "max_results": n, "search_depth": "basic", "include_answer": False}},
    "brave": lambda q, n, key: {"method": "GET", "params": {"q": q, "count": n}, "headers": {
        "X-Subscription-Token": key, "Accept": "application/json"}},
    "exa": lambda q, n, key: {"method": "POST", "headers": {"x-api-key": key}, "json": {
        "query": q, "numResults": n, "type": "auto", "contents": {"highlights": True}}},
    "kagi": lambda q, n, key: {"method": "POST", "headers": {"Authorization": f"Bearer {key}"}, "json": {
        "query": q, "limit": n}},
}


def _items(value) -> list:
    return [r for r in value if isinstance(r, dict)] if isinstance(value, list) else []


def _sub(data, key):
    return data.get(key) if isinstance(data, dict) else None


def _exa_snippet(r: dict) -> str:
    highlights = [h for h in (r.get("highlights") or []) if isinstance(h, str)]
    return " … ".join(highlights) if highlights else (r.get("text") or r.get("summary") or "")


SEARCH_RESULTS = {
    "tavily": lambda d: [(r.get("title"), r.get("url"), r.get("content")) for r in _items(_sub(d, "results"))],
    "brave": lambda d: [(r.get("title"), r.get("url"), r.get("description"))
                        for r in _items(_sub(_sub(d, "web"), "results"))],
    "exa": lambda d: [(r.get("title"), r.get("url"), _exa_snippet(r)) for r in _items(_sub(d, "results"))],
    "kagi": lambda d: [(r.get("title"), r.get("url"), r.get("snippet"))
                       for r in _items(_sub(_sub(d, "data"), "search"))],
}
_TAG = re.compile(r"<[^>]{0,200}>")


def _text(value) -> str:
    """Plain one-line text from an API field (Brave marks hits with <strong>)."""
    if not isinstance(value, str):
        return ""
    return " ".join(_TAG.sub("", value).split())


def search_provider() -> str:
    return os.environ.get("OCBOX_SEARCH_PROVIDER", "").strip().lower()


def search_unavailable() -> str:
    """Why web search cannot work with the current environment ("" = it can)."""
    provider = search_provider()
    if not provider:
        return ("web search is not configured (OCBOX_SEARCH_PROVIDER and OCBOX_SEARCH_API_KEY in "
                "~/.config/opencode-sandbox/env on the host, or `ocbox setup`)")
    if provider not in SEARCH_URLS:
        return (f"unknown search provider {provider!r} (OCBOX_SEARCH_PROVIDER on the host: "
                f"{', '.join(SEARCH_URLS)})")
    if not os.environ.get("OCBOX_SEARCH_API_KEY", "").strip():
        return ("web search is not configured (OCBOX_SEARCH_API_KEY in "
                "~/.config/opencode-sandbox/env on the host, then `ocbox down && ocbox up`)")
    return ""
