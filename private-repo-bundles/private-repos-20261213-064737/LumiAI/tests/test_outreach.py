"""0.5.0 subscriber outreach: the anti-spam rules are enforced in backend code."""
import pytest

from toxicai.socials.driver import RateLimited, StubDriver
from toxicai.socials.outreach import CAP_MAX, DAY, OutreachBlocked, classify, finalize, identity_keys

from socials_helpers import activate, add_agent, make_service

INVITE = "https://grim-virus.example/join"


def setup(tmp_path, driver=None, **kw):
    svc = make_service(tmp_path, driver=driver, **kw)
    aid = add_agent(svc)
    activate(svc, aid, "x", "instagram")
    svc.outreach.save_settings({"invite_url": INVITE})
    return svc, aid


def creator(svc, n=0, platform="x", **kw):
    handle = kw.pop("handle", f"maker{n}")
    return svc.outreach.add_candidate(platform, handle, f"https://x.com/{handle}", kw.pop("name", f"Maker {n}"),
                                      kw.pop("bio", "comics every week"),
                                      kw.pop("links", [f"https://www.patreon.com/{handle}"]), **kw)


def personal(c, extra=""):
    return f"Hey {c['display_name']}, loved the panel you posted on {c['handle']} this week {extra}. Want a spot on my site?"


def approve_and_send(svc, aid, c, platform="x", text=None):
    svc.outreach.approve_person(c["id"])
    it = svc.outreach.draft(c["id"], aid, platform, text or personal(c))
    svc.queue.decide(it["id"], True)
    svc.test["clock"].advance(1)
    return svc.outreach.send(it["id"])


# ---------- detection ----------
def test_detects_each_subscription_kind():
    cases = {"patreon": ["https://patreon.com/neon"], "onlyfans": ["https://onlyfans.com/neon"],
             "kofi": ["https://ko-fi.com/neon"], "bmc": ["https://buymeacoffee.com/neon"],
             "x_subs": ["https://x.com/neon/creator-subscriptions"],
             "youtube_members": ["https://www.youtube.com/@neon/join"]}
    for k, links in cases.items():
        assert k in classify("", links)["sub_platforms"], k
    assert "twitch_subs" in classify("sub to the channel for emotes", [], platform="twitch")["sub_platforms"]
    assert classify("just vibes", ["https://example.com"])["sub_platforms"] == []


def test_musician_detection_and_public_estimate():
    c = classify("producer + singer", ["https://patreon.com/a", "https://open.spotify.com/artist/xyz"],
                 text="Join 2.4k patrons")
    assert c["musician"] and c["sub_estimate"] == {"count": 2400, "what": "patrons"}
    for link in ("https://soundcloud.com/a", "https://a.bandcamp.com/album/b", "https://music.apple.com/us/artist/a/1"):
        assert classify("", ["https://patreon.com/a", link])["musician"], link
    assert not classify("comic artist", ["https://patreon.com/a"])["musician"]


def test_musicians_toggle(tmp_path):
    svc, aid = setup(tmp_path)
    m = creator(svc, 1, bio="rapper and producer")
    assert m and m["musician"]
    svc.outreach.save_settings({"include_musicians": False})
    assert svc.outreach.review_list() == []
    assert creator(svc, 2, bio="singer songwriter") is None
    assert creator(svc, 3) is not None                           # non-musicians still found
    svc.outreach.save_settings({"include_musicians": True})
    assert {c["handle"] for c in svc.outreach.review_list()} == {"maker1", "maker3"}


def test_review_list_shows_link_platform_reason_and_estimate(tmp_path):
    svc, aid = setup(tmp_path)
    creator(svc, 1, links=["https://patreon.com/maker1"], text="312 paid members")
    row = svc.outreach.review_list()[0]
    assert row["url"] == "https://x.com/maker1" and row["platform"] == "x"
    assert "Patreon" in row["reason"] and row["sub_estimate"]["count"] == 312
    assert row["status"] == "new" and row["dnc"] is None


# ---------- approval gating ----------
def test_nothing_sends_without_person_and_message_approval(tmp_path):
    svc, aid = setup(tmp_path)
    c = creator(svc, 1)
    with pytest.raises(OutreachBlocked, match="approved this person"):
        svc.outreach.draft(c["id"], aid, "x", personal(c))
    svc.outreach.approve_person(c["id"])
    it = svc.outreach.draft(c["id"], aid, "x", personal(c))
    assert it["status"] == "pending" and it["kind"] == "outreach_dm"
    with pytest.raises(OutreachBlocked, match="exact message"):
        svc.outreach.send(it["id"])                               # draft not approved yet
    assert not [x for x in svc.test["driver"].calls if x[0] == "dm"]
    svc.queue.decide(it["id"], True)
    assert svc.queue.items[it["id"]]["status"] == "scheduled"
    sent = svc.outreach.send(it["id"])
    assert sent["status"] == "sent"
    assert [x[0] for x in svc.test["driver"].calls].count("dm") == 1


