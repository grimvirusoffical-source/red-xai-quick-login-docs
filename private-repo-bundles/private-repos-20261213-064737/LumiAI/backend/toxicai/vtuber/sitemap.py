"""User-supplied sitemaps for the site reviewer (for sites her crawler can't map well: JS-only nav, hidden areas).

Accepts sitemap.xml, sitemap indexes (resolved recursively), .xml.gz, plain .txt (one URL per line), CSV (any cell
holding a URL / a url|loc column) and JSON (["..."], [{"url"|"loc": ...}] or {"urls": [...]}), uploaded or by URL.
Remote sitemaps are fetched by the caller through her logged-in private browser session, so protected sitemaps and
URLs work. Output URLs are normalized (tracking params stripped), deduped, same-site only, and pass the reviewer's
safety filter (no logout/delete/checkout/... URLs).
"""
from __future__ import annotations

import csv
import gzip
import io
import json
import re
import xml.etree.ElementTree as ET
from urllib.parse import urljoin, urlparse

MAX_BYTES = 10 * 1024 * 1024          # one uploaded/fetched file
MAX_UNZIPPED = 50 * 1024 * 1024       # after .gz (sitemaps.org limit is 50 MB uncompressed)
MAX_RAW_URLS = 50_000                 # per file (sitemaps.org limit)
MAX_SITEMAPS = 50                     # nested sitemap files followed from an index
MAX_DEPTH = 3
MAX_PAGES = 2000                      # pages handed to the picker


class SitemapError(ValueError):
    pass


def _local(tag: str) -> str:
    return tag.rsplit("}", 1)[-1].lower()


def _decode(data: bytes, name: str = "") -> str:
    if len(data) > MAX_BYTES:
        raise SitemapError(f"sitemap file is too big ({len(data) // 1048576} MB; max {MAX_BYTES // 1048576} MB)")
    if data[:2] == b"\x1f\x8b":
        try:
            with gzip.GzipFile(fileobj=io.BytesIO(data)) as g:
                data = g.read(MAX_UNZIPPED + 1)
        except (OSError, EOFError) as e:
            raise SitemapError(f"couldn't unzip {name or 'the .gz sitemap'}: {e}") from e
        if len(data) > MAX_UNZIPPED:
            raise SitemapError(f"unzipped sitemap is over {MAX_UNZIPPED // 1048576} MB")
    elif name.lower().endswith(".gz"):
        raise SitemapError(f"{name} ends in .gz but isn't gzip data")
    for enc in ("utf-8-sig", "utf-16", "latin-1"):
        try:
            return data.decode(enc)
        except UnicodeDecodeError:
            continue
    raise SitemapError("couldn't read the sitemap text")


def parse(data: bytes, name: str = "") -> dict:
    """-> {"kind": "urlset"|"index"|"txt"|"csv"|"json", "pages": [...], "sitemaps": [...]} (raw, unfiltered)."""
    text = _decode(data, name).strip()
    if not text:
        raise SitemapError("the sitemap is empty")
    low = name.lower().removesuffix(".gz")
    if text.startswith("<"):
        if re.search(r"(?i)<!(DOCTYPE|ENTITY)", text[:4096]):
            raise SitemapError("sitemap XML with DOCTYPE/ENTITY declarations isn't accepted")
        try:
            root = ET.fromstring(text)
        except ET.ParseError as e:
            if re.search(r"(?i)<html", text[:2000]):
                raise SitemapError("that's an HTML page, not a sitemap (the link may need a log-in or be wrong)")
            raise SitemapError(f"invalid sitemap XML: {e}") from e
        kind = _local(root.tag)
        locs = [(el.text or "").strip() for el in root.iter() if _local(el.tag) == "loc" and (el.text or "").strip()]
        if kind == "sitemapindex":
            return _cap({"kind": "index", "pages": [], "sitemaps": locs})
        if kind == "urlset":
            return _cap({"kind": "urlset", "pages": locs, "sitemaps": []})
        if kind in ("rss", "feed"):               # RSS/Atom feeds are allowed as sitemaps too
            links = [(el.text or el.get("href") or "").strip() for el in root.iter() if _local(el.tag) == "link"]
            return _cap({"kind": "urlset", "pages": [u for u in links if u], "sitemaps": []})
        raise SitemapError(f"unknown XML root <{kind}> (expected <urlset> or <sitemapindex>)")
    if text[0] in "[{" or low.endswith(".json"):
        try:
            js = json.loads(text)
        except ValueError as e:
            raise SitemapError(f"invalid JSON: {e}") from e
        items = js.get("urls") or js.get("pages") or js.get("sitemap") or [] if isinstance(js, dict) else js
        if not isinstance(items, list):
            raise SitemapError('JSON must be a list of URLs, a list of {"url": ...}, or {"urls": [...]}')
        out, maps = [], []
        for it in items:
            u = it if isinstance(it, str) else (it.get("url") or it.get("loc") or it.get("href") or "") \
                if isinstance(it, dict) else ""
            (maps if isinstance(it, dict) and it.get("type") == "sitemap" else out).append(str(u).strip())
        return _cap({"kind": "json", "pages": [u for u in out if u], "sitemaps": [u for u in maps if u]})
    if low.endswith(".csv") or ("," in text.splitlines()[0] and not low.endswith(".txt")):
        rows = list(csv.reader(io.StringIO(text)))
        head = [c.strip().lower() for c in rows[0]] if rows else []
        col = next((i for i, h in enumerate(head) if h in ("url", "loc", "link", "address", "page", "href")), None)
        cells = [r[col] for r in rows[1:] if col is not None and len(r) > col] if col is not None else \
            [c for r in rows for c in r]
        return _cap({"kind": "csv", "pages": [c.strip() for c in cells if _urlish(c.strip())], "sitemaps": []})
    lines = [ln.strip() for ln in text.splitlines()]
    return _cap({"kind": "txt", "pages": [ln for ln in lines if _urlish(ln) and not ln.startswith("#")],
                 "sitemaps": []})


