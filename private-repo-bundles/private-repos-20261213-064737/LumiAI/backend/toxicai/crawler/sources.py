"""Crawl sources. Each yields Candidate images with tags/license metadata."""
from __future__ import annotations

from dataclasses import dataclass, field
from html.parser import HTMLParser
from typing import Iterator
from urllib.parse import quote_plus, urljoin, urlparse


@dataclass
class Candidate:
    image_url: str
    source: str
    page_url: str = ""
    tags: list[str] = field(default_factory=list)
    license: str = ""
    author: str = ""
    rating: str = ""
    caption: str = ""


class Source:
    name = "base"

    def __init__(self, fetch_json, fetch_text=None, safe_only: bool = True):
        self.fetch_json = fetch_json      # callable(url) -> dict|list|None (polite)
        self.fetch_text = fetch_text      # callable(url) -> str|None (polite)
        self.safe_only = safe_only

    def candidates(self, queries: list[str]) -> Iterator[Candidate]:
        raise NotImplementedError


def _strip_html(s: str) -> str:
    out, depth = [], 0
    for ch in s or "":
        if ch == "<":
            depth += 1
        elif ch == ">":
            depth = max(0, depth - 1)
        elif not depth:
            out.append(ch)
    return "".join(out).strip()


class WikimediaSource(Source):
    """Wikimedia Commons API: freely licensed media; license + author recorded per file."""
    name = "wikimedia"
    API = "https://commons.wikimedia.org/w/api.php"

    def candidates(self, queries: list[str]) -> Iterator[Candidate]:
        for q in queries:
            offset = 0
            while True:
                url = (f"{self.API}?action=query&format=json&generator=search&gsrnamespace=6"
                       f"&gsrsearch={quote_plus(q + ' filetype:bitmap')}&gsrlimit=50&gsroffset={offset}"
                       f"&prop=imageinfo&iiprop=url|size|mime|extmetadata&iiurlwidth=1024&maxlag=5")
                data = self.fetch_json(url)
                if not data:
                    break
                pages = (data.get("query") or {}).get("pages") or {}
                for page in pages.values():
                    info = (page.get("imageinfo") or [{}])[0]
                    if not str(info.get("mime", "")).startswith("image/"):
                        continue
                    meta = info.get("extmetadata") or {}

                    def get(k):
                        return (meta.get(k) or {}).get("value", "")
                    cats = [c.strip().lower().replace(" ", "_") for c in get("Categories").split("|") if c.strip()]
                    yield Candidate(
                        image_url=info.get("thumburl") or info.get("url", ""),
                        source=self.name, page_url=info.get("descriptionurl", ""), tags=cats,
                        license=_strip_html(get("LicenseShortName")), author=_strip_html(get("Artist")),
                        caption=_strip_html(get("ImageDescription"))[:500],
                    )
                cont = data.get("continue") or {}
                if "gsroffset" not in cont:
                    break
                offset = cont["gsroffset"]


class DanbooruSource(Source):
    """Danbooru JSON API. NOTE: danbooru.donmai.us robots.txt currently disallows all bots (incl. *.json), so the
    crawler's robots check skips it; it is off by default and only works if their robots.txt allows it.
    Danbooru public JSON API (tag-rich anime art). Images are copyrighted by their artists: stored for
    personal, local reference/training only; the license field records that."""
    name = "danbooru"
    API = "https://danbooru.donmai.us/posts.json"
    SAFE = {"g", "s"}   # general / sensitive; q and e excluded when safe_only

    def candidates(self, queries: list[str]) -> Iterator[Candidate]:
        for q in queries:
            for page in range(1, 51):
                data = self.fetch_json(f"{self.API}?tags={quote_plus(q)}&limit=100&page={page}")
                if not data or not isinstance(data, list):
                    break
                for p in data:
                    rating = p.get("rating", "")
                    if self.safe_only and rating not in self.SAFE:
                        continue
                    url = p.get("large_file_url") or p.get("file_url")
                    if not url or str(p.get("file_ext", "")).lower() not in ("jpg", "jpeg", "png", "webp"):
                        continue
                    tags: list[str] = []
                    for key in ("tag_string_character", "tag_string_copyright", "tag_string_general"):
                        tags += [t for t in (p.get(key) or "").split() if t]
                    yield Candidate(
                        image_url=url, source=self.name, page_url=f"https://danbooru.donmai.us/posts/{p.get('id')}",
                        tags=tags, author=(p.get("tag_string_artist") or "").replace(" ", ", "),
                        license="artist copyright - personal local use only", rating=rating,
                    )


class _ImgParser(HTMLParser):
    def __init__(self):
        super().__init__()
        self.images: list[tuple[str, str]] = []
        self.links: list[str] = []

    def handle_starttag(self, tag, attrs):
        a = dict(attrs)
        if tag == "img":
            src = a.get("src") or a.get("data-src")
            if src:
                self.images.append((src, a.get("alt") or ""))
        elif tag == "meta" and a.get("property") == "og:image" and a.get("content"):
            self.images.append((a["content"], ""))
        elif tag == "a" and a.get("href"):
            self.links.append(a["href"])


class SeedPageSource(Source):
    """User-provided seed pages: collects <img>/og:image and follows same-site links one level deep."""
    name = "web"

    def __init__(self, *a, max_pages: int = 50, **kw):
        super().__init__(*a, **kw)
        self.max_pages = max_pages

    def candidates(self, queries: list[str]) -> Iterator[Candidate]:
        for seed in queries:
            host = urlparse(seed).netloc
            queue, seen = [seed], set()
            while queue and len(seen) < self.max_pages:
                page = queue.pop(0)
                if page in seen:
                    continue
                seen.add(page)
                html = self.fetch_text(page) if self.fetch_text else None
                if not html:
                    continue
                p = _ImgParser()
                p.feed(html)
                for src, alt in p.images:
                    full = urljoin(page, src)
                    if full.startswith("http"):
                        tags = [w.lower() for w in alt.replace(",", " ").split() if len(w) > 2][:20]
                        yield Candidate(image_url=full, source=self.name, page_url=page, tags=tags,
                                        caption=alt[:300], license="unknown - check source")
                if page == seed:
                    for href in p.links:
                        full = urljoin(page, href).split("#")[0]
                        if urlparse(full).netloc == host and full not in seen:
                            queue.append(full)
