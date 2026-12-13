"""HTTP for Lumi Private. Pages: /private/ (phone PWA + in-app chat), /vtuber/private (Mac owner page).
Device traffic is all end-to-end encrypted envelopes: POST /api/private/rpc and GET /api/private/events (SSE).
Owner/admin endpoints (/api/private/admin/*) answer only to this Mac itself (loopback, not via the tunnel)."""
from __future__ import annotations

import asyncio
import json
import queue
from pathlib import Path

from fastapi import APIRouter, HTTPException, Request
from fastapi.responses import FileResponse, Response, StreamingResponse

WEB = Path(__file__).resolve().parent.parent / "web"
PWEB = WEB / "private"
PROXY_HEADERS = ("x-lumi-public", "cf-access-jwt-assertion", "cf-connecting-ip", "cf-ray", "cf-visitor",
                 "x-forwarded-for", "x-forwarded-host", "forwarded", "cdn-loop", "x-real-ip")


def is_local(request: Request) -> bool:
    host = (request.client.host if request.client else "") or ""
    if host not in ("127.0.0.1", "::1", "localhost"):
        return False
    return not any(h in request.headers for h in PROXY_HEADERS)


_LP = {}


def get_lp(ctx, **kw):
    lp = _LP.get(id(ctx))
    if lp is None:
        from .private_chat import LumiPrivate
        lp = _LP[id(ctx)] = LumiPrivate(ctx, ctx.vtuber, **kw)
        try:
            lp.start_background()
        except Exception:
            pass
    return lp


def device_routes(r: APIRouter, lp_fn):
    """Routes a paired device needs (also served by the LAN-only listener)."""
    from .private_chat import CryptoError, b64d, b64e

    def _file(name, mt=None):
        p = (PWEB / name).resolve()
        if PWEB.resolve() not in p.parents or not p.is_file():
            raise HTTPException(404)
        return FileResponse(p, media_type=mt, headers={"Cache-Control": "no-cache"})

    @r.get("/private")
    @r.get("/private/")
    def app_page():
        return _file("app.html")

    @r.get("/private/sw.js")
    def sw():
        return FileResponse(PWEB / "sw.js", media_type="application/javascript",
                            headers={"Service-Worker-Allowed": "/private/", "Cache-Control": "no-cache"})

    @r.get("/private/manifest.webmanifest")
    def man():
        return _file("manifest.webmanifest", "application/manifest+json")

    @r.get("/private/static/{name:path}")
    def static(name: str):
        return _file(name)

    @r.post("/api/private/pair/claim")
    async def claim(request: Request):
        b = await request.json()
        try:
            return lp_fn().claim(b.get("token"), b.get("device_pk"), str(b.get("name", ""))[:40])
        except PermissionError as e:
            raise HTTPException(403, str(e))
        except ValueError as e:
            raise HTTPException(400, str(e))

    def _auth(did: str):
        try:
            return lp_fn().channel(did)
        except PermissionError as e:
            raise HTTPException(403, str(e))

    @r.post("/api/private/rpc")
    async def rpc(request: Request):
        b = await request.json()
        did = str(b.get("d", ""))
        ch = _auth(did)
        try:
            p = ch.open(b)
        except CryptoError as e:
            raise HTTPException(401, str(e))
        lp = lp_fn()
        lp.seen(did)
        try:
            out = await asyncio.to_thread(handle, lp, did, p or {})
        except (ValueError, FileNotFoundError, PermissionError) as e:
            out = {"error": str(e)[:300]}
        except Exception as e:
            out = {"error": f"{type(e).__name__}: {str(e)[:250]}"}
        return ch.seal(out)

    @r.get("/api/private/events")
    async def events(d: str, ticket: str):
        lp = lp_fn()
        ch = _auth(d)
        if not lp.redeem(d, ticket):
            raise HTTPException(401, "bad or expired stream ticket")
        q = lp.subscribe(d)

        async def gen():
            try:
                yield "retry: 3000\n\n"
                yield f"data: {json.dumps(ch.seal({'t': 'hello'}))}\n\n"
                while True:
                    try:
                        ev = await asyncio.to_thread(q.get, True, 15)
                    except queue.Empty:
                        yield ": ping\n\n"
                        continue
                    if ev is None:
                        yield f"data: {json.dumps(ch.seal({'t': 'revoked'}))}\n\n"
                        return
                    yield f"data: {json.dumps(ch.seal(ev))}\n\n"
            finally:
                lp.unsubscribe(d, q)
        return StreamingResponse(gen(), media_type="text/event-stream",
                                 headers={"Cache-Control": "no-cache", "X-Accel-Buffering": "no"})


