import sys
from playwright.sync_api import sync_playwright
out = sys.argv[1]
with sync_playwright() as p:
    b = p.chromium.launch()
    pg = b.new_page(viewport={"width": 1500, "height": 950})
    errs = []
    pg.on("pageerror", lambda e: errs.append(str(e)))
    def shot(url, name, act=None):
        pg.goto("http://127.0.0.1:7860" + url); pg.wait_for_timeout(3500)
        if act: act(); pg.wait_for_timeout(1500)
        pg.screenshot(path=f"{out}/{name}.png")
    shot("/vtuber/reviews", "LumiAI_reviews_tabs_review")
    shot("/vtuber/reviews", "LumiAI_reviews_tabs_live", lambda: pg.click("#revTabs button[data-tab=live]"))
    shot("/vtuber/reviews", "LumiAI_reviews_tabs_publish", lambda: pg.click("#revTabs button[data-tab=publish]"))
    shot("/vtuber/reviews", "LumiAI_health_panel", lambda: pg.click("#health"))
    shot("/vtuber/looks", "LumiAI_looks_generations")
    shot("/vtuber/calls", "LumiAI_prank_calls")
    shot("/vtuber/connections", "LumiAI_connections")
    # progress bar demo: saving an empty creators list is harmless? use the sitemap Apply with no file -> shows Failed reason
    pg.goto("http://127.0.0.1:7860/vtuber/calls"); pg.wait_for_timeout(2000)
    pg.fill("#to", "911"); pg.on("dialog", lambda d: d.accept()); pg.click("#callBtn"); pg.wait_for_timeout(2500)
    pg.screenshot(path=f"{out}/LumiAI_progress_failed_reason.png")
    print("page errors:", errs)
    b.close()
