"""Connections hub (mocked platform APIs), YouTube brand-account errors, Lumi AI rename."""
import json
import urllib.parse
import urllib.request

import pytest

from toxicai.cloudsync.secrets import MemoryKeyring, SecretStore


class R:
    def __init__(self, code=200, js=None, headers=None, text=""):
        self.status_code, self._js, self.headers, self.text = code, js or {}, headers or {}, text

    def json(self):
        return self._js


class FakeHTTP:
    def __init__(self, routes):
        self.routes, self.calls = routes, []

    def _hit(self, m, url, kw):
        self.calls.append((m, url, kw))
        for k, v in self.routes.items():
            if k in url:
                return v(m, url, kw) if callable(v) else v
        return R(404, {"error": "nope"})

    def get(self, url, **kw):
        return self._hit("GET", url, kw)

    def post(self, url, **kw):
        return self._hit("POST", url, kw)

    def put(self, url, **kw):
        return self._hit("PUT", url, kw)

    def patch(self, url, **kw):
        return self._hit("PATCH", url, kw)


def social(tmp_path, routes, **kw):
    from toxicai.vtuber.social import Social
    return Social(tmp_path, SecretStore(MemoryKeyring()), http=FakeHTTP(routes), **kw)


def _connect(s, p):
    d = s.begin(p)
    q = dict(urllib.parse.parse_qsl(urllib.parse.urlparse(d["auth_url"]).query))
    html = urllib.request.urlopen(f"{d['redirect_uri']}?code=c1&state={q['state']}", timeout=10).read().decode()
    return q, html


def test_platform_registry_and_status(tmp_path):
    from toxicai.vtuber.social import PLATFORMS
    assert {"youtube", "twitch", "x", "instagram", "threads", "tiktok", "kik"} <= set(PLATFORMS)
    assert PLATFORMS["kik"]["api"] is None
    s = social(tmp_path, {})
    st = s.status()["platforms"]
    assert set(st) == {"twitch", "x", "instagram", "threads", "tiktok", "kik"}
    assert not any(v["connected"] for v in st.values())
    with pytest.raises(ValueError):
        s.set_client("kik", "id")
    with pytest.raises(ValueError):
        s.begin("myspace")


def test_x_pkce_connect_and_post_with_video(tmp_path):
    def token(m, url, kw):
        d = kw["data"]
        assert d["code_verifier"] and d["code"] == "c1" and kw["auth"] == ("xid", "xsec")
        return R(js={"access_token": "xat", "refresh_token": "xrt", "expires_in": 7200})
    routes = {"oauth2/token": token, "users/me": R(js={"data": {"id": "42", "username": "lumi"}}),
              "media/upload/initialize": R(js={"data": {"id": "m1"}}), "/append": R(204),
              "/finalize": R(js={"data": {"id": "m1"}}), "2/tweets": R(201, js={"data": {"id": "t9"}})}
    s = social(tmp_path, routes)
    s.set_client("x", "xid", "xsec")
    q, html = _connect(s, "x")
    assert q["code_challenge_method"] == "S256" and "tweet.write" in q["scope"] and "offline.access" in q["scope"]
    assert "connected" in html
    st = s.status()["platforms"]["x"]
    assert st["connected"] and st["account"]["name"] == "lumi"
    assert s.secrets.get_json("social.x", "token")["refresh_token"] == "xrt"      # keyring, not a file
    assert not list(tmp_path.rglob("*.json"))
    v = tmp_path / "s.mp4"
    v.write_bytes(b"v" * 100)
    out = s.post("x", "Lumi AI reviewed acme.io", v)
    assert out["id"] == "t9"
    body = [c for c in s.http.calls if c[1].endswith("2/tweets")][0][2]["json"]
    assert body["media"]["media_ids"] == ["m1"] and "Lumi AI" in body["text"]


