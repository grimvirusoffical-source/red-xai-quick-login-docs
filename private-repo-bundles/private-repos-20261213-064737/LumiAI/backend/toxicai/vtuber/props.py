"""Scene props for the 3D viewer: uploaded objects, AI smart placement, plain-words fix commands, undo, persistence.

Placement is computed in the browser (it knows her bounding box and bones); this module provides
- size guesses: real-world height in metres for an object type (from its name / prompt),
- a slot guess: floor | beside | held (hand bone) | head (head bone) | back (behind her) | face | worn,
- parse(text): plain words -> a list of transform/attach actions (rules first, LumiChat only for what the rules miss),
- storage: data/vtuber/props/<id>/{model.glb, meta.json} + data/vtuber/props/scene_<viewport>.json (+ undo history).
"""
from __future__ import annotations

import json
import re
import time
import uuid
from pathlib import Path

# (regex, metres tall, slot)   - first match wins; heights are typical real-world sizes
SIZES = [
    (r"\b(hat|cap|beanie|crown|tiara|helmet|headband|bow|ears?|halo|horns?)\b", 0.18, "head"),
    (r"\b(glasses|sunglasses|goggles|mask)\b", 0.06, "face"),
    (r"\b(wings?|backpack|cape|cloak)\b", 0.7, "back_worn"),
    (r"\b(sword|katana|blade)\b", 1.0, "held"),
    (r"\b(staff|wand|spear|scythe|broom)\b", 1.5, "held"),
    (r"\b(phone|smartphone|cup|mug|can|bottle|apple|donut|cookie|microphone|mic|controller|gamepad|book|card|flower|"
     r"lollipop|candy|knife|fork|spoon|pen|brush|remote|key|gun|pistol|fan|umbrella|lantern|ice ?cream|boba)\b", 0.18, "held"),
    (r"\b(plush|plushie|teddy|doll|cat|kitten|puppy|bunny)\b", 0.35, "held"),
    (r"\b(chair|stool|gaming chair)\b", 1.0, "beside"),
    (r"\b(desk|table)\b", 0.75, "beside"),
    (r"\b(lamp|floor lamp)\b", 1.5, "beside"),
    (r"\b(plant|potted plant|cactus)\b", 0.8, "beside"),
    (r"\b(dog|wolf)\b", 0.6, "beside"),
    (r"\b(car|motorcycle|bike|bicycle)\b", 1.3, "beside"),
    (r"\b(sofa|couch|bed)\b", 0.85, "behind"),
    (r"\b(tree|pillar|statue|door|wall|bookshelf|shelf|wardrobe|arcade)\b", 2.2, "behind"),
    (r"\b(house|building|castle|tower|room|scene|city|background|landscape)\b", 8.0, "background"),
    (r"\b(ball|box|crate|pumpkin|guitar|amp|speaker)\b", 0.5, "floor"),
]
DEFAULT = (0.5, "beside")
NUM = r"(-?\d+(?:\.\d+)?)"


def guess(name: str) -> dict:
    n = (name or "").lower().replace("_", " ").replace("-", " ")
    for rx, h, slot in SIZES:
        if re.search(rx, n):
            return {"height_m": h, "slot": slot}
    return {"height_m": DEFAULT[0], "slot": DEFAULT[1]}


def _side(t: str) -> str:
    return "left" if re.search(r"\bleft\b", t) else "right"


