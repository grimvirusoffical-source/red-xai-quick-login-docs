"""HTTP API for VTuber mode: /api/vtuber/* plus the /vtuber avatar page (OBS browser-source friendly)."""
from __future__ import annotations

import asyncio
import json
import re
import tempfile
from pathlib import Path

from fastapi import APIRouter, File, HTTPException, Request, UploadFile
from fastapi.responses import FileResponse, StreamingResponse

WEB_DIR = Path(__file__).resolve().parent.parent / "web"


def router(ctx) -> APIRouter:
    r = APIRouter()

    def brain():
        return ctx.vtuber()

    @r.get("/vtuber")
    def page():
        return FileResponse(WEB_DIR / "vtuber.html")

    @r.get("/vtuber/reviews")
    def reviews_page():
        return FileResponse(WEB_DIR / "reviews.html")

    @r.get("/vtuber/looks")
    def looks_page():
        return FileResponse(WEB_DIR / "looks.html")

    @r.get("/vtuber/calls")
    def calls_page():
        return FileResponse(WEB_DIR / "calls.html")

    @r.get("/vtuber/training")
    def training_page():
        return FileResponse(WEB_DIR / "training.html")

    @r.get("/vtuber/connections")
    def connections_page():
        return FileResponse(WEB_DIR / "connections.html")

    from .. import feature_guard as fg

    def _social():
        from .social_api import router as social_router
        return social_router(ctx)
    fg.mount(r, "social", _social, "/api/vtuber/social")

    def _reviews():
        from .reviews_api import router as reviews_router
        return reviews_router(ctx)
    fg.mount(r, "reviews", _reviews, "/api/vtuber/site")

    def _private():                     # Lumi Private (E2E-encrypted owner chat) + private mood/persona
        from .private_api import router as private_router
        return private_router(ctx)
    fg.mount(r, "private", _private, "/api/private")

    # ---- per-viewport camera + 3D background (survives cache clears / restarts) ----
    from .viewport import ViewportStore
    def vp():
        return ViewportStore(Path(brain().root))

    @r.get("/api/vtuber/viewport/{name}")
    def viewport_get(name: str):
        try:
            return vp().get(name)
        except KeyError:
            raise HTTPException(404, "unknown viewport")

    @r.api_route("/api/vtuber/viewport/{name}", methods=["PUT", "POST"])   # POST = navigator.sendBeacon on page leave
    async def viewport_put(name: str, request: Request):
        try:
            body = json.loads((await request.body()) or b"{}")
            return vp().update(name, body)
        except KeyError:
            raise HTTPException(404, "unknown viewport")
        except ValueError as e:
            raise HTTPException(400, str(e))

    @r.get("/api/vtuber/status")
    def status():
        return brain().status()

    @r.get("/api/vtuber/persona")
    def get_persona():
        return brain().persona.get()

    @r.put("/api/vtuber/persona")
    async def put_persona(request: Request):
        try:
            return brain().persona.update(await request.json())
        except ValueError as e:
            raise HTTPException(400, str(e))

    # ---- free mocap library (CMU, retargeted) for mood-driven motion ----
    def _motions():
        from .mocap import Motions
        return Motions(brain().root)

    @r.get("/api/vtuber/motions")
    def motions_index():
        return _motions().index()

    @r.get("/api/vtuber/motions/{cid}")
    def motions_clip(cid: str):
        try:
            return FileResponse(_motions().clip(cid), media_type="application/json")
        except (KeyError, ValueError):
            raise HTTPException(404)

    @r.post("/api/vtuber/say")
    async def say(request: Request):
        """{text, user?, source?, speak_only?} -> the published 'say' event (reply text, expression, audio, visemes)."""
        b = await request.json()
        text = (b.get("text") or "").strip()
        if not text:
            raise HTTPException(400, "text required")
        fn = brain().speak if b.get("speak_only") else brain().handle
        args = (text,) if b.get("speak_only") else (text, str(b.get("user", ""))[:40], str(b.get("source", "local"))[:20])
        return await asyncio.to_thread(fn, *args)

    @r.post("/api/vtuber/outfit")
    async def outfit(request: Request):
        b = await request.json()
        try:
            patch = {k: b[k] for k in ("footwear", "bottom", "model") if k in b}
            if not patch:
                raise ValueError("send footwear, bottom and/or model")
            p = brain().persona.update({"outfit": patch})
        except ValueError as e:
            raise HTTPException(400, str(e))
        brain().publish({"type": "outfit", **p["outfit"]})
        return p["outfit"]

    @r.post("/api/vtuber/chat/start")
    async def chat_start(request: Request):
        b = await request.json()
        try:
            return brain().start_chat(b.get("platform", ""), b.get("channel", ""), b.get("video_id", ""),
                                      b.get("api_key", ""))
        except ValueError as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/chat/stop")
    async def chat_stop(request: Request):
        b = await request.json() if (await request.body()) else {}
        return brain().stop_chat(b.get("platform", ""))

    @r.post("/api/vtuber/stt")
    async def stt(audio: UploadFile = File(...), respond: bool = True, cohost: bool = False):
        from .stt import STT
        if not STT.available():
            raise HTTPException(400, "Speech input needs faster-whisper (pip install faster-whisper).")
        suffix = Path(audio.filename or "a.webm").suffix[:8] or ".webm"
        with tempfile.NamedTemporaryFile(suffix=suffix, delete=False) as f:
            f.write(await audio.read())
        try:
            text = await asyncio.to_thread(brain().stt.transcribe, Path(f.name))
        finally:
            Path(f.name).unlink(missing_ok=True)
        if not text:
            return {"text": ""}
        b = brain()
        user, src = (b.config.get()["creatorUsername"], "cohost") if cohost else ("mic", "voice")
        ev = await asyncio.to_thread(b.handle, text, user, src) if respond else None
        return {"text": text, "event": ev}

    # ---- tentari.json, mood, modes ----
    @r.get("/api/vtuber/config")
    def get_config():
        return brain().config.get()

    @r.put("/api/vtuber/config")
    async def put_config(request: Request):
        try:
            return brain().config.save(await request.json())
        except ValueError as e:
            raise HTTPException(400, str(e))

    @r.get("/api/vtuber/mood")
    def get_mood():
        return brain().mood.snapshot()

    @r.post("/api/vtuber/mood")
    async def post_mood(request: Request):
        b = await request.json()
        try:
            if b.get("mood"):
                brain().mood.set(b["mood"])
            elif b.get("event"):
                brain().mood.event(str(b["event"]), float(b.get("strength", 1.0)))
        except ValueError as e:
            raise HTTPException(400, str(e))
        snap = brain().mood.snapshot()
        brain().publish({"type": "mood", **snap})
        return snap

    @r.post("/api/vtuber/mode")
    async def post_mode(request: Request):
        b = await request.json()
        return brain().set_mode(b.get("evil"), b.get("cohost"))

    # ---- learning ----
    @r.get("/api/vtuber/learning")
    def learning_state():
        L = brain().learning()
        return {**L.state(), "memories": L.count()}

    @r.post("/api/vtuber/learning")
    async def learning_toggle(request: Request):
        b = await request.json()
        L = brain().learning()
        if "enabled" in b:
            return await asyncio.to_thread(L.set_enabled, bool(b["enabled"]))
        if "auto_train" in b or "min_new_for_train" in b:
            s = L.state()
            s.update({k: b[k] for k in ("auto_train", "min_new_for_train") if k in b})
            L._save_state(s)
            return s
        raise HTTPException(400, "send enabled, auto_train or min_new_for_train")

    @r.post("/api/vtuber/learning/upload")
    async def learning_upload(files: list[UploadFile] = File(...)):
        L = brain().learning()
        out = []
        for f in files:
            suffix = Path(f.filename or "f.bin").suffix[:10]
            with tempfile.NamedTemporaryFile(suffix=suffix, delete=False) as t:
                t.write(await f.read())
            try:
                r = await asyncio.to_thread(L.learn_file, Path(t.name), True)   # explicit uploads learn even when auto-learning is off
            except Exception as e:
                r = {"ok": False, "error": str(e)[:300]}
            finally:
                Path(t.name).unlink(missing_ok=True)
            out.append({"file": f.filename, **r})
        return {"results": out}

    @r.post("/api/vtuber/learning/cloud")
    async def learning_cloud(request: Request):
        b = await request.json()
        return await asyncio.to_thread(brain().learning().learn_cloud, ctx.cloud(), str(b.get("connection", "")),
                                       int(b.get("limit", 500)))

    @r.post("/api/vtuber/learning/train")
    async def learning_train():
        return await asyncio.to_thread(brain().learning().maybe_train, True)

    @r.post("/api/vtuber/learning/seed")
    async def learning_seed(request: Request):
        """Gather real training data from everything Lumi has done + legit public sources (background job)."""
        try:
            b = await request.json()
        except Exception:
            b = {}
        from ..lumi.seed import seed_all
        job = ctx.jobs.submit("seed", "Gather Lumi training data",
                              lambda rep: seed_all(ctx, brain(), rep, site=b.get("site", True),
                                                   recordings=b.get("recordings", True)))
        return {"job": job.to_dict()}

    @r.get("/api/vtuber/learning/seed")
    def learning_seed_report():
        p = ctx.lumi().root / "seed_report.json"
        return json.loads(p.read_text()) if p.exists() else {}

    @r.get("/api/vtuber/learning/recall")
    def learning_recall(q: str = "", k: int = 5):
        return brain().learning().recall(q, k) if q else []

    # ---- reviewer ----
    @r.post("/api/vtuber/review")
    async def review(request: Request):
        """{url, kind?, perform?: true} -> plan (script + score + screenshot), then perform live in the background."""
        b = await request.json()
        try:
            sess = await asyncio.to_thread(brain().reviewer().plan, str(b.get("url", "")), str(b.get("kind", "website")))
        except ValueError as e:
            raise HTTPException(400, str(e))
        except Exception as e:
            raise HTTPException(502, f"could not open the page: {str(e)[:200]}")
        if b.get("perform", True):
            brain().reviewer().perform_async(sess["id"])
        return sess

    @r.get("/api/vtuber/review/{sid}")
    def review_get(sid: str):
        s = brain().reviewer().sessions.get(sid)
        if not s:
            raise HTTPException(404)
        return s

    @r.post("/api/vtuber/review/{sid}/video")
    async def review_video(sid: str, autocut: bool = True):
        rv = brain().reviewer()
        if sid not in rv.sessions:
            raise HTTPException(404)
        try:
            out = await asyncio.to_thread(rv.compose_video, sid, autocut)
        except (ValueError, RuntimeError) as e:
            raise HTTPException(400, str(e))
        return {"video": f"/api/vtuber/review/{sid}/video.mp4", "path": str(out)}

    @r.get("/api/vtuber/review/{sid}/video.mp4")
    def review_video_file(sid: str):
        s = brain().reviewer().sessions.get(sid)
        if not s or not s.get("video"):
            raise HTTPException(404)
        return FileResponse(s["video"], media_type="video/mp4")

    @r.get("/api/vtuber/review/{sid}/page.png")
    def review_shot(sid: str):
        s = brain().reviewer().sessions.get(sid)
        if not s or not s.get("screenshot"):
            raise HTTPException(404)
        return FileResponse(s["screenshot"], media_type="image/png")

    @r.post("/api/vtuber/review/avatar")
    async def review_avatar(expression: str = "neutral", image: UploadFile = File(...)):
        if not re.fullmatch(r"[a-z]{2,12}", expression):
            raise HTTPException(400, "bad expression")
        p = brain().reviewer().root / f"avatar_{expression}.png"
        p.write_bytes(await image.read())
        return {"ok": True}

    @r.post("/api/vtuber/rtmp")
    async def rtmp(request: Request):
        b = await request.json()
        rv = brain().reviewer()
        if b.get("stop"):
            return rv.stop_rtmp()
        server, key = str(b.get("server", "")).strip(), str(b.get("key", "")).strip()
        if not key:   # one stream key: the one saved under Connections > Twitch (keychain)
            try:
                tgt = brain().social().rtmp_target()
                server, key = tgt.rsplit("/", 1)[0] + "/", tgt.rsplit("/", 1)[1]
            except Exception:
                raise HTTPException(400, "no stream key: save it once under Connections > Twitch")
        try:
            return rv.start_rtmp(server or "rtmp://live.twitch.tv/app/", key, video_file=str(b.get("video", "")))
        except ValueError as e:
            raise HTTPException(400, str(e))

    # ---- VTube Studio ----
    @r.get("/api/vtuber/vts")
    def vts_status():
        return brain().vts().status()

    @r.post("/api/vtuber/vts")
    async def vts_connect(request: Request):
        b = await request.json() if (await request.body()) else {}
        v = brain().vts()
        if b.get("disconnect"):
            v.disconnect()
            return v.status()
        st = await asyncio.to_thread(v.connect, str(b.get("url", "")))
        if v.authenticated:
            v.attach(brain())
        return st

    # ---- collab: a second VRM (grim's) next to Lumi AI ----
    @r.post("/api/vtuber/collab")
    async def collab_upload(model: UploadFile = File(...)):
        name = re.sub(r"[^A-Za-z0-9_.-]", "_", Path(model.filename or "collab.vrm").name)
        if not name.lower().endswith(".vrm"):
            raise HTTPException(400, "upload a .vrm file")
        d = brain().root / "collab"
        d.mkdir(parents=True, exist_ok=True)
        (d / name).write_bytes(await model.read())
        brain().publish({"type": "collab", "model": f"/api/vtuber/collab/{name}"})
        return {"model": f"/api/vtuber/collab/{name}"}

    @r.get("/api/vtuber/collab")
    def collab_list():
        d = brain().root / "collab"
        return [f"/api/vtuber/collab/{p.name}" for p in sorted(d.glob("*.vrm"))] if d.exists() else []

    @r.get("/api/vtuber/collab/{name}")
    def collab_file(name: str):
        p = brain().root / "collab" / Path(name).name
        if not p.exists():
            raise HTTPException(404)
        return FileResponse(p, media_type="model/gltf-binary")

    @r.get("/api/vtuber/audio/{name}")
    def audio(name: str):
        if not re.fullmatch(r"[0-9a-f]{12}\.wav", name):
            raise HTTPException(404)
        p = brain().audio_dir / name
        if not p.exists():
            raise HTTPException(404)
        return FileResponse(p, media_type="audio/wav")

    @r.get("/api/vtuber/events")
    async def events(request: Request):
        q = brain().subscribe()

        async def gen():
            try:
                yield "retry: 2000\n\n"
                while not await request.is_disconnected():
                    try:
                        ev = await asyncio.to_thread(q.get, True, 15)
                        yield f"data: {json.dumps(ev)}\n\n"
                    except Exception:
                        yield ": ping\n\n"
            finally:
                brain().unsubscribe(q)
        return StreamingResponse(gen(), media_type="text/event-stream")

    return r
