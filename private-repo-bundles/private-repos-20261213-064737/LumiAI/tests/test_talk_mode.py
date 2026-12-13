import numpy as np, pytest
from toxicai.vtuber.talk_mode import TalkMode, SR

def voice(f0, seed, secs=12):
    r = np.random.default_rng(seed); t = np.arange(int(SR * secs)) / SR
    f = f0 * (1 + 0.05 * np.sin(2 * np.pi * 3 * t))
    ph = 2 * np.pi * np.cumsum(f) / SR
    a = sum(np.sin(k * ph) / k ** (1.2 if f0 > 180 else 0.6) for k in range(1, 12))
    env = (np.sin(2 * np.pi * 2.5 * t) > -0.3).astype(np.float32)
    return (a * env * 0.1 + r.normal(0, 0.002, len(t))).astype(np.float32)

class S(dict):
    def get(self, c, f): return dict.get(self, (c, f))
    def set(self, c, f, v): self[(c, f)] = v

def test_consent_enroll_identify_delete(tmp_path):
    tm = TalkMode(tmp_path, S())
    with pytest.raises(ValueError):
        tm.enroll("grim", voice(110, 1), consent=False)
    tm.enroll("grim", voice(110, 1), consent=True, is_creator=True)
    tm.enroll("ava", voice(240, 2), consent=True)
    assert b"grim" not in (tmp_path / "talk" / "people.enc").read_bytes()      # encrypted at rest
    w = tm.identify(voice(110, 3, 4)); assert w["name"] == "grim" and w["is_creator"]
    assert tm.identify(voice(240, 4, 4))["name"] == "ava"
    tm.remember("grim", "likes goth sites"); tm.remember("unknown", "x")
    assert tm.memory("grim") == ["likes goth sites"]
    assert tm.delete_me("ava") and [p["name"] for p in tm.people()] == ["grim"]

def test_nightly_due(tmp_path):
    import time
    from toxicai.vtuber.learning import LearningStore
    ls = LearningStore(tmp_path, embed=lambda t: [0.0])
    s = ls.state(); s["nightly_hour"] = time.localtime().tm_hour; ls._save_state(s)
    assert ls.nightly_due() and not ls.nightly_due(busy=True)
    assert ls.nightly_tick()["started"] is False and not ls.nightly_due()
