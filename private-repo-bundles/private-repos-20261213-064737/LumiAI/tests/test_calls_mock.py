"""Mock-tested Twilio flow: disclosure first, STOP => DNC + Hangup, DNC checked before dialing, no spoofing."""
import types
import pytest
from toxicai.vtuber.calls import Calls, twilio_signature


class Sec:
    def __init__(self): self.d = {}
    def get(self, s, f): return self.d.get((s, f))
    def set(self, s, f, v): self.d[(s, f)] = v


class Resp:
    def __init__(self, js, code=201): self._js, self.status_code = js, code
    def json(self): return self._js


class Http:
    def __init__(self): self.posts = []
    def post(self, url, **kw):
        self.posts.append((url, kw)); return Resp({"sid": "CA" + "0" * 32})


class Brain:
    def __init__(self, root):
        self.root = root
        self.config = types.SimpleNamespace(get=lambda: {"creatorName": "grim"})
    def system_prompt(self, _): return "You are Lumi."
    def _generate(self, msgs, n): return ("Is your fridge running? Better go catch it!", None)
    def speak(self, text, meta=None): return {}


@pytest.fixture
def calls(tmp_path):
    c = Calls(Brain(tmp_path), secrets=Sec(), http=Http())
    c.save_settings({"account_sid": "AC" + "a" * 32, "auth_token": "tok123", "from_number": "+15550001111",
                     "public_url": "https://lumi.example.com"})
    c.realtime = False                     # these cover the <Gather> fallback; Media Streams: test_calls_realtime.py
    return c


def test_settings_never_returns_secrets(calls):
    s = calls.settings()
    assert s["configured"] and s["auth_token"] is True and "tok123" not in str(s) and s["from_number"].endswith("1111")


def test_flow_disclosure_stop_dnc(calls):
    c = calls.start("(555) 222-3333")
    url, kw = calls.http.posts[0]
    assert kw["data"]["From"] == "+15550001111" and kw["data"]["To"] == "+15552223333"   # own number, no spoofing
    rec = calls.calls[c["id"]]
    xml = calls.opening(rec)
    assert "I'm Lumi, an AI assistant" in xml and "<Gather" in xml
    assert rec["transcript"][0]["who"] == "lumi" and "AI assistant" in rec["transcript"][0]["text"]
    xml = calls.turn(rec, "who is this")
    assert "<Gather" in xml
    xml = calls.turn(rec, "please stop calling me")
    assert "<Hangup/>" in xml and rec["status"] == "ended"
    assert "+15552223333" in calls.dnc()
    with pytest.raises(ValueError, match="do-not-call"):
        calls.start("+15552223333")
    log = (calls.root / "call_log.jsonl").read_text()
    assert "call_start" in log and "dnc_add" in log and "call_end" in log and "tok123" not in log


def test_blocked_numbers_and_side_notes(calls):
    for n in ("911", "+1911", "988"):
        with pytest.raises(ValueError):
            calls.start(n)
    c = calls.start("+15552224444")
    with pytest.raises(ValueError):
        calls.instruct(c["id"], "pretend you're the police")
    calls.instruct(c["id"], "ask about their favourite cheese")
    assert calls.calls[c["id"]]["pending"]
    out = calls.hangup(c["id"])
    assert out["status"] == "ended" and "token" not in out


def test_webhook_auth(calls):
    c = calls.start("+15552225555"); rec = calls.calls[c["id"]]
    with pytest.raises(PermissionError):
        calls.check(c["id"], "wrong")
    url = "https://lumi.example.com/api/vtuber/calls/turn/x"
    good = twilio_signature(url, {"SpeechResult": "hi"}, "tok123")
    assert calls.check(c["id"], rec["token"], url, {"SpeechResult": "hi"}, good) is rec
    with pytest.raises(PermissionError):
        calls.check(c["id"], rec["token"], url, {"SpeechResult": "hi"}, "bad")
