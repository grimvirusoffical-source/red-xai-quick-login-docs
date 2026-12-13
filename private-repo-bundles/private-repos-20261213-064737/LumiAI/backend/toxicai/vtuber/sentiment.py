"""Tiny lexicon sentiment -> VRM expression preset. Dependency-free and fast enough to run on every line."""
from __future__ import annotations

import re

LEX = {
    "happy": {"love", "lol", "yay", "great", "awesome", "cute", "nice", "fun", "glad", "happy",
              "thanks", "thank", "cool", "best", "amazing", "wonderful", "excited", "good", "sweet",
              "adorable", "perfect", "win", "yes", "hi", "hello", "hey", ":)", "<3"},
    "fun": {"lmao", "lmfao", "haha", "hahaha", "hehe", "xd", ":d", "pog", "troll", "trolled", "prank", "gotcha",
            "gg", "ez", "kekw", "lul", "rofl", "bruh"},
    "angry": {"hate", "angry", "mad", "stupid", "idiot", "shut", "annoying", "furious", "rage", "worst", "dumb", "ugh",
              "trash", "garbage", "pissed"},
    "sad": {"sad", "sorry", "cry", "crying", "miss", "lonely", "depressed", "tired", "sick", "hurt", "lost", "alone",
            "unfortunately", "sigh", "rip", "pain", ":(", "tears", "broken"},
    "surprised": {"wow", "whoa", "omg", "really", "seriously", "wait", "huh", "no way", "unbelievable",
                  "shocked", "insane", "wild"},
    "relaxed": {"calm", "chill", "relax", "cozy", "comfy", "peaceful", "sleepy", "soft", "gentle", "quiet", "mhm"},
}
NEGATORS = {"not", "no", "never", "don't", "dont", "isn't", "isnt", "wasn't", "can't", "cant", "won't"}
TOKEN = re.compile(r"<3|:\)|:\(|:d|xd|[a-z']+", re.I)


def analyze(text: str) -> dict:
    """-> {"expression", "intensity" 0..1, "scores"}. A negator flips happy<->sad for the next two words."""
    low = (text or "").lower()
    toks = TOKEN.findall(low)
    scores = {k: 0.0 for k in LEX}
    neg = 0
    for t in toks:
        if t in NEGATORS:
            neg = 2
            continue
        for k, words in LEX.items():
            if t in words:
                scores[{"happy": "sad", "sad": "happy"}.get(k, k) if neg else k] += 1.0
        neg = max(0, neg - 1)
    for k, words in LEX.items():
        for w in words:
            if " " in w and w in low:
                scores[k] += 1.0
    scores["surprised"] += 0.4 * min(low.count("!"), 3) + (0.6 if "?!" in low or "!?" in low else 0)
    best = max(scores, key=scores.get)
    total = sum(scores.values())
    if scores[best] < 0.75:
        return {"expression": "neutral", "intensity": 0.0, "scores": scores}
    return {"expression": best, "intensity": round(min(1.0, 0.45 + 0.55 * scores[best] / max(total, 1.0)), 3),
            "scores": scores}
