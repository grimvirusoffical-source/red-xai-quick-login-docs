"""LumiAI Reviews: site reviewer (real Playwright against a local fixture site), YouTube OAuth/upload (mocked Google),
looks library + Tripo (mocked Tripo), voices, Mac requirements pin + llama source fallback."""
import json
import shutil
import subprocess
import threading
import time
import urllib.request
import wave
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs

import pytest

from toxicai.cloudsync.secrets import MemoryKeyring, SecretStore

ROOT = Path(__file__).resolve().parents[1]


def _chromium_ok():
    try:
        from playwright.sync_api import sync_playwright
        with sync_playwright() as p:
            p.chromium.launch(headless=True).close()
        return True
    except Exception:
        return False


CHROMIUM = _chromium_ok()

# ---------------- fixture site ----------------
LOGIN = """<html><head><title>Acme - Sign in</title></head><body>
<h1>Welcome</h1>
<form id="signup" action="/signup" method="post"><input name="email" type="email"><input name="password" type="password">
<button type="submit">Create account</button></form>
<button id="quick">Quick sign in</button>
<a href="#" id="manual" onclick="document.getElementById('login').style.display='block';return false">Log in manually</a>
<form id="login" action="/login" method="post" style="display:none"><input name="username" type="text">
<input name="password" type="password"><button type="submit">Log in</button></form></body></html>"""
NAV = '<nav><a href="/">Home</a> <a href="/docs">Docs</a> <a href="/about?utm_source=x">About</a> <a href="/logout">Sign out</a> <a href="/account/delete">Delete account</a> <a href="/checkout">Checkout</a></nav>'
PAGES = {
    "/": "<title>Acme Dashboard</title>" + NAV + "<p>" + "Dashboard words " * 60 + "</p>"
         "<button aria-expanded='false' onclick=\"this.nextElementSibling.hidden=false;this.setAttribute('aria-expanded','true')\">Show details</button><div hidden>More</div>"
         "<button onclick=\"fetch('/hit/delete',{method:'POST'})\">Delete account</button>"
         "<form action='/settings' method='post'><input name='x'><button>Save changes</button></form>",
    "/docs": "<title>Docs</title>" + NAV + '<a href="/docs/start">Getting started</a><div style="height:3000px">long</div>',
    "/docs/start": "<title>Getting started</title>" + NAV + "<details><summary>FAQ</summary>answer</details>",
    "/about": "<title>About Acme</title>" + NAV + "<p>About us</p>",
}


class Site(BaseHTTPRequestHandler):
    log = []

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
        Site.log.append(("GET", self.path))
        path = self.path.split("?")[0]
        if "sess=ok" not in (self.headers.get("Cookie") or ""):
            return self._send(LOGIN)
        if path in PAGES:
            return self._send(PAGES[path])
        self._send("<title>gone</title>", 404)

    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(n).decode()
        Site.log.append(("POST", self.path, body))
        if self.path == "/login":
            q = parse_qs(body)
            if q.get("username") == ["grim"] and q.get("password") == ["hunter2-secret"]:
                return self._send("", 302, {"Location": "/", "Set-Cookie": "sess=ok; Path=/"})
            return self._send(LOGIN)
        self._send("no", 400)


@pytest.fixture
def site():
    Site.log = []
    srv = ThreadingHTTPServer(("127.0.0.1", 0), Site)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    yield f"http://127.0.0.1:{srv.server_address[1]}"
    srv.shutdown()


class FakeTTS:
    def engines(self):
        return {"piper": True}

    def synth(self, text, cfg):
        import numpy as np
        t = np.arange(int(16000 * 0.6)) / 16000
        return (0.3 * np.sin(2 * np.pi * 300 * t)).astype("float32"), 16000


@pytest.fixture
def b(tmp_path):
    from toxicai.context import AppContext
    from toxicai.vtuber.brain import VTuberBrain
    ctx = AppContext(tmp_path / "home")
    ctx._vtuber = VTuberBrain(ctx, llm=lambda m, n: "not json", tts=FakeTTS())
    return ctx._vtuber


