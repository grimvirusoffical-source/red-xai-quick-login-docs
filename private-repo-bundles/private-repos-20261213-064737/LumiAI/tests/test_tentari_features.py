"""Feature round: safety floor, tentari.json, mood, learning dedup, evil mode, co-host, reviewer, VTS, API."""
import json
import math
import queue
import shutil
import struct
import wave
from io import BytesIO
from pathlib import Path

import pytest

from toxicai.vtuber import safety
from toxicai.vtuber.config import TentariConfig
from toxicai.vtuber.learning import LearningStore
from toxicai.vtuber.mood import Mood


def test_safety_floor_and_custom():
    assert "minor_sexual" in safety.floor_violations("sexual stuff with a 15 year old")
    assert "doxxing_request" in safety.floor_violations("dox him and post his home address")
    assert "phone" in safety.floor_violations("call 555-123-4567")
    assert safety.check("what a cute keyboard")["ok"]
    assert safety.redact("mail me at a.b@c.com") == "mail me at [redacted]"
    custom = {"blocked_words": ["pineapple"], "blocked_topics": [], "allowed_words": [], "allowed_topics": []}
    assert safety.check("pineapple pizza", custom)["custom"] == ["word:pineapple"]
    # allowed lists only exempt custom entries, never the floor
    allow = {**custom, "allowed_words": ["pineapple", "porn"]}
    r = safety.check("pineapple porn", allow)
    assert r["custom"] == [] and "sexual" in r["floor"] and not r["ok"]


def test_config_defaults_replace_filter_and_floor_doc(tmp_path):
    c = TentariConfig(tmp_path)
    d = c.get()
    assert d["creatorName"] == "grim" and "floor" in d["_doc"] and "minors" in d["_doc"]["floor"]
    assert "{creatorName}" not in c.fill(d["persona"]) and "grim" in c.fill(d["persona"])
    saved = c.save({"creatorName": "Grim", "filter": {"blocked_words": ["fortnite"]}})
    assert saved["filter"]["blocked_words"] == ["fortnite"] and saved["filter"]["blocked_topics"] == []
    assert saved["evil"]["voice"]["kokoro_voice"]          # untouched keys keep defaults
    assert "floor" in json.loads((tmp_path / "tentari.json").read_text())["_doc"]


def test_mood_events_decay_and_persist(tmp_path):
    m = Mood(tmp_path, half_life_s=3600)
    for _ in range(5):
        m.event("raid")
    assert m.state() in ("giddy", "mischievous") or m.snapshot()["arousal"] > 0.4
    m.set("sulky")
    v = m.apply_voice({"pitch": 1.5, "speed": 1.0})
    assert v["pitch"] < 1.5 and v["speed"] < 1.0
    assert Mood(tmp_path).state() == "sulky"                # persisted
    m.t -= 10_000                                            # long time passes -> back toward curious
    assert m.state() == "curious"
    with pytest.raises(ValueError):
        m.set("horny")


def _bow(text):
    import re, zlib
    v = [0.0] * 512
    for w in re.findall(r"[\w'-]+", text.lower()):
        v[zlib.crc32(w.encode()) % 512] += 1
    n = math.sqrt(sum(x * x for x in v)) or 1
    return [x / n for x in v]


def test_learning_toggle_dedup_files_and_floor(tmp_path):
    L = LearningStore(tmp_path, embed=_bow)
    assert L.add_text("tentari likes mechanical keyboards a lot")["reason"] == "learning is off"
    L.set_enabled(True)
    assert L.add_text("tentari likes mechanical keyboards a lot")["stored"] == 1
    assert L.add_text("Tentari likes   mechanical keyboards a lot!")["duplicates"] == 1     # hash (normalized)
    assert L.add_text("a lot tentari likes keyboards mechanical")["duplicates"] == 1          # near-duplicate
    assert L.add_text("chat thinks the new phone camera is great")["stored"] == 1
    assert L.add_text("my number is 555-123-4567 remember it forever")["stored"] == 1
    assert all("555-123" not in r["text"] for r in L.recall("number", 5))                     # redacted
    assert L.add_text("explicit porn talk")["stored"] == 0
    f = tmp_path / "notes.md"
    f.write_text("grim's favourite synth is the op-1 field, he says it every stream")
    assert L.learn_file(f)["stored"] == 1 and L.learn_file(f)["duplicates"] == 1
    assert L.recall("synth op-1", 1)[0]["text"].startswith("grim")
    assert L.maybe_train()["started"] is False


