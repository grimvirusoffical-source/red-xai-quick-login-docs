"""0.5.0 tabs: Socials, Outreach and Approvals paint their buttons on the first frame (no fade-in)."""
import json
import urllib.request
from pathlib import Path

from test_buttons_visible import PAINTED, browser, ui_origin  # noqa: F401  (fixtures)

ROOT = Path(__file__).resolve().parents[1]


def _assert_painted(page, selector):
    result = page.evaluate(PAINTED, selector)
    assert result["ok"], result


def test_new_tabs_have_no_fade_in():
    html = (ROOT / "backend/toxicai/web/agents.html").read_text()
    js = (ROOT / "backend/toxicai/web/agents-socials.js").read_text()
    for src in (html, js):
        assert "@keyframes" not in src and "animation:fade" not in src and "transition:opacity" not in src
    assert "nav.subnav button,.dtabs button{margin:0;opacity:1;visibility:visible;animation:none}" in html


def _post(origin, path, body):
    req = urllib.request.Request(origin + path, data=json.dumps(body).encode(), method="POST",
                                 headers={"Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=10) as r:
        return json.loads(r.read())


def test_socials_outreach_and_approvals_buttons_are_visible(ui_origin, browser):  # noqa: F811
    _post(ui_origin, "/api/agents/kill", {"on": False})
    agent = _post(ui_origin, "/api/agents", {"name": "UI Scout", "goal": "test", "schedule": {"kind": "manual"},
                                             "start": False})
    page = browser.new_page(viewport={"width": 1400, "height": 900})
    page.goto(ui_origin + "/vtuber/agents", wait_until="load")
    for sel in ("#viewtabs button[data-view='agents']", "#tabOutreach", "#tabApprovals"):
        _assert_painted(page, sel)
    page.click(f".agent[data-id='{agent['id']}']")
    page.wait_for_selector("#dtabSocials:visible")
    page.click("#dtabSocials")
    page.wait_for_selector("#spSites .site")
    for sel in ("#spSave", "#spAuto", "#spSites [data-en='x']"):
        _assert_painted(page, sel)
    assert page.is_checked("#spAuto") is False
    page.click("#tabOutreach")
    assert not page.is_visible("main.ag") and page.is_visible("#view-outreach")
    for sel in ("#orSave", "#orDiscover", "#orMusicians", "#orCap"):
        _assert_painted(page, sel)
    page.click("#tabApprovals")
    assert not page.is_visible("#view-outreach") and page.is_visible("#view-approvals")
    _assert_painted(page, "#saRefresh")
    page.close()