def test_auto_approve_posts_never_covers_outreach(tmp_path):
    svc, aid = setup(tmp_path)
    svc.profiles.update(aid, {"auto_approve_posts": True})
    svc.profiles.set_site(aid, "x", posted_once=True)
    c = creator(svc, 1)
    svc.outreach.approve_person(c["id"])
    it = svc.outreach.draft(c["id"], aid, "x", personal(c))
    assert it["status"] == "pending"
    assert not [x for x in svc.test["driver"].calls if x[0] == "dm"]


def test_editing_an_approved_message_voids_the_approval(tmp_path):
    svc, aid = setup(tmp_path)
    c = creator(svc, 1)
    svc.outreach.approve_person(c["id"])
    it = svc.outreach.draft(c["id"], aid, "x", personal(c))
    svc.queue.decide(it["id"], True)
    svc.queue.items[it["id"]]["text"] += " also check out this crypto"
    with pytest.raises(OutreachBlocked, match="exact message"):
        svc.outreach.send(it["id"])


def test_denied_draft_sends_nothing(tmp_path):
    svc, aid = setup(tmp_path)
    c = creator(svc, 1)
    svc.outreach.approve_person(c["id"])
    it = svc.outreach.draft(c["id"], aid, "x", personal(c))
    svc.queue.decide(it["id"], False)
    svc.outreach.tick()
    assert not [x for x in svc.test["driver"].calls if x[0] == "dm"]
    assert svc.outreach.get(c["id"])["status"] == "approved"


def test_drafts_must_be_personal_not_copy_paste(tmp_path):
    svc, aid = setup(tmp_path)
    a, b = creator(svc, 1), creator(svc, 2)
    svc.outreach.approve_person(b["id"])
    with pytest.raises(OutreachBlocked, match="personalized"):
        svc.outreach.draft(b["id"], aid, "x", "Hey! Join my site, it's great.")
    approve_and_send(svc, aid, a)
    svc.test["clock"].advance(3600)
    with pytest.raises(OutreachBlocked, match="too close"):
        svc.outreach.draft(b["id"], aid, "x", personal(b))       # same template, name swapped
    ok = svc.outreach.draft(b["id"], aid, "x",
                            f"{b['display_name']}! Your Sunday sketch streams got me. I run a small art space; you'd fit.")
    assert ok["status"] == "pending"


# ---------- one invite ever, deduped ----------
def test_one_invite_per_person_ever_deduped_across_platforms(tmp_path):
    svc, aid = setup(tmp_path)
    c = creator(svc, 1, links=["https://www.patreon.com/neonkat"], handle="neonkat_x")
    same = svc.outreach.add_candidate("instagram", "neonkat.art", "https://www.instagram.com/neonkat.art/",
                                      "Neon Kat", "art", ["https://patreon.com/neonkat"])
    assert same["id"] == c["id"]                                  # merged, not a second entry
    assert len(svc.outreach.candidates()) == 1 and "instagram" in same["also_on"]
    approve_and_send(svc, aid, c)
    svc.test["clock"].advance(DAY)
    svc.outreach._update(c["id"], status="approved")
    with pytest.raises(OutreachBlocked, match="one invite per person"):
        svc.outreach.draft(c["id"], aid, "instagram", f"Hi Neon Kat, it's me again from instagram about neonkat_x")


def test_second_draft_while_one_waits_is_refused(tmp_path):
    svc, aid = setup(tmp_path)
    c = creator(svc, 1)
    svc.outreach.approve_person(c["id"])
    svc.outreach.draft(c["id"], aid, "x", personal(c))
    with pytest.raises(OutreachBlocked, match="already waiting"):
        svc.outreach.draft(c["id"], aid, "instagram", personal(c, "again"))


def test_identity_keys_normalize_hosts_and_handles():
    a = identity_keys("x", "@Neon", "https://twitter.com/Neon/status/1", ["https://www.patreon.com/c/NeonKat"])
    assert a == ["patreon.com/neonkat", "x.com/neon"]


