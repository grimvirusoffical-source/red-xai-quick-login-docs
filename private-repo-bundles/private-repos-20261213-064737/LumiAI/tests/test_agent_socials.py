"""0.5.0 agent social profiles: private sign-up, Keychain-only logins, AI labels and the Approvals gating."""
import json
from pathlib import Path

import pytest

from toxicai import private_browser
from toxicai.socials.driver import NeedsHuman, RateLimited, StubDriver, challenge
from toxicai.socials.profiles import ensure_bio
from toxicai.socials.sites import AI_BIO_TAG, ORDER, SITES

from socials_helpers import SIGNUP_PW, activate, add_agent, make_service

ROOT = Path(__file__).resolve().parents[1]


def test_all_nine_sites_and_defaults(tmp_path):
    svc = make_service(tmp_path)
    aid = add_agent(svc)
    assert set(ORDER) == {"x", "instagram", "tiktok", "youtube", "twitch", "threads", "bluesky", "reddit", "discord"}
    prof = svc.profiles.get(aid)
    assert prof["auto_approve_posts"] is False
    assert all(not s["enabled"] and s["status"] == "off" for s in prof["sites"].values())
    assert AI_BIO_TAG in prof["bio"]


def test_bio_always_says_ai_agent_by_grim_virus(tmp_path):
    assert ensure_bio("beats and memes").endswith(AI_BIO_TAG)
    assert ensure_bio("I am an AI agent by GRIM-VIRUS here").count(AI_BIO_TAG) == 1
    long = ensure_bio("x" * 400)
    assert len(long) <= 160 and long.endswith(AI_BIO_TAG)
    svc = make_service(tmp_path)
    aid = add_agent(svc)
    svc.profiles.update(aid, {"bio": "no tag at all"})
    assert AI_BIO_TAG in svc.profiles.get(aid)["bio"]


def test_profile_fields_validate(tmp_path):
    svc = make_service(tmp_path)
    aid = add_agent(svc)
    svc.profiles.update(aid, {"display_name": "Scout", "handle": "@scout_bot", "avatar": "me.png",
                              "sites": {"x": {"enabled": True}, "bluesky": True}})
    p = svc.profiles.public(aid)
    assert p["handle"] == "scout_bot" and p["avatar"] == "me.png"
    assert p["sites"]["x"]["status"] == "not_signed_up" and p["sites"]["bluesky"]["enabled"]
    assert p["sites"]["x"]["profile_url"] == "https://x.com/scout_bot"
    with pytest.raises(ValueError):
        svc.profiles.update(aid, {"handle": "bad handle!"})
    with pytest.raises(ValueError):
        svc.profiles.update(aid, {"avatar": "../../etc/passwd.png"})


# ---------- private session for sign-up ----------
def test_signup_opens_the_sites_own_page_through_the_private_opener(tmp_path):
    svc = make_service(tmp_path)
    aid = add_agent(svc)
    with pytest.raises(ValueError):
        svc.profiles.open_signup(aid, "x")            # site must be on first
    svc.profiles.update(aid, {"sites": {"x": {"enabled": True}}})
    r = svc.profiles.open_signup(aid, "x")
    assert svc.test["opened"] == [SITES["x"]["signup"]]
    assert r["mode"] == "ephemeral"
    assert svc.profiles.get(aid)["sites"]["x"]["status"] == "signup_opened"


def test_default_opener_is_the_private_browser_and_never_the_shared_profile(tmp_path, monkeypatch):
    svc = make_service(tmp_path)
    svc.profiles.opener = None
    aid = add_agent(svc)
    svc.profiles.update(aid, {"sites": {"reddit": {"enabled": True}}})
    seen = {}

    def fake_open_login(url, **kw):
        seen["url"] = url
        plan = private_browser.plan(url, {"bundle_id": "com.google.Chrome", "name": "Chrome",
                                          "path": "/Applications/Google Chrome.app"})
        seen["argv"] = plan["argv"]
        return {"opened": True, "mode": plan["mode"], "browser": "Chrome", "argv": plan["argv"]}

    monkeypatch.setattr(private_browser, "open_login", fake_open_login)
    r = svc.profiles.open_signup(aid, "reddit")
    assert seen["url"] == "https://www.reddit.com/register/"
    assert "--incognito" in seen["argv"]
    assert r["mode"] == "private" and "argv" not in r
    # Safari / unknown browser = an ephemeral session, never the default profile
    assert private_browser.plan("https://x.com/i/flow/signup", {"bundle_id": "com.apple.Safari", "name": "Safari",
                                                                 "path": "/Applications/Safari.app"})["mode"] == "ephemeral"