def test_url_helpers():
    from toxicai.vtuber.site_review import normalize_url, crawlable, build_tree, UNSAFE_TEXT
    assert normalize_url("HTTPS://A.com/x/?utm_source=1&b=2#frag") == "https://a.com/x?b=2"
    root = "https://a.com"
    assert crawlable("https://www.a.com/docs", root)
    for bad in ("https://a.com/logout", "https://a.com/account/delete", "https://b.com/", "https://a.com/f.pdf",
                "https://a.com/checkout"):
        assert not crawlable(bad, root)
    t = build_tree([{"url": "/", "parent": None}, {"url": "/d", "parent": "/"}, {"url": "/d/s", "parent": "/d"}])
    assert t[0]["children"][0]["children"][0]["url"] == "/d/s"
    for s in ("Delete account", "Sign out", "Buy now", "Submit", "Place order", "Pay $5", "Save changes"):
        assert UNSAFE_TEXT.search(s), s
    assert not UNSAFE_TEXT.search("Show details")


@pytest.mark.skipif(not CHROMIUM or not shutil.which("ffmpeg"), reason="needs playwright chromium + ffmpeg")
def test_site_review_end_to_end(b, site):
    sr = b.site_reviewer()
    s = sr.run(sr.start, site + "/")
    sid = s["id"]
    sr.run(sr.login, sid, "grim", "hunter2-secret")
    posts = [x for x in Site.log if x[0] == "POST"]
    assert [p[1] for p in posts] == ["/login"]                  # manual login form, not signup / quick sign-in
    out = sr.run(sr.crawl, sid)
    urls = {p["url"].replace(site, "") for p in out["pages"]}
    assert {"/", "/docs", "/docs/start", "/about"} <= urls
    assert not any(u.startswith(("/logout", "/account/delete", "/checkout")) for u in urls)
    start = next(p for p in out["pages"] if p["url"].endswith("/docs/start"))
    assert start["parent"].endswith("/docs")                     # subpage tree
    sr.select(sid, "all")
    res = sr.run(sr.review, sid)
    assert res["status"] == "done", res.get("render_error")
    tested = {t["control"] for r in res["reviews"] for t in r.get("tested", [])}
    assert "Show details" in tested and "Delete account" not in tested and "Save changes" not in tested
    gets = [x[1] for x in Site.log if x[0] == "GET"]
    assert not any(g.startswith(("/logout", "/account/delete", "/checkout")) for g in gets)
    assert [p[1] for p in Site.log if p[0] == "POST"] == ["/login"]   # nothing else was ever submitted
    assert Path(res["video"]).stat().st_size > 10000 and len(res["shorts"]) >= 1
    probe = subprocess.run(["ffprobe", "-v", "error", "-show_entries", "stream=width,height", "-of", "csv=p=0",
                            res["shorts"][0]], capture_output=True, text=True).stdout
    assert "1080,1920" in probe
    assert res["overall"]["score"] >= 0
    # the password never lands anywhere
    for f in sr.root.rglob("*.json"):
        assert "hunter2-secret" not in f.read_text()
    assert "hunter2-secret" not in json.dumps(sr.public(sid), default=str)
    sr.run(sr.close)


@pytest.mark.skipif(not CHROMIUM, reason="needs playwright chromium")
def test_login_wrong_password_errors(b, site):
    sr = b.site_reviewer()
    sid = sr.run(sr.start, site + "/")["id"]
    with pytest.raises(RuntimeError, match="sign-in"):
        sr.run(sr.login, sid, "grim", "wrong")
    sr.run(sr.close)


def test_highlights_pick_reactions():
    from toxicai.vtuber.site_review import SiteReviewer
    lines = [{"page": "A", "expression": "relaxed"}, {"page": "A", "expression": "surprised"},
             {"page": "B", "expression": "neutral"}, {"page": "V", "expression": "happy", "score": 7}]
    clips = SiteReviewer.pick_highlights(lines, 2)
    assert clips[0][0]["page"] == "V" and clips[1][0]["expression"] == "surprised"


# ---------------- YouTube ----------------
class R:
    def __init__(self, code=200, js=None, headers=None, text=""):
        self.status_code, self._js, self.headers, self.text = code, js or {}, headers or {}, text

    def json(self):
        return self._js