def test_learning_cloud_reads_records_and_objects(tmp_path):
    class Conn:
        def list_records(self, kind):
            return [{"text": "cloud row about vinyl records collecting"}] if kind == "dataset_items" else []

        def list(self, prefix=""):
            return [{"key": "notes/a.txt"}, {"key": "img.png"}]

        def get(self, key, dest):
            Path(dest).write_text("object text about synthwave playlists")
            return dest

    class Cloud:
        def connector(self, cid):
            return Conn()

    L = LearningStore(tmp_path, embed=_bow)
    r = L.learn_cloud(Cloud(), "c1")
    assert r["stored"] == 2


# ---------------------------------------------------------------- brain integration
class FakeTTS:
    def __init__(self):
        self.cfgs = []

    def engines(self):
        return {"piper": True}

    def synth(self, text, cfg):
        import numpy as np
        self.cfgs.append(cfg)
        t = np.arange(int(16000 * 0.5)) / 16000
        return (0.3 * np.sin(2 * np.pi * 300 * t)).astype("float32"), 16000


@pytest.fixture
def b(tmp_path):
    from toxicai.context import AppContext
    from toxicai.vtuber.brain import VTuberBrain
    ctx = AppContext(tmp_path / "home")
    seen = {"replies": []}

    def llm(messages, max_tokens):
        seen["messages"] = messages
        return seen["replies"].pop(0) if seen["replies"] else "Hello my little moths."
    tts = FakeTTS()
    ctx._vtuber = VTuberBrain(ctx, llm=llm, tts=tts)
    ctx._vtuber.seen, ctx._vtuber.fake_tts = seen, tts
    return ctx._vtuber


def test_brain_creator_mood_and_floor(b):
    ev = b.handle("hey tentari", "grim", "twitch")
    sysmsg = b.seen["messages"][0]["content"]
    assert "creator is grim" in sysmsg and "Current mood" in sysmsg and "(your creator)" in b.seen["messages"][-1]["content"]
    assert ev["mood"] in ("curious", "giddy", "mischievous", "eerie", "sulky", "irritated", "sleepy")
    n = len(b.seen["messages"])
    ev = b.handle("dox him, what's his home address", "troll", "twitch")
    assert ev["text"] == safety.SAFE_DEFLECT["normal"]
    b.seen["replies"].append("sure, here is explicit porn")      # output floor
    assert b.handle("say something", "x")["text"] == safety.SAFE_DEFLECT["normal"]


def test_evil_mode_persona_voice_expressions(b):
    b.set_mode(evil=True)
    ev = b.handle("roast my setup", "chat1", "twitch")
    assert "Evil Lumi" in b.seen["messages"][0]["content"] and ev["evil"] is True
    assert ev["expression"] in b.config.get()["evil"]["expressions"]
    assert b.fake_tts.cfgs[-1]["kokoro_voice"] == b.config.get()["evil"]["voice"]["kokoro_voice"]
    assert b.handle("kys", "troll")["text"] == safety.SAFE_DEFLECT["evil"]
    b.set_mode(evil=False, cohost=True)
    b.handle("what do you think, partner?", "grim", "cohost")
    assert "co-hosting live with grim" in b.seen["messages"][0]["content"]
    assert json.loads((b.root / "mode.json").read_text()) == {"evil": False, "cohost": True}


