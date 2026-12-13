"""Remember-login (Keychain) + re-login mid-review, auto-publish wiring, go-live (fakes only), moderation."""
import io
import json
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs

import pytest

from toxicai.cloudsync.secrets import MemoryKeyring, SecretStore
from toxicai.vtuber.golive import AudioMixer, GoLive, Moderator, ffmpeg_cmd
from test_sitemap_creator import CHROMIUM

LOGIN = """<html><head><title>Sign in</title></head><body><form id="login" action="/login" method="post">
<input name="username" type="text"><input name="password" type="password"><button type="submit">Log in</button></form>
</body></html>"""


class Site(BaseHTTPRequestHandler):
    tokens, log, n = set(), [], 0

    def log_message(self, *a):
        pass

    def _send(self, body, code=200, headers=None):
        self.send_response(code)
        self.send_header("Content-Type", "text/html")
        for k, v in (headers or {}).items():
            self.send_header(k, v)
        self.end_headers()
        self.wfile.write(body.encode())

    def do_GET(self):
        Site.log.append(self.path)
        ck = (self.headers.get("Cookie") or "").replace("sess=", "")
        if ck not in Site.tokens:
            return self._send("", 302, {"Location": "/login"}) if self.path != "/login" else self._send(LOGIN)
        if self.path == "/p2":
            Site.n += 1
            if Site.n == 2:                     # crawl opens /p2 once; the review visit gets signed out
                Site.tokens.discard(ck)
                return self._send("", 302, {"Location": "/login"})
        links = "<a href='/p1'>p1</a><a href='/p2'>p2</a><a href='/p3'>p3</a>"
        self._send(f"<title>{self.path}</title>{links}<p>{'words ' * 80}</p>")

    def do_POST(self):
        q = parse_qs(self.rfile.read(int(self.headers.get("Content-Length") or 0)).decode())
        if self.path == "/login" and q.get("password") == ["kc-pass"]:
            tok = f"t{len(Site.tokens) + time.time_ns()}"
            Site.tokens.add(tok)
            return self._send("", 302, {"Location": "/", "Set-Cookie": f"sess={tok}; Path=/"})
        self._send(LOGIN)


@pytest.fixture
def site():
    Site.tokens, Site.log, Site.n = set(), [], 0
    srv = ThreadingHTTPServer(("127.0.0.1", 0), Site)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    yield f"http://127.0.0.1:{srv.server_address[1]}"
    srv.shutdown()


@pytest.fixture
def b(tmp_path):
    from toxicai.context import AppContext
    from toxicai.vtuber.brain import VTuberBrain
    ctx = AppContext(tmp_path / "home")
    ctx._vtuber = VTuberBrain(ctx, llm=lambda m, n: "not json", tts=None)
    return ctx._vtuber


def _kc(b):
    kr = MemoryKeyring()
    sr = b.site_reviewer()
    sr._secrets = SecretStore(kr)
    return sr, kr


def test_remember_forget_keychain_only(b):
    sr, kr = _kc(b)
    sr.remember_login("https://www.Acme.com/x", "grim", "kc-pass")
    assert sr.saved_login("https://acme.com/") == ("grim", "kc-pass")
    assert sr.remembered() == ["acme.com"]
    idx = sr._logins_index().read_text()
    assert "kc-pass" not in idx and "grim" not in idx                     # JSON holds host names only
    assert sr.forget_login("acme.com") == [] and not kr.store and sr.saved_login("https://acme.com") is None


@pytest.mark.skipif(not CHROMIUM, reason="needs playwright chromium")
def test_relogin_mid_review_resumes_same_page(b, site):
    sr, kr = _kc(b)
    sr.remember_login(site, "grim", "kc-pass")
    sid = sr.run(sr.start, site + "/")["id"]
    sr.sessions[sid]["remember"] = True
    sr.run(sr.login, sid, *sr.saved_login(site))
    sr.run(sr.crawl, sid)
    sr.select(sid, [site + "/p1", site + "/p2", site + "/p3"])
    res = sr.run(sr.review, sid)
    assert res["relogins"] == 1
    ok = [r["url"].replace(site, "") for r in res["reviews"] if not r.get("error")]
    assert ok == ["/p1", "/p2", "/p3"]                                     # /p2 resumed after re-login
    for f in sr.root.rglob("*.json"):
        assert "kc-pass" not in f.read_text()
    assert "kc-pass" not in json.dumps(sr.public(sid), default=str)
    sr.run(sr.close)


