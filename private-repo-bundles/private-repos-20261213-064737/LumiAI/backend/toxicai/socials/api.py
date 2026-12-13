"""HTTP for agent socials, the social Approvals queue and outreach. Local Mac app only (same rule as Agents).
Logins and passwords are never accepted or returned here: they live in the Keychain."""
from __future__ import annotations

import asyncio
import threading
import time

from fastapi import APIRouter, HTTPException, Request

from .driver import NeedsHuman
from .outreach import Outreach, OutreachBlocked
from .profiles import Profiles
from .queue import SocialQueue
from .sites import ORDER, SITES

_SERVICES: dict[int, "Service"] = {}
_LOCK = threading.Lock()


class Service:
    def __init__(self, store, secrets=None, opener=None, driver_factory=None, clock=time.time, rng=None,
                 search_fn=None, read_fn=None):
        self.store = store
        self.profiles = Profiles(store, secrets=secrets, opener=opener)
        self.queue = SocialQueue(store, self.profiles, driver_factory=driver_factory)
        self.outreach = Outreach(store, self.queue, clock=clock, rng=rng, search_fn=search_fn, read_fn=read_fn)
        self._ticker = None

    def ensure_ticker(self):
        if self._ticker is not None:
            return
        from .. import feature_guard as fg

        def loop():
            while True:
                time.sleep(60)
                self.outreach.tick()
        self._ticker = fg.supervise("socials.outreach", loop)


def get_service(ctx) -> Service:
    with _LOCK:
        s = _SERVICES.get(id(ctx))
        if s is None:
            from ..agents.manager import get_manager
            s = Service(get_manager(ctx).store)
            _SERVICES[id(ctx)] = s
        return s


def router(ctx, service: Service | None = None) -> APIRouter:
    r = APIRouter()
    svc = service or get_service(ctx)

    def local(request: Request):
        from ..remote.access import request_is_remote
        host = (request.client.host if request.client else "") or ""
        if request_is_remote(host, request.headers) or host not in ("127.0.0.1", "::1", "localhost"):
            raise HTTPException(403, "only from the LumiAI app on this Mac")

    async def body(request):
        try:
            return await request.json()
        except Exception:
            return {}

    def run(fn, *a, **k):
        try:
            return fn(*a, **k)
        except HTTPException:
            raise
        except OutreachBlocked as e:
            raise HTTPException(409, str(e))
        except NeedsHuman as e:
            raise HTTPException(409, f"needs you: {e.step}")
        except KeyError as e:
            raise HTTPException(404, str(e).strip("'"))
        except (ValueError, RuntimeError) as e:
            raise HTTPException(400, str(e)[:400])

    def agent(aid):
        if not svc.store.get(aid):
            raise HTTPException(404, "no such agent")

    # ---------- approvals queue ----------
    @r.get("/api/social-approvals")
    def approvals(request: Request):
        local(request)
        return {"pending": svc.queue.pending(), "recent": svc.queue.recent(60)}

    @r.post("/api/social-approvals/{iid}")
    async def decide(iid: str, request: Request):
        local(request)
        b = await body(request)
        if "text" in b and b.get("text") is not None:
            run(svc.queue.edit, iid, str(b["text"]))
        out = run(svc.queue.decide, iid, bool(b.get("approve")), by="grim")
        if out.get("kind") == "outreach_dm" and b.get("approve"):
            svc.ensure_ticker()
        return svc.queue.items[iid]

    # ---------- outreach ----------
    @r.get("/api/outreach")
    def outreach_get(request: Request):
        local(request)
        o = svc.outreach
        accts = {}
        for c in o.contacts():
            accts.setdefault(c["account"], 0)
        for a in accts:
            aid, p = a.rsplit(":", 1)
            accts[a] = o.sent_today(aid, p)
        return {"settings": o.settings(), "candidates": o.review_list(), "sent_today": accts,
                "dnc_count": len(o.dnc()), "cap_max": 25}

    @r.put("/api/outreach/settings")
    async def outreach_settings(request: Request):
        local(request)
        return run(svc.outreach.save_settings, await body(request))

    @r.post("/api/outreach/discover")
    async def outreach_discover(request: Request):
        local(request)
        b = await body(request)
        return await asyncio.to_thread(run, svc.outreach.discover, str(b.get("agent") or ""))

    @r.post("/api/outreach/candidates")
    async def outreach_add(request: Request):
        local(request)
        b = await body(request)
        c = run(svc.outreach.add_candidate, str(b.get("platform") or ""), str(b.get("handle") or ""),
                str(b.get("url") or ""), str(b.get("display_name") or ""), str(b.get("bio") or ""),
                b.get("links") or [], "", "grim")
        if c is None:
            raise HTTPException(422, "no public subscription signals on that profile (or musicians are off)")
        return c

    @r.post("/api/outreach/{cid}/person")
    async def outreach_person(cid: str, request: Request):
        local(request)
        return run(svc.outreach.approve_person, cid, bool((await body(request)).get("approve", True)))

    @r.post("/api/outreach/{cid}/draft")
    async def outreach_draft(cid: str, request: Request):
        local(request)
        b = await body(request)
        agent(str(b.get("agent") or ""))
        return run(svc.outreach.draft, cid, str(b["agent"]), str(b.get("platform") or ""), str(b.get("text") or ""),
                   str(b.get("kind") or "invite"))

    @r.post("/api/outreach/{cid}/response")
    async def outreach_response(cid: str, request: Request):
        local(request)
        b = await body(request)
        return run(svc.outreach.record_response, cid, str(b.get("kind") or ""), str(b.get("text") or ""))

    # ---------- per-agent socials ----------
    @r.get("/api/socials/sites")
    def sites(request: Request):
        local(request)
        return {"order": list(ORDER), "sites": SITES}

    @r.get("/api/socials/{aid}")
    def profile(aid: str, request: Request):
        local(request)
        agent(aid)
        logs = [l for l in svc.store.logs(aid, 400) if l.get("type") == "social"][-60:]
        return {**run(svc.profiles.public, aid), "activity": logs}

    @r.put("/api/socials/{aid}")
    async def profile_put(aid: str, request: Request):
        local(request)
        agent(aid)
        b = await body(request)
        for k in ("password", "username", "credentials", "token"):
            b.pop(k, None)
        run(svc.profiles.update, aid, b)
        return run(svc.profiles.public, aid)

    @r.post("/api/socials/{aid}/{p}/signup")
    async def signup(aid: str, p: str, request: Request):
        local(request)
        agent(aid)
        mode = str((await body(request)).get("mode") or "private")
        if mode == "agent":
            return await asyncio.to_thread(run, svc.queue.agent_signup, aid, p)
        return run(svc.profiles.open_signup, aid, p)

    @r.post("/api/socials/{aid}/{p}/done")
    def signup_done(aid: str, p: str, request: Request):
        local(request)
        agent(aid)
        return run(svc.profiles.mark_active, aid, p)

    @r.post("/api/socials/{aid}/{p}/forget")
    def forget(aid: str, p: str, request: Request):
        local(request)
        agent(aid)
        run(svc.profiles.forget_login, aid, p)
        return run(svc.profiles.set_site, aid, p, status="not_signed_up")

    @r.post("/api/socials/{aid}/{p}/action")
    async def action(aid: str, p: str, request: Request):
        local(request)
        agent(aid)
        b = await body(request)
        return await asyncio.to_thread(run, svc.queue.submit, aid, p, str(b.get("kind") or ""),
                                       str(b.get("text") or ""), str(b.get("target") or ""), None, "grim")

    return r
