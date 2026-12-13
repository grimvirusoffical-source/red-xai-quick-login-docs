from toxicai.vtuber.creator_control import CreatorControl, parse

def test_parse():
    assert parse("!end stream")["cmd"] == "end_stream"
    assert parse("lumi, call me")["cmd"] == "call_me"
    assert parse("!review example.com/x") == {"cmd": "review", "arg": "example.com/x"}
    assert parse("!text me hi there")["arg"] == "hi there"
    assert parse("!evil mode on")["cmd"] == "evil_on" and parse("!roam off")["cmd"] == "roam_off"
    assert parse("end stream pls") is None

def test_identity_and_voice(tmp_path):
    ran = []
    cc = CreatorControl(tmp_path, {"end_stream": lambda a: ran.append("end") or "ending", "evil_on": lambda a: "evil"})
    cc.save({"accounts": [{"platform": "twitch", "username": "maindirectoryreal", "user_id": "123"},
                          {"platform": "site", "username": "grim"}], "confirm_phrase": "frozen crown"})
    assert cc.on_chat("twitch", {"user": "maindirectoryreal", "user_id": "999", "text": "!end stream"}) == {"ignored": True}
    assert cc.on_chat("twitch", {"user": "someone", "user_id": "123", "text": "!end stream"})["ok"]
    assert cc.on_chat("site", {"user": "grim", "text": "!end stream"})["ok"] is False      # weak id: no destructive
    assert cc.on_chat("site", {"user": "grim", "text": "!evil on"})["ok"]
    assert cc.on_voice({"is_creator": False}, "lumi end stream") == {"ignored": True}
    assert cc.on_voice({"is_creator": True}, "lumi end stream")["ok"] is False
    assert cc.on_voice({"is_creator": True}, "lumi end stream, frozen crown")["ok"]
    assert ran == ["end", "end"] and len(cc.log()) >= 4
