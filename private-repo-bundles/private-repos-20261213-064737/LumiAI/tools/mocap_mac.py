"""Free human motion library for Lumi: CMU Graphics Lab Motion Capture Database (ASF/AMC) -> retargeted clips.

Licenses (checked 2026-10-14):
  - CMU Graphics Lab MoCap DB (mocap.cs.cmu.edu): "free for all uses"; "may be copied, modified, or redistributed
    without permission". Commercial streaming OK. Requested acknowledgment is stored with every clip.
  - Bandai Namco Research Motiondataset 1 & 2: CC BY-NC 4.0 -> NON-commercial; excluded (her streams are monetised).
  - AMASS / HumanML3D (and the SMPL body model they need): research / non-commercial licences -> excluded unless
    grim gets a commercial licence.

Clip format (JSON, world-space retarget, skeleton independent):
  {"name", "fps", "frames", "tags": [...], "mood": [...], "source", "license",
   "rot": {humanoidBone: [[x,y,z,w] per frame]},   # world rotation relative to the T-pose (canonical frame: +Y up,
   "hips_y": [...]}                                 #   character faces +Z, left = +X); hips height / leg length
The player (avatar3d.js) applies target_world = F * rot * F^-1 * rest_world for each bone (F = model facing).
"""
from __future__ import annotations

import io
import json
import math
import re
import zipfile
from pathlib import Path

import numpy as np

CMU_ACK = ("The data used in this project was obtained from mocap.cs.cmu.edu. "
           "The database was created with funding from NSF EIA-0196217.")
CMU_LICENSE = "CMU Graphics Lab Motion Capture Database - free for all uses (commercial OK)"
SOURCES = [
    {"id": "cmu", "name": "CMU Graphics Lab Motion Capture Database", "url": "http://mocap.cs.cmu.edu",
     "license": "Free for all uses; may be copied, modified or redistributed without permission",
     "commercial": True, "used": True},
    {"id": "bandai", "name": "Bandai Namco Research Motiondataset 1+2",
     "url": "https://github.com/BandaiNamcoResearchInc/Bandai-Namco-Research-Motiondataset",
     "license": "CC BY-NC 4.0 (non-commercial)", "commercial": False, "used": False,
     "why": "non-commercial licence - not allowed on monetised streams"},
    {"id": "amass", "name": "AMASS / HumanML3D", "url": "https://amass.is.tue.mpg.de",
     "license": "research-only (non-commercial), SMPL licence", "commercial": False, "used": False,
     "why": "research-only licence - excluded unless grim gets a commercial licence"},
]

# ASF bone -> humanoid (VRM names). CMU has no individual fingers: hands come from procedural poses.
BONES = {"root": "hips", "lowerback": "spine", "upperback": "chest", "thorax": "upperChest", "lowerneck": "neck",
         "head": "head", "lclavicle": "leftShoulder", "lhumerus": "leftUpperArm", "lradius": "leftLowerArm",
         "lwrist": "leftHand", "rclavicle": "rightShoulder", "rhumerus": "rightUpperArm", "rradius": "rightLowerArm",
         "rwrist": "rightHand", "lfemur": "leftUpperLeg", "ltibia": "leftLowerLeg", "lfoot": "leftFoot",
         "rfemur": "rightUpperLeg", "rtibia": "rightLowerLeg", "rfoot": "rightFoot"}

