import json
from types import SimpleNamespace
from toxicai.vtuber.brain import VTuberBrain as Brain

def test_evil_look_swap(tmp_path):
    b = SimpleNamespace(root=str(tmp_path), mode={}, published=[])
    b.config = SimpleNamespace(get=lambda: {"evil": {"auto_look": True, "look": "lib:evil1"}})
    b.publish = b.published.append
    (tmp_path / "reviews_settings.json").write_text(json.dumps({"look": "lib:normal"}))
    Brain._evil_look(b, True)
    assert json.loads((tmp_path / "reviews_settings.json").read_text())["look"] == "lib:evil1"
    Brain._evil_look(b, False)
    assert json.loads((tmp_path / "reviews_settings.json").read_text())["look"] == "lib:normal"
    assert [e["look"] for e in b.published] == ["lib:evil1", "lib:normal"]
