"""Per-viewport camera + 3D background persistence (VTuber stage, Looks viewer, face bubble).

Stored in <vtuber root>/viewport_settings.json so it survives cache clears and app restarts/updates.
"""
from __future__ import annotations

import json
import math
import re
import threading
from pathlib import Path

VIEWPORTS = ("vtuber", "looks", "bubble", "global", "stream")   # global = camera locked from Looks, used by every viewport
BACKGROUNDS = ("none", "emo_bedroom", "stream_room", "gothic_bedroom", "neon_city", "night_sky", "studio")
_NAME = re.compile(r"^[a-z_]{1,24}$")
_lock = threading.Lock()


def _num(v, lo, hi):
    if isinstance(v, bool) or not isinstance(v, (int, float)) or not math.isfinite(v):
        raise ValueError("not a finite number")
    return float(min(hi, max(lo, v)))


def _vec(v):
    if not isinstance(v, (list, tuple)) or len(v) != 3:
        raise ValueError("expected [x, y, z]")
    return [_num(x, -100, 100) for x in v]


def clean(body: dict) -> dict:
    """Validate a partial update. Unknown keys are dropped; bad values raise ValueError."""
    if not isinstance(body, dict):
        raise ValueError("expected an object")
    out: dict = {}
    if "background" in body:
        if body["background"] not in BACKGROUNDS:
            raise ValueError(f"background must be one of {', '.join(BACKGROUNDS)}")
        out["background"] = body["background"]
    if "locked" in body:
        if not isinstance(body["locked"], bool):
            raise ValueError("locked must be true/false")
        out["locked"] = body["locked"]
    if "camera" in body:
        c = body["camera"]
        if c is None:
            out["camera"] = None                  # reset view
        else:
            if not isinstance(c, dict):
                raise ValueError("camera must be an object")
            cam = {}
            if "target" in c: cam["target"] = _vec(c["target"])
            if "position" in c: cam["position"] = _vec(c["position"])
            if "yaw" in c: cam["yaw"] = _num(c["yaw"], -1e4, 1e4)
            if "pitch" in c: cam["pitch"] = _num(c["pitch"], -1.55, 1.55)
            if "distance" in c: cam["distance"] = _num(c["distance"], 0.05, 120)
            if "zoom" in c: cam["zoom"] = _num(c["zoom"], 0.05, 20)
            if "model_yaw" in c: cam["model_yaw"] = _num(c["model_yaw"], -1e4, 1e4)
            if "world_position" in c: cam["world_position"] = _vec(c["world_position"])
            if "world_target" in c: cam["world_target"] = _vec(c["world_target"])
            if "view" in c and isinstance(c["view"], str) and _NAME.match(c["view"]): cam["view"] = c["view"]
            out["camera"] = cam
    return out


class ViewportStore:
    def __init__(self, root: Path):
        self.file = Path(root) / "viewport_settings.json"

    def _all(self) -> dict:
        try:
            d = json.loads(self.file.read_text("utf-8"))
            return d if isinstance(d, dict) else {}
        except Exception:
            return {}

    def get(self, name: str) -> dict:
        if name not in VIEWPORTS:
            raise KeyError(name)
        d = self._all().get(name) or {}
        return {"viewport": name, "background": d.get("background", "none"), "camera": d.get("camera"),
                "locked": bool(d.get("locked", False)) if name == "global" else False, "backgrounds": list(BACKGROUNDS)}

    def update(self, name: str, body: dict) -> dict:
        if name not in VIEWPORTS:
            raise KeyError(name)
        patch = clean(body)
        with _lock:
            d = self._all()
            cur = d.get(name) or {}
            cur.update(patch)
            d[name] = cur
            self.file.parent.mkdir(parents=True, exist_ok=True)
            tmp = self.file.with_suffix(".tmp")
            tmp.write_text(json.dumps(d, indent=1), "utf-8")
            tmp.replace(self.file)
        return self.get(name)