# ---------- follow-ups ----------
def test_no_follow_ups_by_default_and_at_most_one(tmp_path):
    svc, aid = setup(tmp_path)
    c = creator(svc, 1)
    approve_and_send(svc, aid, c)
    svc.outreach._update(c["id"], status="approved")
    svc.test["clock"].advance(6 * DAY)
    fu = f"{c['display_name']}, just a quick nudge on that invite about your weekly panels, no pressure at all."
    with pytest.raises(OutreachBlocked, match="follow-ups are off"):
        svc.outreach.draft(c["id"], aid, "x", fu, kind="followup")
    svc.outreach.save_settings({"followups_enabled": True})
    it = svc.outreach.draft(c["id"], aid, "x", fu, kind="followup")
    svc.queue.decide(it["id"], True)
    assert svc.outreach.send(it["id"])["status"] == "sent"
    svc.outreach._update(c["id"], status="approved")
    with pytest.raises(OutreachBlocked, match="already followed up"):
        svc.outreach.draft(c["id"], aid, "x", fu + " one more", kind="followup")


def test_follow_up_not_too_soon_and_not_after_reply(tmp_path):
    svc, aid = setup(tmp_path)
    svc.outreach.save_settings({"followups_enabled": True})
    c = creator(svc, 1)
    approve_and_send(svc, aid, c)
    svc.outreach._update(c["id"], status="approved")
    with pytest.raises(OutreachBlocked, match="too soon"):
        svc.outreach.draft(c["id"], aid, "x", f"{c['handle']} nudge about the panels", kind="followup")
    svc.outreach.record_response(c["id"], "replied", "maybe, tell me more")
    svc.test["clock"].advance(6 * DAY)
    svc.outreach._update(c["id"], status="approved")
    with pytest.raises(OutreachBlocked, match="replied"):
        svc.outreach.draft(c["id"], aid, "x", f"{c['handle']} nudge about the panels", kind="followup")


# ---------- do-not-contact ----------
@pytest.mark.parametrize("kind,text", [("declined", ""), ("blocked", ""), ("stop", ""), ("replied", "STOP"),
                                       ("replied", "no thanks"), ("replied", "not interested lol")])
def test_do_not_contact_is_permanent(tmp_path, kind, text):
    svc, aid = setup(tmp_path)
    c = creator(svc, 1)
    approve_and_send(svc, aid, c)
    svc.outreach.record_response(c["id"], kind, text)
    assert svc.outreach.is_dnc(c["keys"])
    assert not hasattr(svc.outreach, "remove_dnc")
    with pytest.raises(OutreachBlocked, match="do-not-contact"):
        svc.outreach.approve_person(c["id"])
    svc.outreach.save_settings({"invite_url": INVITE, "followups_enabled": True, "dnc": {}})
    assert svc.outreach.is_dnc(c["keys"])
    # the same person found again on another site is still blocked
    again = svc.outreach.add_candidate("instagram", "other", "https://instagram.com/other", "Maker 1", "",
                                       ["https://patreon.com/maker1"])
    assert svc.outreach.review_list()[0]["dnc"]
    with pytest.raises(OutreachBlocked):
        svc.outreach.draft(again["id"], aid, "instagram", "Maker 1 hi")


def test_no_answer_in_14_days_goes_on_do_not_contact(tmp_path):
    svc, aid = setup(tmp_path)
    c = creator(svc, 1)
    approve_and_send(svc, aid, c)
    svc.test["clock"].advance(13 * DAY)
    assert svc.outreach.sweep() == 0
    svc.test["clock"].advance(DAY)
    assert svc.outreach.sweep() == 1
    assert svc.outreach.is_dnc(c["keys"]) == "no_answer_14d"
    assert svc.outreach.save_settings({"reply_window_days": 99})["reply_window_days"] == 14


def test_a_send_is_rechecked_against_do_not_contact(tmp_path):
    svc, aid = setup(tmp_path)
    c = creator(svc, 1)
    svc.outreach.approve_person(c["id"])
    it = svc.outreach.draft(c["id"], aid, "x", personal(c))
    svc.queue.decide(it["id"], True)
    svc.outreach.add_dnc(c["keys"], "stop")
    svc.test["clock"].advance(60)
    svc.outreach.tick()
    assert svc.queue.items[it["id"]]["status"] == "blocked"
    assert not [x for x in svc.test["driver"].calls if x[0] == "dm"]


