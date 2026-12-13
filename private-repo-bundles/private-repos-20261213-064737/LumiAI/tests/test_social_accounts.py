import time
from toxicai.vtuber.social import Social


class FakeSecrets:
    def __init__(self): self.d = {}
    def get(self, c, f): return self.d.get((c, f))
    def set(self, c, f, v): self.d[(c, f)] = v
    def get_json(self, c, f): return self.d.get((c, f))
    def set_json(self, c, f, v): self.d[(c, f)] = dict(v)
    def delete(self, c, f): self.d.pop((c, f), None)


class R:
    def __init__(self, code, js): self.status_code, self._js, self.text = code, js, ""
    def json(self): return self._js


class Http:
    def post(self, url, **k): return R(200, {"access_token": "lumi_at", "refresh_token": "r", "expires_in": 3600})
    def get(self, url, **k):
        if "streams/key" in url:
            assert k["params"]["broadcaster_id"] == "222"
            return R(200, {"data": [{"stream_key": "live_lumi"}]})
        return R(200, {"data": [{"id": "222", "login": "lumi_ai", "display_name": "Lumi_AI"}]})


def test_add_second_twitch_account_and_switch(tmp_path, monkeypatch):
    s = Social(tmp_path, secrets=FakeSecrets(), http=Http())
    s.secrets.set("social.twitch", "client_id", "cid")
    s.secrets.set_json("social.twitch", "token", {"access_token": "grim_at", "expires_at": time.time() + 999,
                                                   "account": {"id": "111", "name": "maindirectoryreal"}})
    s.secrets.set("social.twitch", "stream_key", "live_grim")
    monkeypatch.setattr(s, "_listen", lambda: None)
    monkeypatch.setattr(s, "whoami", lambda p, at=None: {"id": "222", "name": "lumi_ai"})
    a = s.begin("twitch", add=True)
    state = a["auth_url"].split("state=")[1].split("&")[0]
    s.finish(state, "code")
    acc = s.accounts("twitch")
    assert acc["active"] == "lumi_ai" and acc["default"] == "lumi_ai"
    assert {x["name"] for x in acc["accounts"]} == {"maindirectoryreal", "lumi_ai"}
    assert s.secrets.get("social.twitch", "stream_key") == "live_lumi"
    assert s.secrets.get("social.twitch@maindirectoryreal", "stream_key") == "live_grim"
    s.use_account("twitch", "maindirectoryreal")
    assert s.secrets.get("social.twitch", "stream_key") == "live_grim"
    assert s.secrets.get_json("social.twitch", "token")["access_token"] == "grim_at"
    s.use_account("twitch", "lumi_ai")
    assert s.secrets.get("social.twitch", "stream_key") == "live_lumi"


def test_saved_login_never_in_status(tmp_path):
    s = Social(tmp_path, secrets=FakeSecrets(), http=Http())
    s.save_login("instagram", "lumi", "hunter2pw")
    st = s.status()["platforms"]["instagram"]
    assert st["login_saved"] is True and "hunter2pw" not in str(s.status())
    s.forget_login("instagram")
    assert s.status()["platforms"]["instagram"]["login_saved"] is False
