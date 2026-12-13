"""Reviews/VTuber header buttons must not be captured by the tab switcher (blank-page bug)."""
import re
from pathlib import Path

WEB = Path(__file__).resolve().parents[1] / "backend" / "toxicai" / "web"


def test_tab_switcher_only_binds_data_tab_buttons():
    js = (WEB / "app.js").read_text()
    assert '$$("#tabs button").forEach' not in js
    assert '$$("#tabs button[data-tab]").forEach(b => b.onclick' in js


def test_reviews_and_vtuber_buttons_have_handlers_and_no_data_tab():
    html = (WEB / "index.html").read_text()
    tag = re.search(r'<button id="vtuberBtn"[^>]*>', html).group(0)
    assert "data-tab" not in tag
    rv = re.search(r'<a class="navlink" href="/vtuber/reviews" id="reviewsBtn"', html)
    assert rv, "Reviews is a plain link in the sidebar"
    assert "openVtuber" in (WEB / "shell.js").read_text()


def test_every_data_tab_has_a_panel():
    html = (WEB / "index.html").read_text()
    for tab in re.findall(r'data-tab="([^"]+)"', html):
        assert f'id="tab-{tab}"' in html, tab
