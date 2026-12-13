"""HTTP for Settings → Updates. Responses never include the GitHub token."""
from __future__ import annotations

import json

from fastapi import HTTPException, Request

from ..remote.access import request_is_remote
from .secrets import TokenStoreError
from .service import UpdateService

LOCAL_HOSTS = {"127.0.0.1", "::1", "localhost", "testclient"}


def install(app) -> None:
    ctx = app.state.ctx
    service = UpdateService(
        ctx,
        http=getattr(ctx, "update_http", None),
        host=getattr(ctx, "update_host", None),
        secrets=getattr(ctx, "update_secrets", None),
        install_root=getattr(ctx, "update_root", None),
        trust_root=bool(getattr(ctx, "update_trust_root", False)),
    )
    app.state.updates = service

    def local(request: Request) -> None:
        host = (request.client.host if request.client else "") or ""
        if request_is_remote(host, request.headers) or host not in LOCAL_HOSTS:
            raise HTTPException(403, "Updates can only be run from Lumi on this Mac.")

    @app.get("/api/updates")
    def updates_status(request: Request):
        local(request)
        service.kick_check_if_stale()
        return service.view()

    @app.put("/api/updates/token")
    async def updates_token(request: Request):
        local(request)
        try:
            body = json.loads(await request.body() or b"{}")
        except json.JSONDecodeError:
            raise HTTPException(400, "Token request must be JSON.")
        try:
            return service.save_token(str(body.get("token") or ""))
        except TokenStoreError as exc:
            raise HTTPException(400, str(exc))

    @app.post("/api/updates/check")
    def updates_check(request: Request):
        local(request)
        service.refresh(manual=True)
        service.arm()
        snapshot = service.view()
        if snapshot.get("update_available"):
            service.follow()
        return snapshot