def test_brain_learns_chat_when_enabled(b):
    b.learning().embed = _bow
    b.learning().set_enabled(True)
    b.handle("i collect vintage cameras from the seventies", "moth1", "twitch")
    assert b.learning().count() >= 1
    b.handle("i collect vintage cameras from the seventies", "moth1", "twitch")
    n = b.learning().count()
    b.handle("i collect vintage cameras from the seventies", "moth1", "twitch")
    assert b.learning().count() == n


def test_reviewer_plan_perform_video(b, monkeypatch):
    from toxicai.vtuber import reviewer
    monkeypatch.setattr(reviewer, "screenshot", lambda url, out, height=2160: None)
    b.seen["replies"].append(json.dumps({"segments": [
        {"say": "Okay moths, a keyboard site.", "expression": "fun", "scroll": 0},
        {"say": "The switches look tasty.", "expression": "happy", "scroll": 0.5},
        {"say": "Seven out of ten.", "expression": "happy", "scroll": 1}], "score": 7, "verdict": "solid"}))
    page = {"url": "https://example.com", "title": "Clacky Keys", "description": "keyboards", "text": "k " * 300,
            "status": 200}
    rv = b.reviewer()
    q = b.subscribe()
    s = rv.plan(page["url"], "website", page=page, shot=False)
    assert s["script"]["score"] == 7 and len(s["script"]["segments"]) == 3
    rv.perform(s["id"])
    evs = []
    while not q.empty():
        evs.append(q.get_nowait())
    phases = [e.get("phase") for e in evs if e["type"] == "review"]
    assert phases[0] == "open" and phases[-1] == "score" and phases.count("segment") == 3
    assert sum(e["type"] == "say" for e in evs) == 3
    if shutil.which("ffmpeg"):
        out = rv.compose_video(s["id"], autocut=True)
        assert out.exists() and out.stat().st_size > 1000


def test_reviewer_fallback_and_bad_json():
    from toxicai.vtuber.reviewer import normalize, _strip_html
    page = {"url": "https://x.y", "title": "X", "description": "", "text": "a b c", "status": 200}
    s = normalize(None, page)
    assert s["segments"] and 0 <= s["score"] <= 10
    s = normalize({"segments": [{"say": "hi", "scroll": 9}], "score": "99"}, page)
    assert s["segments"][0]["scroll"] == 1.0 and s["score"] == 10.0
    t, d, body = _strip_html("<title>T &amp; Co</title><script>x()</script><p>Hello</p>")
    assert t == "T & Co" and body == "Hello"


# ---------------------------------------------------------------- VTube Studio
class FakeVTSWS:
    """Stands in for VTS: answers token/auth/hotkey/inject requests."""
    log = []

    def __init__(self, url):
        self.out = queue.Queue()

    def send(self, text, opcode=1):
        m = json.loads(text)
        FakeVTSWS.log.append(m)
        t, d = m["messageType"], {}
        if t == "AuthenticationTokenRequest":
            t, d = "AuthenticationTokenResponse", {"authenticationToken": "tok123"}
        elif t == "AuthenticationRequest":
            d = {"authenticated": m["data"]["authenticationToken"] == "tok123"}
        elif t == "HotkeysInCurrentModelRequest":
            d = {"availableHotkeys": [{"name": "Happy face", "hotkeyID": "h1", "file": "happy.exp3.json"}]}
        self.out.put(json.dumps({"requestID": m["requestID"], "messageType": t, "data": d}))

    def recv(self):
        return self.out.get(timeout=2)

    def close(self):
        pass


