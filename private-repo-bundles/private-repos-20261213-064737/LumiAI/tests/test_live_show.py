"""Live show: human speech helpers, the real 30 fps compositor + ffmpeg pipeline (to a local FLV, not a platform),
YouTube lifecycle against a fake API, the liveStreamingNotEnabled preflight, and the one-click autopilot flow
(goes live -> intro -> login -> explore -> review -> verdict -> outro -> ends stream) on a local test site."""
import json
import shutil
import subprocess
import time
import wave

import numpy as np
import pytest

from toxicai.vtuber.golive import GoLive, LiveError
from toxicai.vtuber.live_show import humanize, split_sentences
from test_live_relogin import Resp, Site, b, site  # noqa: F401  (fixtures)
from test_sitemap_creator import CHROMIUM

FF = shutil.which("ffmpeg")


def test_split_and_humanize():
    txt = "Okay so. This is honestly wild! Is it good though? Yes... I think it might be."
    parts = split_sentences(txt)
    assert len(parts) == 3 and " ".join(parts) == txt and parts[0] == "Okay so. This is honestly wild!"
    h = humanize("Clicked 'Pricing' and it opened a modal.")
    assert not h.lower().startswith("clicked") and "Pricing" in h
    assert not humanize("This page contains a hero banner.").lower().startswith("this page contains")
    assert "http" not in humanize("go to https://x.com now") and "*" not in humanize("**wow** ok")
    ops = []
    humanize("Okay so, first.", ops)
    assert humanize("Okay so, second.", ops) == "Second."                 # no repeated openers


class FakeYT:
    """liveStreams goes inactive -> active; broadcast stays 'ready' until we transition it (auto-start off)."""

    def __init__(self, enabled=True):
        self.enabled, self.calls, self.polls, self.lc = enabled, [], 0, "ready"

    def _r(self, m, url, **kw):
        path = url.split("/v3/")[-1]
        self.calls.append((m, path, kw.get("params"), kw.get("json")))
        if not self.enabled and "live" in path:
            return Resp({"error": {"code": 403, "errors": [{"reason": "liveStreamingNotEnabled"}],
                                   "message": "The user is not enabled for live streaming."}}, 403)
        if path == "liveStreams" and m == "POST":
            return Resp({"id": "st1", "cdn": {"ingestionInfo": {"ingestionAddress": "rtmp://a.rtmp.youtube.com/live2",
                                                                "streamName": "k"}}})
        if path == "liveBroadcasts" and m == "POST":
            return Resp({"id": "bc1", "snippet": {"liveChatId": "chat1"}})
        if path == "liveBroadcasts/bind":
            return Resp({"id": "bc1", "contentDetails": {"boundStreamId": "st1"}})
        if path == "liveStreams" and m == "GET":
            self.polls += 1
            return Resp({"items": [{"status": {"streamStatus": "active" if self.polls > 1 else "inactive",
                                               "healthStatus": {"status": "good"}}}]})
        if path == "liveBroadcasts" and m == "GET":
            return Resp({"items": [{"status": {"lifeCycleStatus": self.lc}}]} if kw["params"].get("id") else {"items": []})
        if path == "liveBroadcasts/transition":
            self.lc = kw["params"]["broadcastStatus"]
            return Resp({"status": {"lifeCycleStatus": self.lc}})
        if path == "liveChat/messages" and m == "GET":
            return Resp({"items": [], "pollingIntervalMillis": 60000})
        return Resp({}, 204)

    get = lambda self, u, **k: self._r("GET", u, **k)          # noqa: E731
    post = lambda self, u, **k: self._r("POST", u, **k)        # noqa: E731
    patch = lambda self, u, **k: self._r("PATCH", u, **k)      # noqa: E731
    delete = lambda self, u, **k: self._r("DELETE", u, **k)    # noqa: E731


class YTAuth:
    def _h(self, **extra):
        return {"Authorization": "Bearer fake", **extra}


def _wav(path, secs=1.0, sr=22050):
    t = np.arange(int(secs * sr)) / sr
    with wave.open(str(path), "wb") as f:
        f.setnchannels(1); f.setsampwidth(2); f.setframerate(sr)
        f.writeframes((np.sin(2 * np.pi * 220 * t) * 9000).astype("int16").tobytes())


def _probe(p):
    r = subprocess.run(["ffprobe", "-v", "error", "-show_streams", "-show_format", "-of", "json", str(p)],
                       capture_output=True, text=True)
    return json.loads(r.stdout)


def _media_duration(p):
    """Live FLV is written with no_duration_filesize, so format.duration is absent. Packet times are the length."""
    r = subprocess.run(["ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "packet=pts_time",
                        "-of", "csv=p=0", str(p)], capture_output=True, text=True)
    times = []
    for line in r.stdout.splitlines():
        try:
            times.append(float(line.strip()))
        except ValueError:
            continue
    if len(times) >= 2:
        return times[-1] - times[0]
    return float((_probe(p).get("format") or {}).get("duration") or 0)


def _golive_to_file(b, tmp_path, http):
    out = tmp_path / "stream.flv"
    b._yt = YTAuth()
    gl = GoLive(b, tmp_path, http=http, ffmpeg=FF, poll_s=0.2)
    gl._yt_setup_real = gl._yt_setup

    def setup(yt, meta, privacy):                                  # real API sequence, but ingest -> local file
        _url, info = gl._yt_setup_real(yt, meta, privacy)
        return str(out), info
    gl._yt_setup = setup
    gl.save_settings({"twitch": False, "youtube": True, "privacy": "private"})
    b._golive = gl
    return gl, out


