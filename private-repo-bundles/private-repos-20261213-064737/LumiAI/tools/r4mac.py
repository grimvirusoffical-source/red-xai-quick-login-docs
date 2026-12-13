import asyncio, json
from playwright.async_api import async_playwright
import os; B="http://127.0.0.1:7860"; O=os.path.expanduser("~/LumiAI/hotfix/r4mac_")
async def main():
  async with async_playwright() as p:
    b=await p.chromium.launch(args=["--use-angle=metal","--enable-webgl","--ignore-gpu-blocklist"])
    pg=await b.new_page(viewport={"width":1400,"height":1000})
    errs=[]; pg.on("pageerror",lambda e:errs.append(str(e)))
    await pg.goto(B+"/ui/looks.html"); await pg.wait_for_timeout(9000)
    r={}
    r["clips"]=await pg.eval_on_selector_all("#animSel option","els=>els.map(e=>e.textContent)")
    await pg.locator("#viewer").scroll_into_view_if_needed()
    await pg.screenshot(path=O+"viewer_loaded.png")
    opts=r["clips"]
    if opts:
      await pg.select_option("#animSel",index=min(1,len(opts)-1)); await pg.click("#animPlay"); await pg.wait_for_timeout(1500)
      r["anim_state"]=await pg.evaluate("window.__looks&&window.__looks.anim?window.__looks.anim.state:null")
      await pg.screenshot(path=O+"anim_playing.png")
    await pg.click("#animRest"); await pg.wait_for_timeout(800); await pg.screenshot(path=O+"anim_tpose.png")
    await pg.click("#focusBtn"); await pg.wait_for_timeout(800); await pg.screenshot(path=O+"focus.png")
    await pg.click("#cleanBtn"); await pg.wait_for_timeout(12000)
    r["cleanup"]=await pg.evaluate("window.__lastCleanup||null")
    await pg.screenshot(path=O+"cleanup.png")
    await pg.set_input_files("#rrFile",os.path.expanduser("~/LumiAI/hotfix/lying_figure.obj")); await pg.click("#rrPrep"); await pg.wait_for_timeout(8000)
    r["rerig_info"]=await pg.inner_text("#rrInfo")
    await pg.screenshot(path=O+"rerig_prep.png")
    r["errors"]=errs
    print(json.dumps(r,indent=1,default=str)[:5000])
    await b.close()
asyncio.run(main())