def test_agent_signup_runs_only_in_an_ephemeral_session(tmp_path):
    class Persistent(StubDriver):
        ephemeral = False
    svc = make_service(tmp_path, driver=Persistent())
    aid = add_agent(svc)
    svc.profiles.update(aid, {"sites": {"x": {"enabled": True}}})
    with pytest.raises(RuntimeError, match="ephemeral"):
        svc.queue.agent_signup(aid, "x")
    src = (ROOT / "backend/toxicai/socials/driver.py").read_text()
    code = "\n".join(l for l in src.splitlines() if not l.strip().startswith("#") and "never used" not in l)
    assert "new_context(" in code and "launch_persistent_context(" not in code
    assert "user_data_dir" not in code


def test_agent_signup_keeps_logins_in_the_keychain_only(tmp_path):
    svc = make_service(tmp_path)
    aid = add_agent(svc)
    svc.profiles.update(aid, {"sites": {"x": {"enabled": True}}})
    r = svc.queue.agent_signup(aid, "x")
    drv = svc.test["driver"]
    call = [c for c in drv.calls if c[0] == "signup"][0]
    assert call[2]["has_password"] is True
    user = svc.test["secrets"].get(f"agent-social:{aid}:x", "username")
    assert user.startswith("redxverify+") and user.endswith("@gmail.com")
    assert svc.test["secrets"].get(f"agent-social:{aid}:x", "password") == SIGNUP_PW
    on_disk = "".join(p.read_text() for p in (tmp_path / "agents").rglob("*") if p.is_file())
    assert SIGNUP_PW not in on_disk and user not in on_disk
    assert svc.profiles.get(aid)["sites"]["x"]["status"] == "active"
    assert r == {"platform": "x", "status": "active"}
    assert svc.profiles.get(aid)["sites"]["x"]["ai_label"] == "on"          # X has an account-level label


def test_account_label_that_needs_settings_asks_grim(tmp_path):
    drv = StubDriver({"set_ai_label": {"ok": False, "needs_human": "settings", "detail": "turn on Automated"}})
    svc = make_service(tmp_path, driver=drv)
    aid = add_agent(svc)
    svc.profiles.update(aid, {"sites": {"x": {"enabled": True}}})
    r = svc.queue.agent_signup(aid, "x")
    assert r["kind"] == "human_step" and "AI label" in r["text"]
    assert svc.profiles.get(aid)["sites"]["x"]["ai_label"] == "pending"


def test_no_stored_signup_password_means_no_signup(tmp_path):
    svc = make_service(tmp_path)
    svc.test["secrets"].delete("site-login:default", "password")
    aid = add_agent(svc)
    svc.profiles.update(aid, {"sites": {"bluesky": {"enabled": True}}})
    with pytest.raises(ValueError, match="sign-up password"):
        svc.queue.agent_signup(aid, "bluesky")


@pytest.mark.parametrize("step", ["phone", "2fa", "captcha"])
def test_phone_2fa_or_captcha_pauses_and_asks_grim(tmp_path, step):
    svc = make_service(tmp_path, driver=StubDriver({"signup": NeedsHuman(step, "https://x.com/i/flow/signup")}))
    aid = add_agent(svc)
    svc.profiles.update(aid, {"sites": {"x": {"enabled": True}}})
    it = svc.queue.agent_signup(aid, "x")
    assert it["kind"] == "human_step" and it["status"] == "pending"
    s = svc.profiles.get(aid)["sites"]["x"]
    assert s["status"] == "needs_human" and s["needs"] == step
    assert any(i["id"] == it["id"] for i in svc.queue.pending())


def test_challenge_detection():
    assert challenge("Please verify you are human") == "captcha"
    assert challenge("Add your phone number to continue") == "phone"
    assert challenge("Enter the code from your authenticator app") == "2fa"
    assert challenge("Welcome to your timeline") is None


# ---------- approvals gating ----------
def test_browse_follow_like_run_right_away_and_are_logged(tmp_path):
    svc = make_service(tmp_path)
    aid = add_agent(svc)
    activate(svc, aid, "bluesky")
    for kind in ("browse", "follow", "like"):
        it = svc.queue.submit(aid, "bluesky", kind, target="https://bsky.app/profile/someone")
        assert it["status"] == "sent" and it["decided_by"] == "rule"
    assert [c[0] for c in svc.test["driver"].calls] == ["browse", "follow", "like"]
    assert not svc.queue.pending()
    acts = [l["action"] for l in svc.store.logs(aid, 100) if l["type"] == "social"]
    assert acts.count("auto") == 3 and acts.count("done") == 3


def test_first_post_always_waits_even_with_auto_approve(tmp_path):
    svc = make_service(tmp_path)
    aid = add_agent(svc)
    activate(svc, aid, "x")
    svc.profiles.update(aid, {"auto_approve_posts": True})
    it = svc.queue.submit(aid, "x", "post", text="hello world")
    assert it["status"] == "pending" and it["reason"] == "first post on this account"
    assert not [c for c in svc.test["driver"].calls if c[0] == "post"]
    svc.queue.decide(it["id"], True)
    assert svc.queue.items[it["id"]]["status"] == "sent"
    assert svc.profiles.get(aid)["sites"]["x"]["posted_once"] is True
    it2 = svc.queue.submit(aid, "x", "post", text="second")
    assert it2["status"] == "sent" and it2["reason"] == "auto-approve posts is on"   # covers later posts