class FakeGoogle:
    def __init__(self):
        self.calls, self.uploaded = [], 0

    def post(self, url, **kw):
        self.calls.append(("POST", url, kw))
        if "token" in url and "revoke" not in url:
            d = kw["data"]
            if d["grant_type"] == "authorization_code":
                assert d["code_verifier"] and d["code"] == "abc"
                return R(js={"access_token": "at1", "refresh_token": "rt1", "expires_in": 3600})
            return R(js={"access_token": "at2", "expires_in": 3600})
        if "upload/youtube/v3/videos" in url:
            assert kw["json"]["snippet"]["title"]
            return R(headers={"Location": "https://upload.example/session1"})
        return R()

    def put(self, url, **kw):
        self.calls.append(("PUT", url, kw))
        if url.startswith("https://upload.example"):
            self.uploaded += len(kw["data"])
            if "/" in kw["headers"]["Content-Range"] and self.uploaded < int(kw["headers"]["Content-Range"].split("/")[1]):
                return R(308, headers={"Range": f"bytes=0-{self.uploaded - 1}"})
            return R(200, js={"id": "vid123"})
        return R(200, js={})

    def get(self, url, **kw):
        self.calls.append(("GET", url, kw))
        return R(js={"items": [{"id": "UC1", "snippet": {"title": "LumiAI Reviews"}, "brandingSettings": {"channel": {}}}]})


def test_youtube_metadata_creators_email():
    from toxicai.vtuber.youtube import build_metadata, BUSINESS_EMAIL
    s = {"url": "https://acme.io", "overall": {"title": "Acme is weird", "score": 7, "verdict": "solid",
                                               "highlights": ["The delete button hides"]},
         "reviews": [{"url": "https://acme.io/", "title": "Home", "lines": [1, 2]}]}
    m = build_metadata(s, [{"name": "Riley", "socials": {"x": "@riley", "website": "https://riley.dev"}}])
    d = m["snippet"]["description"]
    assert BUSINESS_EMAIL == "grimvirusoffical@gmail.com" and f"Business inquiries: {BUSINESS_EMAIL}" in d
    assert "https://x.com/riley" in d and "https://riley.dev" in d and "00:00 Home" in d
    assert m["snippet"]["categoryId"] == "28" and "Riley" in m["snippet"]["tags"]
    assert m["status"]["selfDeclaredMadeForKids"] is False
    sm = build_metadata(s, [], short=True)
    assert sm["snippet"]["title"].endswith("#Shorts") and "#Shorts" in sm["snippet"]["description"]


def test_youtube_oauth_loopback_and_resumable_upload(tmp_path):
    from toxicai.vtuber.youtube import YouTube
    g = FakeGoogle()
    yt = YouTube(tmp_path, SecretStore(MemoryKeyring()), http=g)
    with pytest.raises(ValueError):
        yt.set_client("{}")
    yt.set_client({"installed": {"client_id": "x.apps.googleusercontent.com", "client_secret": "s"}})
    d = yt.begin()
    assert "code_challenge_method=S256" in d["auth_url"] and "access_type=offline" in d["auth_url"]
    assert d["redirect_uri"].startswith("http://127.0.0.1:")
    # Google redirects the popup to the loopback listener
    html = urllib.request.urlopen(f"{d['redirect_uri']}?code=abc&state={d['state']}", timeout=10).read().decode()
    assert "connected" in html
    st = yt.status()
    assert st["connected"] and st["channel"]["id"] == "UC1"
    assert yt.secrets.get_json("youtube", "token")["refresh_token"] == "rt1"   # persisted in keyring
    v = tmp_path / "v.mp4"
    v.write_bytes(b"x" * 2500)
    out = yt.upload(v, {"snippet": {"title": "t"}, "status": {}}, chunk=1000)
    assert out["id"] == "vid123" and g.uploaded == 2500
    assert yt.setup_channel()["ok"]
    body = [c for c in g.calls if c[0] == "PUT" and "channels" in c[1]][0][2]["json"]
    assert "grimvirusoffical@gmail.com" in body["brandingSettings"]["channel"]["description"]
    with pytest.raises(ValueError):
        yt.finish("forged-state", "abc")


