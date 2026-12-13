"""/api/storage/*: storage tiers (Local / Cloud / Both, local cap, offload, restore) + opt-in Google Cloud features."""
from __future__ import annotations

from fastapi import APIRouter, HTTPException, Request

from .tiers import CAT, StorageTiers


def tiers_for(ctx) -> StorageTiers:
    cloud = None
    try:
        cloud = ctx.cloud()
    except Exception:
        pass
    return StorageTiers(ctx.paths.root, cloud)


def _busy(ctx) -> bool:
    """Live stream or any generation/Tripo/rig/storage job running -> don't sync now."""
    try:
        v = getattr(ctx, "_vtuber", None)
        gl = v and getattr(v, "_golive", None)
        if gl and getattr(gl, "state", {}).get("live"):
            return True
        lib = v and getattr(v, "_lib", None)
        if lib and any(j.get("status") not in ("done", "error", "cancelled")
                       for j in (getattr(lib, "jobs", None) or {}).values()):
            return True
    except Exception:
        return True
    try:
        return any(j.get("status") in ("queued", "running") for j in (x.to_dict() for x in ctx.jobs.list()))
    except Exception:
        return False


def start_output_sync(ctx, every_s: float = 1800, first_after_s: float = 120):
    """Background auto-sync of outputs to the bucket (upload, verify, free over-cap copies)."""
    import threading
    import time

    def loop():
        time.sleep(first_after_s)
        while True:
            try:
                if not _busy(ctx):
                    res = tiers_for(ctx).sync_outputs(busy=lambda: _busy(ctx))
                    ctx.__dict__["_output_sync_last"] = {"at": time.time(), **res}
            except Exception as e:
                ctx.__dict__["_output_sync_last"] = {"at": time.time(), "error": f"{type(e).__name__}: {e}"[:200]}
            time.sleep(every_s)
    t = threading.Thread(target=loop, daemon=True, name="output-sync")
    t.start()
    return t


def router(ctx) -> APIRouter:
    r = APIRouter(prefix="/api/storage")
    if not getattr(ctx, "_testing", False):
        start_output_sync(ctx)

    @r.post("/sync_outputs")
    def sync_outputs_now():
        if _busy(ctx):
            raise HTTPException(409, "busy: live stream or a job is running")
        return tiers_for(ctx).sync_outputs(busy=lambda: _busy(ctx))

    @r.get("/sync_outputs")
    def sync_outputs_last():
        return ctx.__dict__.get("_output_sync_last") or {}

    def need_cat(cat):
        if cat not in CAT:
            raise HTTPException(404, f"unknown category {cat}")

    @r.get("")
    def usage():
        t = tiers_for(ctx)
        u = t.usage()
        try:
            u["gcs_connections"] = [{"id": c["id"], "label": c["label"], "bucket": c["fields"].get("bucket", "")}
                                    for c in ctx.cloud().list() if c["provider"] == "gcs"]
        except Exception:
            u["gcs_connections"] = []
        if not u["connection"] and len(u["gcs_connections"]) == 1:
            u["connection_suggested"] = u["gcs_connections"][0]["id"]
        return u

    @r.put("")
    async def save(request: Request):
        try:
            return tiers_for(ctx).set_config(await request.json())
        except ValueError as e:
            raise HTTPException(400, str(e))

    @r.get("/{cat}/items")
    def items(cat: str):
        need_cat(cat)
        t = tiers_for(ctx)
        return {"items": t.items(cat), "plan": [i["key"] for i in t.plan(cat)]}

    @r.post("/offload")
    async def offload(request: Request):
        b = await request.json()
        cat = b.get("category") or None
        if cat:
            need_cat(cat)

        def work(p):
            p.stage("offloading to Google Cloud Storage")
            return tiers_for(ctx).enforce(cat)
        return ctx.jobs.submit("storage", f"Offload {cat or 'all categories'}", work).to_dict()

    @r.post("/restore")
    async def restore(request: Request):
        b = await request.json()
        cat = b.get("category", "")
        need_cat(cat)
        key = b.get("key")

        def work(p):
            p.stage("restoring from Google Cloud Storage")
            t = tiers_for(ctx)
            return {"restored": [str(t.restore_item(cat, key))] if key else t.restore_all(cat)}
        return ctx.jobs.submit("storage", f"Restore {key or cat}", work).to_dict()

    # ---------------------------------------------------------------- cloud-first
    @r.get("/cloud-first")
    def cf_catalog():
        t = tiers_for(ctx)
        c = t.config()
        return {"cloud_first": c["cloud_first"], "cache_cap_gb": c["cache_cap_gb"], "pins": c["pins"],
                "items": t.catalog()}

    @r.post("/pin")
    async def cf_pin(request: Request):
        b = await request.json()
        return tiers_for(ctx).pin(str(b.get("key", "")), bool(b.get("on", True)))

    @r.post("/fetch")
    async def cf_fetch(request: Request):
        b = await request.json()
        cat, key = b.get("category", ""), b.get("key", "")
        need_cat(cat)

        def work(p):
            p.stage(f"downloading {key.split('/', 2)[-1]} from your bucket")
            return {"path": str(tiers_for(ctx).fetch(cat, key, lambda d, t: p(d, t)))}
        return ctx.jobs.submit("storage", f"Fetch {key}", work).to_dict()

    @r.post("/move-all")
    def cf_move_all():
        def work(p):
            p.stage("uploading, verifying, then freeing local space")
            return tiers_for(ctx).move_all_to_cloud()
        return ctx.jobs.submit("storage", "Move everything to cloud", work).to_dict()

    # ---------------------------------------------------------------- opt-in Google Cloud features
    @r.get("/gcp/features")
    def features():
        from ..gcp.features import FeatureStore
        return FeatureStore(ctx.paths.root).describe()

    @r.put("/gcp/features")
    async def set_features(request: Request):
        from ..gcp.features import FeatureStore
        try:
            return FeatureStore(ctx.paths.root).update(await request.json())
        except ValueError as e:
            raise HTTPException(400, str(e))

    return r
