"""robots.txt compliance + per-host rate limiting."""
from __future__ import annotations

import threading
import time
from typing import Callable
from urllib.parse import urlparse
from urllib.robotparser import RobotFileParser


class RobotsCache:
    def __init__(self, session, user_agent: str, timeout: float = 15):
        self.session = session
        self.user_agent = user_agent
        self.timeout = timeout
        self._cache: dict[str, RobotFileParser | bool] = {}
        self._lock = threading.Lock()

    def _load(self, base: str) -> RobotFileParser | bool:
        url = base + "/robots.txt"
        try:
            r = self.session.get(url, timeout=self.timeout, headers={"User-Agent": self.user_agent})
        except Exception:
            return False  # unreachable robots -> be conservative, skip host
        if r.status_code in (401, 403):
            return False
        if r.status_code >= 400:
            return True   # no robots.txt -> allowed
        rp = RobotFileParser()
        rp.parse(r.text.splitlines())
        return rp

    def allowed(self, url: str) -> bool:
        p = urlparse(url)
        base = f"{p.scheme}://{p.netloc}"
        with self._lock:
            if base not in self._cache:
                self._cache[base] = self._load(base)
            rp = self._cache[base]
        if isinstance(rp, bool):
            return rp
        return rp.can_fetch(self.user_agent, url)

    def crawl_delay(self, url: str) -> float | None:
        p = urlparse(url)
        rp = self._cache.get(f"{p.scheme}://{p.netloc}")
        if isinstance(rp, RobotFileParser):
            d = rp.crawl_delay(self.user_agent)
            return float(d) if d else None
        return None


class HostRateLimiter:
    def __init__(self, per_second: float = 1.0, clock: Callable[[], float] = time.monotonic,
                 sleep: Callable[[float], None] = time.sleep):
        self.min_interval = 1.0 / per_second if per_second > 0 else 0.0
        self.clock, self.sleep = clock, sleep
        self._next: dict[str, float] = {}
        self._lock = threading.Lock()

    def wait(self, url: str, extra_delay: float | None = None) -> float:
        host = urlparse(url).netloc
        interval = max(self.min_interval, extra_delay or 0.0)
        with self._lock:
            now = self.clock()
            at = max(now, self._next.get(host, now))
            self._next[host] = at + interval
        delay = at - now
        if delay > 0:
            self.sleep(delay)
        return delay
