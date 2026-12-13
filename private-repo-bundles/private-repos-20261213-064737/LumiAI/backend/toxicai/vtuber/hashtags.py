"""Hashtags + tags for every upload/post, tailored to the reviewed site and within each platform's limits.

Limits used (platform docs / observed behaviour):
- YouTube: description hashtags <= 15 (more than 60 and YouTube ignores all); the first 3 show above the title.
  tags field <= 500 chars total. Shorts carry #Shorts.
- TikTok: caption 2200 chars; 3-8 tags work best (cap 10). Instagram: hard cap 30 (we use <= 20).
- X: 280 chars, 2-3 tags. Threads: one topic tag per post. Twitch chat: none."""
from __future__ import annotations

import re
import urllib.parse

BASE = ["LumiAIReviews", "LumiAI", "AIVTuber", "WebsiteReview"]
GENERIC = ["VTuber", "AIReview", "TechReview", "UXReview", "WebDesign", "ReviewStream", "AI", "Tech"]
TOPICS = {   # keyword in site text/titles -> tags
    r"\bmusic|song|beat|rap|hip.?hop|artist": ["Music", "HipHop", "UndergroundRap", "NewMusic", "IndieArtist"],
    r"\bforum|community|discussion|crew": ["OnlineCommunity", "Forum"],
    r"\bwiki\b": ["Wiki"],
    r"\bshop|store|cart|product|merch": ["Ecommerce", "OnlineShopping"],
    r"\bgame|gaming|play": ["Gaming", "IndieGame"],
    r"\bapp\b|download|ios|android": ["AppReview", "Apps"],
    r"\bchat\b|social|profile|followers": ["SocialMedia", "SocialNetwork"],
    r"\bai\b|machine learning|llm|bot": ["ArtificialIntelligence"],
    r"\branking|leaderboard|chart": ["Leaderboard"],
}
PLATFORM_MAX = {"youtube": 15, "shorts": 15, "tiktok": 10, "instagram": 20, "x": 3, "threads": 1, "twitch": 0}


def _tag(s: str) -> str:
    words = re.findall(r"[A-Za-z0-9]+", s or "")
    t = "".join(w[:1].upper() + w[1:] for w in words)
    return t[:40]


def _corpus(session: dict) -> str:
    ov = session.get("overall") or {}
    parts = [session.get("url", ""), ov.get("title", ""), ov.get("verdict", ""), " ".join(ov.get("highlights") or [])]
    parts += [(r.get("title") or "") + " " + (r.get("verdict") or "") for r in session.get("reviews", [])[:80]]
    parts += [p.get("title", "") for p in (session.get("pages") or [])[:200]]
    return " ".join(parts).lower()


def tags_for(session: dict, platform: str = "youtube", creators: list[dict] | None = None) -> list[str]:
    """Ordered, de-duplicated tag words (no '#'), most specific first."""
    host = urllib.parse.urlparse(session.get("url", "")).netloc.lower().removeprefix("www.")
    name = host.split(".")[0] if host else ""
    text = _corpus(session)
    out = [_tag(name), _tag(name + " review") if name else ""]
    out += [_tag(c.get("name", "")) for c in (creators or []) if c.get("name")]
    for rx, tg in TOPICS.items():
        if re.search(rx, text):
            out += tg
    out += BASE + GENERIC
    if platform in ("shorts",):
        out = ["Shorts"] + out
    if platform == "tiktok":
        out += ["fyp", "foryou"]
    seen, res = set(), []
    for t in out:
        k = t.lower()
        if t and k not in seen:
            seen.add(k)
            res.append(t)
    n = PLATFORM_MAX.get(platform, 10)
    if platform == "threads":
        return [res[0]] if res else []
    if platform == "tiktok" and len(res) > n:      # keep fyp/foryou in TikTok's top 10
        res = res[: n - 2] + ["fyp", "foryou"]
    return res[:n]


def hashtag_line(session: dict, platform: str, creators=None) -> str:
    return " ".join("#" + t for t in tags_for(session, platform, creators))


def youtube_tags(session: dict, creators=None, extra: list[str] | None = None) -> list[str]:
    """Plain tags for the YouTube 'tags' field (<= 500 chars incl. separators/quotes)."""
    host = urllib.parse.urlparse(session.get("url", "")).netloc.removeprefix("www.")
    words = list(extra or []) + [host, f"{host} review"] + [re.sub(r"(?<=[a-z])(?=[A-Z])", " ", t)
                                                           for t in tags_for(session, "youtube", creators)]
    seen, kept, total = set(), [], 0
    for w in words:
        w = (w or "").strip()[:60]
        if not w or w.lower() in seen:
            continue
        cost = len(w) + (2 if " " in w else 0) + 1
        if total + cost > 500:
            break
        seen.add(w.lower())
        kept.append(w)
        total += cost
    return kept