@pytest.mark.skipif(not CHROMIUM, reason="needs playwright chromium")
def test_no_remember_means_no_relogin(b, site):
    sr, kr = _kc(b)
    sid = sr.run(sr.start, site + "/")["id"]
    sr.run(sr.login, sid, "grim", "kc-pass")
    sr.run(sr.crawl, sid)
    sr.select(sid, [site + "/p2"])
    res = sr.run(sr.review, sid)
    assert "Remember login" in res["reviews"][0]["error"] and not kr.store
    sr.run(sr.close)


# ---------------- auto publish
def test_auto_publish_youtube_and_platforms(b, monkeypatch):
    from toxicai.vtuber import reviews_api

    class Ctx:
        vtuber = staticmethod(lambda: b)
    calls = []

    class YT:
        def status(self):
            return {"connected": True}

        def upload(self, path, meta):
            calls.append(("yt", Path(path).name, meta["status"]["privacyStatus"] if "status" in meta else meta.get("privacy")))
            return {"id": "vid123", "url": "https://youtu.be/vid123"}

    class Fut:
        def __init__(self, v):
            self.v = v

        def result(self, *_):
            return self.v

    class Soc:
        def in_browser_thread(self, fn, *a):
            return Fut(fn(*a))

        def post(self, p, text, video=None):
            calls.append((p, "youtu.be/vid123" in text))
            return {"id": p + "1"}
    b._yt, b._social = YT(), Soc()
    r = reviews_api.router(Ctx())
    s = {"id": "a" * 10, "url": "https://acme.com", "video": "/x/full.mp4", "shorts": ["/x/s1.mp4"],
         "overall": {"title": "t", "score": 7, "verdict": "v", "highlights": []}, "reviews": []}
    st = {"auto_upload": True, "privacy": "private", "shorts": True, "creators": [], "share_platforms": ["x", "tiktok"]}
    r.auto_publish(s, st)
    assert [c[0] for c in calls] == ["yt", "yt", "x", "tiktok"]
    assert s["auto_publish"]["youtube"]["video"]["id"] == "vid123" and len(s["auto_publish"]["youtube"]["shorts"]) == 1
    assert all(c[1] for c in calls if c[0] in ("x", "tiktok"))             # posts link the YouTube video


# ---------------- moderation
def test_moderator_floor_custom_spam_strictness():
    m = Moderator({"blocked_words": ["mid"], "blocked_topics": [], "allowed_words": [], "allowed_topics": []}, "medium")
    assert m.decide("a", "i will kill you")["action"] == "ban"
    assert m.decide("a", "all immigrants are bad")["action"] == "ban"
    d = m.decide("b", "call her at 555-123-4567")
    assert d["action"] == "timeout" and d["seconds"] == 3600
    assert m.decide("c", "this site is mid")["action"] == "timeout"
    m.decide("c", "mid"); assert m.decide("c", "so mid")["action"] == "ban"    # 3 strikes on medium
    for _ in range(2):
        m.decide("d", "follow me")
    assert m.decide("d", "follow me")["reason"] == "spam: repeated message"
    assert m.decide("e", "BUY FOLLOWERS NOW")["action"] != "none"
    assert m.decide("f", "love the review lumi")["action"] == "none"
    off = Moderator(None, "off")
    assert off.decide("x", "THIS IS ALL CAPS SHOUTING FOR NO REASON AT ALL")["action"] == "none"
    assert off.decide("x", "kys")["action"] == "ban"                            # floor never turns off
    with pytest.raises(ValueError):
        Moderator(None, "extreme")


def test_audio_mixer_and_ffmpeg_cmd(tmp_path):
    import wave, numpy as np
    w = tmp_path / "a.wav"
    with wave.open(str(w), "wb") as f:
        f.setnchannels(1); f.setsampwidth(2); f.setframerate(22050)
        f.writeframes((np.ones(2205) * 1000).astype("int16").tobytes())
    mx = AudioMixer()
    assert mx.chunk(10) == b"\x00" * 20
    mx.add_wav(w)
    c = mx.chunk(4410)                                                      # 0.1 s at 44.1k = all of it
    assert len(c) == 8820 and abs(int.from_bytes(c[:2], "little", signed=True) - 1000) < 5
    cmd = ffmpeg_cmd("ffmpeg", ["rtmp://a/app/k1", "rtmp://b/live2/k2"], audio_fd=7)
    assert "tee" in cmd and "pipe:0" in cmd and "pipe:7" in cmd and any("k1" in x and "k2" in x for x in cmd)
    assert cmd[cmd.index("-g") + 1] == "60" and "image2pipe" in cmd and "aac" in cmd     # 2 s keyframes at 30 fps


# ---------------- go-live with fakes (never touches real accounts)
class Resp:
    def __init__(self, js=None, code=200):
        self._j, self.status_code, self.text = js or {}, code, json.dumps(js or {})

    def json(self):
        return self._j


