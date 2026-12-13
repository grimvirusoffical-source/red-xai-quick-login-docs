from toxicai.vtuber import voice_design as vd

def test_blend_and_apply(tmp_path):
    a, b = vd.blend(0), vd.blend(1)
    assert a["pitch"] > b["pitch"] and "af_nicole" in a["kokoro_voice"] and "bf_emma" in b["kokoro_voice"]
    assert "af_nicole" not in b["kokoro_voice"]
    d = vd.save_library(tmp_path / "voices")
    assert d["Lumi"]["design"]["blend"] == 0.3 and d["Evil Lumi"]["design"]["blend"] == 0.5 and "af_bella" in d["Evil Lumi"]["kokoro_voice"]
    cfg = vd.apply_to_config({"voice": {"piper_voice": "x"}, "evil": {"persona": "p"}}, d)
    assert cfg["voice"]["piper_voice"] == "x" and cfg["evil"]["persona"] == "p"
    assert cfg["evil"]["voice"]["pitch"] < cfg["voice"]["pitch"]