# ---------------- library + Tripo ----------------
PNG = b"\x89PNG\r\n\x1a\n" + b"0" * 100


def test_tripo_bodies_and_validation():
    from toxicai.vtuber.library import Tripo, sniff_image, build_prompt, LATEST_MODEL, FLOOR_NEGATIVE
    assert sniff_image(PNG) == "png" and sniff_image(b"\xff\xd8\xff" + b"0" * 10) == "jpg"
    assert sniff_image(b"RIFF\0\0\0\0WEBPVP8 ") == "webp"
    with pytest.raises(ValueError):
        sniff_image(b"GIF89a")
    with pytest.raises(ValueError):
        sniff_image(PNG + b"0" * (8 * 1024 * 1024))
    p = build_prompt("witch hat", "upper")
    assert "Anime style Lumi" in p and "Fully clothed" in p and "Upper body" in p
    with pytest.raises(ValueError):
        build_prompt("make her naked")
    t = Tripo(SecretStore(MemoryKeyring()))
    tb = t.generation_body("text", p)
    assert tb["model_version"] == LATEST_MODEL and tb["geometry_quality"] == "detailed" and \
        tb["texture_quality"] == "detailed" and tb["negative_prompt"] == FLOOR_NEGATIVE
    ib = t.generation_body("both", p, "tok", "png")
    assert ib["type"] == "image_to_model" and ib["file"]["file_token"] == "tok" and ib["prompt"]
    assert "prompt" not in t.generation_body("image", p, "tok")
    assert t.outfit_body("task1", p)["original_model_task_id"] == "task1"
    with pytest.raises(ValueError):
        t.set_key("nope")
    assert t.set_key("tsk_abcdefghijklmnop")["saved"] and t.key() == "tsk_abcdefghijklmnop"


class FakeTripo:
    def __init__(self, secrets):
        from toxicai.vtuber.library import Tripo
        self.real = Tripo(secrets)
        self.bodies = []

    def __getattr__(self, k):
        return getattr(self.real, k)

    def has_key(self):
        return True

    def upload(self, data):
        return "tok", "png"

    def task(self, body):
        self.bodies.append(body)
        return f"t{len(self.bodies)}"

    def wait(self, tid, on=None, **k):
        on and on("running", 50)
        return {"status": "success", "output": {"model": "https://tripo.example/m.glb"}}

    def download(self, url, dest):
        Path(dest).write_bytes(b"glTF" + b"\0" * 64)
        return dest


def test_library_generate_outfit_delete(tmp_path):
    from toxicai.vtuber.library import Library
    models = tmp_path / "models"
    models.mkdir()
    (models / "Tentari_v2.vrm").write_bytes(b"vrm")
    ft = FakeTripo(SecretStore(MemoryKeyring()))
    lib = Library(tmp_path, models, tripo=ft)
    assert [l["id"] for l in lib.list()] == ["builtin:Tentari_v2.vrm"]
    j = lib.generate("both", "goth witch", PNG, kind="full", name="Witch")
    assert j["status"] == "done", j
    assert ft.bodies[0]["type"] == "image_to_model" and ft.bodies[1]["type"] == "animate_rig"
    look = j["look"]
    j2 = lib.generate("outfit", "school uniform, long skirt", None, body_of=look, name="Uniform")
    assert j2["status"] == "done" and ft.bodies[2]["type"] == "texture_model"
    assert ft.bodies[2]["original_model_task_id"] == "t1"
    looks = {l["id"]: l for l in lib.list()}
    assert looks[j2["look"]]["body_of"] == look
    with pytest.raises(ValueError):
        lib.generate("outfit", "x", None, body_of="builtin:Tentari_v2.vrm")
    p = lib.path(look)
    assert p.exists()
    lib.delete(look)
    assert not p.exists() and not p.parent.exists()                 # gone for good
    lib.delete("builtin:Tentari_v2.vrm")
    assert not (models / "Tentari_v2.vrm").exists() and "builtin:Tentari_v2.vrm" not in {l["id"] for l in lib.list()}