def test_posts_wait_when_auto_approve_is_off(tmp_path):
    svc = make_service(tmp_path)
    aid = add_agent(svc)
    activate(svc, aid, "x")
    svc.profiles.set_site(aid, "x", posted_once=True)
    for kind in ("post", "reply"):
        it = svc.queue.submit(aid, "x", kind, text="hi", target="https://x.com/a/status/1")
        assert it["status"] == "pending" and it["reason"] == "auto-approve posts is off"
    assert not [c for c in svc.test["driver"].calls if c[0] in ("post", "reply")]


@pytest.mark.parametrize("kind", ["dm", "go_live"])
def test_dms_and_going_live_always_wait(tmp_path, kind):
    svc = make_service(tmp_path)
    aid = add_agent(svc)
    activate(svc, aid, "twitch")
    svc.profiles.update(aid, {"auto_approve_posts": True})
    svc.profiles.set_site(aid, "twitch", posted_once=True)
    it = svc.queue.submit(aid, "twitch", kind, text="yo", target="https://twitch.tv/someone")
    assert it["status"] == "pending"
    assert not [c for c in svc.test["driver"].calls if c[0] == kind]
    svc.queue.decide(it["id"], False)
    assert svc.queue.items[it["id"]]["status"] == "denied"
    assert not [c for c in svc.test["driver"].calls if c[0] == kind]


def test_inactive_or_disabled_sites_refuse_actions(tmp_path):
    svc = make_service(tmp_path)
    aid = add_agent(svc)
    with pytest.raises(ValueError, match="off"):
        svc.queue.submit(aid, "x", "browse", target="https://x.com")
    svc.profiles.update(aid, {"sites": {"x": {"enabled": True}}})
    with pytest.raises(ValueError, match="active"):
        svc.queue.submit(aid, "x", "browse", target="https://x.com")
    with pytest.raises(ValueError):
        svc.queue.submit(aid, "myspace", "browse")


def test_edit_only_while_pending_and_rate_limit_is_respected(tmp_path):
    svc = make_service(tmp_path, driver=StubDriver({"post": RateLimited("429")}))
    aid = add_agent(svc)
    activate(svc, aid, "threads")
    it = svc.queue.submit(aid, "threads", "post", text="draft")
    svc.queue.edit(it["id"], "better draft")
    svc.queue.decide(it["id"], True)
    done = svc.queue.items[it["id"]]
    assert done["text"] == "better draft" and done["status"] == "rate_limited"
    with pytest.raises(ValueError):
        svc.queue.edit(it["id"], "again")


def test_queue_survives_restart(tmp_path):
    svc = make_service(tmp_path)
    aid = add_agent(svc)
    activate(svc, aid, "x")
    it = svc.queue.submit(aid, "x", "dm", text="hi", target="https://x.com/someone")
    svc2 = make_service(tmp_path)
    assert [i["id"] for i in svc2.queue.pending()] == [it["id"]]
    data = json.loads((tmp_path / "agents" / "social_queue.json").read_text())
    assert data[0]["status"] == "pending"


def test_agent_tool_queues_public_actions(tmp_path):
    from toxicai.agents import tools as agent_tools
    assert "social" in agent_tools.SPECS
    svc = make_service(tmp_path)
    aid = add_agent(svc)
    activate(svc, aid, "x")

    class Mgr:
        store = svc.store
    t = agent_tools.Tools.__new__(agent_tools.Tools)
    t.mgr, t.agent, t.run_id, t.stop = Mgr(), svc.store.get(aid), "r1", None
    t.allowed = {"social"}
    t._social_service = svc
    out = t.run("social", {"action": "post", "platform": "x", "text": "gm"})
    assert "waiting for grim" in out
    out = t.run("social", {"action": "dm", "platform": "x", "text": "hey", "url": "https://x.com/a"})
    assert "waiting for grim" in out
    assert len(svc.queue.pending()) == 2
    assert "ERROR" in t.run("social", {"action": "outreach_dm", "platform": "x", "text": "x"})


def test_electron_routes_signup_pages_to_a_private_window():
    import shutil
    import subprocess
    node = shutil.which("node")
    if not node:
        pytest.skip("node not installed")
    urls = [SITES[p]["signup"] for p in ORDER if any(k in SITES[p]["signup"] for k in ("signup", "register"))]
    js = ("const p=require('./desktop/private-browser.js');"
          f"const u={json.dumps(urls)};"
          "const bad=u.filter(x=>!p.isSignIn(x));if(bad.length){console.error(bad);process.exit(1)}"
          "if(p.isSignIn('https://x.com/home'))process.exit(2)")
    subprocess.run([node, "-e", js], check=True, cwd=ROOT)
