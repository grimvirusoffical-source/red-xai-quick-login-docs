"""Add 3-joint fingers + thumb per hand to a rigged GLB that has none (Tripo's biped rig stops at the hand).

Skinning step, no network/credits: for each hand bone we take the vertices it dominates, split them along the
wrist->fingertip axis into palm and fingers, separate the fingers across the hand (quantiles on the lateral axis)
and the thumb (front side, nearer the wrist), place 3 joints along each finger's centre line and move the hand's
skin weight onto those joints (each finger vertex moves to its segment joint). Bone names: L_Thumb1..3,
L_Index1..3, L_Middle1..3, L_Ring1..3, L_Little1..3 (same for R_), parented hand -> 1 -> 2 -> 3.
Works on the GLB in place (JSON + BIN chunk); the original is kept as model.nofingers.glb."""
from __future__ import annotations

import json
import struct
from pathlib import Path

import numpy as np

FINGERS = ("Thumb", "Index", "Middle", "Ring", "Little")
CT = {5120: np.int8, 5121: np.uint8, 5122: np.int16, 5123: np.uint16, 5125: np.uint32, 5126: np.float32}
NC = {"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4, "MAT4": 16}


def read_glb(p: Path) -> tuple[dict, bytearray]:
    b = Path(p).read_bytes()
    n = struct.unpack("<I", b[12:16])[0]
    j = json.loads(b[20:20 + n])
    off = 20 + n
    bn = struct.unpack("<I", b[off:off + 4])[0]
    return j, bytearray(b[off + 8:off + 8 + bn])


def write_glb(p: Path, j: dict, bin_: bytearray):
    js = json.dumps(j, separators=(",", ":")).encode()
    js += b" " * ((4 - len(js) % 4) % 4)
    bin_ += b"\0" * ((4 - len(bin_) % 4) % 4)
    total = 12 + 8 + len(js) + 8 + len(bin_)
    out = struct.pack("<III", 0x46546C67, 2, total) + struct.pack("<II", len(js), 0x4E4F534A) + js + \
        struct.pack("<II", len(bin_), 0x004E4942) + bytes(bin_)
    Path(p).write_bytes(out)


def acc(j, bin_, i) -> np.ndarray:
    a = j["accessors"][i]
    bv = j["bufferViews"][a["bufferView"]]
    dt, nc = CT[a["componentType"]], NC[a["type"]]
    start = bv.get("byteOffset", 0) + a.get("byteOffset", 0)
    stride = bv.get("byteStride") or np.dtype(dt).itemsize * nc
    if stride == np.dtype(dt).itemsize * nc:
        arr = np.frombuffer(bin_, dt, a["count"] * nc, start).reshape(a["count"], nc)
    else:
        raw = np.frombuffer(bin_, np.uint8, stride * (a["count"] - 1) + np.dtype(dt).itemsize * nc, start)
        arr = np.stack([np.frombuffer(raw[k * stride:k * stride + np.dtype(dt).itemsize * nc].tobytes(), dt)
                        for k in range(a["count"])])
    if a.get("normalized") and dt != np.float32:
        arr = arr.astype(np.float32) / np.iinfo(dt).max
    return arr.copy()


def add_acc(j, bin_, arr: np.ndarray, typ: str, ct: int) -> int:
    arr = np.ascontiguousarray(arr.astype(CT[ct]))
    while len(bin_) % 4:
        bin_.append(0)
    off = len(bin_)
    bin_ += arr.tobytes()
    j["bufferViews"].append({"buffer": 0, "byteOffset": off, "byteLength": arr.nbytes})
    a = {"bufferView": len(j["bufferViews"]) - 1, "componentType": ct, "count": int(arr.shape[0]), "type": typ}
    if typ in ("VEC3",) and ct == 5126:
        a["min"], a["max"] = arr.min(0).tolist(), arr.max(0).tolist()
    j["accessors"].append(a)
    j["buffers"][0]["byteLength"] = len(bin_)
    return len(j["accessors"]) - 1


def _find(names, pats):
    for i, n in enumerate(names):
        if any(n.lower() == p.lower() for p in pats):
            return i
    return None


def _ramp(x, a, w):
    """0 below a-w, 1 above a+w, smooth in between."""
    u = np.clip((x - (a - w)) / (2 * w + 1e-9), 0, 1)
    return u * u * (3 - 2 * u)


def _blend(specs, prims, P, J, W, sel, hi, h0, d, lat, palm):
    """Smooth skinning: the hand's weight on each hand vertex is spread over hand + finger joints, blended
    across knuckles (along the finger) and between neighbouring fingers (across the hand), so bends don't tear."""
    if not specs:
        return
    fingers = [s for s in specs if s["f"] != "Thumb"]
    thumb = next((s for s in specs if s["f"] == "Thumb"), None)
    lats = np.array([s["lat"] for s in fingers]) if fingers else np.zeros(0)
    gap = float(np.median(np.diff(np.sort(lats)))) if len(lats) > 1 else 0.01
    sig = max(abs(gap) * 0.35, 1e-5)
    for k in range(len(prims)):
        vs = np.nonzero(sel[k])[0]
        if not len(vs):
            continue
        v = P[k][vs]
        sv, lv = (v - h0) @ d, (v - h0) @ lat
        infl = []   # list of (joint, weight-array) sharing the hand's weight
        if len(fingers):
            g = np.exp(-((lv[:, None] - lats[None]) ** 2) / (2 * sig * sig))
            g /= g.sum(1, keepdims=True) + 1e-12
            for fi, s in enumerate(fingers):
                t = (v - h0) @ s["dd"]
                bw = 0.12 * (s["t1"] - s["t0"])
                a1 = _ramp(t, s["cuts"][0], bw)
                a2, a3 = _ramp(t, s["cuts"][1], bw), _ramp(t, s["cuts"][2], bw)
                m = g[:, fi] * _ramp(sv, palm, bw)
                infl += [(s["ids"][0], m * (a1 - a2).clip(0)), (s["ids"][1], m * (a2 - a3).clip(0)), (s["ids"][2], m * a3)]
        if thumb:
            t = (v - h0) @ thumb["dd"]
            bw = 0.15 * (thumb["t1"] - thumb["t0"])
            m = _ramp(lv, np.percentile(lv, 78), max(sig, bw * 0.5)) * (1 - _ramp(sv, palm, bw))
            a1, a2, a3 = _ramp(t, thumb["cuts"][0], bw), _ramp(t, thumb["cuts"][1], bw), _ramp(t, thumb["cuts"][2], bw)
            infl += [(thumb["ids"][0], m * (a1 - a2).clip(0)), (thumb["ids"][1], m * (a2 - a3).clip(0)), (thumb["ids"][2], m * a3)]
        moved = np.zeros(len(vs))
        for _, w in infl:
            moved += w
        scale = np.where(moved > 1, 1 / np.maximum(moved, 1e-9), 1.0)
        for n, vi in enumerate(vs):
            jj, ww = J[k][vi], W[k][vi]
            wh = float((ww * (jj == hi)).sum())
            if wh <= 0 or moved[n] <= 1e-4:
                continue
            acc_ = {}
            for a in range(4):
                if ww[a] > 0 and jj[a] != hi:
                    acc_[int(jj[a])] = acc_.get(int(jj[a]), 0) + float(ww[a])
            keep = 1 - moved[n] * scale[n]
            if keep > 1e-4:
                acc_[hi] = wh * keep
            for j_, w in infl:
                if w[n] * scale[n] > 1e-4:
                    acc_[j_] = acc_.get(j_, 0) + wh * w[n] * scale[n]
            top = sorted(acc_.items(), key=lambda x: -x[1])[:4]
            tot = sum(w for _, w in top) or 1
            J[k][vi] = [j_ for j_, _ in top] + [0] * (4 - len(top))
            W[k][vi] = [w / tot for _, w in top] + [0] * (4 - len(top))


def has_fingers(j) -> bool:
    return any(any(f.lower() in (n.get("name") or "").lower() for f in ("index", "thumb", "pinky", "little", "middle"))
               for n in j.get("nodes", []))


def add_fingers(src: Path, dst: Path | None = None) -> dict:
    j, bin_ = read_glb(src)
    if has_fingers(j):
        return {"added": 0, "reason": "already has finger bones"}
    skin = j["skins"][0]
    joints = skin["joints"]
    names = [j["nodes"][n].get("name", "") for n in joints]
    ibm = acc(j, bin_, skin["inverseBindMatrices"]).reshape(-1, 4, 4).transpose(0, 2, 1)   # column-major -> row
    bind = np.linalg.inv(ibm)                                                             # joint world (bind)
    pos_of = lambda ji: bind[ji][:3, 3]
    prims = [p for m in j["meshes"] for p in m["primitives"] if "JOINTS_0" in p["attributes"]]
    P = [acc(j, bin_, p["attributes"]["POSITION"]) for p in prims]
    J = [acc(j, bin_, p["attributes"]["JOINTS_0"]).astype(np.int64) for p in prims]
    W = [acc(j, bin_, p["attributes"]["WEIGHTS_0"]).astype(np.float32) for p in prims]
    up = np.array([0, 1.0, 0])
    lu, ru = _find(names, ["L_Upperarm", "LeftArm", "mixamorig:LeftArm"]), _find(names, ["R_Upperarm", "RightArm", "mixamorig:RightArm"])
    left = pos_of(lu) - pos_of(ru)
    left[1] = 0
    left /= np.linalg.norm(left) + 1e-9
    fwd = np.cross(left, up)                                  # character forward
    report, new_nodes = {"added": 0, "hands": {}}, []
    for side, S in (("left", "L"), ("right", "R")):
        hi = _find(names, [f"{S}_Hand", f"{side.capitalize()}Hand", f"mixamorig:{side.capitalize()}Hand"])
        fi = _find(names, [f"{S}_Forearm", f"{side.capitalize()}ForeArm", f"mixamorig:{side.capitalize()}ForeArm"])
        if hi is None or fi is None:
            continue
        h0, d = pos_of(hi), pos_of(hi) - pos_of(fi)
        d /= np.linalg.norm(d) + 1e-9
        lat = np.cross(up, d)
        lat /= np.linalg.norm(lat) + 1e-9
        if np.dot(lat, fwd) < 0:
            lat = -lat                                        # +lat = towards the front (thumb side, palms down)
        sel = []
        for k in range(len(prims)):
            wh = (W[k] * (J[k] == hi)).sum(1)
            sel.append(wh > 0.5)
        pts = np.concatenate([P[k][sel[k]] for k in range(len(prims))]) if any(s.any() for s in sel) else np.zeros((0, 3))
        if len(pts) < 40:
            continue
        s_ = (pts - h0) @ d
        L = np.percentile(s_, 99.5)
        if L <= 0:
            continue
        palm = 0.45 * L
        lt = (pts - h0) @ lat
        fing = s_ > palm
        thumb_m = (~fing) & (s_ > 0.12 * L) & (lt > np.percentile(lt, 80))
        chains = {}
        if fing.sum() > 20:
            qs = np.percentile(lt[fing], [25, 50, 75])
            bins = np.digitize(lt[fing], qs)                  # 0..3 back->front: Little, Ring, Middle, Index
            for b_, f in zip(range(4), ("Little", "Ring", "Middle", "Index")):
                fp = pts[fing][bins == b_]
                if len(fp) >= 5:
                    chains[f] = (fp, d)
        if thumb_m.sum() >= 5:
            tp = pts[thumb_m]
            td = (tp.mean(0) - h0)
            td /= np.linalg.norm(td) + 1e-9
            chains["Thumb"] = (tp, td)
        hand_node = joints[hi]
        made, specs = [], []
        for f in FINGERS:
            if f not in chains:
                continue
            fp, dd = chains[f]
            t = (fp - h0) @ dd
            t0, t1 = np.percentile(t, 2), np.percentile(t, 98)
            if t1 - t0 < 1e-4:
                continue
            cuts = [t0, t0 + (t1 - t0) * 0.45, t0 + (t1 - t0) * 0.75]
            centre = [fp[np.abs(t - c) < (t1 - t0) * 0.15].mean(0) if (np.abs(t - c) < (t1 - t0) * 0.15).any() else h0 + dd * c
                      for c in cuts]
            parent_world = bind[hi]
            parent_node = hand_node
            ids = []
            for k, c in enumerate(centre):
                world = parent_world.copy()
                world[:3, 3] = c
                local = np.linalg.inv(parent_world) @ world
                node = {"name": f"{S}_{f}{k + 1}", "translation": [float(x) for x in local[:3, 3]]}
                j["nodes"].append(node)
                ni = len(j["nodes"]) - 1
                j["nodes"][parent_node].setdefault("children", []).append(ni)
                joints.append(ni)
                bind = np.concatenate([bind, world[None]])
                ids.append((len(joints) - 1, c))
                parent_world, parent_node = world, ni
            made.append(f)
            specs.append({"f": f, "ids": [i for i, _ in ids], "dd": dd, "t0": t0, "t1": t1, "cuts": cuts,
                          "lat": float(np.median((fp - h0) @ lat))})
        _blend(specs, prims, P, J, W, sel, hi, h0, d, lat, palm)
        report["hands"][side] = made
        report["added"] += 3 * len(made)
    if not report["added"]:
        return report
    for kk, p in enumerate(prims):
        p["attributes"]["JOINTS_0"] = add_acc(j, bin_, J[kk], "VEC4", 5123)
        p["attributes"]["WEIGHTS_0"] = add_acc(j, bin_, W[kk], "VEC4", 5126)
    skin["joints"] = joints
    ibm_new = np.linalg.inv(bind).transpose(0, 2, 1).reshape(-1, 16)
    skin["inverseBindMatrices"] = add_acc(j, bin_, ibm_new, "MAT4", 5126)
    dst = Path(dst or src)
    if dst == Path(src):
        bk = Path(src).with_name(Path(src).stem + ".nofingers.glb")
        if not bk.exists():
            bk.write_bytes(Path(src).read_bytes())
    write_glb(dst, j, bin_)
    return report
