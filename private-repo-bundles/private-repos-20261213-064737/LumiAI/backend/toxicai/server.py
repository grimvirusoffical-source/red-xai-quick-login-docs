"""FastAPI backend. Serves the UI (also installable as a PWA for phones) and the JSON API."""
from __future__ import annotations

import argparse
import ipaddress
import json
import os
import re
import time
import uuid
from pathlib import Path

from fastapi import FastAPI, File, Form, HTTPException, Request, UploadFile
from fastapi.middleware.cors import CORSMiddleware
from fastapi.responses import FileResponse, JSONResponse
from fastapi.staticfiles import StaticFiles

from . import __version__, services
from .context import AppContext
from .media import IMAGE_EXT, MAX_REFERENCES, VIDEO_EXT
from .metadata import read_sidecar

WEB_DIR = Path(__file__).parent / "web"
MAX_UPLOAD_BYTES = 500 * 1024 * 1024


def _is_local(host: str | None) -> bool:
    if not host:
        return False
    if host in ("localhost", "testclient"):
        return True
    try:
        return ipaddress.ip_address(host).is_loopback
    except ValueError:
        return False


def bind_host(requested: str | None, *, lan_access: bool = False) -> str:
    """Listen on loopback only. LAN access and any other bind are ignored."""
    del lan_access
    if requested == "::1":
        return "::1"
    return "127.0.0.1"


