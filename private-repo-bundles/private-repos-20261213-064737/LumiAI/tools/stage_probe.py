import json, sys, time
from playwright.sync_api import sync_playwright
out = sys.argv[1]
with sync_playwright() as p:
    b = p.chromium.launch(headless=True, args=["--ignore-gpu-blocklist","--enable-webgl","--use-angle=metal",
        "--disable-background-timer-throttling","--disable-renderer-backgrounding","--disable-backgrounding-occluded-windows"])
    pg = b.new_page(viewport={"width": 1280, "height": 720})
    logs = []; pg.on("console", lambda m: logs.append(m.text)); pg.on("pageerror", lambda e: logs.append("ERR " + str(e)))
    pg.goto("http://127.0.0.1:7860/ui/stage.html?fps=30", wait_until="load")
    pg.wait_for_timeout(15000)
    s0 = pg.evaluate("({...window.__stage, av: undefined})"); t0 = time.time()
    pg.wait_for_timeout(10000)
    s1 = pg.evaluate("({...window.__stage, av: undefined})")
    fps = (s1["sent"] - s0["sent"]) / (time.time() - t0)
    gl = pg.evaluate("(()=>{const c=document.getElementById('stage');const g=c.getContext('webgl2')||c.getContext('webgl');const d=g&&g.getExtension('WEBGL_debug_renderer_info');return d?g.getParameter(d.UNMASKED_RENDERER_WEBGL):'?'})()")
    pg.screenshot(path=out)
    print(json.dumps({"fps_posted": round(fps, 1), "state": s1, "renderer": gl, "logs": logs[-8:]}, default=str)[:1500])
    b.close()
