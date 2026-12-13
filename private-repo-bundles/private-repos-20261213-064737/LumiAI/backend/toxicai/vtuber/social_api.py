"""HTTP API for the Connections hub: /api/vtuber/social/*."""
from __future__ import annotations

import asyncio
from pathlib import Path

from fastapi import APIRouter, HTTPException, Request


def router(ctx) -> APIRouter:
    r = APIRouter()

    def soc():
        return ctx.vtuber().social()

    def run(fn, *a):
        try:
            return fn(*a)
        except HTTPException:
            raise
        except Exception as e:
            raise HTTPException(400, str(e)[:600])

    async def body(request):
        try:
            return await request.json()
        except Exception:
            return {}

    def browsers():
        b = ctx.vtuber()
        if getattr(b, "_browsers", None) is None:
            from .browsers import Browsers
            b._browsers = Browsers(Path(b.root))
        return b._browsers

    def finder():
        b = ctx.vtuber()
        if getattr(b, "_finder", None) is None:
            from .social_find import Finder
            b._finder = Finder(soc(), b.youtube(), browsers())
        return b._finder

    @r.get("/api/vtuber/browsers")
    def browsers_get():
        return run(browsers().settings)

    @r.put("/api/vtuber/browsers")
    async def browsers_put(request: Request):
        return run(browsers().choose, (await body(request)).get("browser", ""))

    @r.post("/api/vtuber/social/find")
    async def find_start(request: Request):
        return run(finder().start, (await body(request)).get("platforms"))

    @r.get("/api/vtuber/social/find")
    def find_status():
        return finder().status()

    @r.post("/api/vtuber/social/find/{p}")
    async def find_answer(p: str, request: Request):
        d = await body(request)
        f = finder()
        return run(f.skip, p) if d.get("skip") else run(f.answer, p, bool(d.get("yes")))

    @r.get("/api/vtuber/social")
    def status():
        s = run(soc().status)
        yt = run(ctx.vtuber().youtube().status)
        s["platforms"] = {"youtube": {"name": "YouTube", "api": "youtube", **yt,
                                      "manual_session": soc().session_info("youtube")}, **s["platforms"]}
        return s

    @r.post("/api/vtuber/social/{p}/client")
    async def client(p: str, request: Request):
        d = await body(request)
        return run(soc().set_client, p, d.get("client_id", ""), d.get("client_secret", ""))

    @r.post("/api/vtuber/social/{p}/token")
    async def token(p: str, request: Request):
        d = await body(request)
        return run(soc().set_token, p, d.get("access_token", ""))

    @r.post("/api/vtuber/social/twitch/stream-key")
    async def stream_key(request: Request):
        return run(soc().set_stream_key, (await body(request)).get("key", ""))

    @r.get("/api/vtuber/social/{p}/accounts")
    def accounts(p: str):
        return run(soc().accounts, p)

    @r.post("/api/vtuber/social/{p}/use")
    async def use_account(p: str, request: Request):
        return run(soc().use_account, p, str((await body(request)).get("name", "")))

    @r.post("/api/vtuber/social/twitch/fetch-key")
    def fetch_key():
        return run(soc().fetch_stream_key)

    @r.post("/api/vtuber/social/{p}/connect")
    def connect(p: str, add: bool = False):
        """OAuth in a private window of the default browser. The page opens a window only if that did not start.
        add=1: connect another account ("Stream as"); the current one stays saved as a secondary."""
        a = run(soc().begin, p, False, add)
        try:
            a.update(browsers().open(a["auth_url"]))
        except Exception as e:
            a["open_error"] = str(e)[:200]
        return a

    @r.post("/api/vtuber/social/{p}/disconnect")
    def disconnect(p: str):
        return run(soc().disconnect, p)

    @r.post("/api/vtuber/social/{p}/credentials")
    async def save_credentials(p: str, request: Request):
        """Username/password straight into the Keychain (for autofill in Lumi's own login window). Never echoed."""
        d = await body(request)
        if d.get("forget"):
            return run(soc().forget_login, p)
        return run(soc().save_login, p, str(d.get("username", "")), str(d.get("password", "")))

    @r.post("/api/vtuber/social/{p}/login")
    async def login(p: str, private: bool = False):
        """Manual login. The default opens a private window of the Mac's default browser.
        private=1 uses Lumi's own window (cookies kept for posting where there is no API)."""
        s = soc()
        spec = run(s._p, p)
        if not private:
            r = run(browsers().open, spec["login"])
            return {"platform": p, "signed_in": None, "opened_in": r.get("browser") or "private", **r}
        fut = s.in_browser_thread(s.manual_login, p)
        try:
            return await asyncio.wrap_future(fut)
        except Exception as e:
            raise HTTPException(400, f"manual login failed: {e}"[:400])

    @r.post("/api/vtuber/social/{p}/forget")
    def forget(p: str):
        s = soc()
        return run(lambda: s.in_browser_thread(s.forget_session, p).result(30))

    @r.post("/api/vtuber/social/{p}/post")
    async def post(p: str, request: Request):
        d = await body(request)
        s = soc()
        video = d.get("video")
        if video:
            v = Path(video).resolve()
            root = Path(ctx.vtuber().root).resolve()
            if root not in v.parents or not v.exists():
                raise HTTPException(400, "video must be one of Lumi AI's own review files")
            video = v
        fut = s.in_browser_thread(s.post, p, str(d.get("text", ""))[:2200], video)
        try:
            return await asyncio.wrap_future(fut)
        except Exception as e:
            raise HTTPException(400, str(e)[:600])

    @r.post("/api/vtuber/social/twitch/chat")
    async def twitch_chat(request: Request):
        d = await body(request)
        if d.get("listen"):
            acct = (soc().secrets.get_json(soc().conn("twitch"), "token") or {}).get("account") or {}
            ch = d.get("channel") or acct.get("name")
            return run(ctx.vtuber().start_chat, "twitch", ch)
        return run(soc().twitch_chat_send, str(d.get("message", "")))

    @r.post("/api/vtuber/social/twitch/stream-info")
    async def twitch_info(request: Request):
        d = await body(request)
        return run(soc().twitch_stream_info, d.get("title", ""), d.get("game_id", ""))

    @r.post("/api/vtuber/social/twitch/clip")
    def twitch_clip():
        return run(soc().twitch_clip)

    return r
