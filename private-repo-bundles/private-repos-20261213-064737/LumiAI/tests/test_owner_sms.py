import json
from pathlib import Path
from toxicai.vtuber.owner_sms import OwnerSMS
from toxicai.vtuber.calls import twilio_signature


class Cfg:
    def get(self): return {"creatorName": "grim", "filter": None}


class Lrn:
    def __init__(self): self.rows = []
    def add_text(self, text, source="", kind=""): self.rows.append((source, text)); return {"stored": 1}
    def forget_source(self, src): n = len(self.rows); self.rows = [r for r in self.rows if r[0] != src]; return n - len(self.rows)


class Brain:
    def __init__(self, root): self.root, self.config, self.lrn, self.seen = root, Cfg(), Lrn(), []
    def system_prompt(self, m): return "sys"
    def _generate(self, msgs, n): self.seen.append(msgs); return "hey grim", "m"
    def learning(self): return self.lrn


class Calls:
    def _get(self, k): return {"auth_token": "tok"}.get(k)


def test_owner_only_off_record_and_forget(tmp_path):
    b = Brain(tmp_path); s = OwnerSMS(b, Calls())
    s.save({"enabled": True, "owner_number": "(352) 555-0123"})
    assert "Response/" not in s.handle({"From": "+13525550999", "Body": "hi"}) and not b.seen   # stranger ignored
    assert "hey grim" in s.handle({"From": "+13525550123", "Body": "hi lumi"})
    assert len(b.lrn.rows) == 1 and s.log.exists()
    assert "Off the record" in s.handle({"From": "+13525550123", "Body": "off the record"})
    s.handle({"From": "+13525550123", "Body": "secret stuff"})
    assert len(b.lrn.rows) == 1 and "secret" not in s.log.read_text()
    assert s.status()["off_record"] and "OFF THE RECORD" in s.status()["mode"]
    s.handle({"From": "+13525550123", "Body": "on the record"})
    assert s.ctx == []                                   # transient context cleared
    s.handle({"From": "+13525550123", "Body": "remember me"})
    assert "forgot" in s.handle({"From": "+13525550123", "Body": "forget that"})
    assert all("remember me" not in t for _, t in b.lrn.rows) and "remember me" not in s.log.read_text()
    assert s.status()["owner_number"].endswith("0123") and "555" not in s.status()["owner_number"]


def test_signature(tmp_path):
    s = OwnerSMS(Brain(tmp_path), Calls())
    f = {"From": "+1", "Body": "x"}
    url = "https://pub.example/api/vtuber/calls/sms"
    assert s.verify(url, f, twilio_signature(url, f, "tok")) and not s.verify(url, f, "bad")