# description keywords -> (action tags, moods)
TAGS = [
    (r"\bdanc|salsa|twist|charleston|cha-cha|jive", ["dance"], ["happy", "excited", "playful"]),
    (r"\bwave|waving", ["wave", "greet"], ["happy", "playful"]),
    (r"\bjump|hop|skip", ["jump"], ["excited", "happy"]),
    (r"\bclap|cheer|celebrat|joy", ["cheer"], ["excited", "happy"]),
    (r"\blaugh", ["laugh"], ["happy", "playful"]),
    (r"\bsad|depress|cry|sob|mourn|dejected", ["sad"], ["sad"]),
    (r"\bangry|anger|frustrat|stomp|punch|kick|fight|box", ["angry"], ["angry"]),
    (r"\bshrug", ["shrug"], ["bored", "thinking"]),
    (r"\bstretch|yawn|bored|tired|lazy|sigh", ["stretch"], ["bored"]),
    (r"\bthink|scratch|ponder|wonder|look around|search", ["think"], ["thinking"]),
    (r"\bsurpris|startle|scare|shock|flinch", ["surprise"], ["surprised"]),
    (r"\bshy|flirt|coy|cute|playful|tease|blow kiss|giggle", ["playful"], ["playful"]),
    (r"\btalk|convers|gestur|explain|argu|point", ["talk"], ["neutral", "thinking"]),
    (r"\bstand|idle|wait|balance|weight shift", ["idle"], ["neutral", "bored"]),
    (r"\bexcit|happy|swing arms|march", ["happy"], ["happy", "excited"]),
    (r"\bnod|bow|greet|hello", ["greet"], ["happy", "neutral"]),
]
SKIP = re.compile(r"(?i)\b(run|jog|sprint|climb|ladder|crawl|swim|cartwheel|flip|roll|fall|sit|lie|lying|ladder|"
                  r"basketball|soccer|golf|swordplay|drink|eat|sweep|wash|mop|suitcase|stairs|step up|bike|car)\b")


# ---------------------------------------------------------------- ASF / AMC
def _rot(axis: str, deg: float) -> np.ndarray:
    a = math.radians(deg)
    c, s = math.cos(a), math.sin(a)
    if axis == "x":
        return np.array([[1, 0, 0], [0, c, -s], [0, s, c]])
    if axis == "y":
        return np.array([[c, 0, s], [0, 1, 0], [-s, 0, c]])
    return np.array([[c, -s, 0], [s, c, 0], [0, 0, 1]])


def _euler(vals: dict, order: str = "xyz") -> np.ndarray:
    m = np.eye(3)
    for ax in order:                     # ASF: rotations applied x, then y, then z  ->  M = Rz Ry Rx
        m = _rot(ax, vals.get(ax, 0.0)) @ m
    return m


def parse_asf(text: str) -> dict:
    bones, hier, cur, sec = {}, {}, None, None
    root_order, root_axis = ["rx", "ry", "rz"], "XYZ"
    for raw in text.splitlines():
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        if line.startswith(":"):
            sec = line.split()[0][1:]
            continue
        tok = line.split()
        if sec == "root":
            if tok[0] == "order":
                root_order = [t.lower() for t in tok[1:] if t.lower().startswith("r")]
            elif tok[0] == "axis":
                root_axis = tok[1]
        elif sec == "bonedata":
            if tok[0] == "begin":
                cur = {"dof": [], "axis": [0, 0, 0]}
            elif tok[0] == "end":
                bones[cur["name"]] = cur
            elif tok[0] == "name":
                cur["name"] = tok[1]
            elif tok[0] == "axis":
                cur["axis"] = [float(x) for x in tok[1:4]]
            elif tok[0] == "dof":
                cur["dof"] = [t.lower() for t in tok[1:]]
        elif sec == "hierarchy" and tok[0] not in ("begin", "end"):
            for ch in tok[1:]:
                hier[ch] = tok[0]
    for b in bones.values():
        b["C"] = _euler(dict(zip("xyz", b["axis"])))
    return {"bones": bones, "parent": hier, "root_order": root_order}


def parse_amc(text: str) -> list[dict]:
    frames, cur = [], None
    for raw in text.splitlines():
        line = raw.strip()
        if not line or line.startswith(("#", ":")):
            continue
        tok = line.split()
        if tok[0].isdigit() and len(tok) == 1:
            cur = {}
            frames.append(cur)
        elif cur is not None:
            cur[tok[0]] = [float(x) for x in tok[1:]]
    return frames


