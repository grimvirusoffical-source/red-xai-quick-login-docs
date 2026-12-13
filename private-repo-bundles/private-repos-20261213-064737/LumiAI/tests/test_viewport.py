"""Viewport camera + 3D background persistence: store, API, and the front-end wiring."""
from pathlib import Path

import pytest

from toxicai.vtuber.viewport import BACKGROUNDS, ViewportStore, clean

WEB = Path(__file__).resolve().parents[1] / "backend" / "toxicai" / "web"


def test_defaults_background_off(tmp_path):
    d = ViewportStore(tmp_path).get("vtuber")
    assert d["background"] == "none" and d["camera"] is None and "neon_city" in d["backgrounds"]


def test_persist_per_viewport_and_survive_reload(tmp_path):
    s = ViewportStore(tmp_path)
    cam = {"target": [0.2, 1.1, 0], "yaw": 0.6, "pitch": 0.1, "distance": 2.2, "zoom": 1.4, "view": "bust"}
    s.update("vtuber", {"camera": cam, "background": "gothic_bedroom"})
    s.update("looks", {"camera": {"target": [0, 0.8, 0], "yaw": -1, "pitch": 0, "distance": 4}})
    s2 = ViewportStore(tmp_path)                       # fresh instance = app restart
    v = s2.get("vtuber")
    assert v["camera"]["target"] == [0.2, 1.1, 0] and v["camera"]["yaw"] == 0.6 and v["background"] == "gothic_bedroom"
    assert s2.get("looks")["camera"]["yaw"] == -1 and s2.get("looks")["background"] == "none"
    s2.update("vtuber", {"background": "none"})        # changing bg keeps camera
    assert s2.get("vtuber")["camera"]["distance"] == 2.2
    s2.update("vtuber", {"camera": None})              # reset view
    assert s2.get("vtuber")["camera"] is None


def test_validation():
    with pytest.raises(ValueError): clean({"background": "../../etc"})
    with pytest.raises(ValueError): clean({"camera": {"target": [1, 2]}})
    with pytest.raises(ValueError): clean({"camera": {"yaw": float("nan")}})
    assert clean({"camera": {"pitch": 9}})["camera"]["pitch"] == 1.55
    assert clean({"junk": 1}) == {}
    assert set(BACKGROUNDS) >= {"none", "stream_room", "gothic_bedroom", "neon_city", "night_sky", "studio"}


def test_api(ctx):
    from fastapi import FastAPI
    from fastapi.testclient import TestClient
    from toxicai.vtuber.api import router
    app = FastAPI(); app.include_router(router(ctx)); c = TestClient(app)
    assert c.get("/api/vtuber/viewport/vtuber").json()["background"] == "none"
    r = c.put("/api/vtuber/viewport/vtuber", json={"background": "neon_city", "camera": {"target": [0, 1, 0], "yaw": 1}})
    assert r.status_code == 200 and r.json()["camera"]["yaw"] == 1
    assert c.post("/api/vtuber/viewport/vtuber", content='{"camera":{"yaw":2}}').json()["camera"]["yaw"] == 2  # beacon
    assert c.get("/api/vtuber/viewport/vtuber").json()["background"] == "neon_city"
    assert c.put("/api/vtuber/viewport/vtuber", json={"background": "lava"}).status_code == 400
    assert c.get("/api/vtuber/viewport/nope").status_code == 404


def test_frontend_wiring():
    vp = (WEB / "vtuber" / "viewport.js").read_text()
    for k in ["localStorage", "sendBeacon", "pagehide", "/api/vtuber/viewport/", "stream_room", "gothic_bedroom",
              "neon_city", "night_sky", "studio", "shiftKey", "button === 1", "ctrlKey"]:
        assert k in vp, k
    vt = (WEB / "vtuber" / "vtuber.js").read_text()
    assert "attachViewport" in vt and 'name: "vtuber"' in vt
    assert "location.reload()" not in vt          # switching model no longer reloads (and resets) the view
    a3 = (WEB / "vtuber" / "avatar3d.js").read_text()
    assert "attachViewport" in a3 and "viewport" in a3
    for page in ["vtuber.html", "looks.html"]:
        assert 'id="bgSel"' in (WEB / page).read_text() or "vpControls" in (WEB / "vtuber" / "viewport.js").read_text()


def test_global_lock_store(tmp_path):
    s = ViewportStore(tmp_path)
    assert s.get("global")["locked"] is False and s.get("global")["camera"] is None
    cam = {"yaw": 0.0, "pitch": 0.05, "zoom": 1.2, "target": [0, 0, 0], "model_yaw": 0,
           "world_position": [0, 1.3, 2.4], "world_target": [0, 1.3, 0], "distance": 2.4}
    s.update("global", {"locked": True, "camera": cam})
    g = ViewportStore(tmp_path).get("global")
    assert g["locked"] is True and g["camera"]["world_position"] == [0, 1.3, 2.4] and g["camera"]["zoom"] == 1.2
    s.update("global", {"locked": False})
    assert s.get("global")["locked"] is False and s.get("global")["camera"]["yaw"] == 0.0   # per-page cameras untouched
    with pytest.raises(ValueError): clean({"locked": "yes"})
    assert clean({"camera": {"distance": 100}})["camera"]["distance"] == 100   # far zoom-out allowed


def test_global_lock_api(ctx):
    from fastapi import FastAPI
    from fastapi.testclient import TestClient
    from toxicai.vtuber.api import router
    app = FastAPI(); app.include_router(router(ctx)); c = TestClient(app)
    assert c.get("/api/vtuber/viewport/global").json()["locked"] is False
    r = c.put("/api/vtuber/viewport/global", json={"locked": True, "camera": {"yaw": 0.1, "pitch": 0}})
    assert r.status_code == 200 and r.json()["locked"] is True
    assert c.put("/api/vtuber/viewport/global", json={"locked": 1}).status_code == 400


def test_lock_frontend_wiring():
    vp = (WEB / "vtuber" / "viewport.js").read_text()
    av = (WEB / "vtuber" / "avatar3d.js").read_text()
    st = (WEB / "vtuber" / "vtuber.js").read_text()
    assert "Lock camera" in vp and "Locked from Looks" in vp and "Unlock" in vp
    assert "BroadcastChannel" in vp and "/api/vtuber/viewport/global" in vp and "localStorage" in vp
    assert "setLocked" in av and "setLocked" in st and 'lockSource: o.viewport === "looks"' in av
    assert 'o.viewport = "bubble"' in av and "lookAt.target = camera" in av
    assert "Math.max(0.1," in av and "Math.min(60, orbit.distance" in st
