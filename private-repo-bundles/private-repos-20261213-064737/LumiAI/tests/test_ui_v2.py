"""UI v2: one design system, one sidebar, merged duplicates, every original control kept."""
import re
import subprocess
from pathlib import Path

WEB = Path(__file__).resolve().parents[1] / "backend" / "toxicai" / "web"
ROOT = Path(__file__).resolve().parents[1]


def ids(html):
    return re.findall(r'\bid="([^"]+)"', html)


def test_no_control_lost_and_no_duplicate_ids():
    old = subprocess.run(["git", "show", "915a1a8:backend/toxicai/web/index.html"], cwd=ROOT, capture_output=True,
                         text=True)
    new = (WEB / "index.html").read_text()
    if old.returncode == 0:
        missing = set(ids(old.stdout)) - set(ids(new))
        assert not missing, missing
    dup = {i for i in ids(new) if ids(new).count(i) > 1}
    assert not dup, dup


def test_single_nav_entry_per_page():
    html = (WEB / "index.html").read_text()
    tabs = re.findall(r'data-tab="([^"]+)"', html)
    assert len(tabs) == len(set(tabs))
    for t in ("dashboard", "chat", "image", "anime", "video", "audio", "crawl", "train", "models", "compare",
              "cloud", "storage", "library", "settings"):
        assert t in tabs and f'id="tab-{t}"' in html
    for href in ("/vtuber/reviews", "/vtuber/looks", "/vtuber/connections"):
        assert html.count(f'class="navlink" href="{href}"') == 1


def test_merges():
    html = (WEB / "index.html").read_text()
    settings = re.search(r'<section id="tab-settings".*?</section>', html, re.S).group(0)
    models = re.search(r'<section id="tab-models".*?</section>', html, re.S).group(0)
    cloud = re.search(r'<section id="tab-cloud".*?</section>', html, re.S).group(0)
    train = re.search(r'<section id="tab-train".*?</section>', html, re.S).group(0)
    # downloads: one card on Models, none in Settings
    assert 'id="modelList"' in models and 'id="mdDownloads"' in models and 'id="modelList"' not in settings
    # cloud compute key lives with the other cloud connections
    assert 'id="cloudKey"' in cloud and 'id="cloudKey"' not in settings
    # data intake on Train
    assert 'id="mdDrop"' in train and 'id="mdImport"' in train and 'id="mdDrop"' not in models
    # sub-pages: header navs replaced by the shared sidebar
    for f in ("reviews.html", "looks.html", "connections.html"):
        s = (WEB / f).read_text()
        assert "/ui/vtuber/nav.js" in s and "/ui/tokens.css" in s and "<nav>" not in s
    # one stream key: VTuber RTMP falls back to the Twitch key saved in Connections
    assert "saved Twitch key" in (WEB / "vtuber.html").read_text()


def test_design_tokens_shared():
    css = (WEB / "style.css").read_text()
    assert '@import url("tokens.css")' in css
    tok = (WEB / "tokens.css").read_text()
    assert "--accent:#9b5cff" in tok and "--font:" in tok
    assert "--green" not in css      # old neon-green theme is gone
