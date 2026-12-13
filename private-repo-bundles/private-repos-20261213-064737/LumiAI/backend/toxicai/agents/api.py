"""HTTP for Lumi Agents. Mounted with feature_guard so a failure becomes a 503 on /api/agents/* only."""
from __future__ import annotations

from pathlib import Path

from fastapi import APIRouter, HTTPException, Request
from fastapi.responses import FileResponse

from .manager import get_manager
from .store import ALL_TOOLS, DEFAULT_TOOLS, SCHEDULES, TRIGGERS, _valid_model
from . import llm

WEB = Path(__file__).resolve().parent.parent / "web"


def router(ctx) -> APIRouter:
    r = APIRouter()
    mgr = get_manager(ctx)

    def local(request: Request):
        from ..remote.access import request_is_remote
        host = (request.client.host if request.client else "") or ""
        if request_is_remote(host, request.headers) or host not in ("127.0.0.1", "::1", "localhost"):
            raise HTTPException(403, "only from the LumiAI app on this Mac")

    @r.get("/vtuber/agents")
    def page():
        return FileResponse(WEB / "agents.html", headers={"Cache-Control": "no-cache"})

    # ---- fixed paths BEFORE /api/agents/{aid} ----
    @r.get("/api/agents")
    def list_agents(request: Request):
        local(request)
        from . import providers
        ps = providers.public_status(mgr.store.root)
        return {"agents": mgr.store.list(), "status": mgr.status(),
                "tools": ALL_TOOLS, "defaults": DEFAULT_TOOLS,
                "schedules": list(SCHEDULES), "triggers": list(TRIGGERS),
                "approvals": mgr.approvals.pending(),
                "provider_models": ps["local_models"] + [
                    {"id": f"{p['id']}:{m}", "label": f"{p['label']} · {m}", "ok": p["has_key"]}
                    for p in ps["providers"] for m in (p["models"] or ["(set key)"])[:6]
                ],
                "default_model": ps["default_model"]}

    @r.get("/api/agents/status")
    def status(request: Request):
        local(request)
        return mgr.status()

    @r.get("/api/agents/models")
    def models(request: Request):
        local(request)
        return {"models": llm.model_options(ctx), "current": mgr.store.settings()["model"]}

    @r.get("/api/agents/approvals")
    def approvals(request: Request):
        local(request)
        return {"pending": mgr.approvals.pending(), "recent": mgr.approvals.recent(40)}

    @r.post("/api/agents/approvals/{cid}")
    async def decide(cid: str, request: Request):
        local(request)
        b = await request.json()
        try:
            return mgr.approvals.decide(cid, bool(b.get("approve")), by=str(b.get("by") or "grim-mac"))
        except ValueError as e:
            raise HTTPException(404, str(e))



    @r.get("/api/agents/audit/cloud")
    def audit_cloud(request: Request):
        local(request)
        from . import audit
        return audit.cloud_first(ctx)

    @r.get("/api/agents/audit/training")
    def audit_training(request: Request):
        local(request)
        from . import audit
        return audit.training_sources(ctx)

    @r.post("/api/agents/audit/fetch-test")
    def audit_fetch(request: Request):
        local(request)
        from . import audit
        return audit.test_fetch_one_offloaded(ctx)

    @r.post("/api/agents/audit/fix-junk")
    def audit_fix_junk(request: Request):
        local(request)
        from . import audit
        return audit.fix_junk_docs(ctx)

    @r.get("/api/agents/providers")
    def providers_get(request: Request):
        local(request)
        from . import providers, trajectories
        st = providers.public_status(mgr.store.root)
        st["trajectories"] = trajectories.stats(mgr.store.root)
        return st

    @r.post("/api/agents/providers/key")
    async def providers_key(request: Request):
        """Save or clear an API key in the Keychain. Body: {provider, key}. Empty key clears. Never echoed back."""
        local(request)
        from . import providers
        b = await request.json()
        pid = str(b.get("provider") or "")
        key = b.get("key")
        try:
            if pid == "custom" and "base" in b:
                providers.set_custom_base(str(b.get("base") or ""))
            return providers.set_key(pid, None if key in (None, "") else str(key))
        except Exception as e:
            raise HTTPException(400, str(e))

    @r.post("/api/agents/providers/test")
    async def providers_test(request: Request):
        local(request)
        from . import providers
        b = await request.json()
        import asyncio
        return await asyncio.to_thread(providers.test_provider, str(b.get("provider") or ""))

    @r.post("/api/agents/providers/settings")
    async def providers_settings(request: Request):
        local(request)
        from . import providers
        return providers.save_settings(mgr.store.root, await request.json())

    @r.post("/api/agents/providers/switch-local")
    async def providers_switch_local(request: Request):
        """One-click: set every agent's model to the current local Lumi/default local model."""
        local(request)
        from . import providers
        b = await request.json() if request.headers.get("content-type", "").startswith("application/json") else {}
        target = str(b.get("model") or "local:auto")
        if not target.startswith("local:"):
            target = "local:auto"
        providers.save_settings(mgr.store.root, {"default_model": target})
        mgr.store.save_settings({"model": target})
        n = 0
        for a in mgr.store.list():
            mgr.store.update(a["id"], model=target)
            n += 1
        return {"ok": True, "model": target, "updated": n}

    @r.post("/api/agents/settings")
    async def settings(request: Request):
        local(request)
        return mgr.store.save_settings(await request.json())

    @r.post("/api/agents/kill")
    async def kill(request: Request):
        local(request)
        try:
            b = await request.json()
        except Exception:
            b = {}
        if b.get("on", True):
            mgr.stop_all()
            return {"kill": True, **mgr.status()}
        return {**mgr.store.save_settings({"kill": False}), **mgr.status()}

    @r.post("/api/agents/from-chat")
    async def from_chat(request: Request):
        local(request)
        from . import intents
        b = await request.json()
        r = intents.handle_text(mgr, str(b.get("text") or ""))
        return r or {"handled": False}

    @r.post("/api/agents")
    async def create(request: Request):
        local(request)
        b = await request.json()
        try:
            a = mgr.create(name=str(b.get("name") or "agent"), goal=str(b.get("goal") or ""),
                           instructions=str(b.get("instructions") or ""),
                           tools=b.get("tools"), schedule=b.get("schedule"),
                           model=_valid_model(b.get("model") or ""), source="ui")
            if (a.get("schedule") or {}).get("kind") == "once" and b.get("start", True):
                mgr.enqueue(a["id"], reason="created")
            return a
        except (ValueError, RuntimeError) as e:
            raise HTTPException(400, str(e))

    # ---- parameterized ----
    @r.get("/api/agents/{aid}")
    def get(aid: str, request: Request):
        local(request)
        a = mgr.store.get(aid)
        if not a:
            raise HTTPException(404, "no such agent")
        return {"agent": a, "memory": mgr.store.memory(aid), "scratch": mgr.store.scratch(aid),
                "logs": mgr.store.logs(aid, 200), "workspace": str(mgr.store.workspace(aid))}

    @r.get("/api/agents/{aid}/logs")
    def logs(aid: str, request: Request, n: int = 200, run: str = ""):
        local(request)
        if not mgr.store.get(aid):
            raise HTTPException(404)
        return {"logs": mgr.store.logs(aid, min(500, max(1, n)), run)}

    @r.post("/api/agents/{aid}/start")
    def start(aid: str, request: Request):
        local(request)
        try:
            return mgr.enqueue(aid, reason="manual")
        except (ValueError, RuntimeError) as e:
            raise HTTPException(400, str(e))

    @r.post("/api/agents/{aid}/stop")
    def stop(aid: str, request: Request):
        local(request)
        return {"stopped": mgr.stop(aid), "agent": mgr.store.get(aid)}

    @r.delete("/api/agents/{aid}")
    def delete(aid: str, request: Request):
        local(request)
        return {"deleted": mgr.delete(aid)}

    return r