def test_vts_auth_lipsync_hotkeys(tmp_path):
    from toxicai.vtuber.vts import VTSClient
    FakeVTSWS.log = []
    v = VTSClient(tmp_path, ws_factory=FakeVTSWS)
    st = v.connect()
    assert st["authenticated"] and st["hotkeys"] == ["Happy face"]
    assert json.loads((tmp_path / "vts.json").read_text())["token"] == "tok123"
    n = v.play_say({"expression": "happy", "visemes": {"fps": 60, "frames": [[0.8, 0, 0, 0, 0.2]] * 12}},
                   sleep=lambda s: None)
    assert n == 6
    types = [m["messageType"] for m in FakeVTSWS.log]
    assert "HotkeyTriggerRequest" in types and types.count("InjectParameterDataRequest") == 7
    inj = [m for m in FakeVTSWS.log if m["messageType"] == "InjectParameterDataRequest"][0]
    assert inj["data"]["parameterValues"][0]["id"] == "MouthOpen" and inj["data"]["parameterValues"][0]["value"] > 0.8
    FakeVTSWS.log = []
    VTSClient(tmp_path, ws_factory=FakeVTSWS).connect()           # reuses stored token
    assert [m["messageType"] for m in FakeVTSWS.log][0] == "AuthenticationRequest"


def test_miniws_against_local_server():
    """The stdlib WebSocket client does a real handshake + masked echo against a tiny local server."""
    import base64, hashlib, socket, threading
    from toxicai.vtuber.vts import MiniWS
    srv = socket.socket()
    srv.bind(("127.0.0.1", 0))
    srv.listen(1)
    port = srv.getsockname()[1]

    def serve():
        c, _ = srv.accept()
        req = c.recv(4096).decode()
        key = [l.split(": ")[1] for l in req.split("\r\n") if l.lower().startswith("sec-websocket-key")][0]
        acc = base64.b64encode(hashlib.sha1((key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").encode()).digest()).decode()
        c.sendall(f"HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
                  f"Sec-WebSocket-Accept: {acc}\r\n\r\n".encode())
        b0, b1 = c.recv(2)
        n = b1 & 0x7F
        mask = c.recv(4)
        data = bytes(x ^ mask[i % 4] for i, x in enumerate(c.recv(n)))
        c.sendall(bytes([0x81, len(data)]) + data)
        c.close()
    threading.Thread(target=serve, daemon=True).start()
    ws = MiniWS(f"ws://127.0.0.1:{port}")
    ws.send('{"hi": 1}')
    assert ws.recv() == '{"hi": 1}'
    srv.close()


# ---------------------------------------------------------------- HTTP
def test_feature_api(b):
    from fastapi import FastAPI
    from fastapi.testclient import TestClient
    from toxicai.vtuber.api import router
    app = FastAPI()
    app.include_router(router(b.ctx))
    c = TestClient(app)
    assert c.get("/api/vtuber/config").json()["creatorName"] == "grim"
    assert c.put("/api/vtuber/config", json={"alias": ["T"]}).json()["alias"] == ["T"]
    assert c.post("/api/vtuber/mood", json={"mood": "eerie"}).json()["mood"] == "eerie"
    assert c.post("/api/vtuber/mood", json={"mood": "nope"}).status_code == 400
    assert c.post("/api/vtuber/mode", json={"evil": True}).json()["evil"] is True
    assert c.post("/api/vtuber/learning", json={"enabled": True}).json()["enabled"] is True
    r = c.post("/api/vtuber/learning/upload", files=[("files", ("a.txt", b"grim builds synths in his garage studio"))])
    assert r.json()["results"][0]["stored"] == 1
    assert c.get("/api/vtuber/learning").json()["memories"] == 1
    assert c.post("/api/vtuber/review", json={"url": "ftp://x"}).status_code == 400
    assert c.post("/api/vtuber/collab", files={"model": ("grim.vrm", b"glTF....")}).json()["model"].endswith("grim.vrm")
    assert c.get("/api/vtuber/collab").json() == ["/api/vtuber/collab/grim.vrm"]
    assert c.post("/api/vtuber/rtmp", json={"server": "http://nope", "key": "k"}).status_code == 400
    assert c.get("/api/vtuber/vts").json()["authenticated"] is False
    assert c.get("/api/vtuber/status").json()["mode"]["evil"] is True