def test_twitch_connect_chat_clip_streamkey(tmp_path):
    routes = {"id.twitch.tv/oauth2/token": R(js={"access_token": "tat", "refresh_token": "trt", "expires_in": 1000}),
              "helix/users": R(js={"data": [{"id": "77", "login": "grim"}]}),
              "helix/chat/messages": R(js={"data": [{"is_sent": True}]}),
              "helix/clips": R(202, js={"data": [{"id": "clip1", "edit_url": "https://clips"}]}),
              "helix/channels": R(204)}
    s = social(tmp_path, routes)
    s.set_client("twitch", "tid", "tsec")
    q, _ = _connect(s, "twitch")
    assert "chat:read" in q["scope"] and "clips:edit" in q["scope"] and q["client_id"] == "tid"
    assert s.twitch_chat_send("hi chat")["data"][0]["is_sent"]
    sent = [c for c in s.http.calls if "chat/messages" in c[1]][0][2]
    assert sent["json"]["broadcaster_id"] == "77" and sent["headers"]["Client-Id"] == "tid"
    assert s.twitch_clip()["id"] == "clip1"
    assert s.twitch_stream_info("Lumi AI reviews stuff")["ok"]
    with pytest.raises(ValueError):
        s.set_stream_key("nope")
    s.set_stream_key("live_123_abc")
    assert s.rtmp_target() == "rtmp://live.twitch.tv/app/live_123_abc"


def test_tiktok_direct_post_private(tmp_path):
    def init(m, url, kw):
        j = kw["json"]
        assert j["post_info"]["privacy_level"] == "SELF_ONLY" and j["source_info"]["source"] == "FILE_UPLOAD"
        return R(js={"data": {"upload_url": "https://up.tiktok/1", "publish_id": "p1"}, "error": {"code": "ok"}})
    routes = {"oauth/token": R(js={"access_token": "kat", "expires_in": 86400, "open_id": "o"}),
              "user/info": R(js={"data": {"user": {"open_id": "o", "display_name": "Lumi"}}}),
              "video/init": init, "up.tiktok": R(201)}
    s = social(tmp_path, routes)
    s.set_client("tiktok", "ckey", "csec")
    q, _ = _connect(s, "tiktok")
    assert q["client_key"] == "ckey" and q["scope"] == "user.info.basic,video.upload,video.publish"
    v = tmp_path / "s.mp4"
    v.write_bytes(b"v" * 300)
    assert s.post("tiktok", "cap", v)["publish_id"] == "p1"


def test_meta_token_paste_and_reel_needs_public_url(tmp_path):
    routes = {"graph.instagram.com/v21.0/me": R(js={"user_id": "9", "username": "lumi.ai"}),
              "/media_publish": R(js={"id": "pub1"}), "/9/media": R(js={"id": "c1"}),
              "graph.instagram.com/v21.0/c1": R(js={"status_code": "FINISHED"})}
    s = social(tmp_path, routes)
    with pytest.raises(ValueError):
        s.set_token("x", "a" * 30)
    st = s.set_token("instagram", "IGQ" + "a" * 40)
    assert st["connected"] and st["account"]["name"] == "lumi.ai"
    v = tmp_path / "s.mp4"
    v.write_bytes(b"v")
    from toxicai.vtuber.social import SocialError
    with pytest.raises(SocialError):
        s.instagram_reel("cap", v)
    s.public_url = lambda p: "https://storage.googleapis.com/b/x?sig"
    assert s.instagram_reel("cap", v)["id"] == "pub1"


def test_manual_login_session_and_fallback(tmp_path):
    class Ctx:
        def __init__(self):
            self.pages, self.visited, self.closed, self.routed = [], [], False, False

        def cookies(self):
            return [{"name": "auth_token"}] if self.visited else []

        def new_page(self):
            ctx = self

            class P:
                def goto(self, u):
                    ctx.visited.append(u)
            p = P()
            self.pages.append(p)
            return p

        def route(self, *a):
            self.routed = True

        def close(self):
            self.closed = True
    made = []

    def factory(p, d, headless):
        assert not headless and d.name == p
        made.append(Ctx())
        return made[-1]
    s = social(tmp_path, {}, browser_factory=factory)
    r = s.manual_login("x", wait_s=5)
    assert r["signed_in"] and made[0].visited == ["https://x.com/i/flow/login"] and made[0].closed and made[0].routed
    assert s.status()["platforms"]["x"]["manual_session"]["exists"]
    # never any password field anywhere in the API
    import inspect
    from toxicai.vtuber import social as mod
    assert "password" not in inspect.signature(mod.Social.manual_login).parameters
    out = s.post("x", "Lumi AI reviewed acme")           # no API token -> composer in signed-in browser
    assert out["opened"] and "intent/post?text=Lumi%20AI" in made[1].visited[0]
    s.forget_session("x")
    assert not s.session_info("x")["exists"]


