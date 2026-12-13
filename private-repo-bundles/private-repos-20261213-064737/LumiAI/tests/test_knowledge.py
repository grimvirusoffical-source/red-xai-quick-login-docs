import json
from toxicai.vtuber.knowledge import Knowledge


def test_block_only_on_topic(tmp_path):
    (tmp_path / "knowledge").mkdir()
    (tmp_path / "knowledge" / "creator.json").write_text(json.dumps(
        {"facts": [{"fact": "Dark Dreams, single, 2026-04-18.", "source": "x"}], "unknown": ["lyrics"], "rule": "not sure"}))
    k = Knowledge(tmp_path)
    assert k.block("what's the weather") == ""
    b = k.block("what songs has grim virus put out?")
    assert "Dark Dreams" in b and "not sure" in b and "lyrics" in b
    assert Knowledge(tmp_path / "nope").block("grim", force=True) == ""