def _quat(m: np.ndarray) -> list[float]:
    t = m[0, 0] + m[1, 1] + m[2, 2]
    if t > 0:
        s = math.sqrt(t + 1.0) * 2
        q = [(m[2, 1] - m[1, 2]) / s, (m[0, 2] - m[2, 0]) / s, (m[1, 0] - m[0, 1]) / s, 0.25 * s]
    elif m[0, 0] > m[1, 1] and m[0, 0] > m[2, 2]:
        s = math.sqrt(1.0 + m[0, 0] - m[1, 1] - m[2, 2]) * 2
        q = [0.25 * s, (m[0, 1] + m[1, 0]) / s, (m[0, 2] + m[2, 0]) / s, (m[2, 1] - m[1, 2]) / s]
    elif m[1, 1] > m[2, 2]:
        s = math.sqrt(1.0 + m[1, 1] - m[0, 0] - m[2, 2]) * 2
        q = [(m[0, 1] + m[1, 0]) / s, 0.25 * s, (m[1, 2] + m[2, 1]) / s, (m[0, 2] - m[2, 0]) / s]
    else:
        s = math.sqrt(1.0 + m[2, 2] - m[0, 0] - m[1, 1]) * 2
        q = [(m[0, 2] + m[2, 0]) / s, (m[1, 2] + m[2, 1]) / s, 0.25 * s, (m[1, 0] - m[0, 1]) / s]
    n = math.sqrt(sum(x * x for x in q)) or 1.0
    return [round(x / n, 5) for x in q]


def _yaw(m: np.ndarray) -> float:
    f = m @ np.array([0, 0, 1.0])
    return math.atan2(f[0], f[2])


def retarget(asf: dict, frames: list[dict], src_fps: int = 120, fps: int = 30, max_s: float = 10.0) -> dict:
    """World rotations (relative to the ASF T-pose) for humanoid bones; root yaw zeroed at frame 0, no travel."""
    bones, parent = asf["bones"], asf["parent"]
    order = []

    def visit(n):
        for ch, p in parent.items():
            if p == n:
                order.append(ch)
                visit(ch)
    visit("root")
    step = max(1, round(src_fps / fps))
    use = frames[::step][: int(max_s * fps)]
    rot = {h: [] for h in BONES.values()}
    hips_y = []
    yaw0 = None
    leg = 0.0
    for b in ("lfemur", "ltibia"):
        leg += float(bones.get(b, {}).get("length", 0) or 0)
    for fr in use:
        r = fr.get("root", [0] * 6)
        rv = dict(zip(asf["root_order"], r[3:6]))
        G = {"root": _euler({k[1]: v for k, v in rv.items()})}
        if yaw0 is None:
            yaw0 = _yaw(G["root"])
        Y = _rot("y", -math.degrees(yaw0))
        G["root"] = Y @ G["root"]
        hips_y.append(round(r[1], 3))
        for n in order:
            b = bones.get(n)
            if not b:
                continue
            vals = dict(zip([d[1] for d in b["dof"]], fr.get(n, [])))
            M = _euler(vals)
            G[n] = G[parent[n]] @ b["C"] @ M @ b["C"].T
        for a, h in BONES.items():
            if a in G:
                rot[h].append(_quat(G[a]))
    hy = np.array(hips_y) if hips_y else np.zeros(1)
    rest = float(np.median(hy)) or 1.0
    return {"fps": fps, "frames": len(use), "rot": {k: v for k, v in rot.items() if v},
            "hips_y": [round(float(y / rest), 4) for y in hy]}


# ---------------------------------------------------------------- tagging + library build
def tag(desc: str) -> tuple[list[str], list[str]]:
    acts, moods = [], []
    for rx, a, m in TAGS:
        if re.search(rx, desc, re.I):
            acts += [x for x in a if x not in acts]
            moods += [x for x in m if x not in moods]
    return acts, moods


