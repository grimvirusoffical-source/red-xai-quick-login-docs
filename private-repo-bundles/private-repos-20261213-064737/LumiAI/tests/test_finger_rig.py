import json, struct
import numpy as np
from toxicai.vtuber import finger_rig as fr


def _glb(tmp):
    # tiny skeleton: root, L/R upperarm, forearm, hand; hand-skinned point cloud with 5 "fingers"
    names = ["Root", "L_Upperarm", "L_Forearm", "L_Hand", "R_Upperarm", "R_Forearm", "R_Hand"]
    pos = [(0, 0, 0), (0.2, 1.4, 0), (0.45, 1.4, 0), (0.7, 1.4, 0), (-0.2, 1.4, 0), (-0.45, 1.4, 0), (-0.7, 1.4, 0)]
    nodes = [{"name": n, "translation": list(p)} for n, p in zip(names, pos)]
    rng = np.random.default_rng(0)
    pts, js = [], []
    for s, hi in ((1, 3), (-1, 6)):
        for k in range(400):  # palm
            pts.append((s * (0.7 + rng.random() * 0.08), 1.4 + rng.normal() * 0.005, (rng.random() - .5) * 0.08)); js.append(hi)
        for f, z in enumerate((-0.03, -0.01, 0.01, 0.03)):
            for k in range(100):
                pts.append((s * (0.79 + rng.random() * 0.08), 1.4, z + rng.normal() * 0.003)); js.append(hi)
        for k in range(100):  # thumb front side near wrist
            pts.append((s * (0.72 + rng.random() * 0.05), 1.4, 0.06 + rng.random() * 0.03)); js.append(hi)
    P = np.array(pts, np.float32); J = np.zeros((len(js), 4), np.uint16); J[:, 0] = js
    W = np.zeros((len(js), 4), np.float32); W[:, 0] = 1
    ibm = np.stack([np.linalg.inv(np.array([[1, 0, 0, p[0]], [0, 1, 0, p[1]], [0, 0, 1, p[2]], [0, 0, 0, 1]], np.float32)).T.reshape(16) for p in pos]).astype(np.float32)
    j = {"asset": {"version": "2.0"}, "nodes": nodes, "buffers": [{"byteLength": 0}], "bufferViews": [], "accessors": [],
         "skins": [{"joints": list(range(7))}], "meshes": [{"primitives": [{"attributes": {}}]}]}
    b = bytearray()
    a = j["meshes"][0]["primitives"][0]["attributes"]
    a["POSITION"] = fr.add_acc(j, b, P, "VEC3", 5126)
    a["JOINTS_0"] = fr.add_acc(j, b, J, "VEC4", 5123)
    a["WEIGHTS_0"] = fr.add_acc(j, b, W, "VEC4", 5126)
    j["skins"][0]["inverseBindMatrices"] = fr.add_acc(j, b, ibm, "MAT4", 5126)
    p = tmp / "m.glb"; fr.write_glb(p, j, b); return p


def test_adds_fingers_and_weights_sum(tmp_path):
    p = _glb(tmp_path)
    r = fr.add_fingers(p)
    assert r["added"] == 30
    j, b = fr.read_glb(p)
    names = {n["name"] for n in j["nodes"]}
    for s in "LR":
        for f in fr.FINGERS:
            assert {f"{s}_{f}1", f"{s}_{f}2", f"{s}_{f}3"} <= names
    pr = j["meshes"][0]["primitives"][0]["attributes"]
    W = fr.acc(j, b, pr["WEIGHTS_0"]); J = fr.acc(j, b, pr["JOINTS_0"])
    assert np.allclose(W.sum(1), 1, atol=1e-4)
    assert J.max() < len(j["skins"][0]["joints"])
    assert (tmp_path / "m.nofingers.glb").exists()
    assert fr.add_fingers(p)["added"] == 0  # idempotent


def test_library_copy_keeps_original(tmp_path, monkeypatch):
    from toxicai.vtuber.library import Library
    lib = Library(tmp_path, tmp_path / "models", tripo=object())
    monkeypatch.setattr(lib, "_to_bucket", lambda *a: True)
    src = _glb(tmp_path)
    m = lib.save("Lumi", src, "full", "p", rig_task="r1")
    m["camera"] = {"z": 1}; (lib.root / m["id"] / "meta.json").write_text(json.dumps(m))
    before = (lib.root / m["id"] / "model.glb").read_bytes()
    r = lib.add_fingers_copy(m["id"])
    assert r["added"] == 30 and r["look"] != m["id"]
    assert (lib.root / m["id"] / "model.glb").read_bytes() == before
    nm = json.loads((lib.root / r["look"] / "meta.json").read_text())
    assert nm["fingers_of"] == m["id"] and nm["camera"] == {"z": 1} and nm["name"] == "Lumi (fingers)"