def handle(lp, did: str, p: dict) -> dict:
    from .private_chat import b64d, b64e
    from . import private_persona as pp
    t = p.get("t")
    if t == "ticket":
        return {"ticket": lp.ticket(did)}
    if t == "hello":
        return {"device": did, "off_record": lp.off_record(), "name": next((x["name"] for x in lp.devices() if x["id"] == did), "")}
    if t == "history":
        return {"msgs": lp.history(int(p.get("n", 80)), p.get("before")), "off_record": lp.off_record()}
    if t == "media":
        data, mime = lp.media(str(p.get("id", "")))
        return {"id": p.get("id"), "mime": mime, "data": b64e(data)}
    if t == "poll":       # long-poll (works through the tunnel gate, which can't stream)
        return {"events": lp.poll(did, str(p.get("cid", ""))[:40], min(25.0, float(p.get("wait", 20))))}
    if t in ("send", "voice"):
        def run():
            try:
                if t == "send":
                    return lp.on_text(str(p.get("text", "")), did)
                return lp.on_voice(b64d(p.get("data", "")), str(p.get("mime", "")), did)
            except Exception as e:
                lp.push({"t": "status", "text": f"Couldn't send: {str(e)[:160]}"}, only=did)
                if p.get("sync"):
                    raise
        if p.get("sync"):
            return run()
        import threading
        threading.Thread(target=run, daemon=True, name="lumi-private-turn").start()
        return {"queued": True}
    if t == "image":
        return {"started": lp.send_image(str(p.get("ask", "")))["state"]}
    if t == "call_start":
        lp.call(did)
        return {"ok": True}
    if t == "audio":
        c = lp.calls.get(did)
        if c and not c.closed:
            c.feed(b64d(p.get("pcm", "")))
        return {"ok": bool(c and not c.closed)}
    if t == "barge":
        c = lp.calls.get(did)
        if c:
            c.barge()
        return {"ok": True}
    if t == "call_end":
        lp.end_call(did)
        return {"ok": True}
    if t == "phone_call":
        return lp.phone_call(confirm=bool(p.get("confirm")))
    if t == "settings":
        if isinstance(p.get("patch"), dict):
            lp.save_settings({k: v for k, v in p["patch"].items() if k in ("off_record", "voice_replies", "selfies",
                                                                           "spontaneous", "web", "model")})
        return {"settings": lp.settings(), "off_record": lp.off_record()}
    if t == "persona":
        if isinstance(p.get("patch"), dict):
            pp.save(lp.brain.root, p["patch"])
        return {"persona": pp.get(lp.brain.root)}
    if t == "ping":
        return {"pong": True}
    raise ValueError(f"unknown request {t!r}")


def _open_tunnel_gate():
    """Let the phone app through the public-URL gate: only the page/static files, pairing claim and the encrypted
    RPC. Admin endpoints and everything else stay 404 on the public URL."""
    try:
        import re
        from . import tunnel
        if "api/private" in tunnel.ALLOWED.pattern:
            return
        tunnel.ALLOWED = re.compile("(?:" + tunnel.ALLOWED.pattern + r")|^(?!.*\.\.)/private(?:/[A-Za-z0-9_.\-/]*)?(?:\?.*)?$"
                                    r"|^/api/private/(?:pair/claim|rpc)$")
    except Exception:
        pass