def create_app(ctx: AppContext | None = None) -> FastAPI:
    ctx = ctx or AppContext()
    app = FastAPI(title="LumiAI", version=__version__)
    app.state.ctx = ctx
    # Ephemeral per-launch proof, held by Electron's main process, not the renderer.
    app.state.lumi_connect_native = os.environ.get("LUMIAI_CONNECT_NATIVE_CAPABILITY", "")
    # mobile thin client (Capacitor: capacitor://localhost / http://localhost) talks to this server over LAN
    app.add_middleware(CORSMiddleware, allow_origins=["*"], allow_methods=["*"], allow_headers=["*"])
    from .vtuber import jobs as _jobs
    _jobs.install(app)

    @app.middleware("http")
    async def auth(request: Request, call_next):
        path = request.url.path
        open_paths = path == "/" or path.startswith("/ui") or path in ("/api/health", "/manifest.webmanifest", "/sw.js")
        remote_ok = False
        guard = getattr(request.app.state, "remote", None)
        if guard is not None:
            try:
                denied = guard.authorize(request)
            except Exception:
                return JSONResponse({"detail": "Cloudflare Access required"}, status_code=401)
            if denied is not None:
                return denied
            from .remote.access import request_is_remote
            remote_ok = request_is_remote(request.client.host if request.client else "", request.headers)
        if (request.method != "OPTIONS" and not remote_ok and not open_paths
                and not _is_local(request.client.host if request.client else None)):
            token = request.headers.get("x-lumi-token") or request.headers.get("x-toxic-token") or request.query_params.get("token")
            if token != ctx.settings.access_token:
                return JSONResponse({"detail": "invalid or missing access token"}, status_code=401)
        resp = await call_next(request)
        if path == "/" or path.startswith("/ui") or path.startswith("/vtuber") or path == "/sw.js":
            resp.headers["Cache-Control"] = "no-cache"      # always revalidate the UI (new nav shows up at once)
        return resp

    @app.get("/api/health")
    def health():
        from . import feature_guard as _fg
        fs = _fg.status()
        return {"ok": True, "degraded": not fs["ok"], "features": fs["modules"], "app": "lumiai", "brand": "LumiAI", "modes": ["chat","image","anime","video","audio","crawl","train","models","compare","cloud","vtuber"], "version": __version__}

    @app.get("/api/system")
    def system():
        return services.system_info(ctx)

    @app.get("/api/settings")
    def get_settings():
        return ctx.settings.public_dict()

    @app.put("/api/settings")
    async def put_settings(request: Request):
        try:
            s = ctx.store.update(await request.json())
        except (KeyError, ValueError, TypeError) as e:
            raise HTTPException(400, str(e))
        if any(k.endswith("_model") or k in ("motion_adapter", "ip_adapter_repo") for k in (await request.json())):
            ctx.free_vram()
        return s.public_dict()

    async def _save_uploads(files: list[UploadFile]) -> list[Path]:
        if len(files) > MAX_REFERENCES:
            raise HTTPException(400, f"max {MAX_REFERENCES} references")
        folder = ctx.paths.uploads / time.strftime("%Y-%m-%d") / uuid.uuid4().hex[:8]
        folder.mkdir(parents=True, exist_ok=True)
        out = []
        for f in files:
            name = re.sub(r"[^A-Za-z0-9._-]", "_", Path(f.filename or "ref").name)[:120]
            if Path(name).suffix.lower() not in IMAGE_EXT | VIDEO_EXT:
                raise HTTPException(400, f"unsupported file type: {name}")
            data = await f.read()
            if len(data) > MAX_UPLOAD_BYTES:
                raise HTTPException(400, f"{name} is larger than 500 MB")
            p = folder / name
            p.write_bytes(data)
            out.append(p)
        return out

    async def _generate(kind: str, params: str, files: list[UploadFile]):
        try:
            p = json.loads(params or "{}")
        except json.JSONDecodeError:
            raise HTTPException(400, "params must be JSON")
        if not p.get("prompt") and not files:
            raise HTTPException(400, "give a text prompt and/or reference files")
        paths = await _save_uploads(files)
        job = services.start_generate(ctx, kind, p, paths, p.get("kinds") or {})
        return job.to_dict()

    @app.post("/api/generate/image")
    async def gen_image(params: str = Form("{}"), files: list[UploadFile] = File(default=[])):
        return await _generate("image", params, files)

    @app.post("/api/generate/video")
    async def gen_video(params: str = Form("{}"), files: list[UploadFile] = File(default=[])):
        return await _generate("video", params, files)


    @app.post("/api/generate/audio")
    async def gen_audio(request: Request):
        body = await request.json()
        if not (body.get("prompt") or "").strip():
            raise HTTPException(400, "prompt required")
        return services.start_audio(ctx, body).to_dict()

    @app.post("/api/chat")
    async def chat(request: Request):
        body = await request.json()
        if body.get("lumi_connect") is True:
            from . import lumi_connect_chat
            lumi_connect_chat.require_native(request)
            return lumi_connect_chat.start_chat(ctx, body).to_dict()
        if not body.get("messages") and not body.get("prompt"):
            raise HTTPException(400, "messages or prompt required")
        return services.start_chat(ctx, body).to_dict()

    @app.get("/api/chat/history")
    def chat_history(request: Request, limit: int = 100):
        from .lumi_connect_chat import is_native
        rows = ctx.db.chat_history(limit)
        return rows if is_native(request) else [r for r in rows if not r.get("meta", {}).get("lumi_connect")]

    @app.get("/api/rag/search")
    def rag_search(q: str = "", k: int = 5):
        if not q:
            return []
        return ctx.rag().search(q, k=k)

    @app.post("/api/crawl")
    async def crawl(request: Request):
        try:
            return services.start_crawl(ctx, await request.json()).to_dict()
        except ValueError as e:
            raise HTTPException(400, str(e))

    @app.post("/api/train")
    async def train(request: Request):
        return services.start_train(ctx, await request.json()).to_dict()

    @app.post("/api/models/download")
    async def download(request: Request):
        body = await request.json()
        return services.start_download(ctx, body.get("keys") or []).to_dict()

    @app.post("/api/dataset/retag")
    def retag():
        return services.start_retag(ctx).to_dict()

    @app.get("/api/jobs")
    def jobs(request: Request):
        from .lumi_connect_chat import is_native
        local = is_native(request)
        return [j.to_dict() for j in ctx.jobs.list() if j.kind != "lumi-connect" or local]

    @app.get("/api/jobs/{job_id}")
    def job(job_id: str, request: Request):
        j = ctx.jobs.get(job_id)
        if not j:
            raise HTTPException(404, "no such job")
        if j.kind == "lumi-connect":
            from .lumi_connect_chat import require_native
            require_native(request)
        return j.to_dict()

    @app.post("/api/jobs/{job_id}/cancel")
    def cancel(job_id: str, request: Request):
        j = ctx.jobs.get(job_id)
        if j and j.kind == "lumi-connect":
            from .lumi_connect_chat import require_native
            require_native(request)
        return {"cancelled": ctx.jobs.cancel(job_id)}

    @app.get("/api/library")
    def library(limit: int = 200):
        items = []
        for o in ctx.db.outputs(limit):
            p = Path(o["path"])
            if p.exists():
                items.append({"id": o["id"], "kind": o["kind"], "prompt": o["prompt"], "created": o["created"],
                              "url": "/files/outputs/" + p.relative_to(ctx.paths.outputs).as_posix(),
                              "meta": read_sidecar(p) or o["meta"]})
        return items

    @app.get("/api/dataset")
    def dataset(limit: int = 120, offset: int = 0, q: str = "", source: str = ""):
        rows = ctx.db.images(limit=limit, offset=offset, search=q, source=source)
        for r in rows:
            try:
                r["url"] = "/files/dataset/" + Path(r["path"]).relative_to(ctx.paths.dataset_images).as_posix()
            except ValueError:
                r["url"] = ""
        return {"total": ctx.db.count_images(), "items": rows}

    @app.post("/api/dataset/upload")
    async def upload_training(files: list[UploadFile] = File(...)):
        paths = await _save_uploads(files)
        imgs = [p for p in paths if p.suffix.lower() in IMAGE_EXT]
        return services.import_user_refs(ctx, imgs)

    @app.post("/api/dataset/{image_id}/training")
    async def toggle(image_id: int, request: Request):
        ctx.db.set_training(image_id, bool((await request.json()).get("use", True)))
        return {"ok": True}

    def _serve(root: Path, rel: str):
        p = (root / rel).resolve()
        if root.resolve() not in p.parents or not p.is_file():
            raise HTTPException(404)
        return FileResponse(p)

    @app.get("/files/outputs/{rel:path}")
    def out_file(rel: str):
        return _serve(ctx.paths.outputs, rel)

    @app.get("/files/dataset/{rel:path}")
    def ds_file(rel: str):
        return _serve(ctx.paths.dataset_images, rel)

    # Each feature mounts in isolation: an import/startup error in one shows up in /api/health and as a 503 on
    # its own endpoints, instead of killing the whole server (it used to be one ImportError = blank app).
    from . import feature_guard as fg

    def _lumi():
        from .lumi.api import router as lumi_router
        return lumi_router(ctx)
    fg.mount(app, "lumi", _lumi, "/api/lumi")
    try:
        from .lumi.api import file_routes
        file_routes(app, ctx)
    except Exception as e:
        fg.note_error("lumi", f"file routes: {e}")

    def _vt():
        from .vtuber.api import router as vtuber_router
        return vtuber_router(ctx)
    fg.mount(app, "vtuber", _vt, "/api/vtuber")

    def _st():
        from .storage.api import router as storage_router
        return storage_router(ctx)
    fg.mount(app, "storage", _st, "/api/storage")

    def _cl():
        from .cloudsync.api import router as cloud_router
        return cloud_router(ctx)
    fg.mount(app, "cloud", _cl, "/api/cloud")

    def _ag():
        from .agents.api import router as agents_router
        return agents_router(ctx)
    fg.mount(app, "agents", _ag, "/api/agents")

    def _so():
        from .socials.api import router as socials_router
        return socials_router(ctx)
    fg.mount(app, "socials", _so, "/api/socials")

    @app.get("/manifest.webmanifest")
    def manifest():
        return FileResponse(WEB_DIR / "manifest.webmanifest", media_type="application/manifest+json")

    @app.get("/sw.js")
    def sw():
        return FileResponse(WEB_DIR / "sw.js", media_type="application/javascript")

    @app.get("/")
    def index():
        return FileResponse(WEB_DIR / "index.html")

    app.mount("/ui", StaticFiles(directory=WEB_DIR), name="ui")
    from .updater.api import install as install_updates
    install_updates(app)
    from .remote.api import install as install_remote
    install_remote(app)
    return app


def main():
    import uvicorn

    ap = argparse.ArgumentParser(description="LumiAI backend")
    ap.add_argument("--port", type=int, default=int(os.environ.get("LUMIAI_PORT") or os.environ.get("TOXICAI_PORT", 7860)))
    ap.add_argument("--host", default=None, help="ignored unless it is ::1; Lumi binds 127.0.0.1")
    ap.add_argument("--home", default=None, help="data folder (default %%USERPROFILE%%/LumiAI/data)")
    a = ap.parse_args()
    ctx = AppContext(Path(a.home) if a.home else None)
    host = bind_host(a.host, lan_access=ctx.settings.lan_access)
    os.environ["LUMIAI_BOUND_PORT"] = str(a.port)
    print(f"LumiAI {__version__} data={ctx.paths.root} http://{host}:{a.port}", flush=True)
    app = create_app(ctx)
    app.state.updates.start()
    app.state.remote.start()
    import atexit
    atexit.register(app.state.remote.stop)
    uvicorn.run(app, host=host, port=a.port, log_level="info")


if __name__ == "__main__":
    main()