class FakeHTTP:
    def __init__(self):
        self.calls = []

    def _r(self, m, url, **kw):
        self.calls.append((m, url.split("/v3/")[-1].split("/helix/")[-1], kw.get("params"), kw.get("json")))
        if url.endswith("/liveBroadcasts") and m == "POST":
            return Resp({"id": "bc1", "snippet": {"liveChatId": "chat1"}})
        if url.endswith("/liveStreams"):
            return Resp({"id": "st1", "cdn": {"ingestionInfo": {"ingestionAddress": "rtmp://a.rtmp.youtube.com/live2",
                                                                "streamName": "yt-key"}}})
        if url.endswith("/games"):
            return Resp({"data": [{"id": "1469308723"}]})
        if url.endswith("/liveChat/messages") and m == "GET":
            return Resp({"items": [], "pollingIntervalMillis": 60000})
        return Resp({}, 204)

    get = lambda self, u, **k: self._r("GET", u, **k)          # noqa: E731
    post = lambda self, u, **k: self._r("POST", u, **k)        # noqa: E731
    patch = lambda self, u, **k: self._r("PATCH", u, **k)      # noqa: E731
    delete = lambda self, u, **k: self._r("DELETE", u, **k)    # noqa: E731


class FakeProc:
    def __init__(self, cmd, **kw):
        self.cmd, self.stdin, self.stderr, self.dead = cmd, io.BytesIO(), io.BytesIO(), False
        self.stdin.close = lambda: None

    def poll(self):
        return 0 if self.dead else None

    def terminate(self):
        self.dead = True
    kill = terminate

    def wait(self, timeout=None):
        return 0


def test_golive_twitch_youtube_chat_moderation(b, tmp_path):
    procs = []
    http = FakeHTTP()

    class Soc:
        def _twh(self):
            return {"Authorization": "Bearer fake"}

        def _acct(self, p):
            return {"id": "42", "name": "lumiai"}

        def rtmp_target(self):
            return "rtmp://live.twitch.tv/app/live_fake"

        def twitch_chat_send(self, t):
            http.calls.append(("CHAT", t, None, None))

    class YT:
        def _h(self, **extra):
            return {"Authorization": "Bearer fake", **extra}
    b._social, b._yt = Soc(), YT()
    b._generate = lambda m, n: ('{"title": "LIVE: grim\'s beat store review", "category": "Music", '
                                '"tags": ["LumiAI", "beat store"], "description": "honest"}', "fake")
    started = []
    b._start = None
    gl = GoLive(b, tmp_path, http=http, popen=lambda cmd, **kw: procs.append(FakeProc(cmd)) or procs[-1],
                ffmpeg="ffmpeg")
    gl._start_twitch_chat = lambda ch: started.append(ch)
    gl.save_settings({"twitch": True, "youtube": True, "strictness": "high", "privacy": "private"})
    st = gl.start("grimvirus.com")
    assert st["live"] and st["meta"]["title"].startswith("LIVE") and st["meta"]["tags"] == ["LumiAI", "beatstore"]
    assert started == ["lumiai"] and st["youtube"]["chat_id"] == "chat1"
    cmd = " ".join(" ".join(p.cmd) for p in procs)
    assert "mpegts" in " ".join(procs[0].cmd) and len(procs) == 3     # one encoder + one relay per platform
    assert "live_fake" in cmd and "rtmp://a.rtmp.youtube.com/live2/yt-key" in cmd
    patch = next(c for c in http.calls if c[0] == "PATCH")
    assert patch[3]["game_id"] == "1469308723" and patch[3]["title"].startswith("LIVE")
    bc = next(c for c in http.calls if c[1] == "liveBroadcasts" and c[0] == "POST")
    assert bc[3]["status"]["privacyStatus"] == "private"
    # chat: bad -> ban via Helix; youtube doxxing -> liveChat ban (temporary); good -> queued for a reply
    assert gl.on_chat("twitch", {"user": "troll", "user_id": "9", "text": "i will kill you"})["action"] == "ban"
    ban = next(c for c in http.calls if c[1] == "moderation/bans")
    assert ban[3]["data"]["user_id"] == "9" and "duration" not in ban[3]["data"]
    gl.on_chat("youtube", {"user": "x", "user_id": "UCx", "text": "his address is 12 Oak Street"})
    yb = next(c for c in http.calls if c[1] == "liveChat/bans")
    assert yb[3]["snippet"]["type"] == "temporary" and yb[3]["snippet"]["banDurationSeconds"] == 3600
    b._ensure_picker = lambda: None
    assert gl.on_chat("twitch", {"user": "fan", "text": "love this lumi"})["action"] == "none"
    assert b.chat.items
    log = gl.moderation_log()
    assert len(log) == 2 and "12 Oak Street" not in json.dumps(log)        # personal info redacted in the log
    gl.reply("twitch", "hi chat")
    assert ("CHAT", "hi chat", None, None) in http.calls
    # emergency stop: ffmpeg killed, YouTube broadcast completed, nothing still running
    out = gl.stop(emergency=True)
    assert not out["live"] and out["emergency"] and all(p.dead for p in procs)
    import time as _t
    for _ in range(60):                     # YouTube end now runs in the background (stop() returns within 5 s)
        if any(c[1] == "liveBroadcasts/transition" and c[2]["broadcastStatus"] == "complete" for c in http.calls):
            break
        _t.sleep(0.05)
    assert any(c[1] == "liveBroadcasts/transition" and c[2]["broadcastStatus"] == "complete" for c in http.calls)


