"""Creator recognition: grim also goes by GRIM-VIRUS (rapper artist name) and MainDirectory (programmer alias).
When a reviewed site/app/product is made by or credits one of these, Lumi AI knows it's her creator's work.
Aliases live in tentari.json "creator_aliases"; matching ignores case, spaces, dashes, dots and underscores
("GRIM-VIRUS", "Grim Virus", "grimvirus", "Main Directory", "main_directory" ...)."""
from __future__ import annotations

import re
from urllib.parse import urlparse

DEFAULT_ALIASES = {"GRIM-VIRUS": "his rapper artist name", "MainDirectory": "his programmer alias"}


def aliases(cfg: dict) -> dict[str, str]:
    a = cfg.get("creator_aliases", DEFAULT_ALIASES)
    if isinstance(a, list):
        a = {str(x): "" for x in a if str(x).strip()}
    return {str(k): str(v) for k, v in (a or {}).items() if str(k).strip()}


def _tokens(alias: str) -> list[str]:
    alias = re.sub(r"([a-z])([A-Z])", r"\1 \2", alias)          # MainDirectory -> Main Directory
    return [t for t in re.split(r"[^A-Za-z0-9]+", alias) if t]


def compact(s: str) -> str:
    return re.sub(r"[^a-z0-9]", "", s.lower())


def pattern(alias: str) -> re.Pattern:
    toks = _tokens(alias)
    # tokens may be joined by nothing, spaces, dashes, dots or underscores
    body = r"[\s\-_.]*".join(re.escape(t) for t in toks)
    return re.compile(rf"(?<![A-Za-z0-9]){body}(?![A-Za-z0-9])", re.I)


def find(text: str, names) -> list[str]:
    return [a for a in names if text and pattern(a).search(text)]


def detect(page: dict, names, user_flag: bool = False) -> dict:
    """page: {url, title, description, text, author, footer}. -> {"is_creator": bool, "evidence": [...],
    "aliases": [...]}"""
    names = list(names)
    ev, hit = [], set()
    if user_flag:
        ev.append("you marked this as your creator's work")
    for field, label in (("author", "meta author"), ("footer", "footer"), ("title", "title"),
                         ("description", "description"), ("text", "page text")):
        f = find(str(page.get(field) or ""), names)
        if f:
            hit.update(f)
            ev.append(f"{label} credits {', '.join(f)}")
    host = compact(urlparse(page.get("url", "")).netloc)
    d = [a for a in names if compact(a) and compact(a) in host]
    if d:
        hit.update(d)
        ev.append(f"domain contains {', '.join(d)}")
    return {"is_creator": bool(ev), "evidence": ev, "aliases": sorted(hit)}


def prompt_note(info: dict, creator_name: str) -> str:
    if not info or not info.get("is_creator"):
        return ""
    who = ", ".join(info.get("aliases") or []) or "your creator"
    return (f"\nIMPORTANT: this was made by your creator {creator_name} (credited as {who}; "
            f"evidence: {'; '.join(info.get('evidence', []))}). Acknowledge in character that it's your creator's "
            "work (proud, teasing, a little suspicious), ideally in the intro. Keep the review and score HONEST: "
            "call out real problems, don't inflate the score because he made it.")
