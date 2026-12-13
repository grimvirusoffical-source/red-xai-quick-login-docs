import json, sys
from playwright.sync_api import sync_playwright
O = sys.argv[1]
with sync_playwright() as p:
    b = p.chromium.launch(headless=True, args=["--ignore-gpu-blocklist","--enable-webgl","--use-angle=metal"])
    pg = b.new_page(viewport={"width": 1280, "height": 720})
    logs = []; pg.on("pageerror", lambda e: logs.append("ERR " + str(e)))
    pg.goto("http://127.0.0.1:7860/ui/stage.html?fps=30&obs=1", wait_until="load")
    pg.wait_for_function("window.__stage && window.__stage.loaded", timeout=60000)
    pg.evaluate("""(async()=>{const m=await import('/ui/vtuber/avatar3d.js'); const lib=await (await fetch('/api/vtuber/library')).json();
       const l=lib.looks.find(x=>x.id==='172b9b96041a'); await window.__stage.av.load(m.lookUrl(l), l.kind);})()""")
    pg.wait_for_timeout(3000)
    print(json.dumps(pg.evaluate("window.__stage.av.anim.fingers")))
    for pose in ["relaxed", "fist", "point", "peace", "wave"]:
        pg.evaluate(f"window.__stage.av.anim.hand('{pose}')"); pg.wait_for_timeout(1200)
        pg.screenshot(path=f"{O}/stage_fingers_{pose}.png")
    for mood in ["happy", "sad", "angry", "surprised"]:
        pg.evaluate(f"window.__stage.av.anim.mood('{mood}')"); pg.wait_for_timeout(2500)
        st = pg.evaluate("window.__stage.av.anim.state")
        print(mood, st.get("source"), st.get("mood"), round(st.get("time", 0), 2))
        pg.screenshot(path=f"{O}/stage_mood_{mood}.png")
    print(logs[-5:]); b.close()