def test_youtube_scopes_prompt_and_brand_errors(tmp_path):
    from toxicai.vtuber.youtube import YouTube, YouTubeError, explain
    g = FakeHTTP({"oauth2.googleapis.com/token": R(js={"access_token": "a", "refresh_token": "r", "expires_in": 3600,
                  "scope": "https://www.googleapis.com/auth/youtube.upload https://www.googleapis.com/auth/youtube "
                           "https://www.googleapis.com/auth/youtube.force-ssl"}),
                  "youtube/v3/channels": R(js={"items": []})})
    yt = YouTube(tmp_path, SecretStore(MemoryKeyring()), http=g)
    yt.set_client({"installed": {"client_id": "x.apps.googleusercontent.com"}})
    d = yt.begin()
    q = dict(urllib.parse.parse_qsl(urllib.parse.urlparse(d["auth_url"]).query))
    assert q["prompt"] == "consent select_account" and "youtube.force-ssl" in q["scope"]
    html = urllib.request.urlopen(f"{d['redirect_uri']}?code=abc&state={d['state']}", timeout=10).read().decode()
    assert "youtubeSignupRequired" in html and "BRAND" in html
    assert "youtubeSignupRequired" in yt.status()["last_error"]
    assert (tmp_path / "logs" / "youtube.log").exists()
    assert "Test users" in explain("access_denied")
    # access_denied from Google's consent (account isn't a test user)
    d2 = yt.begin()
    html = urllib.request.urlopen(f"{d2['redirect_uri']}?error=access_denied&state={d2['state']}", timeout=10).read()
    assert b"Test users" in html
    # partial consent -> insufficientPermissions
    g.routes["oauth2.googleapis.com/token"] = R(js={"access_token": "a", "refresh_token": "r", "expires_in": 3600,
                                                    "scope": "https://www.googleapis.com/auth/youtube.upload"})
    d3 = yt.begin()
    with pytest.raises(YouTubeError) as e:
        yt.finish(d3["state"], "abc")
    assert e.value.reason == "insufficientPermissions"


def test_youtube_channel_list_and_select(tmp_path):
    from toxicai.vtuber.youtube import YouTube

    def ch(m, url, kw):
        if kw["params"].get("mine"):
            return R(js={"items": [{"id": "UCbrand", "snippet": {"title": "LumiAI Reviews"}}]})
        return R(js={"items": [{"id": "UCother", "snippet": {"title": "Other"}}]})
    g = FakeHTTP({"oauth2.googleapis.com/token": R(js={"access_token": "a", "refresh_token": "r", "expires_in": 3600}),
                  "youtube/v3/channels": ch})
    yt = YouTube(tmp_path, SecretStore(MemoryKeyring()), http=g)
    yt.set_client({"installed": {"client_id": "x.apps.googleusercontent.com"}})
    st = yt.finish(yt.begin()["state"], "abc")
    assert st["connected"] and st["channel"]["id"] == "UCbrand" and len(st["channels"]) == 2 and not st["last_error"]
    assert yt.select_channel("UCother")["channel"]["title"] == "Other"
    with pytest.raises(ValueError):
        yt.select_channel("UCnope")