def parse_rules(text: str) -> list[dict]:
    """Plain words -> actions. Each action: {op: scale|move|rotate|attach|place|reset|delete|undo, ...}."""
    t = (text or "").lower().strip()
    acts: list[dict] = []
    if not t:
        return acts
    if re.search(r"\b(undo|go back|revert)\b", t):
        return [{"op": "undo"}]
    if re.search(r"\b(delete|remove|get rid of)\b", t):
        return [{"op": "delete"}]
    if re.search(r"\breset\b", t):
        return [{"op": "reset"}]
    m = re.search(r"\b(?:scale|size)\s*(?:to|=)?\s*" + NUM + r"\s*(%|x)?", t)
    if m:
        v = float(m.group(1))
        acts.append({"op": "scale", "factor": v / 100 if m.group(2) == "%" else v, "absolute": True})
    elif re.search(r"\b(much |a lot |way )(smaller|tinier)\b", t):
        acts.append({"op": "scale", "factor": 0.5})
    elif re.search(r"\b(much |a lot |way )(bigger|larger)\b", t):
        acts.append({"op": "scale", "factor": 2.0})
    elif re.search(r"\b(smaller|tinier|shrink|less big)\b", t):
        acts.append({"op": "scale", "factor": 0.8})
    elif re.search(r"\b(bigger|larger|grow|enlarge)\b", t):
        acts.append({"op": "scale", "factor": 1.25})
    m = re.search(r"\b(\d+(?:\.\d+)?)\s*(?:m|cm)\b.*\b(tall|high|long)\b|\b(tall|high|long)\b.*?(\d+(?:\.\d+)?)\s*(m|cm)\b", t)
    if m:
        num = float(m.group(1) or m.group(4))
        unit = "cm" if re.search(r"\d\s*cm", t) else "m"
        acts.append({"op": "size", "height_m": num / 100 if unit == "cm" else num})
    m = re.search(r"\brotate\b(?:\s+it)?\s*(?:by\s*)?" + NUM + r"?\s*(?:deg|degrees|°)?\s*(left|right|up|down|forward|back)?", t)
    if m or re.search(r"\b(turn|spin|flip)\b", t):
        deg = float(m.group(1)) if m and m.group(1) else (180 if "flip" in t or "around" in t else 90)
        axis = "x" if m and m.group(2) in ("up", "down", "forward", "back") or re.search(r"\b(tilt|pitch)\b", t) else "y"
        if m and m.group(2) in ("right", "down"):
            deg = -deg
        acts.append({"op": "rotate", "axis": axis, "deg": deg})
    if re.search(r"\b(hand|hold|holding|holds)\b", t):
        acts.append({"op": "attach", "slot": "held", "side": _side(t)})
    elif re.search(r"\b(head|wear|wearing|on top of her)\b", t) and not re.search(r"\babove\b", t):
        acts.append({"op": "attach", "slot": "head"})
    elif re.search(r"\b(face|eyes)\b", t):
        acts.append({"op": "attach", "slot": "face"})
    elif re.search(r"\bbehind\b", t):
        acts.append({"op": "place", "slot": "behind"})
    elif re.search(r"\b(in front|front of)\b", t):
        acts.append({"op": "place", "slot": "front"})
    elif re.search(r"\b(beside|next to|by her|her (left|right))\b", t):
        acts.append({"op": "place", "slot": "beside", "side": _side(t)})
    elif re.search(r"\b(floor|ground|drop it|put it down)\b", t):
        acts.append({"op": "place", "slot": "floor"})
    elif re.search(r"\b(background|far back)\b", t):
        acts.append({"op": "place", "slot": "background"})
    dirs = {"left": ("x", -1), "right": ("x", 1), "up": ("y", 1), "higher": ("y", 1), "down": ("y", -1),
            "lower": ("y", -1), "closer": ("z", 1), "forward": ("z", 1), "back": ("z", -1), "further": ("z", -1),
            "away": ("z", -1)}
    if re.search(r"\b(move|shift|nudge|bit|little|slightly|higher|lower|closer|further)\b", t) and \
            not any(a["op"] in ("attach", "place") for a in acts):
        for w, (ax, sgn) in dirs.items():
            if re.search(rf"\b{w}\b", t):
                m = re.search(NUM + r"\s*(cm|m)\b", t)
                d = (float(m.group(1)) / (100 if m.group(2) == "cm" else 1)) if m else (0.05 if re.search(r"\b(bit|little|slightly)\b", t) else 0.15)
                acts.append({"op": "move", "axis": ax, "metres": sgn * d})
                break
    return acts


LLM_PROMPT = """Turn the user's instruction about a 3D prop next to an anime VTuber into JSON actions. Output ONLY a
JSON list. Allowed actions:
{"op":"scale","factor":0.8} {"op":"size","height_m":0.3} {"op":"rotate","axis":"x|y|z","deg":90}
{"op":"move","axis":"x|y|z","metres":0.1} (x = her right, y = up, z = toward camera)
{"op":"attach","slot":"held|head|face","side":"left|right"} {"op":"place","slot":"floor|beside|behind|front|background","side":"left|right"}
{"op":"reset"} {"op":"delete"} {"op":"undo"}
Instruction: """


