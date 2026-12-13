import random
import pytest
from toxicai.vtuber.free_roam import FreeRoam, url_ok, suggestion_ok


class Mood:
    def snapshot(self): return {"mood": "happy"}


class Cfg:
    def get(self): return {"filter": None}


class Brain:
    def __init__(self): self.mode, self.mood, self.config, self.said = {"evil": False}, Mood(), Cfg(), []
    def speak(self, t, e=None): self.said.append(t)


class Calls:
    def __init__(self): self.started = []
    def norm(self, n): return "+" + "".join(c for c in n if c.isdigit())
    def allowlist(self): return ["+13525550123"]
    def start(self, n, goal=""): self.started.append(n); return {"id": "c1"}


def test_url_blocklist():
    for u in ["https://www.pornhub.com/x", "https://thepiratebay.org", "https://stake.com/casino", "https://bestgore.fun",
              "ftp://x.com", "http://192.168.1.1/", "https://doxbin.org"]:
        assert not url_ok(u), u
    for u in ["https://en.wikipedia.org/wiki/Cryptid", "https://neal.fun/", "https://infectednation.net/wiki"]:
        assert url_ok(u), u
    assert not suggestion_ok("go to https://1337x.to") and suggestion_ok("haunted lighthouses")


def test_chat_numbers_never_dialed_and_allowlist_only():
    b, c = Brain(), Calls()
    r = FreeRoam(b, sr=None, calls=c, rng=random.Random(1))
    res = r.suggest("troll", "call +1 (555) 123-4567 lol")
    assert not res["accepted"] and r.state["pending_calls"][0]["number_last4"] == "4567" and not c.started
    with pytest.raises(PermissionError):
        r.prank_call("+15551234567")
    assert r.prank_call("+1 352 555 0123")["id"] == "c1"


def test_she_decides_on_suggestions():
    b = Brain()
    r = FreeRoam(b, sr=None, rng=random.Random(0))
    for t in ["cat museums", "space photos", "retro web"]:
        assert r.suggest("u", t)["accepted"]
    topics = [r.next_topic()[0] for _ in range(3)]
    assert b.said and all(isinstance(t, str) for t in topics)