def parse_index(html: str) -> dict[str, str]:
    """CMU search.php listing (one <TR> per trial: number, description, ... /subjects/S/S_T.amc) -> {"13_29": desc}."""
    out = {}
    for row in re.split(r"(?i)<tr", html):
        m = re.search(r"(?is)<td>\s*\d+\s*</td>\s*<td>([^<]{2,200})</td>.*?/subjects/\d+/(\d+_\d+)\.amc", row)
        if m:
            out[m.group(2)] = re.sub(r"\s+", " ", m.group(1)).strip()
    return out


def build_library(zip_path: Path, descriptions: dict[str, str], out_dir: Path, limit_per_tag: int = 8,
                  progress=None) -> dict:
    """Pick tagged trials (skipping travel/props/floor work), retarget, write clips + index.json."""
    out_dir.mkdir(parents=True, exist_ok=True)
    zf = zipfile.ZipFile(zip_path)
    names = zf.namelist()
    asf_for = {}
    picked, per_tag = [], {}
    for trial, desc in sorted(descriptions.items()):
        if SKIP.search(desc):
            continue
        acts, moods = tag(desc)
        if not acts:
            continue
        if all(per_tag.get(a, 0) >= limit_per_tag for a in acts):
            continue
        amc = next((n for n in names if n.endswith(f"/{trial}.amc")), None)
        if not amc:
            continue
        for a in acts:
            per_tag[a] = per_tag.get(a, 0) + 1
        picked.append((trial, desc, acts, moods, amc))
    clips = []
    for i, (trial, desc, acts, moods, amc) in enumerate(picked):
        subj = trial.split("_")[0]
        asf_name = next((n for n in names if n.endswith(f"/{subj}.asf")), None)
        if not asf_name:
            continue
        if subj not in asf_for:
            asf_for[subj] = parse_asf(zf.read(asf_name).decode("latin-1"))
        try:
            clip = retarget(asf_for[subj], parse_amc(zf.read(amc).decode("latin-1")))
        except Exception:
            continue
        if clip["frames"] < 30:
            continue
        clip.update(name=f"CMU {trial}: {desc}"[:80], id=f"cmu_{trial}", tags=acts, mood=moods, source="cmu",
                    license=CMU_LICENSE, acknowledgment=CMU_ACK, description=desc)
        (out_dir / f"cmu_{trial}.json").write_text(json.dumps(clip, separators=(",", ":")), "utf-8")
        clips.append({k: clip[k] for k in ("id", "name", "tags", "mood", "fps", "frames", "source", "license")})
        if progress:
            progress(i + 1, len(picked))
    idx = {"clips": clips, "sources": SOURCES, "acknowledgment": CMU_ACK}
    (out_dir / "index.json").write_text(json.dumps(idx, indent=1), "utf-8")
    return idx


class Motions:
    """Library on disk: data/vtuber/motions/{index.json, <clip>.json}."""

    def __init__(self, root: Path):
        self.dir = Path(root) / "motions"
        self.dir.mkdir(parents=True, exist_ok=True)

    def index(self) -> dict:
        try:
            return json.loads((self.dir / "index.json").read_text("utf-8"))
        except (OSError, ValueError):
            return {"clips": [], "sources": SOURCES, "acknowledgment": CMU_ACK}

    def clip(self, cid: str) -> Path:
        if not re.fullmatch(r"[a-z]+_[0-9_]+", cid or ""):
            raise ValueError("bad clip id")
        p = self.dir / f"{cid}.json"
        if not p.exists():
            raise KeyError(cid)
        return p

    def pick(self, mood: str, action: str | None = None) -> list[dict]:
        cl = self.index()["clips"]
        hit = [c for c in cl if (not action or action in c["tags"]) and mood in c["mood"]]
        return hit or [c for c in cl if action and action in c["tags"]] or [c for c in cl if mood in c["mood"]]