def test_golive_api_settings_validation(b, tmp_path):
    gl = GoLive(b, tmp_path, http=FakeHTTP(), popen=lambda *a, **k: None)
    assert gl.settings()["enabled"] is False                                 # off by default
    with pytest.raises(ValueError):
        gl.save_settings({"strictness": "nuke"})
    with pytest.raises(ValueError):
        gl.start("x", [])  if not gl.save_settings({"twitch": False, "youtube": False}) else gl.start("x")


def test_golive_no_double_start_and_add_remove_platform(b, tmp_path):
    procs = []

    class Soc:
        def _twh(self): return {"Authorization": "Bearer fake"}
        def _acct(self, p): return {"id": "42", "name": "lumiai"}
        def rtmp_target(self): return "rtmp://live.twitch.tv/app/live_fake"

    class YT:
        def _h(self, **extra): return {"Authorization": "Bearer fake", **extra}
    b._social, b._yt = Soc(), YT()
    b._generate = lambda m, n: ('{"title": "LIVE", "category": "Music", "tags": [], "description": "d"}', "fake")
    gl = GoLive(b, tmp_path, http=FakeHTTP(), popen=lambda cmd, **kw: procs.append(FakeProc(cmd)) or procs[-1],
                ffmpeg="ffmpeg")
    gl._start_twitch_chat = lambda ch: None
    gl.save_settings({"twitch": True, "youtube": False})
    st = gl.start("x.com")
    assert st["platforms"] == ["twitch"] and len(procs) == 2
    with pytest.raises(RuntimeError, match="already live"):
        gl.start("x.com")
    st = gl.add_platform("youtube")                             # mid-stream: a second RTMP output, own process
    assert st["platforms"] == ["twitch", "youtube"] and st["outputs"]["youtube"]["status"] == "live"
    assert "yt-key" in " ".join(procs[-1].cmd) and len(procs) == 3
    st = gl.remove_platform("twitch")
    assert st["platforms"] == ["youtube"] and procs[1].dead and not procs[2].dead
    with pytest.raises(ValueError, match="last platform"):
        gl.remove_platform("youtube")
    gl.stop(emergency=True)


def test_stop_bounded_with_hung_ffmpeg_and_slow_apis(b, tmp_path):
    """stop() returns < 5 s even if ffmpeg ignores terminate/wait and the YouTube API hangs; children get killed."""
    class Hung(FakeProc):
        def terminate(self):
            pass                                     # ignores SIGTERM

        def kill(self):
            self.dead = True

        def wait(self, timeout=None):
            if not self.dead:
                time.sleep(timeout or 30)
                raise __import__("subprocess").TimeoutExpired("ffmpeg", timeout)
            return 0

    class SlowHTTP(FakeHTTP):
        def _r(self, m, url, **kw):
            if "transition" in url:
                time.sleep(20)
            return super()._r(m, url, **kw)
    procs = []

    class Soc:
        _twh = lambda self: {"Authorization": "Bearer fake"}           # noqa: E731
        _acct = lambda self, p: {"id": "42", "name": "lumiai"}         # noqa: E731
        rtmp_target = lambda self: "rtmp://live.twitch.tv/app/live_fake"  # noqa: E731

    class YT:
        def _h(self, **extra):
            return {"Authorization": "Bearer fake", **extra}
    b._social, b._yt = Soc(), YT()
    b._generate = lambda m, n: ('{"title": "LIVE: t", "category": "Music", "tags": [], "description": "d"}', "f")
    gl = GoLive(b, tmp_path, http=SlowHTTP(), popen=lambda cmd, **kw: procs.append(Hung(cmd)) or procs[-1],
                ffmpeg="ffmpeg")
    gl._start_twitch_chat = lambda ch: None
    gl.save_settings({"twitch": True, "youtube": True})
    assert gl.start("example.com")["live"]
    t0 = time.monotonic()
    out = gl.stop()
    took = time.monotonic() - t0
    assert not out["live"] and took < 5.0, took
    assert all(p.dead for p in procs)
