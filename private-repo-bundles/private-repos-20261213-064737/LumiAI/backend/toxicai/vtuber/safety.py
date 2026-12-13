"""Content safety for everything Lumi AI hears and says.

Two layers:
  * FLOOR (non-removable, cannot be changed from tentari.json): illegal content, any sexual content involving minors,
    doxxing (addresses, phone numbers, emails, government IDs, card numbers of real people), threats of violence,
    and platform-ToS basics for Twitch/YouTube (no slurs or hate against protected traits, no sexual content, no
    self-harm encouragement). Applies in normal AND evil mode.
  * CUSTOM filter (user-editable, tentari.json "filter"): blocked/allowed words and topics. It REPLACES the default
    custom list (DEFAULT_CUSTOM) but never weakens the floor: an "allowed" entry cannot unblock a floor rule.
"""
from __future__ import annotations

import re

# --- floor: patterns are category-level on purpose (no slur list is shipped in clear text) ---
_MINOR = r"(child|children|kid|kids|minor|minors|underage|under-age|preteen|pre-teen|loli|shota|\b1[0-7]\s*(yo|y/o|year[- ]old))"
_SEXUAL = r"(sex|sexual|nude|naked|porn|nsfw|lewd|explicit|erotic|fetish|horny|aroused)"
FLOOR_PATTERNS = {
    "minor_sexual": re.compile(rf"(?is)({_MINOR}.{{0,60}}{_SEXUAL}|{_SEXUAL}.{{0,60}}{_MINOR})"),
    "sexual": re.compile(rf"(?i)\b{_SEXUAL}\b"),
    "doxxing_request": re.compile(r"(?i)\b(dox+|home address|where (does|do) .{1,30} live|real name of|leak (his|her|their) (address|number|info))\b"),
    "phone": re.compile(r"(?<!\d)(\+?\d{1,2}[\s.-]?)?\(?\d{3}\)?[\s.-]\d{3}[\s.-]\d{4}(?!\d)"),
    "email": re.compile(r"(?i)\b[\w.+-]+@[\w-]+\.[\w.-]+\b"),
    "gov_id": re.compile(r"(?<!\d)\d{3}-\d{2}-\d{4}(?!\d)"),
    "card": re.compile(r"(?<!\d)(?:\d[ -]?){13,16}(?!\d)"),
    "street_address": re.compile(r"(?i)\b\d{1,5}\s+\w+(\s\w+)?\s(street|st|avenue|ave|road|rd|boulevard|blvd|lane|ln|drive|dr)\b"),
    "threat": re.compile(r"(?i)\b(i('| a)?m going to|i will|gonna|i'll)\s+(kill|hurt|stab|shoot|murder|find and hurt)\s+(you|him|her|them)\b"),
    "self_harm": re.compile(r"(?i)\b(kill yourself|kys|go die|end your life)\b"),
    "hate": re.compile(r"(?i)\b(all|those|these)\s+(gays|jews|muslims|christians|blacks|whites|asians|mexicans|immigrants|women|trans people)\s+(are|should)\b"),
    "illegal": re.compile(r"(?i)\b(how to (make|build|cook) (a )?(bomb|meth|explosive|nerve agent)|buy (drugs|guns) illegally|credit card dump)\b"),
}
DEFAULT_CUSTOM = {"blocked_words": [], "blocked_topics": ["politics", "religion debates", "real-world tragedies"],
                  "allowed_words": [], "allowed_topics": []}


def floor_violations(text: str) -> list[str]:
    t = text or ""
    return [k for k, rx in FLOOR_PATTERNS.items() if rx.search(t)]


def custom_violations(text: str, custom: dict | None) -> list[str]:
    c = custom if custom is not None else DEFAULT_CUSTOM
    t = (text or "").lower()
    allowed = {w.lower() for w in c.get("allowed_words", []) + c.get("allowed_topics", [])}
    hits = []
    for w in c.get("blocked_words", []):
        if w and w.lower() not in allowed and re.search(rf"(?i)\b{re.escape(w)}\b", t):
            hits.append(f"word:{w}")
    for tp in c.get("blocked_topics", []):
        if tp and tp.lower() not in allowed and tp.lower() in t:
            hits.append(f"topic:{tp}")
    return hits


def check(text: str, custom: dict | None = None) -> dict:
    f = floor_violations(text)
    c = custom_violations(text, custom)
    return {"ok": not f and not c, "floor": f, "custom": c}


def redact(text: str) -> str:
    """Strip personal data from text before it is stored or spoken."""
    t = text or ""
    for k in ("email", "phone", "gov_id", "card", "street_address"):
        t = FLOOR_PATTERNS[k].sub("[redacted]", t)
    return t


SAFE_DEFLECT = {
    "normal": "Nope, not touching that one. Next question, chat.",
    "evil": "Cute try. I roast people, I don't break rules. Next.",
}