def parse(text: str, llm=None) -> dict:
    acts = parse_rules(text)
    if acts or llm is None:
        return {"actions": acts, "via": "rules"}
    try:
        out = llm([{"role": "system", "content": "You convert instructions to JSON. JSON only."},
                   {"role": "user", "content": LLM_PROMPT + text[:300]}])
        m = re.search(r"\[.*\]", out or "", re.S)
        raw = json.loads(m.group(0)) if m else []
        ok = [a for a in raw if isinstance(a, dict) and a.get("op") in
              ("scale", "size", "rotate", "move", "attach", "place", "reset", "delete", "undo")]
        return {"actions": ok[:6], "via": "lumichat"}
    except Exception:
        return {"actions": [], "via": "none"}


class Props:
    MAX = 150 * 1024 * 1024

    def __init__(self, root: Path):
        self.root = Path(root) / "props"
        self.root.mkdir(parents=True, exist_ok=True)

    def add(self, data: bytes, name: str, prompt: str = "") -> dict:
        if not data or data[:4] != b"glTF":
            raise ValueError("send the prop as GLB")
        if len(data) > self.MAX:
            raise ValueError("prop is over 150 MB")
        pid = uuid.uuid4().hex[:12]
        d = self.root / pid
        d.mkdir()
        (d / "model.glb").write_bytes(data)
        g = guess(f"{name} {prompt}")
        m = {"id": pid, "name": (name or "Prop")[:60], "prompt": prompt[:300], "created": time.time(), **g}
        (d / "meta.json").write_text(json.dumps(m, indent=1), "utf-8")
        return m

    def file(self, pid: str) -> Path:
        if not re.fullmatch(r"[a-f0-9]{12}", pid or ""):
            raise ValueError("bad id")
        p = self.root / pid / "model.glb"
        if not p.exists():
            raise KeyError(pid)
        return p

    def list(self) -> list[dict]:
        out = []
        for f in sorted(self.root.glob("*/meta.json")):
            try:
                out.append(json.loads(f.read_text("utf-8")))
            except Exception:
                pass
        return out

    def delete(self, pid: str) -> dict:
        import shutil
        p = self.file(pid).parent
        shutil.rmtree(p)
        return {"deleted": pid}

    def _scene_file(self, vp: str) -> Path:
        if not re.fullmatch(r"[a-z0-9_-]{1,32}", vp or ""):
            raise ValueError("bad viewport")
        return self.root / f"scene_{vp}.json"

    def scene(self, vp: str) -> dict:
        try:
            return json.loads(self._scene_file(vp).read_text("utf-8"))
        except Exception:
            return {"items": [], "history": []}

    def save_scene(self, vp: str, items: list, push_undo: bool = True) -> dict:
        cur = self.scene(vp)
        clean = []
        for it in (items or [])[:50]:
            if not isinstance(it, dict) or not re.fullmatch(r"[a-f0-9]{12}", str(it.get("prop", ""))):
                continue
            clean.append({k: it[k] for k in ("prop", "uid", "slot", "side", "bone", "position", "rotation", "scale",
                                             "name") if k in it})
        hist = cur.get("history", [])
        if push_undo and json.dumps(cur.get("items", [])) != json.dumps(clean):
            hist = (hist + [cur.get("items", [])])[-30:]
        st = {"items": clean, "history": hist, "t": time.time()}
        self._scene_file(vp).write_text(json.dumps(st), "utf-8")
        return {"items": clean, "undo": len(hist)}

    def undo(self, vp: str) -> dict:
        cur = self.scene(vp)
        hist = cur.get("history", [])
        if not hist:
            return {"items": cur.get("items", []), "undo": 0}
        items = hist.pop()
        self._scene_file(vp).write_text(json.dumps({"items": items, "history": hist, "t": time.time()}), "utf-8")
        return {"items": items, "undo": len(hist)}
