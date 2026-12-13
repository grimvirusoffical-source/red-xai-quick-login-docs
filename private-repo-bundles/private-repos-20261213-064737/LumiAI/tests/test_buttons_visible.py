"""Primary buttons are painted the first time a page is shown.

The old panel fade started at opacity 0. On macOS Electron that first frame
could stick until the next click, so the buttons looked missing.
"""
import shutil
import socket
import subprocess
import threading
import time
import urllib.request
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[1]

PAINTED = """
(selector) => {
  const el = document.querySelector(selector);
  if (!el) return { ok: false, reason: "missing", selector };
  const rect = el.getBoundingClientRect();
  let node = el;
  while (node && node.nodeType === 1) {
    const style = getComputedStyle(node);
    if (style.display === "none") return { ok: false, reason: "display", selector, id: node.id || node.tagName };
    if (style.visibility === "hidden" || style.visibility === "collapse") {
      return { ok: false, reason: "visibility", selector, id: node.id || node.tagName };
    }
    const opacity = parseFloat(style.opacity);
    const selfDisabled = node === el && !!el.disabled;
    if (selfDisabled) {
      if (!(opacity > 0)) return { ok: false, reason: "disabled-opacity", selector, opacity };
    } else if (!(opacity >= 0.9)) {
      return { ok: false, reason: "opacity", selector, opacity, id: node.id || node.tagName };
    }
    node = node.parentElement;
  }
  if (rect.width <= 2 || rect.height <= 2) {
    return { ok: false, reason: "size", selector, width: rect.width, height: rect.height };
  }
  return { ok: true, selector, width: rect.width, height: rect.height, disabled: !!el.disabled };
}
"""

PAGES = (
    ("chat", ("#chatGo",)),
    ("image", ("#imgGo",)),
    ("anime", ("#go",)),
    ("video", ("#vidGo",)),
    ("audio", ("#audGo",)),
    ("cloud", ("#saveCompute",)),
    ("settings", ("#cfConnect", "#updSaveToken", "#updCheck", "#lcSignIn", "#saveSettings")),
)


def test_pages_do_not_fade_buttons_in_from_zero():
    css = (ROOT / "backend/toxicai/web/style.css").read_text()
    assert "@keyframes fade" not in css
    assert "animation:fade" not in css
    topbar = css.split(".topbar{", 1)[1].split("}", 1)[0]
    assert "backdrop-filter" not in topbar
    tokens = (ROOT / "backend/toxicai/web/tokens.css").read_text()
    assert "opacity:1" in tokens
    assert "animation:none" in tokens
    reviews = (ROOT / "backend/toxicai/web/vtuber/reviews.css").read_text()
    header = reviews.split("header.top{", 1)[1].split("}", 1)[0]
    assert "backdrop-filter" not in header
    main = (ROOT / "desktop/main.js").read_text()
    prefs = main.split("webPreferences", 1)[1].split("}", 1)[0]
    assert "backgroundThrottling: false" in prefs
    assert "CalculateNativeWinOcclusion" in main


@pytest.mark.skipif(not shutil.which("node"), reason="node not installed")
def test_desktop_shell_parses():
    node = shutil.which("node")
    for name in ("main.js", "private-browser.js"):
        subprocess.run([node, "--check", str(ROOT / "desktop" / name)], check=True)


def _free_port():
    sock = socket.socket()
    sock.bind(("127.0.0.1", 0))
    port = sock.getsockname()[1]
    sock.close()
    return port


@pytest.fixture(scope="module")
def ui_origin(tmp_path_factory):
    import uvicorn
    from toxicai.context import AppContext
    from toxicai.server import create_app

    home = tmp_path_factory.mktemp("buttons")
    app = create_app(AppContext(home / "data"))
    port = _free_port()
    server = uvicorn.Server(uvicorn.Config(app, host="127.0.0.1", port=port, log_level="warning"))
    thread = threading.Thread(target=server.run, daemon=True)
    thread.start()
    origin = f"http://127.0.0.1:{port}"
    deadline = time.time() + 20
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(origin + "/api/health", timeout=1) as response:
                if response.status == 200:
                    break
        except Exception:
            time.sleep(0.05)
    else:
        server.should_exit = True
        raise RuntimeError("UI server did not start")
    yield origin
    server.should_exit = True
    thread.join(timeout=5)


@pytest.fixture(scope="module")
def browser():
    pytest.importorskip("playwright.sync_api")
    from playwright.sync_api import sync_playwright

    pw = sync_playwright().start()
    launch_error = None
    launched = None
    for kwargs in (
        {"channel": "chrome", "headless": True, "args": ["--no-sandbox", "--disable-dev-shm-usage"]},
        {"headless": True, "args": ["--no-sandbox", "--disable-dev-shm-usage"]},
    ):
        try:
            launched = pw.chromium.launch(**kwargs)
            break
        except Exception as exc:
            launch_error = exc
    if launched is None:
        pw.stop()
        pytest.fail(f"Playwright could not launch a browser: {launch_error}")
    yield launched
    launched.close()
    pw.stop()


def _assert_painted(page, selector):
    result = page.evaluate(PAINTED, selector)
    assert result["ok"], result


def test_primary_buttons_are_visible_on_first_paint(ui_origin, browser):
    page = browser.new_page(viewport={"width": 1400, "height": 900})
    page.goto(ui_origin + "/", wait_until="load")
    for selector in ("#tabs button[data-tab='dashboard']", "[data-go='chat']", "#dashVtuber"):
        _assert_painted(page, selector)
    for tab, buttons in PAGES:
        page.click(f"#tabs button[data-tab='{tab}']")
        for selector in buttons:
            _assert_painted(page, selector)
    page.goto(ui_origin + "/vtuber/connections", wait_until="load")
    _assert_painted(page, "#findBtn")
    page.close()