def _urlish(s: str) -> bool:
    return bool(re.match(r"(?i)^(https?://\S+|/\S*)$", s))


def _cap(d: dict) -> dict:
    if len(d["pages"]) + len(d["sitemaps"]) > MAX_RAW_URLS:
        raise SitemapError(f"sitemap lists more than {MAX_RAW_URLS:,} URLs; split it or upload a smaller one")
    if not d["pages"] and not d["sitemaps"]:
        raise SitemapError("no URLs found in the sitemap")
    return d


def is_sitemap_url(u: str) -> bool:
    return bool(re.search(r"(?i)(sitemap[^/]*|\.xml(\.gz)?)$", urlparse(u).path))


def resolve(first: dict, fetch, root: str, normalize_url, crawlable) -> dict:
    """Follow nested sitemaps (index -> child sitemaps, recursively) with `fetch(url) -> bytes`, then clean.
    Returns {"urls": [...], "sitemaps_read": n, "skipped": {"offsite": n, "unsafe": n, "dupes": n},
    "errors": [...], "truncated": bool}."""
    pages, errors, read = list(first["pages"]), [], 1
    seen_maps: set[str] = set()
    queue = [(urljoin(root, m), 1) for m in first["sitemaps"]]
    # a JSON/TXT list may point at sitemap files too
    queue += [(urljoin(root, p), 1) for p in first["pages"] if is_sitemap_url(p) and first["kind"] != "urlset"]
    pages = [p for p in pages if not (is_sitemap_url(p) and first["kind"] != "urlset")]
    from .site_review import same_site
    while queue:
        sm, depth = queue.pop(0)
        if sm in seen_maps:
            continue
        seen_maps.add(sm)
        if not same_site(sm, root):
            errors.append(f"skipped off-site sitemap {sm}")
            continue
        if depth > MAX_DEPTH:
            errors.append(f"sitemap nesting deeper than {MAX_DEPTH} at {sm}")
            continue
        if read >= MAX_SITEMAPS:
            errors.append(f"stopped after {MAX_SITEMAPS} sitemap files")
            break
        try:
            d = parse(fetch(sm), urlparse(sm).path)
            read += 1
        except Exception as e:
            errors.append(f"{sm}: {str(e)[:160]}")
            continue
        pages += d["pages"]
        queue += [(urljoin(sm, m), depth + 1) for m in d["sitemaps"]]
    return {**clean(pages, root, normalize_url, crawlable), "sitemaps_read": read, "errors": errors[:20]}


def clean(urls: list[str], root: str, normalize_url, crawlable) -> dict:
    from .site_review import UNSAFE_URL, same_site
    out, seen = [], set()
    sk = {"offsite": 0, "unsafe": 0, "dupes": 0, "invalid": 0}
    for u in urls:
        u = urljoin(root, u.strip())
        if not re.match(r"(?i)^https?://[^/\s]+", u):
            sk["invalid"] += 1
            continue
        n = normalize_url(u)
        key = re.sub(r"^(https?://)www\.", r"\1", n, flags=re.I).split("://", 1)[-1]   # www/http dupes too
        if key in seen:
            sk["dupes"] += 1
            continue
        seen.add(key)
        if not same_site(n, root):
            sk["offsite"] += 1
        elif UNSAFE_URL.search(n) or not crawlable(n, root):
            sk["unsafe"] += 1
        else:
            out.append(n)
    trunc = len(out) > MAX_PAGES
    return {"urls": out[:MAX_PAGES], "skipped": sk, "truncated": trunc, "total": len(out)}


def path_parent(url: str, known: set[str], home: str | None) -> str | None:
    """Nearest known ancestor by path: /a/b/c -> /a/b -> /a -> home."""
    p = urlparse(url)
    parts = [x for x in p.path.split("/") if x]
    base = f"{p.scheme}://{p.netloc}"
    if p.query:                                   # /a?x=1 -> /a
        cand = base + ("/" + "/".join(parts) if parts else "/")
        if cand in known and cand != url:
            return cand
    for i in range(len(parts) - 1, -1, -1):
        cand = base + ("/" + "/".join(parts[:i]) if i else "/")
        if cand in known and cand != url:
            return cand
    return home if home and home != url else None


def title_from_path(url: str) -> str:
    seg = [x for x in urlparse(url).path.split("/") if x]
    if not seg:
        return "Home"
    t = re.sub(r"\.(html?|php|aspx?)$", "", seg[-1])
    return re.sub(r"[-_]+", " ", t).strip().capitalize() or url


UNSAFE_FETCH = re.compile(r"(?i)(log-?out|sign-?out|logoff|delete|destroy|unsubscribe|checkout|/pay\b|purchase)")
