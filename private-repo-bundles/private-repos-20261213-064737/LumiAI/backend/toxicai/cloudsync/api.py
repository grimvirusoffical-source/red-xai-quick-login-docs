"""/api/cloud/*: Data & Cloud settings (connections, OAuth loopback, test, sync, guided setup)."""
from __future__ import annotations

import html

from fastapi import APIRouter, HTTPException, Request
from fastapi.responses import HTMLResponse

from .providers import catalog
from .secrets import SecretStoreError


def router(ctx) -> APIRouter:
    r = APIRouter(prefix="/api/cloud")

    def cloud():
        return ctx.cloud()

    def engine():
        from .sync import SyncEngine
        return SyncEngine(ctx, cloud())

    def bad(e):
        raise HTTPException(400, str(e))

    def redirect(request: Request) -> str:
        base = str(request.base_url).replace("localhost", "127.0.0.1")
        return cloud().redirect_hint(base)

    @r.get("/providers")
    def providers(request: Request):
        return {"providers": catalog(), "redirect_uri": redirect(request), **cloud().status()}

    @r.get("/connections")
    def connections():
        return cloud().list()

    @r.post("/connections")
    async def create(request: Request):
        b = await request.json()
        try:
            c = cloud().save(b.get("provider", ""), b.get("mode", "form"), b.get("values") or {}, b.get("label", ""))
        except (ValueError, SecretStoreError) as e:
            bad(e)
        if b.get("test", True):
            c["last_test"] = cloud().test(c["id"])
        return c

    @r.put("/connections/{conn_id}")
    async def update(conn_id: str, request: Request):
        b = await request.json()
        try:
            c = cloud().get(conn_id)
            return cloud().save(c["provider"], b.get("mode", c["mode"]), b.get("values") or {}, b.get("label", ""),
                                conn_id)
        except (ValueError, SecretStoreError) as e:
            bad(e)

    @r.delete("/connections/{conn_id}")
    def delete(conn_id: str):
        return {"deleted": cloud().delete(conn_id)}

    @r.post("/connections/{conn_id}/test")
    def test(conn_id: str):
        try:
            return cloud().test(conn_id)
        except ValueError as e:
            bad(e)

    @r.post("/connections/{conn_id}/sync")
    async def sync(conn_id: str, request: Request):
        try:
            b = await request.json()
        except Exception:
            b = {}
        try:
            c = cloud().get(conn_id)
        except ValueError as e:
            bad(e)
        what = b.get("what") or ["datasets", "models", "vectors", "compares"]
        return ctx.jobs.submit("cloud", f"sync {', '.join(what)} -> {c['label']}",
                               lambda rep: engine().sync(conn_id, what, rep)).to_dict()

    @r.post("/connections/{conn_id}/pull")
    def pull(conn_id: str):
        try:
            c = cloud().get(conn_id)
        except ValueError as e:
            bad(e)
        return ctx.jobs.submit("cloud", f"pull Lumi models <- {c['label']}",
                               lambda rep: engine().pull_models(conn_id, rep)).to_dict()

    @r.get("/connections/{conn_id}/state")
    def state(conn_id: str):
        st = engine().state(conn_id)
        return {k: len(v) for k, v in st.items()}

    # ---------------- OAuth desktop flow (PKCE + loopback)
    @r.post("/oauth/start")
    async def oauth_start(request: Request):
        b = await request.json()
        try:
            started = cloud().oauth_start(b.get("provider", ""), b.get("client_id", ""), redirect(request),
                                          b.get("client_secret", ""), b.get("values") or {}, b.get("label", ""),
                                          b.get("conn_id"), b.get("setup", ""))
        except ValueError as e:
            bad(e)
        from ..private_browser import open_login
        try:
            opened = open_login(started["auth_url"])
        except Exception:
            opened = {"opened": False, "mode": "", "browser": ""}
        started["opened"] = bool(opened.get("opened"))
        started["mode"] = opened.get("mode") or ""
        started["browser"] = opened.get("browser") or ""
        return started

    @r.get("/oauth/callback", response_class=HTMLResponse)
    def oauth_callback(state: str = "", code: str = "", error: str = "", error_description: str = ""):
        if error:
            cloud().flows.mark(state, "error", error=f"{error}: {error_description}")
            msg, ok = f"Authorization was not granted ({html.escape(error)}).", False
        else:
            try:
                c = cloud().oauth_callback(state, code)
                msg, ok = f"Connected <b>{html.escape(c['label'])}</b>. You can close this tab and go back to LumiAI.", True
            except Exception as e:
                msg, ok = f"Connection failed: {html.escape(str(e))}", False
        return HTMLResponse(f"<!doctype html><meta charset=utf-8><title>LumiAI</title><body style='font:16px system-ui;"
                            f"background:#111;color:#eee;padding:40px'><h2>{'✅' if ok else '⚠️'} LumiAI</h2>"
                            f"<p>{msg}</p></body>", status_code=200 if ok else 400)

    @r.get("/oauth/status/{state}")
    def oauth_status(state: str):
        return cloud().flows.status(state)

    # ---------------- guided setup
    @r.post("/setup/gcp")
    async def setup_gcp(request: Request):
        b = await request.json()
        from .setup_flows import gcp_setup
        try:
            cloud().get(b.get("conn_id", ""))
        except ValueError as e:
            bad(e)
        return ctx.jobs.submit("cloud", f"set up GCP project {b.get('project')}", lambda rep: gcp_setup(
            cloud(), b["conn_id"], b.get("project", ""), b.get("bucket", ""), b.get("location") or "us-central1",
            bool(b.get("create_project")), rep)).to_dict()

    @r.post("/setup/supabase")
    async def setup_supabase(request: Request):
        b = await request.json()
        from .setup_flows import supabase_setup
        tok = b.get("access_token", "")
        if not tok:
            bad(ValueError("paste a Supabase personal access token"))
        try:
            _, dim = engine().rag_points()
        except Exception:
            dim = 0
        return ctx.jobs.submit("cloud", f"set up Supabase project {b.get('name') or b.get('project_ref')}",
                               lambda rep: supabase_setup(cloud(), tok, b.get("name") or "lumiai",
                                                          b.get("region") or "us-east-1", b.get("org_id", ""),
                                                          b.get("project_ref", ""), dim or None, rep)).to_dict()

    return r