# ---------------- voices ----------------
def _wav(path, secs):
    with wave.open(str(path), "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(8000)
        w.writeframes(b"\0\0" * int(8000 * secs))
    return path.read_bytes()


class FakeXai:
    def __init__(self, code):
        self.code = code

    def post(self, url, **kw):
        assert url.endswith("/custom-voices")
        return R(self.code, js={"voice_id": "abcd1234"} if self.code == 200 else {"error": "enterprise"})


def test_voice_takes_and_ids(tmp_path, monkeypatch):
    from toxicai.vtuber.voice import VoiceBank
    monkeypatch.delenv("XAI_API_KEY", raising=False)
    vb = VoiceBank(tmp_path, SecretStore(MemoryKeyring()), http=FakeXai(403))
    with pytest.raises(ValueError, match="30-120"):
        vb.add_take("Tentari", "short.wav", _wav(tmp_path / "s.wav", 10))
    with pytest.raises(ValueError, match="30-120"):
        vb.add_take("Tentari", "long.wav", _wav(tmp_path / "l.wav", 130))
    r = vb.add_take("Tentari", "ok.wav", _wav(tmp_path / "o.wav", 45))
    assert r["takes"] == 1 and "paste" in r["note"]
    assert vb.add_take("Tentari", "ok2.wav", _wav(tmp_path / "o2.wav", 60))["takes"] == 2   # more takes, same name
    with pytest.raises(ValueError):
        vb.set_voice_id("Tentari", "TOO-LONG-ID")
    vb.set_voice_id("Tentari", "q1w2e3r4")
    assert vb.active_voice_id() == "q1w2e3r4"
    vb.secrets.set("xai", "api_key", "xai-test")
    vb2 = VoiceBank(tmp_path / "b", vb.secrets, http=FakeXai(200))
    assert vb2.add_take("Lumi", "a.wav", _wav(tmp_path / "a.wav", 31))["voice_id"] == "abcd1234"


# ---------------- API + packaging ----------------
def test_reviews_api(b):
    from fastapi import FastAPI
    from fastapi.testclient import TestClient
    from toxicai.vtuber.api import router
    app = FastAPI()
    app.include_router(router(b.ctx))
    c = TestClient(app)
    assert c.get("/vtuber/reviews").status_code == 200 and c.get("/vtuber/looks").status_code == 200
    s = c.put("/api/vtuber/reviews/settings", json={"auto_upload": True, "creators": [{"name": "Riley",
              "socials": {"x": "@r"}}], "framing": "full"}).json()
    assert s["auto_upload"] and s["creators"][0]["socials"]["x"] == "@r" and s["framing"] == "full"
    assert c.put("/api/vtuber/reviews/settings", json={"privacy": "everyone"}).status_code == 400
    assert c.post("/api/vtuber/site/start", json={"url": "ftp://x"}).status_code in (400, 503)
    assert "looks" in c.get("/api/vtuber/library").json()
    assert c.post("/api/vtuber/voices/id", json={"name": "T", "voice_id": "bad"}).status_code == 400
    assert c.post("/api/vtuber/library/generate", data={"mode": "image"}).status_code == 400
    assert c.get("/api/vtuber/site/0123456789").status_code == 404


def test_requirements_mac_pin_and_keyring():
    req = (ROOT / "requirements.txt").read_text()
    assert 'llama-cpp-python==0.3.16; sys_platform == "darwin"' in req
    assert "==0.3.35" not in req and "!=0.3.35" in req
    assert "\nkeyring" in req and "\nplaywright" in req


@pytest.mark.skipif(not shutil.which("node"), reason="node not installed")
def test_llama_source_fallback():
    js = ("const p=require(%s);console.log(JSON.stringify([p.llamaSourceFallback({platform:'darwin',"
          "error:'Failed to extract llama_cpp_python-0.3.35'}),p.llamaSourceFallback({platform:'win32',error:'llama'}),"
          "p.llamaSourceFallback({platform:'darwin',error:'torch'})]))") % json.dumps(str(ROOT / "desktop" / "platform.js"))
    a, w, o = json.loads(subprocess.run(["node", "-e", js], capture_output=True, text=True).stdout)
    assert a["env"]["CMAKE_ARGS"] == "-DGGML_METAL=on" and "llama-cpp-python==0.3.16" in a["args"]
    assert "--no-binary" in a["args"] and w is None and o is None
