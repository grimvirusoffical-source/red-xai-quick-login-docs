import asyncio
from playwright.async_api import async_playwright
async def main():
  async with async_playwright() as p:
    b=await p.chromium.launch(); pg=await b.new_page(viewport={"width":1400,"height":900}); errs=[]
    pg.on("pageerror",lambda e:errs.append(str(e)))
    await pg.goto("http://127.0.0.1:7860/ui/connections.html"); await pg.wait_for_timeout(2500)
    await pg.screenshot(path="mac_connections_browser_picker.png")
    await pg.goto("http://127.0.0.1:7860/ui/calls.html"); await pg.wait_for_timeout(2000)
    await pg.screenshot(path="mac_calls_page.png"); print("errors",errs); await b.close()
asyncio.run(main())
