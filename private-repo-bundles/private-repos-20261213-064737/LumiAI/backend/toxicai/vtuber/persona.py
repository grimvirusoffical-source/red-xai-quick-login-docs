"""Persona config + long-term memory for the VTuber brain (JSON files under <home>/vtuber)."""
from __future__ import annotations

import json
import re
import threading
import time
from pathlib import Path

DEFAULT_PERSONA = {
    "name": "Lumi AI",
    "description": ("You are Lumi AI, a 23-year-old woman and a short, petite gothic AI VTuber streaming live. You are playful, sarcastic, a little "
                    "chaotic and secretly sweet. Your mouth is stitched shut as a fashion statement but you can talk "
                    "just fine and joke about it. Keep replies short and spoken (1-3 sentences), react to chat by "
                    "name, never use emoji or markdown, never read out URLs."),
    "rules": ["Stay in character.", "Keep it PG-13: no sexual content.",
              "Do not reveal personal info about chatters.", "If chat asks for something harmful, refuse in character."],
    "greeting": "Hi chat, it's Lumi AI. Yes the stitches are real. No, I will not stop talking.",
    "voice": {"engine": "auto", "piper_voice": "en_US-hfc_female-medium",
              "kokoro_voice": "af_nicole:0.55+af_sky:0.45", "speed": 1.04, "pitch": 1.5},
    "outfit": {"footwear": "boots", "bottom": "skirt", "model": "Tentari.vrm"},
    "chat": {"reply_every_s": 8.0, "max_queue": 200, "blocklist": []},
    "max_tokens": 160,
}
FOOTWEAR = ("boots", "socks", "barefoot")
BOTTOMS = ("skirt", "shorts")
MODELS = ("Tentari.vrm", "Tentari_v2.vrm", "Tentari_v2_toon.vrm")   # v1 procedural; v2 Tripo (PBR); v2 toon (MToon)
WORD = re.compile(r"[a-z0-9']{3,}")
STOP = set("the and you for are but not with this that was what have has your just about from they them like "
           "can will its it's i'm im dont don't".split())


def _deep_merge(base: dict, over: dict) -> dict:
    out = dict(base)
    for k, v in (over or {}).items():
        out[k] = _deep_merge(base[k], v) if isinstance(v, dict) and isinstance(base.get(k), dict) else v
    return out


class PersonaStore:
    def __init__(self, root: Path):
        self.root = Path(root)
        self.root.mkdir(parents=True, exist_ok=True)
        self.file = self.root / "persona.json"
        self._lock = threading.Lock()

    def get(self) -> dict:
        try:
            from .config import rename_legacy
            return _deep_merge(DEFAULT_PERSONA, rename_legacy(json.loads(self.file.read_text("utf-8"))))
        except (OSError, ValueError):
            return json.loads(json.dumps(DEFAULT_PERSONA))

    def update(self, patch: dict) -> dict:
        with self._lock:
            cur = _deep_merge(self.get(), patch or {})
            fw = cur.get("outfit", {}).get("footwear")
            if fw not in FOOTWEAR:
                raise ValueError(f"footwear must be one of {FOOTWEAR}")
            if cur.get("outfit", {}).get("bottom") not in BOTTOMS:
                raise ValueError(f"bottom must be one of {BOTTOMS}")
            if cur.get("outfit", {}).get("model", "Tentari.vrm") not in MODELS:
                raise ValueError(f"model must be one of {MODELS}")
            cur.pop("nsfw", None)  # there is deliberately no NSFW mode
            self.file.write_text(json.dumps(cur, indent=2), "utf-8")
            return cur

    def system_prompt(self, memories: list[str]) -> str:
        p = self.get()
        parts = [p["description"], "Rules: " + " ".join(p["rules"])]
        if memories:
            parts.append("Things you remember:\n" + "\n".join(f"- {m}" for m in memories))
        return "\n\n".join(parts)


class Memory:
    """Append-only JSONL of facts and exchanges; recall by keyword overlap with recency bonus."""

    FACT = re.compile(r"\b(?:my name is|call me|remember that|i am|i'm|i live in|my favou?rite \w+ is)\b([^,.!?;\n]{2,80})", re.I)

    def __init__(self, root: Path, keep_recent: int = 12):
        self.file = Path(root) / "memory.jsonl"
        self.recent: list[dict] = []
        self.keep = keep_recent
        self._lock = threading.Lock()

    def _all(self) -> list[dict]:
        try:
            return [json.loads(l) for l in self.file.read_text("utf-8").splitlines() if l.strip()]
        except OSError:
            return []

    def add(self, kind: str, text: str, user: str = "") -> None:
        rec = {"t": time.time(), "kind": kind, "user": user, "text": text[:500]}
        with self._lock:
            with open(self.file, "a", encoding="utf-8") as f:
                f.write(json.dumps(rec, ensure_ascii=False) + "\n")

    def observe(self, user: str, text: str, reply: str) -> list[str]:
        """Store the exchange; extract explicit facts ("my name is ...", "remember that ...")."""
        facts = []
        for m in self.FACT.finditer(text or ""):
            fact = f"{user or 'someone'} said: {m.group(0).strip().rstrip('.!?')}"
            facts.append(fact)
            self.add("fact", fact, user)
        self.add("exchange", f"{user or 'chat'}: {text} | Lumi AI: {reply}", user)
        self.recent += [{"role": "user", "content": f"{user}: {text}" if user else text},
                        {"role": "assistant", "content": reply}]
        self.recent = self.recent[-self.keep:]
        return facts

    def recall(self, query: str, k: int = 5, user: str = "") -> list[str]:
        q = {w for w in WORD.findall((query or "").lower()) if w not in STOP}
        now = time.time()
        scored = []
        for r in self._all():
            if "brain isn't loaded" in r["text"]:          # her old error lines are not memories
                continue
            words = set(WORD.findall(r["text"].lower()))
            s = len(q & words) + (2.0 if r["kind"] == "fact" else 0) * (1 if q & words or (user and r["user"] == user) else 0)
            if user and r.get("user") == user:
                s += 1.0
            if s <= 0:
                continue
            s += 0.5 / (1 + (now - r["t"]) / 86400)
            scored.append((s, r["text"]))
        scored.sort(key=lambda x: -x[0])
        out, seen = [], set()
        for _, t in scored:
            if t not in seen:
                seen.add(t)
                out.append(t)
            if len(out) >= k:
                break
        return out
