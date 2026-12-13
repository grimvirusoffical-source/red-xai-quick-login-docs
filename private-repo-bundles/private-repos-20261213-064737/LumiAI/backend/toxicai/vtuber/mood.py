"""Lumi AI's mood: a small state machine on a valence/arousal plane, driven by events and chat sentiment,
persisted between sessions (mood.json). The mood shifts voice pitch/speed, biases expressions and adds a wording
hint to the prompt. It drifts back toward 'curious' over time."""
from __future__ import annotations

import json
import math
import threading
import time
from pathlib import Path

#            valence, arousal, pitch(st), speed, expression bias, wording hint
MOODS = {
    "curious":     (0.2, 0.4, 0.0, 1.00, "relaxed", "You are curious and attentive, asking little probing questions."),
    "giddy":       (0.8, 0.8, 1.5, 1.08, "happy", "You are giddy: quick, giggly, sing-song, slightly too excited."),
    "mischievous": (0.5, 0.6, 0.8, 1.03, "fun", "You are mischievous: teasing, plotting, playful little threats about bad reviews."),
    "eerie":       (0.0, 0.2, -1.0, 0.93, "relaxed", "You are eerie: calm, soft, saying sweet things in an unsettling way."),
    "sulky":       (-0.6, 0.3, -0.8, 0.95, "sad", "You are sulky: short answers, dramatic sighs, fishing for compliments."),
    "irritated":   (-0.6, 0.8, 0.3, 1.06, "angry", "You are irritated: clipped, sarcastic, but still polite-ish."),
    "sleepy":      (0.0, -0.6, -1.5, 0.88, "relaxed", "You are sleepy: slow, dreamy, trailing off."),
}
EVENTS = {   # event -> (d_valence, d_arousal)
    "chat_happy": (0.08, 0.05), "chat_fun": (0.06, 0.08), "chat_sad": (-0.05, -0.02), "chat_angry": (-0.08, 0.08),
    "chat_surprised": (0.0, 0.1), "praise": (0.2, 0.1), "insult": (-0.15, 0.15), "creator_spoke": (0.12, 0.05),
    "raid": (0.25, 0.35), "follow": (0.1, 0.1), "donation": (0.2, 0.2), "review_good": (0.1, 0.05),
    "review_bad": (-0.05, 0.15), "silence": (-0.03, -0.08), "stream_start": (0.1, 0.25), "stream_end": (0.0, -0.3),
}


def nearest(v: float, a: float) -> str:
    return min(MOODS, key=lambda m: (MOODS[m][0] - v) ** 2 + (MOODS[m][1] - a) ** 2)


class Mood:
    def __init__(self, root: Path, half_life_s: float = 900.0):
        self.file = Path(root) / "mood.json"
        self.half_life = half_life_s
        self._lock = threading.Lock()
        try:
            d = json.loads(self.file.read_text("utf-8"))
            self.v, self.a, self.t = float(d["v"]), float(d["a"]), float(d.get("t", time.time()))
        except Exception:
            self.v, self.a, self.t = MOODS["curious"][0], MOODS["curious"][1], time.time()
        self.history: list[dict] = []

    def _decay(self, now: float):
        k = 0.5 ** (max(0.0, now - self.t) / self.half_life)
        bv, ba = MOODS["curious"][:2]
        self.v = bv + (self.v - bv) * k
        self.a = ba + (self.a - ba) * k
        self.t = now

    def event(self, name: str, strength: float = 1.0, now: float | None = None) -> str:
        dv, da = EVENTS.get(name, (0.0, 0.0))
        with self._lock:
            self._decay(now or time.time())
            self.v = max(-1.0, min(1.0, self.v + dv * strength))
            self.a = max(-1.0, min(1.0, self.a + da * strength))
            m = nearest(self.v, self.a)
            self.history = (self.history + [{"event": name, "mood": m, "t": self.t}])[-50:]
            self._save()
            return m

    def from_sentiment(self, analysis: dict) -> str:
        e = analysis.get("expression", "neutral")
        return self.event(f"chat_{e}", 0.5 + analysis.get("intensity", 0.5)) if f"chat_{e}" in EVENTS else self.state()

    def state(self) -> str:
        with self._lock:
            self._decay(time.time())
            return nearest(self.v, self.a)

    def snapshot(self) -> dict:
        m = self.state()
        v, a, pitch, speed, expr, hint = MOODS[m]
        return {"mood": m, "valence": round(self.v, 3), "arousal": round(self.a, 3), "pitch": pitch, "speed": speed,
                "expression_bias": expr, "hint": hint}

    def apply_voice(self, voice: dict) -> dict:
        s = self.snapshot()
        out = dict(voice)
        out["pitch"] = float(voice.get("pitch", 0.0)) + s["pitch"]
        out["speed"] = float(voice.get("speed", 1.0)) * s["speed"]
        return out

    def set(self, mood: str) -> str:
        if mood not in MOODS:
            raise ValueError(f"mood must be one of {list(MOODS)}")
        with self._lock:
            self.v, self.a = MOODS[mood][:2]
            self.t = time.time()
            self._save()
        return mood

    def _save(self):
        self.file.parent.mkdir(parents=True, exist_ok=True)
        self.file.write_text(json.dumps({"v": self.v, "a": self.a, "t": self.t}), "utf-8")
