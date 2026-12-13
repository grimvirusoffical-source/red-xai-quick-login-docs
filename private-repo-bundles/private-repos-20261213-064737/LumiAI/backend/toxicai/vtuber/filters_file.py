"""filters.json: grim's own filter file, layered ON TOP of the fixed safety floor (safety.FLOOR_PATTERNS can't be
weakened from here). Starts empty; hot-reloaded on every read (mtime-cached). Schema: filters.schema.json.

{
  "blocked_words": [], "blocked_topics": [], "allowed_topics": [],      # applied in every mode
  "modes": {"normal": {...same keys...}, "evil": {...}, "just_chat": {...}, "review": {...}},
  "chat": {"blocked_words": [], "timeout_s": 60, "ban_after": 3, "max_caps_ratio": 0.8, "max_repeats": 3}
}
'allowed_*' only removes entries of the *custom* lists (tentari.json + this file); it can never unblock the floor."""
from __future__ import annotations

import json
import threading
from pathlib import Path

KEYS = ("blocked_words", "blocked_topics", "allowed_words", "allowed_topics")
MODES = ("normal", "evil", "just_chat", "review", "free_roam", "sms")
EMPTY = {"blocked_words": [], "blocked_topics": [], "allowed_topics": [],
         "modes": {m: {"blocked_words": [], "blocked_topics": []} for m in ("normal", "evil")},
         "chat": {"blocked_words": [], "timeout_s": 60, "ban_after": 3}}
EXAMPLE = {"blocked_words": ["examplebadword"], "blocked_topics": ["crypto shilling"], "allowed_topics": ["horror movies"],
           "modes": {"evil": {"blocked_topics": ["grim's family"]}, "just_chat": {"blocked_words": ["spoiler"]}},
           "chat": {"blocked_words": ["follow4follow"], "timeout_s": 120, "ban_after": 2}}
SCHEMA = {
    "$schema": "https://json-schema.org/draft/2020-12/schema", "title": "Lumi AI filters.json", "type": "object",
    "additionalProperties": False,
    "$defs": {"list": {"type": "array", "items": {"type": "string", "maxLength": 200}, "maxItems": 2000},
              "rules": {"type": "object", "additionalProperties": False,
                        "properties": {k: {"$ref": "#/$defs/list"} for k in KEYS}}},
    "properties": {**{k: {"$ref": "#/$defs/list"} for k in KEYS},
                   "modes": {"type": "object", "additionalProperties": False,
                             "properties": {m: {"$ref": "#/$defs/rules"} for m in MODES}},
                   "chat": {"type": "object", "additionalProperties": False, "properties": {
                       "blocked_words": {"$ref": "#/$defs/list"}, "timeout_s": {"type": "integer", "minimum": 1, "maximum": 1209600},
                       "ban_after": {"type": "integer", "minimum": 1, "maximum": 100},
                       "max_caps_ratio": {"type": "number", "minimum": 0, "maximum": 1},
                       "max_repeats": {"type": "integer", "minimum": 1, "maximum": 50}}}}}


def _strs(v) -> list[str]:
    return [str(x).strip() for x in (v or []) if str(x).strip()][:2000] if isinstance(v, list) else []


def validate(d) -> list[str]:
    errs = []
    if not isinstance(d, dict):
        return ["filters.json must be an object"]
    for k in d:
        if k not in (*KEYS, "modes", "chat"):
            errs.append(f"unknown key {k!r}")
    for k in KEYS:
        if k in d and not isinstance(d[k], list):
            errs.append(f"{k} must be a list of strings")
    for m, r in (d.get("modes") or {}).items():
        if m not in MODES:
            errs.append(f"unknown mode {m!r} (use {', '.join(MODES)})")
        elif not isinstance(r, dict):
            errs.append(f"modes.{m} must be an object")
    if "chat" in d and not isinstance(d["chat"], dict):
        errs.append("chat must be an object")
    return errs


class FiltersFile:
    def __init__(self, root: Path):
        self.file = Path(root) / "filters.json"
        self._cache, self._mtime, self.error = {}, None, ""
        self._lock = threading.Lock()
        self.file.parent.mkdir(parents=True, exist_ok=True)
        if not self.file.exists():
            self.file.write_text(json.dumps(EMPTY, indent=2), "utf-8")
        for name, body in (("filters.schema.json", SCHEMA), ("filters.example.json", EXAMPLE)):
            p = self.file.with_name(name)
            if not p.exists():
                p.write_text(json.dumps(body, indent=2), "utf-8")

    def data(self) -> dict:
        """Hot reload: re-read when the file's mtime changes; a broken file keeps the last good copy."""
        with self._lock:
            try:
                mt = self.file.stat().st_mtime
            except OSError:
                return {}
            if mt != self._mtime:
                try:
                    d = json.loads(self.file.read_text("utf-8"))
                    errs = validate(d)
                    if errs:
                        raise ValueError("; ".join(errs))
                    self._cache, self.error = d, ""
                except Exception as e:
                    self.error = f"filters.json ignored (last good copy kept): {str(e)[:200]}"
                self._mtime = mt
            return self._cache

    def save(self, d: dict) -> dict:
        errs = validate(d)
        if errs:
            raise ValueError("; ".join(errs))
        self.file.write_text(json.dumps(d, indent=2), "utf-8")
        return self.data()

    def layer(self, base: dict | None, mode: str = "normal") -> dict:
        """tentari.json filter (or defaults) + filters.json global + filters.json modes[mode]."""
        d = self.data()
        out = {k: list((base or {}).get(k, [])) for k in KEYS}
        for src in (d, (d.get("modes") or {}).get(mode) or {}):
            for k in KEYS:
                out[k] += [x for x in _strs(src.get(k)) if x not in out[k]]
        return out

    def chat_rules(self) -> dict:
        c = dict(self.data().get("chat") or {})
        c["blocked_words"] = _strs(c.get("blocked_words"))
        return c
