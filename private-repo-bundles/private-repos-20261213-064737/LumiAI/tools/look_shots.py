import json, sys
from playwright.sync_api import sync_playwright
LOOK, O, TAG = sys.argv[1], sys.argv[2], sys.argv[3]
EVIL = len(sys.argv) > 4
with sync_playwright() as p:
    b = p.chromium.launch(headless=True, args=["--ignore-gpu-blocklist","--enable-webgl","--use-angle=metal"])
    pg = b.new_page(viewport={"width": 1280, "height": 720})
    logs = []; pg.on("pageerror", lambda e: logs.append("ERR " + str(e)))
    pg.goto("http://127.0.0.1:7860/ui/stage.html?fps=30&obs=1", wait_until="load")
    pg.wait_for_function("window.__stage && window.__stage.loaded", timeout=60000)
    pg.evaluate("""(async()=>{const m=await import('/ui/vtuber/avatar3d.js'); const lib=await (await fetch('/api/vtuber/library')).json();
       const l=lib.looks.find(x=>x.id==='%s'); window.__stage.look='%s'; await window.__stage.av.load(m.lookUrl(l), 'full');})()""" % (LOOK, LOOK))
    pg.wait_for_timeout(4000)
    print(sorted(k for k in pg.evaluate("Object.keys(window.__stage.av)")))
    if EVIL:
        pg.evaluate("window.__stage.av.setEvil && window.__stage.av.setEvil(true)"); pg.wait_for_timeout(500)
    pg.screenshot(path=f"{O}/{TAG}_front.png")
    print(logs[-5:]); b.close()
