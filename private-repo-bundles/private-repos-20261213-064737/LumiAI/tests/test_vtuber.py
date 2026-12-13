"""VTuber mode: sentiment, visemes, persona/memory, chat ingestion, brain pipeline, HTTP API, and the Tentari VRM."""
import json
import math
import struct
from pathlib import Path

import numpy as np
import pytest

from toxicai.vtuber import sentiment, visemes
from toxicai.vtuber.chat_ingest import ChatQueue, YouTubeListener, parse_twitch_line
from toxicai.vtuber.persona import DEFAULT_PERSONA, Memory, PersonaStore

MODELS = Path(__file__).resolve().parents[1] / "backend" / "toxicai" / "web" / "vtuber" / "models"
VRM = MODELS / "Tentari.vrm"
VRM2 = MODELS / "Tentari_v2.vrm"


def tone(freq_list, sr=16000, dur=0.5, amp=0.5):
    t = np.arange(int(sr * dur)) / sr
    return (amp * sum(np.sin(2 * math.pi * f * t) for f in freq_list) / len(freq_list)).astype(np.float32)


# ---------------------------------------------------------------- sentiment -> expression
@pytest.mark.parametrize("text,expr", [
    ("I love this, you're so cute lol", "happy"),
    ("ugh this is stupid and annoying", "angry"),
    ("I'm so sad and lonely today", "sad"),
    ("wait WHAT no way!!", "surprised"),
    ("so cozy and chill tonight", "relaxed"),
    ("the meeting is at noon", "neutral"),
])
def test_sentiment_presets(text, expr):
    assert sentiment.analyze(text)["expression"] == expr


def test_sentiment_negation_flips_happy():
    assert sentiment.analyze("I am not happy")["expression"] == "sad"


# ---------------------------------------------------------------- visemes
def test_viseme_silence_is_closed():
    tl = visemes.timeline(np.zeros(16000, np.float32), 16000)
    assert tl["fps"] == 60 and abs(tl["duration"] - 1.0) < 1e-6
    assert max(max(f) for f in tl["frames"]) == 0