# ---------- caps and spacing ----------
def test_daily_cap_default_10_max_25(tmp_path):
    svc, aid = setup(tmp_path)
    assert svc.outreach.settings()["daily_cap"] == 10
    assert svc.outreach.save_settings({"daily_cap": 500})["daily_cap"] == CAP_MAX == 25
    assert svc.outreach.save_settings({"daily_cap": 0})["daily_cap"] == 1
    svc.outreach.save_settings({"daily_cap": 10})
    styles = ["loved {d}'s ink work", "{d}, your zine series is wild", "{d} the color palettes hit",
              "big fan of {d}'s process vids", "{d}: the dragon sketches!", "your storyboards, {d}, are clean",
              "{d} that mech design thread", "hey {d}, the lettering tutorial helped me", "{d} the cozy cafe series",
              "{d}, saw the charity stream art", "{d} love the pixel tilesets"]
    sent = 0
    for i, st in enumerate(styles):
        c = creator(svc, i)
        svc.outreach.approve_person(c["id"])
        it = svc.outreach.draft(c["id"], aid, "x", st.format(d=c["display_name"]) + f" #{i * 7919}")
        svc.queue.decide(it["id"], True)
        svc.test["clock"].advance(30 * 60)                       # past any spacing
        try:
            svc.outreach.send(it["id"])
            sent += 1
        except OutreachBlocked as e:
            assert "daily cap" in str(e)
            last = it
    assert sent == 10 and svc.outreach.sent_today(aid, "x") == 10
    svc.test["clock"].advance(DAY)
    assert svc.outreach.send(last["id"])["status"] == "sent"


def test_cap_is_per_account(tmp_path):
    svc, aid = setup(tmp_path)
    svc.outreach.save_settings({"daily_cap": 1})
    a, b = creator(svc, 1), creator(svc, 2)
    approve_and_send(svc, aid, a, "x")
    svc.test["clock"].advance(3600)
    r = approve_and_send(svc, aid, b, "instagram",
                         f"{b['display_name']}, your gouache landscapes on insta are something else; my site has a spot.")
    assert r["status"] == "sent"


def test_randomized_spacing_between_messages(tmp_path):
    svc, aid = setup(tmp_path)
    a, b = creator(svc, 1), creator(svc, 2)
    approve_and_send(svc, aid, a)
    gap = svc.outreach._pacing()[f"{aid}:x"]["next_ok"] - svc.test["clock"]()
    s = svc.outreach.settings()
    assert s["min_gap_min"] * 60 <= gap <= s["max_gap_min"] * 60
    svc.outreach.approve_person(b["id"])
    it = svc.outreach.draft(b["id"], aid, "x", f"{b['display_name']} your sketchbook tours are the best thing on my feed")
    svc.queue.decide(it["id"], True)
    with pytest.raises(OutreachBlocked, match="spacing"):
        svc.outreach.send(it["id"])
    svc.outreach.tick()                                           # tick reschedules instead of failing
    assert svc.queue.items[it["id"]]["status"] == "scheduled"
    svc.test["clock"].advance(gap + 1)
    assert svc.outreach.tick()[0]["status"] == "sent"


def test_rate_limited_site_pauses_the_account_for_a_day(tmp_path):
    svc, aid = setup(tmp_path, driver=StubDriver({"dm": RateLimited("429")}))
    c = creator(svc, 1)
    r = approve_and_send(svc, aid, c)
    assert r["status"] == "scheduled"
    assert svc.outreach._pacing()[f"{aid}:x"]["paused_until"] > svc.test["clock"]() + DAY - 5
    assert svc.outreach.contacts() == []


# ---------- disclosure / opt-out / invite URL ----------
def test_every_message_discloses_ai_and_has_an_opt_out(tmp_path):
    t = finalize("Hi Neon, love the comics", "Scout", INVITE)
    assert "AI agent" in t and "Reply STOP" in t and INVITE in t
    svc, aid = setup(tmp_path)
    c = creator(svc, 1)
    svc.outreach.approve_person(c["id"])
    it = svc.outreach.draft(c["id"], aid, "x", personal(c))
    assert "AI agent" in it["text"] and "Reply STOP" in it["text"] and INVITE in it["text"]
    svc.queue.decide(it["id"], True)
    # even an approved message without the disclosure can't go out
    item = svc.queue.items[it["id"]]
    item["text"] = personal(c) + " " + INVITE
    svc.outreach._update(c["id"], approved_hash=__import__("toxicai.socials.outreach", fromlist=["x"]).msg_hash(item["text"]))
    with pytest.raises(OutreachBlocked, match="AI agent"):
        svc.outreach.send(it["id"])