def test_renamed_to_lumi_ai(tmp_path):
    from toxicai.vtuber.config import TentariConfig, rename_legacy
    from toxicai.vtuber.persona import DEFAULT_PERSONA, PersonaStore
    from toxicai.vtuber.youtube import build_metadata, social_text, CHANNEL_DESCRIPTION
    assert DEFAULT_PERSONA["name"] == "Lumi AI" and "You are Lumi AI" in DEFAULT_PERSONA["description"]
    assert "Lumi AI" in DEFAULT_PERSONA["greeting"] and "Tentari" not in DEFAULT_PERSONA["greeting"]
    c = TentariConfig(tmp_path)
    assert c.file.name == "tentari.json" and c.get()["name"] == "Lumi AI"
    # an old saved file is migrated on read, but model file names are kept
    c.file.write_text(json.dumps({"persona": "Tentari, a gothic streamer", "alias": ["Tentari-chan"],
                                  "model": "Tentari_v2.vrm"}))
    g = c.get()
    assert g["persona"].startswith("Lumi AI") and g["alias"] == ["Lumi-chan"] and g["model"] == "Tentari_v2.vrm"
    (tmp_path / "persona.json").write_text(json.dumps({"greeting": "it's Tentari.", "outfit": {"model": "Tentari.vrm"}}))
    p = PersonaStore(tmp_path).get()
    assert p["greeting"] == "it's Lumi AI." and p["outfit"]["model"] == "Tentari.vrm"
    assert rename_legacy("Tentari.vrm") == "Tentari.vrm"
    s = {"url": "https://acme.io", "overall": {"title": "t", "score": 8, "highlights": ["wow"]}, "reviews": []}
    m = build_metadata(s)
    assert "Lumi AI" in m["snippet"]["description"] and "Tentari" not in json.dumps(m)
    assert "Tentari" not in CHANNEL_DESCRIPTION
    assert social_text(s, "x", "https://youtu.be/1").startswith("Lumi AI reviewed acme.io: 8/10")
    assert len(social_text(s, "x")) <= 280


def test_connections_http_routes(tmp_path, monkeypatch):
    from fastapi.testclient import TestClient
    from toxicai.vtuber import social as smod
    import toxicai.cloudsync.secrets as sec
    monkeypatch.setattr(sec.SecretStore, "__init__", lambda self, backend=None, service="LumiAI": (
        setattr(self, "service", service), setattr(self, "_kr", MemoryKeyring()))[0])
    from toxicai.server import create_app
    from toxicai.context import AppContext
    c = TestClient(create_app(AppContext(tmp_path / "h")))
    assert c.get("/vtuber/connections").status_code == 200
    assert c.get("/ui/vtuber/connections.js").status_code == 200
    d = c.get("/api/vtuber/social").json()
    assert set(d["platforms"]) == {"youtube", "twitch", "x", "instagram", "threads", "tiktok", "kik"}
    assert d["redirect_uri"] == smod.REDIRECT
    assert c.post("/api/vtuber/social/kik/client", json={"client_id": "a"}).status_code == 400
    assert c.post("/api/vtuber/social/nope/connect").status_code == 400
    assert c.post("/api/vtuber/social/twitch/client", json={"client_id": "tid"}).json()["configured"]


def test_gcs_v4_signed_url():
    pytest.importorskip("google.oauth2.service_account")
    from cryptography.hazmat.primitives import serialization
    from cryptography.hazmat.primitives.asymmetric import rsa
    from toxicai.cloudsync.connectors import Ctx, GCSConnector
    k = rsa.generate_private_key(public_exponent=65537, key_size=2048)
    pem = k.private_bytes(serialization.Encoding.PEM, serialization.PrivateFormat.PKCS8,
                          serialization.NoEncryption()).decode()
    sa = {"type": "service_account", "client_email": "lumi@p.iam.gserviceaccount.com", "private_key": pem,
          "token_uri": "https://oauth2.googleapis.com/token", "project_id": "p"}
    g = GCSConnector(Ctx({"service_account_json": json.dumps(sa), "bucket": "b"}))
    u = g.signed_url("reviews/social/a b.mp4", 120)
    assert u.startswith("https://storage.googleapis.com/b/reviews/social/a%20b.mp4?X-Goog-Algorithm=GOOG4-RSA-SHA256")
    assert "X-Goog-Expires=7200" in u and len(u.split("X-Goog-Signature=")[1]) == 512