def test_viseme_speech_opens_mouth_and_tracks_vowel_shape():
    sr = 16000
    sig = np.concatenate([np.zeros(sr // 4, np.float32), tone([700, 1200], sr), np.zeros(sr // 4, np.float32),
                          tone([300, 2600], sr), np.zeros(sr // 4, np.float32)])
    tl = visemes.timeline(sig, sr)
    fr = np.array(tl["frames"])
    a_part, e_part = fr[int(0.4 * 60):int(0.7 * 60)], fr[int(1.15 * 60):int(1.45 * 60)]
    assert fr[:10].max() < 0.05                               # leading silence closed
    assert a_part.sum(1).mean() > 0.4 and e_part.sum(1).mean() > 0.4
    VI = visemes.VISEMES
    assert a_part[:, VI.index("aa")].mean() > a_part[:, VI.index("ee")].mean()
    assert e_part[:, VI.index("ee")].mean() + e_part[:, VI.index("ih")].mean() > e_part[:, VI.index("aa")].mean()


def test_wav_roundtrip_and_text_timeline():
    x = tone([440], 22050, 0.25)
    y, sr = visemes.read_wav(visemes.write_wav(x, 22050))
    assert sr == 22050 and len(y) == len(x) and np.abs(x - y).max() < 1e-3
    tl = visemes.text_timeline("hello")
    assert tl["frames"] and any(f[visemes.VISEMES.index("oh")] > 0 for f in tl["frames"])


# ---------------------------------------------------------------- persona + memory
def test_persona_defaults_tentari_and_footwear_validation(tmp_path):
    ps = PersonaStore(tmp_path)
    p = ps.get()
    assert p["name"] == "Lumi AI" and "23-year-old woman" in p["description"]
    assert any("no sexual content" in r for r in p["rules"])
    assert ps.update({"outfit": {"footwear": "socks"}})["outfit"]["footwear"] == "socks"
    with pytest.raises(ValueError):
        ps.update({"outfit": {"footwear": "nothing"}})
    assert "nsfw" not in ps.update({"nsfw": True})
    assert ps.get()["voice"]["engine"] == DEFAULT_PERSONA["voice"]["engine"]   # deep-merge keeps defaults


def test_memory_extracts_facts_and_recalls(tmp_path):
    m = Memory(tmp_path)
    facts = m.observe("grim", "hey, my name is grim. I like phonk", "nice to meet you")
    assert facts == ["grim said: my name is grim"]
    m.observe("bob", "what games do you play?", "mostly horror")
    hits = m.recall("what is my name", user="grim")
    assert hits and "my name is grim" in hits[0]
    assert len(m.recent) == 4


# ---------------------------------------------------------------- chat ingestion
def test_parse_twitch_privmsg_with_tags():
    line = ("@badge-info=;color=#0000FF;display-name=Shady_Char;id=m1;mod=0;user-id=42 :shady_char!shady_char@shady_char.tmi.twitch.tv "
            "PRIVMSG #xqc :tentari say hi\r\n")
    assert parse_twitch_line(line) == {"platform": "twitch", "user": "Shady_Char", "text": "tentari say hi",
                                       "channel": "xqc", "user_id": "42", "msg_id": "m1", "login": "shady_char"}
    assert parse_twitch_line(":tmi.twitch.tv 001 justinfan1 :Welcome") is None


def test_chat_queue_filters_and_prefers_mentions():
    q = ChatQueue(blocklist=["badword"])
    assert not q.push({"text": "!command"}) and not q.push({"text": "this has badword"}) and not q.push({"text": " "})
    q.push({"user": "a", "text": "random spam"})
    q.push({"user": "b", "text": "tentari what's your favourite song?"})
    assert q.pick()["user"] == "b"
    assert q.pick()["user"] == "a" and q.pick() is None


def test_youtube_listener_reads_only():
    from conftest import FakeResp as _FR

    class FakeResp(_FR):
        def raise_for_status(self):
            assert self.status_code < 400

    class S:
        def __init__(self):
            self.calls = []

        def get(self, url, params=None, timeout=None):
            self.calls.append((url, dict(params or {})))
            if url.endswith("/videos"):
                return FakeResp(200, {"items": [{"liveStreamingDetails": {"activeLiveChatId": "CHAT1"}}]})
            n = sum(1 for u, _ in self.calls if u.endswith("/messages"))
            items = [{"snippet": {"displayMessage": f"msg{n}"}, "authorDetails": {"displayName": "viewer"}}]
            return FakeResp(200, {"items": items, "nextPageToken": f"p{n}", "pollingIntervalMillis": 0})

    s, got = S(), []
    yl = YouTubeListener("vid", "KEY", got.append, session=s)
    def wait(_t):
        if len(got) >= 2 or len(s.calls) > 6:
            yl._stop.set()
        return yl._stop.is_set()
    yl._stop.wait = wait
    yl.run()
    assert got[0] == {"platform": "youtube", "user": "viewer", "text": "msg2"}      # first page = backlog, skipped
    assert all(u.startswith("https://www.googleapis.com/youtube/v3/") for u, _ in s.calls)
    assert all(not hasattr(s, m) for m in ("post", "put", "delete"))


# ---------------------------------------------------------------- brain + API
class FakeTTS:
    def engines(self):
        return {"piper": True, "kokoro": False}

    def synth(self, text, cfg):
        return tone([600, 1100], 16000, 0.6), 16000


@pytest.fixture
def brain_ctx(tmp_path):
    from toxicai.context import AppContext
    from toxicai.vtuber.brain import VTuberBrain
    ctx = AppContext(tmp_path / "home")
    seen = {}

    def llm(messages, max_tokens):
        seen["messages"] = messages
        return "Hi **grim**! I love it here :) https://example.com"
    ctx._vtuber = VTuberBrain(ctx, llm=llm, tts=FakeTTS())
    return ctx, seen


def test_brain_handle_pipeline(brain_ctx):
    ctx, seen = brain_ctx
    b = ctx.vtuber()
    q = b.subscribe()
    ev = b.handle("my name is grim, how are you?", "grim", "twitch")
    assert seen["messages"][0]["role"] == "system" and "Lumi AI" in seen["messages"][0]["content"]
    assert seen["messages"][-1]["content"] == "[twitch] grim (your creator): my name is grim, how are you?"
    assert ev["text"] == "Hi grim! I love it here :)"                       # markdown + URL stripped for speech
    assert ev["expression"] == "happy" and ev["audio"].endswith(".wav") and ev["visemes"]["frames"]
    assert (b.audio_dir / f"{ev['id']}.wav").exists()
    assert q.get_nowait()["id"] == ev["id"]
    b.handle("what's my name?", "grim")
    assert "my name is grim" in seen["messages"][0]["content"]               # recalled long-term memory


def test_brain_falls_back_to_text_lipsync_without_tts(tmp_path):
    from toxicai.context import AppContext
    from toxicai.vtuber.brain import VTuberBrain

    class NoTTS(FakeTTS):
        def synth(self, text, cfg):
            raise RuntimeError("no engine")
    ctx = AppContext(tmp_path / "h")
    b = VTuberBrain(ctx, llm=lambda m, n: "hello there", tts=NoTTS())
    ev = b.speak("hello there")
    assert ev["audio"] is None and "no engine" in ev["tts_error"] and ev["visemes"]["frames"]


def test_vtuber_http_api(brain_ctx):
    from fastapi.testclient import TestClient
    from toxicai.server import create_app
    ctx, _ = brain_ctx
    c = TestClient(create_app(ctx))
    assert "vtuber" in c.get("/api/health").json()["modes"]
    page = c.get("/vtuber")
    assert page.status_code == 200 and "three-vrm" in page.text
    assert c.get("/ui/vtuber/vtuber.js").status_code == 200
    assert c.get("/api/vtuber/persona").json()["name"] == "Lumi AI"
    r = c.post("/api/vtuber/say", json={"text": "hey Tentari", "user": "grim"})
    assert r.status_code == 200 and r.json()["type"] == "say"
    wav = c.get(r.json()["audio"])
    assert wav.status_code == 200 and wav.content[:4] == b"RIFF"
    assert c.get("/api/vtuber/audio/..%2Fsecrets.wav").status_code == 404
    assert c.post("/api/vtuber/say", json={"text": ""}).status_code == 400
    assert c.post("/api/vtuber/outfit", json={"footwear": "barefoot"}).json() == {"footwear": "barefoot", "bottom": "skirt", "model": "Tentari.vrm"}
    assert c.post("/api/vtuber/outfit", json={"bottom": "shorts"}).json()["bottom"] == "shorts"
    assert c.post("/api/vtuber/outfit", json={"bottom": "nothing"}).status_code == 400
    assert c.post("/api/vtuber/outfit", json={}).status_code == 400
    assert c.post("/api/vtuber/outfit", json={"footwear": "none"}).status_code == 400
    assert c.post("/api/vtuber/chat/start", json={"platform": "twitch", "channel": "bad name!"}).status_code == 400
    assert c.post("/api/vtuber/chat/start", json={"platform": "youtube", "video_id": "x"}).status_code == 400
    st = c.get("/api/vtuber/status").json()
    assert st["persona"] == "Lumi AI" and st["tts"]["piper"] is True


# ---------------------------------------------------------------- the Tentari VRM asset
def _gltf(path):
    b = path.read_bytes()
    assert b[:4] == b"glTF"
    n = struct.unpack("<I", b[12:16])[0]
    return json.loads(b[20:20 + n])


@pytest.mark.skipif(not VRM.exists(), reason="Tentari.vrm not built")
def test_tentari_vrm_structure():
    g = _gltf(VRM)
    vrm = g["extensions"]["VRMC_vrm"]
    meta = vrm["meta"]
    assert meta["name"] == "Tentari"  # baked VRM file metadata; UI shows Lumi AI
    assert "pixiv" in meta["copyrightInformation"] and "VRM Public License" in meta["copyrightInformation"]
    assert meta["allowExcessivelySexualUsage"] is False
    presets = set(vrm["expressions"]["preset"])
    assert {"aa", "ih", "ou", "ee", "oh", "blink", "happy", "angry", "sad", "relaxed", "surprised"} <= presets
    names = {n.get("name") for n in g["nodes"]}
    assert {"Footwear_Boots", "Footwear_Socks", "Tentari_Choker", "Tentari_Piercings", "Body", "Face", "Hair",
            "Bottom_Skirt", "Tentari_Corset", "Tentari_ArmWarmers"} <= names
    acc = g["accessors"]
    top = max(acc[p["attributes"]["POSITION"]]["max"][1] for m in g["meshes"] for p in m["primitives"])
    body = next(m for m in g["meshes"] if m["name"] == "Body")
    body_top = max(acc[p["attributes"]["POSITION"]]["max"][1] for p in body["primitives"])
    assert 1.45 < body_top < 1.55          # short and petite (~1.50 m), adult proportions from the base model
    assert top < 1.62                      # buns included


def test_tts_pitch_and_blend(monkeypatch, tmp_path):
    import numpy as np
    from toxicai.vtuber import tts as T
    t = T.TTS(tmp_path)
    seen = {}

    def fake(text, cfg):
        seen.update(cfg)
        return np.zeros(2400, np.float32), 24000
    monkeypatch.setattr(t, "_kokoro_synth", fake)
    a, sr = t.synth("hi", {"engine": "kokoro", "pitch": 12, "speed": 1.0})
    assert sr == 48000 and abs(seen["speed"] - 0.5) < 1e-6

    class K:
        def get_voice_style(self, n):
            return np.full(3, 1.0 if n == "a" else 3.0)
    v = T.kokoro_voice(K(), "a:0.5+b:0.5")
    assert np.allclose(v, 2.0) and T.kokoro_voice(K(), "af_sky") == "af_sky"
    x = np.sin(np.arange(48000) / 10).astype(np.float32)
    assert abs(len(T._retime(x, 2.0)) - 24000) < 2000


@pytest.mark.skipif(not VRM.exists(), reason="Tentari.vrm not built")
def test_vrm_pro_pass_structure():
    import json
    import struct
    from pathlib import Path
    p = Path(__file__).resolve().parents[1] / "backend/toxicai/web/vtuber/models/Tentari.vrm"
    d = p.read_bytes()
    n = struct.unpack("<I", d[12:16])[0]
    j = json.loads(d[20:20 + n])
    names = {x.get("name") for x in j["nodes"]}
    assert {"Tentari_Fingernails", "Feet_Toenails"} <= names
    springs = j["extensions"]["VRMC_springBone"]["springs"]
    assert sum(1 for s in springs if s.get("name") == "Skirt") == 8
    assert any(s.get("name") == "Hair" for s in springs)
    mt = [m["extensions"]["VRMC_materials_mtoon"] for m in j["materials"] if "VRMC_materials_mtoon" in m.get("extensions", {})]
    assert any(m.get("rimLightingMixFactor", 0) > 0 and m.get("outlineWidthFactor", 0) > 0 for m in mt)


def test_round3_fun_expression():
    from toxicai.vtuber import sentiment
    assert sentiment.analyze("lmao gotcha, ez")["expression"] == "fun"


@pytest.mark.skipif(not VRM.exists(), reason="Tentari.vrm not built")
def test_round3_structure_and_fun():
    import json
    import struct
    from pathlib import Path
    p = Path(__file__).resolve().parents[1] / "backend/toxicai/web/vtuber/models/Tentari.vrm"
    d = p.read_bytes()
    j = json.loads(d[20:20 + struct.unpack("<I", d[12:16])[0]])
    names = {x.get("name") for x in j["nodes"]}
    assert {"Feet_Toes", "Tentari_HairCards", "Tentari_LaceCollarSleeves"} <= names
    springs = j["extensions"]["VRMC_springBone"]["springs"]
    assert sum(s.get("name") == "HairCard" for s in springs) == 22
    assert sum(s.get("name") == "ArmWarmerCuff" for s in springs) == 8
    assert "fun" in j["extensions"]["VRMC_vrm"]["expressions"].get("custom", {})


def test_persona_model_choice(tmp_path):
    import pytest
    from toxicai.vtuber.persona import MODELS, PersonaStore as Persona
    assert MODELS == ("Tentari.vrm", "Tentari_v2.vrm", "Tentari_v2_toon.vrm")
    p = Persona(tmp_path)
    assert p.update({"outfit": {"model": "Tentari_v2.vrm"}})["outfit"]["model"] == "Tentari_v2.vrm"
    with pytest.raises(ValueError):
        p.update({"outfit": {"model": "../evil.vrm"}})


@pytest.mark.skipif(not VRM2.exists(), reason="Tentari_v2.vrm not built")
def test_tentari_v2_vrm_structure():
    import json
    import struct
    from pathlib import Path
    p = Path(__file__).resolve().parents[1] / "backend/toxicai/web/vtuber/models/Tentari_v2.vrm"
    d = p.read_bytes()
    j = json.loads(d[20:20 + struct.unpack("<I", d[12:16])[0]])
    vrm = j["extensions"]["VRMC_vrm"]
    hb = vrm["humanoid"]["humanBones"]
    assert {"hips", "spine", "head", "leftUpperArm", "rightHand", "leftUpperLeg", "rightFoot"} <= set(hb)
    pre = vrm["expressions"]["preset"]
    assert {"aa", "ih", "ou", "ee", "oh", "blink", "happy", "angry", "sad", "relaxed", "surprised"} <= set(pre)
    assert {"fun", "feetHide", "feetTuck"} <= set(vrm["expressions"]["custom"])
    assert vrm["meta"]["allowExcessivelySexualUsage"] is False
    names = {n.get("name") for n in j["nodes"]}
    assert {"Footwear_Boots", "Footwear_Socks", "Body"} <= names


@pytest.mark.skipif(not VRM2.exists(), reason="Tentari_v2.vrm not built")
def test_tentari_v2_springs_and_toon():
    import json
    import struct
    from pathlib import Path
    root = Path(__file__).resolve().parents[1] / "backend/toxicai/web/vtuber/models"

    def load(name):
        d = (root / name).read_bytes()
        return json.loads(d[20:20 + struct.unpack("<I", d[12:16])[0]])
    j = load("Tentari_v2.vrm")
    sb = j["extensions"]["VRMC_springBone"]
    names = {s.get("name") for s in sb["springs"]}
    assert {"hair_L", "hair_R"} <= names and sum(n.startswith("skirt") for n in names) == 8
    assert sb["colliders"] and sb["colliderGroups"]
    t = load("Tentari_v2_toon.vrm")
    assert all("VRMC_materials_mtoon" in m.get("extensions", {}) for m in t["materials"])
    assert t["extensions"]["VRMC_vrm"]["meta"]["allowExcessivelySexualUsage"] is False