@pytest.mark.skipif(not FF, reason="needs ffmpeg")
def test_real_30fps_pipeline_and_youtube_lifecycle(b, tmp_path):
    http = FakeYT()
    gl, out = _golive_to_file(b, tmp_path, http)
    st = gl.start("example.com")
    assert st["live"] and st["youtube"]["broadcast_id"] == "bc1"
    w = tmp_path / "a.wav"
    _wav(w, 1.5)
    gl.mixer.add_wav(w, {"id": "x", "text": "hi chat, it's Lumi AI", "expression": "happy"})
    gl.on_chat("youtube", {"user": "moth", "user_id": "UC1", "text": "hiii lumi"})
    from PIL import Image
    import io
    buf = io.BytesIO()
    Image.new("RGB", (1280, 720), (240, 240, 250)).save(buf, "JPEG")
    gl.push_browser_frame(buf.getvalue())
    for _ in range(50):
        if (gl.state["youtube"] or {}).get("lifecycle") == "live":
            break
        time.sleep(0.2)
    time.sleep(3.0)
    assert gl.state["youtube"]["lifecycle"] == "live" and gl.state["youtube"]["stream_status"] == "active"
    assert ("POST", "liveBroadcasts/transition", {"broadcastStatus": "live", "id": "bc1", "part": "status"}, None) \
        in [(c[0], c[1], c[2], c[3]) for c in http.calls]
    res = gl.stop()
    import time as _t
    for _ in range(100):                    # YouTube end runs in the background now (stop() returns within 5 s)
        if (res.get("youtube") or {}).get("lifecycle") == "complete":
            break
        _t.sleep(0.05)
    assert not res["live"] and res["youtube"]["lifecycle"] == "complete" and res["frames"] > 60
    pr = _probe(out)
    v = next(s for s in pr["streams"] if s["codec_type"] == "video")
    a = next(s for s in pr["streams"] if s["codec_type"] == "audio")
    assert (v["width"], v["height"]) == (1280, 720) and v["codec_name"] == "h264" and v["r_frame_rate"] == "30/1"
    assert a["codec_name"] == "aac" and _media_duration(out) > 3
    assert gl.viewers["moth"]["count"] == 1


def test_live_not_enabled_is_reported_plainly(b, tmp_path):
    b._yt = YTAuth()
    gl = GoLive(b, tmp_path, http=FakeYT(enabled=False), ffmpeg="ffmpeg")
    gl.save_settings({"twitch": False, "youtube": True})
    with pytest.raises(LiveError) as e:
        gl.start("x.com")
    assert "liveStreamingNotEnabled" in str(e.value) and "youtube.com/verify" in str(e.value)
    assert "liveStreamingNotEnabled" in gl.status()["error"] and not gl.status()["live"]


def _fake_llm(msgs, n):
    p = msgs[-1]["content"]
    if "stream listing" in p:
        return '{"title": "LIVE: Lumi AI vs a tiny test site", "category": "Just Chatting", "tags": ["LumiAI"], "description": "x"}'
    if "about to review" in p:
        return json.dumps({"lines": [{"say": "Hiii chat, it's Lumi AI. Today we review a tiny site.", "expression": "happy"}]})
    if "page " in p and "of" in p and "segments" in p:
        return json.dumps({"segments": [{"say": "Ooh okay, first impression... it's very beige.", "expression": "surprised", "scroll": 0},
                                        {"say": "Clicked 'Menu' and nothing happened. Rude.", "expression": "angry", "scroll": 0.5},
                                        {"say": "Six out of ten, I guess.", "expression": "relaxed", "scroll": 1}],
                           "score": 6, "verdict": "beige but fine", "memorable": "the beige"})
    if "whole-site verdict" in p:
        return json.dumps({"segments": [{"say": "Whole site? Remember the beige? Six out of ten.", "expression": "fun"}],
                           "score": 6, "verdict": "fine", "title": "I reviewed a beige site"})
    if "finished reviewing" in p:
        return json.dumps({"lines": [{"say": "That's it, thank you for watching. Sleep tight.", "expression": "happy"}]})
    return json.dumps({"lines": [{"say": "hi chat!", "expression": "happy"}]})


@pytest.mark.skipif(not (CHROMIUM and FF), reason="needs playwright chromium + ffmpeg")
def test_one_click_live_autopilot(b, site, tmp_path):  # noqa: F811
    http = FakeYT()
    gl, out = _golive_to_file(b, tmp_path, http)
    b._llm = _fake_llm
    said, q = [], b.subscribe()
    import threading
    stop = threading.Event()

    def collect():
        while not stop.is_set():
            try:
                ev = q.get(timeout=0.2)
            except Exception:
                continue
            if ev.get("type") == "say":
                said.append(ev["text"])
    threading.Thread(target=collect, daemon=True).start()
    gl.start("127.0.0.1")
    sr = b.site_reviewer()
    sid = sr.run(sr.start, site + "/")["id"]
    res = sr.run(sr.autopilot, sid, "lumi", "kc-pass", site + "/login", live=gl, max_pages=10,
                 end_live=gl.stop)
    time.sleep(0.5)
    stop.set()
    s = sr.sessions[sid]
    assert s["logged_in"] and s["autopilot"] and s["went_live"] and len(s["selected"]) >= 3
    assert any("Lumi AI" in t for t in said[:3])                                  # intro first
    assert not any(t.lower().startswith("clicked") for t in said)                 # humanized
    assert any("thank you" in t.lower() for t in said[-4:])                       # outro last
    assert s["overall"]["score"] == 6 and res.get("video")
    assert not gl.state["live"] and gl.state["youtube"]["lifecycle"] == "complete"
    assert gl.comp._browser is not None                                          # screencast frames reached the stream
    assert float(_probe(out)["format"]["duration"]) > 2
