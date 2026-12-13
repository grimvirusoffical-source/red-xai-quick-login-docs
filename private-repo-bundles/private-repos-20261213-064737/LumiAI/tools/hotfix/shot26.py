import sys
from playwright.sync_api import sync_playwright
name = sys.argv[1] if len(sys.argv) > 1 else "train"
with sync_playwright() as p:
    b = p.chromium.launch(headless=True)
    pg = b.new_page(viewport={"width": 1440, "height": 1000})
    pg.goto("http://127.0.0.1:7860/vtuber/training", wait_until="load"); pg.wait_for_timeout(4000)
    pg.screenshot(path=f"shots26/{name}.png", full_page=True)
    b.close()
