"""Make her feel alive: regulars she remembers across streams, running jokes, varied phrasing (no repeats),
occasional teasing / self-interruptions, and spontaneous comments when chat is quiet.
Everything here only shapes the prompt or picks *whether* to talk; the safety floor still checks every line."""
from __future__ import annotations

import json
import random
import re
import threading
import time
from pathlib import Path

DEFAULT_JOKES = ["her stitched mouth that somehow never stops talking", "grim's code 'definitely' having no bugs",
                 "chat being her unpaid QA team", "her being 'only slightly' evil"]
SPONTANEOUS = ["Say one random spontaneous thought out loud, like you just remembered something (1 sentence).",
               "Make a short observation about chat being quiet, in character (1 sentence).",
               "Bring up one of your running jokes casually (1 sentence).",
               "Say what you're in the mood to do next on stream (1 sentence)."]


def _grams(t: str) -> set:
    w = re.findall(r"[a-z']+", (t or "").lower())
    return {" ".join(w[i:i + 3]) for i in range(len(w) - 2)}


class Alive:
    def __init__(self, root: Path, rng=None):
        self.file = Path(root) / "regulars.json"
        self.rng = rng or random.Random()
        self.recent: list[str] = []
        self.session_seen: set[str] = set()
        self._lock = threading.Lock()

    # ---- regulars ----
    def _load(self) -> dict:
        try:
            return json.loads(self.file.read_text("utf-8"))
        except (OSError, ValueError):
            return {}

    def seen(self, user: str, platform: str = "") -> dict:
        if not user:
            return {}
        k = user.lower().lstrip("@")
        with self._lock:
            d = self._load()
            r = d.setdefault(k, {"name": user, "streams": 0, "messages": 0, "first": time.time(), "platform": platform})
            prev_last = r.get("last", 0)
            r["messages"] += 1
            if k not in self.session_seen:
                self.session_seen.add(k)
                r["streams"] += 1
                r["prev_last"] = prev_last
            r["last"] = time.time()
            self.file.write_text(json.dumps(d, indent=1), "utf-8")
            return dict(r)

    def new_session(self):
        self.session_seen = set()

    def user_hint(self, user: str) -> str:
        r = self._load().get((user or "").lower().lstrip("@"))
        if not r:
            return ""
        if r["streams"] <= 1 and r["messages"] <= 1:
            return f"{user} is new here; welcome them."
        ago = (time.time() - (r.get("prev_last") or r.get("last") or time.time())) / 86400
        return (f"{user} is a regular ({r['streams']} streams, {r['messages']} messages; last seen "
                f"{'today' if ago < 1 else f'{int(ago)} days ago'}). Treat them like someone you know.")

    # ---- prompt spice ----
    def extras(self, cfg: dict, user: str = "", creator: bool = False) -> str:
        bits = []
        h = self.user_hint(user)
        if h:
            bits.append(h)
        jokes = cfg.get("running_jokes") or DEFAULT_JOKES
        if jokes and self.rng.random() < 0.25:
            bits.append(f"If it fits naturally, nod to your running joke about {self.rng.choice(jokes)}.")
        if self.rng.random() < 0.15:
            bits.append(("Playfully tease grim a little." if creator else "Playfully tease chat a little (never "
                         "about who someone is)."))
        if self.rng.random() < 0.08:
            bits.append("Interrupt yourself mid-thought once (e.g. 'wait, no, actually...').")
        if self.recent:
            bits.append("Vary your wording: don't reuse openers or phrases from your last lines: "
                        + " | ".join(r[:60] for r in self.recent[-3:]))
        return "\n".join(bits)

    def too_similar(self, out: str) -> bool:
        g = _grams(out)
        if not g:
            return False
        first = " ".join(re.findall(r"[a-z']+", out.lower())[:3])
        for r in self.recent[-15:]:
            rg = _grams(r)
            if rg and len(g & rg) / max(1, min(len(g), len(rg))) > 0.5:
                return True
            if first and " ".join(re.findall(r"[a-z']+", r.lower())[:3]) == first:
                return True
        return False

    def said(self, out: str):
        self.recent = (self.recent + [out])[-30:]

    def spontaneous_prompt(self) -> str:
        return self.rng.choice(SPONTANEOUS)
