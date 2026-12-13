"""Polite crawler that turns web sources into a local, tagged, deduplicated dataset."""
from __future__ import annotations

import hashlib
import io
import itertools
from pathlib import Path
from typing import Iterator

from ..db import Database
from ..metadata import write_sidecar
from .polite import HostRateLimiter, RobotsCache
from .sources import Candidate, DanbooruSource, SeedPageSource, WikimediaSource

MIN_SIDE = 256
# Official APIs whose published API terms permit programmatic access (identified UA, rate limit, maxlag).
# robots.txt "Disallow: /w/" on Wikimedia targets page crawlers, not the documented Action API.
# Every other URL (image files, seed pages, Danbooru etc.) must pass robots.txt.
OFFICIAL_API_PREFIXES = ("https://commons.wikimedia.org/w/api.php?",)
MAX_BYTES = 25 * 1024 * 1024


class Crawler:
    def __init__(self, db: Database, out_dir: Path, session=None, user_agent: str = "ToxicAI-Crawler/0.1",
                 rate_per_host: float = 1.0, safe_only: bool = True, limiter: HostRateLimiter | None = None,
                 tagger=None):
        if session is None:
            import requests
            session = requests.Session()
        self.db, self.out_dir, self.session = db, Path(out_dir), session
        self.ua = user_agent
        self.safe_only = safe_only
        self.robots = RobotsCache(session, user_agent)
        self.limiter = limiter or HostRateLimiter(rate_per_host)
        self.tagger = tagger     # optional callable(PIL.Image) -> (tags, caption)
        self.stats = {"saved": 0, "skipped_robots": 0, "duplicates": 0, "errors": 0, "too_small": 0}

    def _get(self, url: str):
        if not url.startswith(OFFICIAL_API_PREFIXES) and not self.robots.allowed(url):
            self.stats["skipped_robots"] += 1
            return None
        self.limiter.wait(url, self.robots.crawl_delay(url))
        try:
            r = self.session.get(url, timeout=30, headers={"User-Agent": self.ua})
        except Exception:
            self.stats["errors"] += 1
            return None
        if r.status_code == 429:   # server asked us to slow down
            self.limiter.wait(url, 30)
            self.stats["errors"] += 1
            return None
        if r.status_code != 200:
            self.stats["errors"] += 1
            return None
        return r

    def fetch_json(self, url: str):
        r = self._get(url)
        if r is None:
            return None
        try:
            return r.json()
        except ValueError:
            return None

    def fetch_text(self, url: str):
        r = self._get(url)
        if r is None or "html" not in r.headers.get("Content-Type", "text/html"):
            return None
        return r.text

    def build_sources(self, sources: list[str], queries: list[str], danbooru_tags: list[str],
                      seed_urls: list[str]) -> Iterator[Candidate]:
        gens = []
        if "wikimedia" in sources and queries:
            gens.append(WikimediaSource(self.fetch_json, safe_only=self.safe_only).candidates(queries))
        if "danbooru" in sources and danbooru_tags:
            gens.append(DanbooruSource(self.fetch_json, safe_only=self.safe_only).candidates(danbooru_tags))
        if seed_urls:
            gens.append(SeedPageSource(self.fetch_json, self.fetch_text, safe_only=self.safe_only).candidates(seed_urls))
        for batch in itertools.zip_longest(*gens):   # round-robin so no source starves the others
            for c in batch:
                if c is not None:
                    yield c

    def save_candidate(self, c: Candidate) -> bool:
        from PIL import Image

        if self.db.visited(c.image_url):
            self.stats["duplicates"] += 1
            return False
        r = self._get(c.image_url)
        if r is None:
            return False
        self.db.mark_visited(c.image_url, r.status_code)
        data = r.content
        if len(data) > MAX_BYTES or not r.headers.get("Content-Type", "image/").startswith("image/"):
            self.stats["errors"] += 1
            return False
        sha = hashlib.sha256(data).hexdigest()
        if self.db.has_sha(sha):
            self.stats["duplicates"] += 1
            return False
        try:
            Image.open(io.BytesIO(data)).verify()
            img = Image.open(io.BytesIO(data))
            w, h = img.size
            fmt = (img.format or "PNG").lower().replace("jpeg", "jpg")
        except Exception:
            self.stats["errors"] += 1
            return False
        if min(w, h) < MIN_SIDE:
            self.stats["too_small"] += 1
            return False
        tags, caption = list(c.tags), c.caption
        if self.tagger is not None:
            try:
                t_tags, t_caption = self.tagger(img.convert("RGB"))
                tags = list(dict.fromkeys(t_tags + tags))
                caption = caption or t_caption
            except Exception:
                pass
        folder = self.out_dir / c.source / sha[:2]
        folder.mkdir(parents=True, exist_ok=True)
        path = folder / f"{sha}.{fmt}"
        path.write_bytes(data)
        write_sidecar(path, "dataset_image", source=c.source, source_url=c.image_url, page_url=c.page_url,
                      license=c.license, author=c.author, tags=tags, caption=caption, width=w, height=h,
                      rating=c.rating)
        self.db.add_image(sha256=sha, path=str(path), source=c.source, source_url=c.image_url,
                          page_url=c.page_url, license=c.license, author=c.author, tags=tags, caption=caption,
                          width=w, height=h, rating=c.rating,
                          use_for_training=False)   # crawled refs feed the searchable library, not training
        self.stats["saved"] += 1
        return True

    def run(self, progress, sources: list[str], queries: list[str], danbooru_tags: list[str],
            seed_urls: list[str], max_images: int) -> dict:
        progress.stage("crawling " + ", ".join(sources + (["seed pages"] if seed_urls else [])), max_images)
        for c in self.build_sources(sources, queries, danbooru_tags, seed_urls):
            progress.check()
            if self.save_candidate(c):
                progress(self.stats["saved"])
                if self.stats["saved"] % 25 == 0:
                    progress.log(f"saved {self.stats['saved']} images {self.stats}")
            if self.stats["saved"] >= max_images:
                break
        progress.log(f"crawl finished: {self.stats}")
        return dict(self.stats)
