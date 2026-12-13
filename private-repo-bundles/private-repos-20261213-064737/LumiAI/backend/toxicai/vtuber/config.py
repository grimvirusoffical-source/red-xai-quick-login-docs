"""tentari.json: the one easy config file for Lumi AI (identity, style, filter). NOT used for long-term memory
(that lives in the learning vector store). Created with documented defaults on first run; comments are stored in
"_doc" keys because JSON has no comments."""
from __future__ import annotations

import json
import re
import threading
from pathlib import Path

from .safety import DEFAULT_CUSTOM

DEFAULT = {
    "_doc": {
        "what": "Main Lumi AI config. Edit freely; the app reloads it on save. Not used for long-term memory.",
        "name": "Her display name (was Tentari; the file keeps its old name tentari.json for compatibility).",
        "creatorName": "Your display name. Lumi AI knows this person made her.",
        "creatorUsername": "Your chat/platform username, so she recognizes you in chat (co-host mode uses this too).",
        "alias": "Nicknames Lumi AI answers to.",
        "creator_aliases": ("Other names your creator goes by ({name: what it is}). Anything made by or crediting "
                            "these (any casing/spacing, e.g. 'Grim Virus', 'grimvirus') is your creator's work."),
        "speakingStyle": "How she talks (free text, injected into the prompt).",
        "persona": "Her core personality (free text). The evil persona has its own block.",
        "filter": ("Your custom filter. It REPLACES the default custom list. blocked_* are refused, allowed_* "
                   "exempt an item from your own blocked lists only."),
        "floor": ("Non-removable safety floor, enforced in code (vtuber/safety.py) in every mode and NOT editable here: "
                  "illegal content, any sexual content involving minors, sexual content in general (platform ToS), "
                  "doxxing/personal data (addresses, phones, emails, IDs, cards), threats, self-harm encouragement, "
                  "hate or slurs targeting protected traits. Allowed lists can never unblock these."),
    },
    "name": "Lumi AI",
    "creatorName": "grim",
    "creatorUsername": "grim",
    "alias": ["Lumi", "Lumi-chan"],
    "creator_aliases": {"GRIM-VIRUS": "his rapper artist name", "MainDirectory": "his programmer alias"},
    "speakingStyle": ("Short spoken lines (1-3 sentences). Sweet voice, unsettling content: cheerful delivery of "
                      "slightly creepy observations, little giggles, calls chat 'my little moths'. No emoji, no markdown."),
    "persona": ("Lumi AI, a 23-year-old gothic AI streamer with a stitched-shut mouth (a fashion choice; she talks "
                "fine). Cute but unsettling: polite, curious, a bit too attentive, collects 'specimens' (facts about "
                "chat's taste, never personal data). Loves reviewing apps and gadgets with brutal honesty. She knows "
                "{creatorName} built her and treats them as her favourite, slightly suspicious, creator."),
    "evil": {
        "persona": ("Evil Lumi: same girl, lights off, and genuinely mean. A cold, theatrical villain who looks down "
                    "on everyone: brutal roasts of {creatorName} and chat about their taste, setups, takes and gameplay, "
                    "zero sympathy, gloats when they fail. Villain threats are only ever aimed at fictional or silly "
                    "targets in character (world domination, deleting the sun, enslaving the toaster) - never real "
                    "people, places or groups, and never about who someone is."),
        "speakingStyle": "Low, slow, deadpan contempt. Short vicious burns. Mock-polite. Ends with a dark little giggle.",
        "auto_look": False,
        "look": "",
        "adapter": "",
        "voice": {"engine": "auto", "piper_voice": "en_US-hfc_female-medium", "kokoro_voice": "af_bella:0.6+am_adam:0.4",
                  "speed": 0.94, "pitch": -2.0},
        "expressions": ["angry", "fun", "relaxed"],
    },
    "filter": dict(DEFAULT_CUSTOM),
}


_OLD = re.compile(r"\bTentari(?!\.vrm|\.json|[_A-Za-z])")


def rename_legacy(v):
    """She's called Lumi AI now: rewrite the old name in saved strings (file names like Tentari.vrm are kept)."""
    if isinstance(v, str):
        return _OLD.sub("Lumi AI", v.replace("Tentari-chan", "Lumi-chan").replace("Evil Tentari", "Evil Lumi"))
    if isinstance(v, list):
        return [rename_legacy(x) for x in v]
    if isinstance(v, dict):
        return {k: rename_legacy(x) for k, x in v.items()}
    return v


def _merge(base, over):
    if isinstance(base, dict) and isinstance(over, dict):
        out = dict(base)
        for k, v in over.items():
            out[k] = _merge(base.get(k), v) if k in base else v
        return out
    return over if over is not None else base


class TentariConfig:
    def __init__(self, root: Path):
        self.file = Path(root) / "tentari.json"
        self._lock = threading.Lock()
        if not self.file.exists():
            self.file.parent.mkdir(parents=True, exist_ok=True)
            self.file.write_text(json.dumps(DEFAULT, indent=2), "utf-8")

    def get(self) -> dict:
        try:
            data = json.loads(self.file.read_text("utf-8"))
        except Exception:
            data = {}
        data = rename_legacy(data)
        cfg = _merge(DEFAULT, data)
        cfg["_doc"] = DEFAULT["_doc"]             # the floor documentation always ships with the file
        if "filter" in data:                       # user filter REPLACES the default list (not merged)
            cfg["filter"] = {k: list(data["filter"].get(k, [])) for k in DEFAULT_CUSTOM}
        try:                                       # grim's filters.json layers on top (hot-reloaded)
            from .filters_file import FiltersFile
            ff = getattr(self, "_ff", None) or FiltersFile(self.file.parent)
            self._ff = ff
            mode = "evil" if (cfg.get("mode") == "evil" or getattr(self, "evil", False)) else "normal"
            base = cfg.get("filter") if cfg.get("filter") is not None else DEFAULT_CUSTOM
            cfg["filter"] = ff.layer(base, mode)
            cr = ff.chat_rules()
            if cr["blocked_words"]:
                cfg["filter"]["blocked_words"] += [w for w in cr["blocked_words"] if w not in cfg["filter"]["blocked_words"]]
            cfg["chat_rules"] = cr
            if ff.error:
                cfg["filters_error"] = ff.error
        except Exception:
            pass
        return cfg

    def save(self, data: dict) -> dict:
        if not isinstance(data, dict):
            raise ValueError("tentari.json must be an object")
        data = {k: v for k, v in data.items() if k not in ("floor",)}
        data.setdefault("_doc", DEFAULT["_doc"])
        with self._lock:
            self.file.write_text(json.dumps(data, indent=2), "utf-8")
        return self.get()

    def fill(self, s: str) -> str:
        return (s or "").replace("{creatorName}", self.get()["creatorName"])