def router(ctx) -> APIRouter:
    from . import private_persona as pp
    pp.install()
    _open_tunnel_gate()
    r = APIRouter()
    lp_fn = lambda: get_lp(ctx)
    device_routes(r, lp_fn)
    _mirror_text_me(lp_fn)

    def local(request: Request):
        if not is_local(request):
            raise HTTPException(403, "only from the LumiAI app on this Mac")

    @r.get("/vtuber/private")
    def mac_page(request: Request):
        return FileResponse(PWEB / "mac.html", headers={"Cache-Control": "no-cache"})

    @r.get("/api/private/admin/status")
    def status(request: Request):
        local(request)
        return lp_fn().status()

    @r.post("/api/private/admin/pair")
    def pair(request: Request, replace: str = ""):
        local(request)
        lp = lp_fn()
        d = lp.start_pair(replace)
        return {**d, "public_url": lp.public_url(), "lan_urls": lp.lan_urls() if lp.settings()["lan"] else []}

    @r.post("/api/private/admin/pair_local")
    async def pair_local(request: Request):
        local(request)
        b = await request.json()
        try:
            return lp_fn().claim("", b.get("device_pk"), "This Mac (LumiAI app)", local=True)
        except ValueError as e:
            raise HTTPException(400, str(e))

    @r.post("/api/private/admin/revoke/{did}")
    def revoke(did: str, request: Request):
        local(request)
        return {"revoked": lp_fn().revoke(did), "devices": lp_fn().devices()}

    @r.post("/api/private/admin/settings")
    async def settings(request: Request):
        local(request)
        return lp_fn().save_settings(await request.json())

    @r.get("/api/private/admin/persona")
    def persona_get(request: Request):
        local(request)
        return pp.get(lp_fn().brain.root)

    @r.post("/api/private/admin/persona")
    async def persona_set(request: Request):
        local(request)
        return pp.save(lp_fn().brain.root, await request.json())

    @r.post("/api/private/admin/text_me")
    async def text_me(request: Request):
        local(request)
        return await asyncio.to_thread(lp_fn().text_me)

    @r.post("/api/private/admin/try")
    async def try_reply(request: Request):
        """Local-only debug: assemble the private prompt and run one reply with the real model, storing nothing."""
        local(request)
        b = await request.json()
        lp = lp_fn()
        text = str(b.get("text", ""))[:2000]

        def run():
            import time as _t
            from . import private_web as pw
            blk, srcs = ("", [])
            if lp.settings()["web"] and b.get("web", True):
                blk, srcs = pw.research(text)
            saved, lp.msgs = lp.msgs, ([] if b.get("fresh", True) else lp.msgs)
            lp.model_override = b.get("model")
            from . import private_persona as _pp
            prev_preset = _pp.get(lp.brain.root)["preset"]
            if "preset" in b:
                _pp.save(lp.brain.root, {"preset": b["preset"]})
            if isinstance(b.get("history"), list):      # simulated prior turns: [[who, text], ...]
                lp.msgs = [{"id": str(i), "t": 0, "who": w, "kind": "text", "text": t} for i, (w, t) in enumerate(b["history"])]
            t0 = _t.time()
            if b.get("legacy"):          # reproduce the h24c behaviour for diagnosis
                from . import safety, private_persona as pp
                from .private_chat import PRIVATE_RULES
                c = lp.brain.config.get()
                if not safety.check(text, c.get("filter"))["ok"]:
                    return {"text": text, "reply": safety.SAFE_DEFLECT["normal"], "path": "legacy input blocked",
                            "hits": safety.check(text, c.get("filter"))}
                d = pp.get(lp.brain.root)
                sysp = (lp.brain.system_prompt([]) + "\n\n" + PRIVATE_RULES.format(creator=c.get("creatorName", "grim"))
                        + ("\n\n" + pp._old_mood(d) if d["text"] else "") + ("\n\n" + blk if blk else ""))
                raw = lp._gen([{"role": "system", "content": sysp}, {"role": "user", "content": text}], 160)
                out = {"text": text, "raw": raw, "path": "legacy", "seconds": round(_t.time() - t0, 1),
                       "output_floor": safety.floor_violations(raw)}
                if b.get("show_system"):
                    out["system"] = sysp
                return out
            from .private_chat import IMG_RE
            try:
                reply = "(picture path, no model) give me a sec, making one just for you 🖤" if IMG_RE.search(text) else lp.think(text, extra=blk)
            finally:
                lp.msgs, lp.model_override = saved, None
                if "preset" in b:
                    _pp.save(lp.brain.root, {"preset": prev_preset})
            d = dict(getattr(lp, "last_debug", {}))
            if not b.get("show_system"):
                d.pop("system", None)
            if b.get("history"):
                pass
            return {"text": text, "reply": reply, "sources": srcs, "seconds": round(_t.time() - t0, 1), **d}
        return await asyncio.to_thread(run)

    @r.post("/api/private/admin/clear")
    def clear(request: Request):
        local(request)
        return {"cleared": lp_fn().clear_history()}

    return r


def _mirror_text_me(lp_fn):
    """The Mac's texting 'Text me' button also opens the conversation in Lumi Private (same opener text)."""
    try:
        from .owner_sms import OwnerSMS
        fn = OwnerSMS.text_me
        if getattr(fn, "_lumi_private_mirror", False):
            return

        def text_me(self, dry_run: bool = False, *a, **k):
            res = fn(self, dry_run, *a, **k)
            if not dry_run and res.get("text"):
                try:
                    lp = lp_fn()
                    if lp.devices():
                        m = lp.add("lumi", "text", res["text"], opener=True, via="text_me")
                        lp.push({"t": "notify", "title": "Lumi", "body": m["text"][:120]})
                except Exception:
                    pass
            return res
        text_me._lumi_private_mirror = True
        OwnerSMS.text_me = text_me
    except Exception:
        pass


def lan_app(lp):
    """Tiny app for the LAN port: only the phone app + pairing + encrypted device API. Nothing else of LumiAI."""
    from fastapi import FastAPI
    app = FastAPI(docs_url=None, redoc_url=None, openapi_url=None)
    r = APIRouter()
    device_routes(r, lambda: lp)
    app.include_router(r)

    @app.get("/")
    def root():
        return Response(status_code=307, headers={"Location": "/private/"})
    return app
