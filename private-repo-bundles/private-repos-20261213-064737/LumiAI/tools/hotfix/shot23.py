from playwright.sync_api import sync_playwright
from PIL import Image
with sync_playwright() as p:
    b = p.chromium.launch(headless=True)
    pg = b.new_page(viewport={"width": 1440, "height": 1000})
    pg.goto("http://127.0.0.1:7860/vtuber/calls", wait_until="load"); pg.wait_for_timeout(6000)
    pg.locator("#textingCard").scroll_into_view_if_needed(); pg.wait_for_timeout(500)
    pg.locator("#textingCard").screenshot(path="shots23/card.png")
    pg.goto("http://127.0.0.1:7860/#dashboard", wait_until="load"); pg.wait_for_timeout(6000)
    pg.screenshot(path="shots23/dash.png")
    b.close()
a, c = Image.open("shots23/dash.png"), Image.open("shots23/card.png")
out = Image.new("RGB", (max(a.width, c.width), a.height + c.height), "white"); out.paste(a, (0, 0)); out.paste(c, (0, a.height))
out.save("shots23/LumiAI_texting.png")
