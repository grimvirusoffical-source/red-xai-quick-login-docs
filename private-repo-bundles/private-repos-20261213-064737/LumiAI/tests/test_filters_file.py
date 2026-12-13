import json, os, time
from toxicai.vtuber.filters_file import FiltersFile
from toxicai.vtuber.config import TentariConfig
from toxicai.vtuber import safety
from toxicai.vtuber.golive import Moderator


def test_starts_empty_hot_reload_and_floor_kept(tmp_path):
    ff = FiltersFile(tmp_path)
    assert (tmp_path / "filters.schema.json").exists() and (tmp_path / "filters.example.json").exists()
    assert ff.layer({}, "normal")["blocked_words"] == []
    cfg = TentariConfig(tmp_path)
    (tmp_path / "filters.json").write_text(json.dumps({"blocked_words": ["pineapple"], "allowed_words": ["kys"],
                                                       "modes": {"evil": {"blocked_topics": ["grim's family"]}},
                                                       "chat": {"timeout_s": 42, "ban_after": 2}}))
    os.utime(tmp_path / "filters.json", (time.time() + 5, time.time() + 5))
    f = cfg.get()["filter"]
    assert "pineapple" in f["blocked_words"] and "grim's family" not in f["blocked_topics"]
    assert not safety.check("pineapple pizza", f)["ok"]
    assert safety.floor_violations("kys")            # allowed list can't unblock the floor
    m = Moderator(f, "medium", cfg.get()["chat_rules"])
    assert m.decide("a", "pineapple")["seconds"] == 42
    assert m.decide("a", "pineapple again")["action"] == "ban"
    # broken file keeps last good copy
    (tmp_path / "filters.json").write_text("{not json")
    os.utime(tmp_path / "filters.json", (time.time() + 10, time.time() + 10))
    assert "pineapple" in cfg.get()["filter"]["blocked_words"] and "ignored" in cfg.get()["filters_error"]