def test_grim_editing_a_draft_keeps_disclosure_and_opt_out(tmp_path):
    svc, aid = setup(tmp_path)
    c = creator(svc, 1)
    svc.outreach.approve_person(c["id"])
    it = svc.outreach.draft(c["id"], aid, "x", personal(c))
    edited = svc.queue.edit(it["id"], f"Yo {c['display_name']}, shorter version")
    assert "AI agent" in edited["text"] and "Reply STOP" in edited["text"] and INVITE in edited["text"]
    svc.queue.decide(it["id"], True)
    assert svc.outreach.send(it["id"])["status"] == "sent"


def test_invite_url_is_a_setting_and_must_be_https(tmp_path):
    svc, aid = setup(tmp_path)
    svc.outreach.save_settings({"invite_url": ""})
    c = creator(svc, 1)
    svc.outreach.approve_person(c["id"])
    with pytest.raises(OutreachBlocked, match="invite URL"):
        svc.outreach.draft(c["id"], aid, "x", personal(c))
    with pytest.raises(ValueError):
        svc.outreach.save_settings({"invite_url": "http://insecure.example"})
    src = open(__import__("toxicai.socials.outreach", fromlist=["x"]).__file__).read()
    assert "grim-virus.example" not in src


# ---------- discovery reads public pages only ----------
def test_discover_uses_public_search_and_skips_blocked_pages(tmp_path):
    hits = {"q": [{"url": "https://www.patreon.com/neonkat", "title": "Neon Kat", "snippet": "comics"},
                  {"url": "http://insecure.example/x", "title": "nope"},
                  {"url": "https://ko-fi.com/blocked", "title": "Blocked"}]}
    pages = {"https://www.patreon.com/neonkat": {"text": "Neon Kat is creating comics. 1,024 paid members "
                                                         "https://x.com/neonkat https://patreon.com/neonkat"},
             "https://ko-fi.com/blocked": {"error": "robots"}}
    svc, aid = setup(tmp_path, search_fn=lambda q: hits["q"], read_fn=lambda u: pages.get(u, {"error": "x"}))
    svc.outreach.save_settings({"queries": ["q"]})
    r = svc.outreach.discover(aid)
    assert len(r["added"]) == 1
    c = svc.outreach.review_list()[0]
    assert c["platform"] == "patreon" and c["sub_estimate"]["count"] == 1024 and "x.com/neonkat" in c["keys"]
    assert set(c) >= {"url", "platform", "reason", "sub_estimate"}
    assert not [x for x in svc.test["driver"].calls if x[0] in ("dm", "post", "login")]


# ---------- HTTP ----------
def test_http_is_local_only_and_runs_the_full_flow(tmp_path):
    from fastapi import FastAPI
    from fastapi.testclient import TestClient
    from toxicai.socials.api import router

    svc, aid = setup(tmp_path)
    app = FastAPI()
    app.include_router(router(None, service=svc))
    remote = TestClient(app, client=("203.0.113.5", 4000))
    assert remote.get("/api/outreach").status_code == 403
    assert remote.get(f"/api/socials/{aid}").status_code == 403
    c = TestClient(app, client=("127.0.0.1", 4000))
    assert c.get(f"/api/socials/{aid}").json()["sites"]["x"]["status"] == "active"
    r = c.put(f"/api/socials/{aid}", json={"password": "hunter2", "bio": "hi"}).json()
    assert "password" not in str(r) and "hunter2" not in str(r)
    cand = c.post("/api/outreach/candidates", json={"platform": "x", "handle": "neonkat", "url": "https://x.com/neonkat",
                                                    "display_name": "Neon Kat", "links": ["https://patreon.com/neonkat"]}).json()
    assert c.post(f"/api/outreach/{cand['id']}/draft", json={"agent": aid, "platform": "x",
                                                             "text": "Neon Kat hi"}).status_code == 409
    c.post(f"/api/outreach/{cand['id']}/person", json={"approve": True})
    it = c.post(f"/api/outreach/{cand['id']}/draft", json={"agent": aid, "platform": "x",
                                                           "text": "Neon Kat, your comic about the moth was perfect"}).json()
    assert [p["id"] for p in c.get("/api/social-approvals").json()["pending"]] == [it["id"]]
    assert not [x for x in svc.test["driver"].calls if x[0] == "dm"]
    svc._ticker = object()                                         # no background thread in tests
    assert c.post(f"/api/social-approvals/{it['id']}", json={"approve": True}).json()["status"] == "scheduled"
    assert c.put("/api/outreach/settings", json={"daily_cap": 99}).json()["daily_cap"] == 25
