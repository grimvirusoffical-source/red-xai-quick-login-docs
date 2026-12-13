"""Choose browser (scan installed apps by bundle id, default Opera, saved) + Find my socials (OAuth in that browser,
'Is @x Lumi's account?' before saving). Fakes only: no real browser, no network."""
import plistlib
import threading
import time
import urllib.parse

from toxicai.vtuber.browsers import Browsers, scan
from toxicai.vtuber.social_find import Finder
from test_social import R, social


def _app(d, name, bid, http=False):
    c = d / f"{name}.app" / "Contents"
    c.mkdir(parents=True)
    info = {"CFBundleIdentifier": bid, "CFBundleName": name, "CFBundleShortVersionString": "1.2"}
    if http:
        info["CFBundleURLTypes"] = [{"CFBundleURLSchemes": ["http", "https"]}]
        if http == "browser":
            info["CFBundleDocumentTypes"] = [{"LSItemContentTypes": ["public.html"]}]
    (c / "Info.plist").write_bytes(plistlib.dumps(info))


def test_scan_finds_browsers_and_defaults_to_opera(tmp_path):
    a, u = tmp_path / "Applications", tmp_path / "home" / "Applications"
    _app(a, "Safari", "com.apple.Safari")
    _app(a, "Google Chrome", "com.google.Chrome")
    _app(a, "Opera", "com.operasoftware.Opera")
    _app(a, "Firefox", "org.mozilla.firefox")
    _app(u, "Arc", "company.thebrowser.Browser")
    _app(a, "NewBrowser", "com.example.newbrowser", http="browser")  # unknown, but opens http(s) links + HTML
    _app(a, "ChatApp", "com.example.chat", http=True)                 # handles links only: not a browser
    _app(a, "Notes", "com.apple.Notes")
    _app(a, "Calculator", "com.apple.calculator")
    found = scan([a, u])
    ids = [b["id"] for b in found]
    assert ids[0] == "com.operasoftware.Opera"
    assert {"com.apple.Safari", "com.google.Chrome", "org.mozilla.firefox", "company.thebrowser.Browser",
            "com.example.newbrowser"} <= set(ids)
    assert "com.example.chat" not in ids and "com.apple.Notes" not in ids and "com.apple.calculator" not in ids
    opened = []
    br = Browsers(tmp_path, scanner=lambda: found, opener=lambda b, url: opened.append((b, url)))
    assert br.settings()["browser"] == "com.operasoftware.Opera" and not br.settings()["saved"]
    br.choose("com.apple.Safari")
    assert Browsers(tmp_path, scanner=lambda: found).settings()["browser"] == "com.apple.Safari"
    br.open("https://id.twitch.tv/oauth2/authorize?x=1")
    assert opened == [("com.apple.Safari", "https://id.twitch.tv/oauth2/authorize?x=1")]
    try:
        br.open("file:///etc/passwd")
        assert False
    except ValueError:
        pass


class YT:
    def status(self):
        return {"connected": False}

    def begin(self):
        raise RuntimeError("no client")


def test_find_my_socials_asks_before_saving(tmp_path, monkeypatch):
    s = social(tmp_path, {
        "id.twitch.tv/oauth2/token": R(200, {"access_token": "tw-tok", "refresh_token": "r", "expires_in": 3600}),
        "api.twitch.tv/helix/users": R(200, {"data": [{"id": "77", "login": "lumi_ai_vt"}]}),
        "api.x.com/2/oauth2/token": R(200, {"access_token": "x-tok", "expires_in": 3600}),
        "api.x.com/2/users/me": R(200, {"data": {"id": "5", "username": "grim_personal"}}),
    })
    monkeypatch.setattr(s, "_listen", lambda: None)
    s.set_client("twitch", "cid", "sec")
    s.set_client("x", "xcid", "xsec")
    opened = []

    def opener(bid, url):                     # the user's browser: OAuth consent, then redirect back with a code
        opened.append((bid, url))
        q = dict(urllib.parse.parse_qsl(urllib.parse.urlparse(url).query))
        if "state" in q:
            threading.Timer(0.2, lambda: s.finish(q["state"], "code123")).start()
    br = Browsers(tmp_path, scanner=lambda: [{"id": "com.operasoftware.Opera", "name": "Opera", "path": "", "version": ""}],
                  opener=opener)
    f = Finder(s, YT(), br, wait_s=5)
    f.start(["twitch", "x", "kik"])

    def until(pred, t=8):
        end = time.time() + t
        while time.time() < end:
            st = f.status()
            if pred(st):
                return st
            time.sleep(0.05)
        raise AssertionError(f.status())
    st = until(lambda st: st["items"]["twitch"]["state"] == "confirm")
    assert st["items"]["twitch"]["account"]["name"] == "lumi_ai_vt"
    assert opened[0][0] == "com.operasoftware.Opera" and "force_verify=true" in opened[0][1]
    assert not s.status()["platforms"]["twitch"]["connected"]          # nothing saved before grim says yes
    f.answer("twitch", True)
    st = until(lambda st: st["items"]["x"]["state"] == "confirm")
    assert s.status()["platforms"]["twitch"]["connected"]
    assert st["items"]["x"]["account"]["name"] == "grim_personal"
    f.answer("x", False)                                                # not Lumi's -> discarded
    st = until(lambda st: not st["running"])
    assert not s.status()["platforms"]["x"]["connected"] and st["items"]["x"]["state"] == "skipped"
    assert st["items"]["kik"]["state"] == "opened" and opened[-1][1].startswith("https://www.kik.com")
    assert st["progress"] == 100
