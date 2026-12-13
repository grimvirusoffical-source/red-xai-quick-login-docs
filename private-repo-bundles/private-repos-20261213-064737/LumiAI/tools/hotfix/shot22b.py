from playwright.sync_api import sync_playwright
from PIL import Image
with sync_playwright() as p:
    b = p.chromium.launch(headless=True)
    pg = b.new_page(viewport={"width": 1440, "height": 900})
    pg.goto("http://127.0.0.1:7860/#dashboard", wait_until="load"); pg.wait_for_timeout(3500)
    pg.screenshot(path="shots22b/dash.png")
    pg.goto("http://127.0.0.1:7860/vtuber/training", wait_until="load"); pg.wait_for_timeout(3000)
    pg.screenshot(path="shots22b/train.png", full_page=False)
    b.close()
a, c = Image.open("shots22b/dash.png"), Image.open("shots22b/train.png")
out = Image.new("RGB", (a.width, a.height + c.height), "white"); out.paste(a, (0, 0)); out.paste(c, (0, a.height))
out.save("shots22b/LumiAI_training_page.png")
