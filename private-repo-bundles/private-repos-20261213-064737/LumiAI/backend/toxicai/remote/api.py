"""Settings → Remote access. Local only. Responses never include tunnel credentials."""
from __future__ import annotations

import json

from fastapi import HTTPException, Request
from fastapi.responses import JSONResponse

from ..remote.access import request_is_remote
from .service import RemoteError, RemoteService


def install(app) -> None:
    ctx = app.state.ctx
    service = RemoteService(
        ctx,
        secrets=getattr(ctx, "remote_secrets", None),
        runner=getattr(ctx, "remote_runner", None),
        tunnel=getattr(ctx, "remote_tunnel", None),
        binary=getattr(ctx, "remote_binary", None),
    )
    if getattr(ctx, "remote_certs", None) is not None:
        service._test_certs = ctx.remote_certs
    app.state.remote = service

    def local(request: Request) -> None:
        host = request.client.host if request.client else ""
        if request_is_remote(host, request.headers) or host not in {"127.0.0.1", "::1", "localhost", "testclient"}:
            raise HTTPException(403, "Remote access can only be connected from Lumi on this Mac.")

    @app.get("/api/remote")
    def remote_status(request: Request):
        local(request)
        return service.view()

    @app.post("/api/remote/connect")
    async def remote_connect(request: Request):
        local(request)
        try:
            body = json.loads(await request.body() or b"{}")
        except json.JSONDecodeError:
            raise HTTPException(400, "Connect request must be JSON.")
        try:
            return service.begin_connect(
                str(body.get("hostname") or ""),
                str(body.get("team") or ""),
                str(body.get("aud") or ""),
                str(body.get("email") or ""),
            )
        except RemoteError as exc:
            return JSONResponse(status_code=400, content={"detail": str(exc)})
