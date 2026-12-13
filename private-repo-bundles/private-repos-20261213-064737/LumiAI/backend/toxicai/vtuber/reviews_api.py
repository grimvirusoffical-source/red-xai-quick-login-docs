"""HTTP API for LumiAI Reviews: /api/vtuber/site/*, /youtube/*, /library/*, /voices/*, /reviews/settings."""
from __future__ import annotations

import asyncio
import json
import re
from pathlib import Path

from fastapi import APIRouter, File, Form, HTTPException, Request, UploadFile
from fastapi.responses import Response as _Resp, FileResponse

SID = re.compile(r"[a-f0-9]{10}")
SHARE_OK = ("x", "instagram", "threads", "tiktok", "twitch")


def router(ctx) -> APIRouter:
    r = APIRouter()
    brain = ctx.vtuber

    def sr():
        return brain().site_reviewer()

    def sess(sid):
        if not SID.fullmatch(sid) or sid not in sr().sessions:
            raise HTTPException(404)
        return sr().sessions[sid]

    settings_file = lambda: Path(brain().root) / "reviews_settings.json"

    def settings() -> dict:
        try:
            d = json.loads(settings_file().read_text("utf-8"))
        except Exception:
            d = {}
        return {"auto_upload": bool(d.get("auto_upload", False)), "privacy": d.get("privacy", "public"),
                "shorts": bool(d.get("shorts", True)), "creators": d.get("creators", []),
                "look": d.get("look", "builtin:Tentari_v2_toon.vrm"), "framing": d.get("framing", "upper"),
                "share_platforms": [p for p in d.get("share_platforms", []) if p in SHARE_OK]}

    @r.get("/api/vtuber/reviews/settings")
    def get_settings():
        return settings()

    @r.put("/api/vtuber/reviews/settings")
    async def put_settings(request: Request):
        b = await request.json()
        cur = settings()
        if "privacy" in b and b["privacy"] not in ("public", "unlisted", "private"):
            raise HTTPException(400, "privacy must be public, unlisted or private")
        if "framing" in b and b["framing"] not in ("upper", "full"):
            raise HTTPException(400, "framing must be upper or full")
        if "creators" in b:
            b["creators"] = [{"name": str(c.get("name", ""))[:80],
                              "socials": {str(k)[:20]: str(v)[:200] for k, v in (c.get("socials") or {}).items()}}
                             for c in (b["creators"] or [])[:20]]
        if "share_platforms" in b:
            b["share_platforms"] = [p for p in (b["share_platforms"] or []) if p in SHARE_OK]
        cur.update({k: b[k] for k in ("auto_upload", "privacy", "shorts", "creators", "look", "framing",
                                      "share_platforms") if k in b})
        settings_file().write_text(json.dumps(cur, indent=2), "utf-8")
        brain().publish({"type": "look", "look": cur["look"], "framing": cur["framing"]})
        return cur

    # ---- site reviewer ----
    @r.post("/api/vtuber/site/start")
    async def site_start(request: Request):
        """{url, kind?, username?, password?, login_url?} -> session; sign-in + crawl run in her private browser."""
        b = await request.json()
        url, user = str(b.get("url", "")).strip(), str(b.get("username", ""))
        pw = b.pop("password", "") or ""
        try:
            sm = _sitemap_arg(b.get("sitemap"))
            s = await asyncio.to_thread(sr().run, sr().start, url, str(b.get("kind", "website")),
                                        bool(b.get("creator_work")))
        except ValueError as e:
            raise HTTPException(400, str(e))
        except RuntimeError as e:
            raise HTTPException(503, str(e))
        sid = s["id"]
        from . import jobs as _jb
        sr().sessions[sid]["job"] = _jb.keep_open()
        remember = bool(b.get("remember"))
        sr().sessions[sid]["remember"] = remember

        def job(password):
            try:
                u = user
                if remember and u and password:
                    sr().remember_login(url, u, password)        # Keychain only
                if remember and not password:
                    cred = sr().saved_login(url)
                    if cred:
                        u, password = cred
                if not password and b.get("quick_login", True):
                    cred = sr().best_login(url)            # her own identity (Keychain) by default
                    if cred:
                        u, password = cred
                if u and password:
                    sr().login(sid, u, password, str(b.get("login_url", "")))
                password = None
                if not (sm and sm["mode"] == "only"):
                    sr().crawl(sid, b.get("max_pages"))
                else:
                    sr()._guard(sr()._ctx[sid])
                if sm:                                  # applied AFTER login, in the logged-in session
                    try:
                        sr().apply_sitemap(sid, sm["data"], sm["name"], sm["url"], sm["mode"])
                    except Exception as e:
                        s_ = sr().sessions[sid]
                        s_["sitemap_error"] = str(e)[:300]
                        if sm["mode"] == "only" or not s_.get("pages"):
                            raise
                        sr()._publish(sid, "picking", text=f"Sitemap failed ({str(e)[:80]}); showing scanned pages")
            except Exception as e:
                sr()._publish(sid, "error", text=str(e)[:200])
        sr()._ex.submit(job, pw)
        pw = None
        return s

    def _sitemap_arg(v):
        """{"url"?, "name"?, "data_b64"?, "mode": "merge"|"only"} -> validated dict (or None)."""
        import base64
        from .sitemap import MAX_BYTES
        if not v:
            return None
        if not isinstance(v, dict):
            raise ValueError("sitemap must be an object")
        mode = v.get("mode", "merge")
        if mode not in ("merge", "only"):
            raise ValueError("sitemap mode must be merge or only")
        url, data = str(v.get("url") or "").strip(), None
        if v.get("data_b64"):
            if len(v["data_b64"]) > MAX_BYTES * 4 // 3 + 16:
                raise ValueError(f"sitemap file is too big (max {MAX_BYTES // 1048576} MB)")
            try:
                data = base64.b64decode(v["data_b64"], validate=True)
            except Exception:
                raise ValueError("sitemap file data isn't valid base64")
        if url and not re.match(r"(?i)^(https?://|/)", url):
            raise ValueError("sitemap link must start with http(s):// or /")
        if not url and not data:
            return None
        return {"url": url, "data": data, "name": str(v.get("name") or "")[:200], "mode": mode}

    @r.post("/api/vtuber/site/{sid}/sitemap")
    async def site_sitemap(sid: str, file: UploadFile | None = File(None), url: str = Form(""),
                           mode: str = Form("merge")):
        """Add a sitemap to an existing session (after login/scan): multipart file and/or url, mode merge|only."""
        from .sitemap import MAX_BYTES, SitemapError
        s = sess(sid)
        if s["status"] in ("signing_in", "crawling", "recording", "rendering", "sitemap"):
            raise HTTPException(409, "wait until sign-in and the scan finish")
        data, name = None, ""
        if file is not None:
            data = await file.read(MAX_BYTES + 1)
            name = file.filename or ""
            if len(data) > MAX_BYTES:
                raise HTTPException(413, f"sitemap file is too big (max {MAX_BYTES // 1048576} MB)")
        try:
            return await asyncio.to_thread(sr().run, sr().apply_sitemap, s["id"], data, name, url.strip(), mode)
        except Exception as e:
            s["status"] = "picking"
            raise HTTPException(400 if isinstance(e, SitemapError) else 502, str(e)[:300])

    @r.get("/api/vtuber/site/logins")
    def site_logins():
        return {"sites": sr().remembered()}

    @r.delete("/api/vtuber/site/logins/{host}")
    def site_forget(host: str):
        if not re.fullmatch(r"[A-Za-z0-9.\-:]{1,253}", host):
            raise HTTPException(400, "bad host")
        return {"sites": sr().forget_login(host)}

    @r.get("/api/vtuber/site/{sid}")
    def site_get(sid: str):
        return sr().public(sess(sid)["id"])

    @r.get("/api/vtuber/site/{sid}/live.jpg")
    def site_live(sid: str):
        p = sr().root / sess(sid)["id"] / "live.jpg"
        try:                                   # read a snapshot: the file is rewritten ~1/s while live; FileResponse
            data = p.read_bytes()              # streamed a growing file -> "Too much data for declared Content-Length"
        except OSError:
            raise HTTPException(404)
        return _Resp(data, media_type="image/jpeg", headers={"Cache-Control": "no-store"})

    @r.post("/api/vtuber/site/{sid}/select")
    async def site_select(sid: str, request: Request):
        b = await request.json()
        try:
            return sr().select(sess(sid)["id"], "all" if b.get("all") else b.get("urls", []))
        except ValueError as e:
            raise HTTPException(400, str(e))

    # ---- go-live ----
    @r.get("/api/vtuber/live")
    def live_status():
        return brain().golive().status()

    @r.put("/api/vtuber/live/settings")
    async def live_settings(request: Request):
        try:
            return brain().golive().save_settings(await request.json())
        except ValueError as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/live/start")
    async def live_start(request: Request):
        b = await request.json() if await request.body() else {}
        try:
            return await asyncio.to_thread(brain().golive().start, str(b.get("site") or "a website"),
                                           b.get("platforms"))
        except (ValueError, RuntimeError) as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/live/platform")
    async def live_platform(request: Request):
        """Add/drop YouTube or Twitch while live: {platform, on}."""
        b = await request.json()
        gl = brain().golive()
        try:
            fn = gl.add_platform if b.get("on") else gl.remove_platform
            return await asyncio.to_thread(fn, str(b.get("platform", "")))
        except (ValueError, RuntimeError) as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/live/avatar")
    async def live_avatar(request: Request):
        """Frames of her real 3D viewport from the hidden stage page (stage.html) -> stream compositor."""
        data = await request.body()
        if not data or len(data) > 6_000_000:
            raise HTTPException(400, "bad frame")
        brain().golive().comp.set_avatar(data)
        return {"ok": True}

    @r.get("/api/vtuber/live/stage_bg")
    def live_stage_bg():
        return {"background": brain().golive().settings()["stage_background"]}

    @r.get("/api/vtuber/live/level")
    def live_level():
        return brain().golive().level()

    # ---- output modes: built-in RTMP / Streamlabs-OBS / VTube Studio ----
    def ext():
        b = brain()
        if getattr(b, "_ext_out", None) is None:
            from .obs import ExternalOutput
            b._ext_out = ExternalOutput()
        return b._ext_out

    @r.get("/api/vtuber/output")
    def output_get(request: Request):
        base = str(request.base_url).rstrip("/")
        e = ext()
        return {"mode": brain().golive().settings()["output_mode"],
                "browser_source": f"{base}/ui/stage.html?obs=1", "audio_source": f"{base}/ui/stage.html?obs=1&audio=1",
                "obs_saved": e.has_secret("obs"), "streamlabs_saved": e.has_secret("streamlabs"),
                "vts": brain().vts().status(), "hear_locally": brain().monitor_settings()["hear_locally"]}

    @r.post("/api/vtuber/output/secret")
    async def output_secret(request: Request):
        b = await request.json()
        app, val = str(b.get("app", "")), str(b.get("value", ""))
        if app not in ("obs", "streamlabs") or not val:
            raise HTTPException(400, "app must be obs or streamlabs, value required")
        ext().save_secret(app, val)                   # Keychain only, never echoed back
        return {"ok": True}

    @r.post("/api/vtuber/output/test")
    async def output_test(request: Request):
        b = await request.json()
        app = str(b.get("app", ""))
        if app == "vts":
            v = brain().vts()
            st = await asyncio.to_thread(v.connect, str(b.get("url", "")))
            if v.authenticated:
                v.attach(brain())
            return {"ok": bool(v.authenticated), "app": "vts", **st}
        if app not in ("obs", "streamlabs"):
            raise HTTPException(400, "app must be obs, streamlabs or vts")
        return await asyncio.to_thread(ext().test, app, str(b.get("url", "")))

    @r.post("/api/vtuber/output/control")
    async def output_control(request: Request):
        b = await request.json()
        try:
            return await asyncio.to_thread(ext().control, str(b.get("app", "")), str(b.get("action", "")),
                                           str(b.get("scene", "")), str(b.get("url", "")))
        except Exception as e:
            raise HTTPException(400, str(e)[:300])

    @r.get("/api/vtuber/monitor")
    def monitor_get():
        return brain().monitor_settings()

    @r.put("/api/vtuber/monitor")
    async def monitor_put(request: Request):
        b = await request.json()
        return brain().monitor_settings({"hear_locally": bool(b.get("hear_locally", True))})

    @r.post("/api/vtuber/live/stop")
    def live_stop():
        return brain().golive().stop()

    @r.post("/api/vtuber/live/emergency")
    def live_emergency():
        return brain().golive().stop(emergency=True)

    @r.get("/api/vtuber/live/youtube-check")
    def live_yt_check():
        """Read-only: can the connected channel go live? (liveBroadcasts.list mine=true; starts nothing)."""
        yt = brain().youtube()
        st = yt.status()
        if not st.get("connected"):
            return {"ok": False, "connected": False, "error": "YouTube isn't connected"}
        try:
            brain().golive().yt_preflight(yt)
            return {"ok": True, "connected": True, "channel": st.get("channel")}
        except Exception as e:
            return {"ok": False, "connected": True, "channel": st.get("channel"), "error": str(e)[:400]}

    # ---- Just Chatting (free stream, no review) ----
    @r.get("/api/vtuber/justchat")
    def jc_status():
        return brain().just_chat().status()

    @r.post("/api/vtuber/justchat/start")
    async def jc_start(request: Request):
        b = await request.json() if await request.body() else {}
        try:
            return await asyncio.to_thread(brain().just_chat().start, bool(b.get("live", True)), b.get("platforms"),
                                           str(b.get("url") or ""))
        except (ValueError, RuntimeError) as e:
            raise HTTPException(400, str(e))

    @r.get("/api/vtuber/justchat/live.jpg")
    def jc_live():
        jc = brain().just_chat()
        f = sr().root / str(jc.sid or "none") / "live.jpg"
        try:
            data = f.read_bytes() if jc.sid else b""
        except OSError:
            data = b""
        if not data:
            raise HTTPException(404, "no frame yet")
        return _Resp(data, media_type="image/jpeg", headers={"Cache-Control": "no-store"})

    @r.post("/api/vtuber/justchat/stop")
    async def jc_stop():
        return await asyncio.to_thread(brain().just_chat().stop)

    @r.post("/api/vtuber/justchat/say")
    async def jc_say(request: Request):
        b = await request.json()
        try:
            return await asyncio.to_thread(brain().just_chat().say, str(b.get("text", "")), "text")
        except RuntimeError as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/justchat/mic")
    async def jc_mic(audio: UploadFile = File(...)):
        """Push-to-talk / always-on chunk -> local STT (faster-whisper) -> she answers (or runs the command)."""
        import tempfile
        from pathlib import Path as _P
        from .stt import STT
        if not STT.available():
            raise HTTPException(400, "Mic needs local speech-to-text (faster-whisper isn't installed) - use the text box.")
        suffix = _P(audio.filename or "a.webm").suffix[:8] or ".webm"
        with tempfile.NamedTemporaryFile(suffix=suffix, delete=False) as f:
            f.write(await audio.read())
        try:
            text = await asyncio.to_thread(brain().stt.transcribe, _P(f.name))
        finally:
            _P(f.name).unlink(missing_ok=True)
        if not text or len(text.strip()) < 2:
            return {"text": ""}
        try:
            return {"text": text, **(await asyncio.to_thread(brain().just_chat().say, text, "mic"))}
        except RuntimeError as e:
            raise HTTPException(400, str(e))

    @r.get("/api/vtuber/live/moderation")
    def live_modlog():
        return {"log": brain().golive().moderation_log()}

    def _go_live_for(s) -> object | None:
        """Live toggle on -> start the stream for this session. Errors are shown, never swallowed."""
        gl = brain().golive()
        if not gl.settings()["enabled"] or gl.state["live"]:
            return gl if gl.state["live"] else None
        from urllib.parse import urlparse
        try:
            gl.start(urlparse(s["url"]).netloc)
            s["went_live"] = True
            s.pop("live_error", None)
            return gl
        except Exception as e:
            s["live_error"] = str(e)[:400]
            sr()._publish(s["id"], s.get("status", "recording"), text="Couldn't go live: " + str(e)[:160],
                          live_error=str(e)[:400])
            return None

    def _end_live(s, gl):
        def end():
            if gl is not None and s.get("went_live"):
                res = gl.stop()
                s["live_result"] = {"youtube": res.get("youtube"), "error": res.get("error", ""),
                                    "frames": res.get("frames")}
        return end

    def _after(s):
        def after(_f):
            st = settings()
            if s.get("video") and st["auto_upload"]:
                auto_publish(s, st)
        return after

    @r.post("/api/vtuber/site/{sid}/review")
    def site_review(sid: str):
        s = sess(sid)
        from . import jobs as _jb
        if _jb.current():
            s["job"] = _jb.keep_open()
        if not s["selected"]:
            if s.get("status") in ("signing_in", "crawling", "sitemap", "recording"):
                raise HTTPException(409, "she's still busy with this site")
            s["selected"] = [p["url"] for p in s.get("pages", []) if not p.get("error")][:sr().AUTOPILOT_CAP]
            if not s["selected"]:
                raise HTTPException(400, "pick pages first")
        gl = _go_live_for(s)

        def job():
            try:
                sr().review(s["id"], end_live=_end_live(s, gl))
            except Exception as e:
                sr()._publish(s["id"], "error", text=str(e)[:200])
        fut = sr()._ex.submit(job)
        fut.add_done_callback(_after(s))
        return {"started": True, "id": s["id"], "live": bool(gl), "live_error": s.get("live_error")}

    @r.post("/api/vtuber/site/autoreview")
    async def site_autoreview(request: Request):
        """One click: {url, username?, password?, login_url?, remember?, sitemap?, max_pages?} -> she goes live (if
        the live toggle is on), introduces herself, logs in, explores every page she can find, reviews them all,
        gives the whole-site verdict and outro, ends the stream, renders, and auto-uploads if that's on."""
        b = await request.json()
        try:
            return await asyncio.to_thread(_autoreview, b)
        except ValueError as e:
            raise HTTPException(400, str(e))
        except RuntimeError as e:
            raise HTTPException(503, str(e))

    def _autoreview(b: dict) -> dict:
        url, user = str(b.get("url", "")).strip(), str(b.get("username", ""))
        pw = b.pop("password", "") or ""
        sm = _sitemap_arg(b.get("sitemap"))
        s = sr().run(sr().start, url, str(b.get("kind", "website")), bool(b.get("creator_work")))
        sid = s["id"]
        from . import jobs as _jb
        sr().sessions[sid]["job"] = _jb.keep_open()
        sess_ = sr().sessions[sid]
        remember = bool(b.get("remember"))
        sess_["remember"] = remember
        try:
            cap = max(1, min(int(b.get("max_pages") or sr().AUTOPILOT_CAP), sr().MAX_PAGES))
        except (TypeError, ValueError):
            cap = sr().AUTOPILOT_CAP
        gl = _go_live_for(sess_)

        def job(password):
            try:
                u = user
                if remember and u and password:
                    sr().remember_login(url, u, password)
                if remember and not password:
                    cred = sr().saved_login(url)
                    if cred:
                        u, password = cred
                sr().autopilot(sid, u, password, str(b.get("login_url", "")), live=gl, max_pages=cap, sitemap=sm,
                               end_live=_end_live(sess_, gl))
            except Exception as e:
                sr()._publish(sid, "error", text=str(e)[:200])
            finally:
                password = None
        fut = sr()._ex.submit(job, pw)
        pw = None
        fut.add_done_callback(_after(sess_))
        return {**sr().public(sid), "live": bool(gl), "live_error": sess_.get("live_error")}

    def auto_publish(s, st):
        """Auto-upload on: full video + Shorts to the connected YouTube channel, then the ticked platforms."""
        s["auto_publish"] = {"youtube": None, "share": {}}
        try:
            if brain().youtube().status()["connected"]:
                s["auto_publish"]["youtube"] = _upload(s, st)
            else:
                s["auto_publish"]["youtube"] = {"skipped": "YouTube not connected"}
        except Exception as e:
            s["upload_error"] = str(e)[:200]
            s["auto_publish"]["youtube"] = {"error": str(e)[:200]}
        if st.get("share_platforms"):
            s["auto_publish"]["share"] = share(s, st["share_platforms"])

    def share(s, plats):
        from .youtube import social_text
        clip = (s.get("shorts") or [None])[0] or s.get("video")
        yt_url = ((s.get("uploaded") or {}).get("video") or {}).get("url", "")
        soc = brain().social()
        res = {}
        for p in [p for p in plats if p != "youtube"]:
            try:
                res[p] = soc.in_browser_thread(soc.post, p, social_text(s, p, yt_url),
                                               None if p == "twitch" else (clip and Path(clip))).result(900)
            except Exception as e:
                res[p] = {"error": str(e)[:300]}
        s["shared"] = res
        return res

    r.auto_publish = auto_publish

    def _upload(s, st, creators=None, privacy=None, shorts=None):
        from .youtube import build_metadata
        yt = brain().youtube()
        creators = st["creators"] if creators is None else creators
        privacy = privacy or st["privacy"]
        out = {"video": yt.upload(s["video"], build_metadata(s, creators, privacy=privacy)), "shorts": []}
        if st["shorts"] if shorts is None else shorts:
            for p in s.get("shorts", []):
                out["shorts"].append(yt.upload(p, build_metadata(s, creators, short=True, privacy=privacy)))
        s["uploaded"] = out
        return out

    @r.post("/api/vtuber/site/{sid}/upload")
    async def site_upload(sid: str, request: Request):
        s = sess(sid)
        if not s.get("video"):
            raise HTTPException(400, "no video yet")
        b = await request.json() if await request.body() else {}
        try:
            return await asyncio.to_thread(_upload, s, settings(), b.get("creators"), b.get("privacy"), b.get("shorts"))
        except RuntimeError as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/site/{sid}/share")
    async def site_share(sid: str, request: Request):
        """Lumi AI posts the review (a Short if there is one, else the full MP4) to the picked platforms."""
        from .youtube import social_text
        s = sess(sid)
        b = await request.json() if await request.body() else {}
        plats = [p for p in b.get("platforms", []) if p != "youtube"]
        clip = (s.get("shorts") or [None])[0] or s.get("video")
        yt_url = ((s.get("uploaded") or {}).get("video") or {}).get("url", "")
        soc = brain().social()
        res = {}
        for p in plats:
            try:
                txt = social_text(s, p, yt_url)
                res[p] = await asyncio.wrap_future(soc.in_browser_thread(
                    soc.post, p, txt, None if p == "twitch" else (clip and Path(clip))))
            except Exception as e:
                res[p] = {"error": str(e)[:300]}
        s["shared"] = res
        return res

    @r.get("/api/vtuber/site/{sid}/metadata")
    def site_metadata(sid: str):
        from .youtube import build_metadata
        s, st = sess(sid), settings()
        return {"video": build_metadata(s, st["creators"], privacy=st["privacy"]),
                "short": build_metadata(s, st["creators"], short=True, privacy=st["privacy"])}

    @r.get("/api/vtuber/site/{sid}/video.mp4")
    def site_video(sid: str):
        s = sess(sid)
        if not s.get("video"):
            raise HTTPException(404)
        return FileResponse(s["video"], media_type="video/mp4", filename=Path(s["video"]).name)

    @r.get("/api/vtuber/site/{sid}/short/{n}.mp4")
    def site_short(sid: str, n: int):
        s = sess(sid)
        if not (0 <= n < len(s.get("shorts", []))):
            raise HTTPException(404)
        return FileResponse(s["shorts"][n], media_type="video/mp4", filename=Path(s["shorts"][n]).name)

    # ---- YouTube ----
    @r.get("/api/vtuber/youtube")
    def yt_status():
        return brain().youtube().status()

    @r.post("/api/vtuber/youtube/client")
    async def yt_client(request: Request):
        try:
            return brain().youtube().set_client((await request.body()).decode("utf-8", "replace"))
        except (ValueError, json.JSONDecodeError) as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/youtube/connect")
    def yt_connect():
        try:
            d = brain().youtube().begin()
        except RuntimeError as e:
            raise HTTPException(400, str(e))
        from ..private_browser import open_login
        try:
            opened = open_login(d["auth_url"])
        except Exception:
            opened = {"opened": False, "mode": "", "browser": ""}
        return {"auth_url": d["auth_url"], "redirect_uri": d["redirect_uri"],
                "opened": bool(opened.get("opened")), "mode": opened.get("mode") or "",
                "browser": opened.get("browser") or ""}

    @r.get("/api/vtuber/youtube/channels")
    def yt_channels():
        try:
            return {"channels": brain().youtube().channels()}
        except Exception as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/youtube/select")
    async def yt_select(request: Request):
        try:
            return brain().youtube().select_channel((await request.json()).get("id", ""))
        except Exception as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/youtube/disconnect")
    def yt_disconnect():
        return brain().youtube().disconnect()

    @r.post("/api/vtuber/youtube/channel")
    async def yt_channel():
        try:
            return await asyncio.to_thread(brain().youtube().setup_channel)
        except RuntimeError as e:
            raise HTTPException(400, str(e))

    # ---- looks library + Tripo ----
    @r.get("/api/vtuber/library")
    def lib_list():
        lib = brain().library()
        return {"looks": lib.list(), "tripo_key": lib.tripo.has_key(), "jobs": list(lib.jobs.values())[-10:]}

    @r.get("/api/vtuber/library/{lid}/model")
    def lib_model(lid: str):
        try:
            p = brain().library().path(lid)
        except (ValueError, KeyError):
            raise HTTPException(404)
        return FileResponse(p, media_type="model/gltf-binary")

    @r.delete("/api/vtuber/library/{lid}")
    def lib_delete(lid: str):
        try:
            return brain().library().delete(lid)
        except (ValueError, KeyError):
            raise HTTPException(404)

    @r.post("/api/vtuber/library/tripo-key")
    async def lib_key(request: Request):
        try:
            return brain().library().tripo.set_key((await request.json()).get("key", ""))
        except ValueError as e:
            raise HTTPException(400, str(e))

    @r.get("/api/vtuber/library/tripo-balance")
    def lib_balance():
        try:
            return brain().library().tripo.balance()
        except Exception as e:
            raise HTTPException(503, str(e)[:200])

    @r.post("/api/vtuber/library/generate-multiview")
    async def lib_generate_mv(name: str = Form(""), prompt: str = Form(""), kind: str = Form("full"),
                              front: UploadFile = File(...), left: UploadFile | None = File(None),
                              back: UploadFile | None = File(None), right: UploadFile | None = File(None)):
        views = [await f.read() if f is not None else None for f in (front, left, back, right)]
        try:
            return brain().library().generate_multiview(views, prompt, kind, name, wait=False)
        except ValueError as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/library/generate")
    async def lib_generate(mode: str = Form(...), prompt: str = Form(""), kind: str = Form("full"),
                           name: str = Form(""), body_of: str = Form(""), image: UploadFile | None = File(None)):
        data = await image.read() if image is not None else None
        if mode in ("image", "both") and not data:
            raise HTTPException(400, "attach a reference image (JPEG, PNG or WebP under 8 MB)")
        if mode == "text" and not prompt.strip():
            raise HTTPException(400, "describe the look")
        lib = brain().library()
        if not lib.tripo.has_key():
            raise HTTPException(400, "add your Tripo key first")
        try:
            job = lib.generate(mode, prompt, data if mode != "text" else None, kind, name, body_of or None, wait=False)
            from . import jobs as _jb
            cur = _jb.keep_open()
            if cur:
                _jb.board().jobs[cur]["follow"] = job["id"]
            return job
        except ValueError as e:
            raise HTTPException(400, str(e))

    # ---- generations gallery + Tripo 3D backgrounds ----
    @r.post("/api/vtuber/library/{lid}/add_fingers")
    async def lib_add_fingers(lid: str):
        if not re.fullmatch(r"[0-9a-f]{6,16}", lid):
            raise HTTPException(400, "bad look id")
        try:
            return await asyncio.to_thread(brain().library().add_fingers_copy, lid)
        except ValueError as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/library/rerig")
    async def lib_rerig(model: UploadFile = File(...), name: str = Form(""), kind: str = Form("full"),
                        source: str = Form(""), thumb: UploadFile | None = File(None)):
        lib = brain().library()
        if not lib.tripo.has_key():
            raise HTTPException(400, "add your Tripo key first (Looks > Tripo key)")
        data = await model.read()
        tb = await thumb.read() if thumb is not None else None
        try:
            job = lib.rerig(data, name, kind, tb, source)
        except ValueError as e:
            raise HTTPException(400, str(e))
        from . import jobs as _jb
        cur = _jb.keep_open()
        if cur:
            _jb.board().jobs[cur]["follow"] = job["id"]
        return job

    # ---- scene props (smart placement + plain-words fixes + undo) ----
    def _props():
        from .props import Props
        return Props(Path(brain().root))

    @r.get("/api/vtuber/props")
    def props_list():
        return {"props": _props().list()}

    @r.post("/api/vtuber/props")
    async def props_add(model: UploadFile = File(...), name: str = Form(""), prompt: str = Form("")):
        try:
            return _props().add(await model.read(), name or Path(model.filename or "Prop").stem, prompt)
        except ValueError as e:
            raise HTTPException(400, str(e))

    @r.get("/api/vtuber/props/{pid}/model")
    def props_model(pid: str):
        try:
            return FileResponse(_props().file(pid), media_type="model/gltf-binary")
        except (ValueError, KeyError):
            raise HTTPException(404)

    @r.delete("/api/vtuber/props/{pid}")
    def props_delete(pid: str):
        try:
            return _props().delete(pid)
        except (ValueError, KeyError):
            raise HTTPException(404)

    @r.get("/api/vtuber/scene/{vp}")
    def scene_get(vp: str):
        try:
            s = _props().scene(vp)
        except ValueError:
            raise HTTPException(400)
        return {"items": s.get("items", []), "undo": len(s.get("history", []))}

    @r.put("/api/vtuber/scene/{vp}")
    async def scene_put(vp: str, request: Request):
        b = await request.json()
        try:
            return _props().save_scene(vp, b.get("items", []), b.get("undoable", True))
        except ValueError as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/scene/{vp}/undo")
    def scene_undo(vp: str):
        return _props().undo(vp)

    @r.post("/api/vtuber/scene/command")
    async def scene_command(request: Request):
        """Plain words -> actions (rules first; LumiChat only when the rules can't tell)."""
        from .props import parse
        text = str((await request.json()).get("text", ""))[:300]
        b = brain()
        llm = (lambda msgs: b._generate(msgs, 160)[0])
        return await asyncio.to_thread(parse, text, llm)

    @r.get("/api/vtuber/generations")
    def generations():
        return brain().library().generations()

    @r.get("/api/vtuber/library/{lid}/thumb")
    def lib_thumb(lid: str):
        try:
            return (lambda p: FileResponse(p, media_type="image/png" if p.suffix == ".png" else "image/webp"))(brain().library().thumb(lid))
        except (ValueError, KeyError):
            raise HTTPException(404)

    @r.get("/api/vtuber/backgrounds")
    def bg_list():
        return {"backgrounds": brain().library().backgrounds()}

    @r.get("/api/vtuber/backgrounds/{bid}/model")
    def bg_model(bid: str):
        try:
            return FileResponse(brain().library().bg_file(bid), media_type="model/gltf-binary")
        except (ValueError, KeyError):
            raise HTTPException(404)

    @r.get("/api/vtuber/backgrounds/{bid}/thumb")
    def bg_thumb(bid: str):
        try:
            return FileResponse(brain().library().bg_file(bid, "thumb"), media_type="image/webp")
        except (ValueError, KeyError):
            raise HTTPException(404)

    @r.delete("/api/vtuber/backgrounds/{bid}")
    def bg_delete(bid: str):
        try:
            return brain().library().bg_delete(bid)
        except (ValueError, KeyError):
            raise HTTPException(404)

    @r.post("/api/vtuber/backgrounds/generate")
    async def bg_generate(prompt: str = Form(""), name: str = Form(""), image: UploadFile | None = File(None)):
        data = await image.read() if image is not None else None
        lib = brain().library()
        if not lib.tripo.has_key():
            raise HTTPException(400, "add your Tripo key first (Looks > Tripo key)")
        try:
            job = lib.generate_background(prompt, data or None, name)
        except ValueError as e:
            raise HTTPException(400, str(e))
        from . import jobs as _jb
        cur = _jb.keep_open()
        if cur:                                # the button's progress bar follows the Tripo job
            _jb.board().jobs[cur]["follow"] = job["id"]
        return job

    # ---- prank calls (Twilio) ----
    from fastapi.responses import Response as _Resp

    def _calls():
        return brain().calls()

    def _xml(x):
        return _Resp(x, media_type="application/xml")

    @r.get("/api/vtuber/calls")
    def calls_state():
        c = _calls()
        return {"settings": c.settings(), "dnc": c.dnc(), "history": c.history(),
                "active": [c.public(k) for k, v in c.calls.items() if v["status"] != "ended"]}

    @r.put("/api/vtuber/calls/settings")
    async def calls_settings(request: Request):
        try:
            return _calls().save_settings(await request.json())
        except ValueError as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/calls/start")
    async def calls_start(request: Request):
        b = await request.json()
        try:
            return await asyncio.to_thread(_calls().start, str(b.get("to", "")), str(b.get("goal", "")))
        except (ValueError, RuntimeError) as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/calls/chat")
    async def calls_chat(request: Request):
        b = await request.json()
        try:
            return {"reply": await asyncio.to_thread(_calls().chat, b.get("text", ""), b.get("history") or [])}
        except ValueError as e:
            raise HTTPException(400, str(e))
        except RuntimeError as e:
            raise HTTPException(503, str(e))

    @r.post("/api/vtuber/calls/hear")
    async def calls_hear(audio: UploadFile = File(...)):
        import tempfile
        from pathlib import Path as _P
        from .stt import STT
        if not STT.available():
            raise HTTPException(400, "Mic needs local speech-to-text (faster-whisper) - use the text box.")
        with tempfile.NamedTemporaryFile(suffix=(_P(audio.filename or "a.webm").suffix[:8] or ".webm"), delete=False) as f:
            f.write(await audio.read())
        try:
            return {"text": (await asyncio.to_thread(brain().stt.transcribe, _P(f.name))) or ""}
        finally:
            _P(f.name).unlink(missing_ok=True)

    @r.get("/api/vtuber/calls/ping")
    def calls_ping():
        return {"ok": True}

    @r.post("/api/vtuber/calls/inbound")
    async def calls_inbound(request: Request):
        """Someone calls the Twilio number back: polite AI notice, no conversation, hang up."""
        form = dict(await request.form())
        c = _calls()
        tok, pub = c._get("auth_token"), c._get("public_url")
        sig = request.headers.get("x-twilio-signature", "")
        from .calls import twilio_signature
        import hmac as _h
        if tok and pub and not (sig and _h.compare_digest(twilio_signature(pub + request.url.path, form, tok), sig)):
            raise HTTPException(403)
        c._log({"event": "inbound", "from": str(form.get("From", ""))[-4:]})
        return _xml('<?xml version="1.0" encoding="UTF-8"?><Response><Say voice="Polly.Joanna">Hi, this number '
                    'belongs to Lumi, an AI assistant. It doesn\'t take incoming calls. Bye!</Say><Hangup/></Response>')

    def _sms():
        b = brain()
        if getattr(b, "_owner_sms", None) is None:
            from .owner_sms import OwnerSMS
            b._owner_sms = OwnerSMS(b, _calls())
        return b._owner_sms

    @r.post("/api/vtuber/calls/sms")
    async def owner_sms_in(request: Request):
        """Twilio Messaging webhook. Fail closed: needs auth token + public URL + a valid signature."""
        form = {k: str(v) for k, v in (await request.form()).items()}
        c = _calls()
        pub = c._get("public_url")
        if not pub or not _sms().verify(pub + request.url.path, form, request.headers.get("x-twilio-signature", "")):
            raise HTTPException(403)
        dry = bool(request.headers.get("x-lumi-dry-run")) and not request.headers.get("x-lumi-public")
        return _xml(await asyncio.to_thread(_sms().handle, form, dry))

    @r.post("/api/vtuber/calls/sms/status")
    async def owner_sms_delivery(request: Request):
        """Twilio delivery status callback for Lumi's texts (signature checked)."""
        form = {k: str(v) for k, v in (await request.form()).items()}
        pub = _calls()._get("public_url")
        url = pub + request.url.path + ("?" + request.url.query if request.url.query else "")
        if not pub or not _sms().verify(url, form, request.headers.get("x-twilio-signature", "")):
            raise HTTPException(403)
        _sms().on_delivery(form, request.query_params.get("m", "")[:16])
        return {"ok": True}

    @r.get("/api/vtuber/sms/numbers")
    async def sms_numbers():
        """Numbers on the Twilio account Lumi can text from (read-only)."""
        try:
            ns = await asyncio.to_thread(_calls().numbers)
        except Exception as e:
            raise HTTPException(400, f"couldn't list your Twilio numbers: {str(e)[:120]}")
        return {"numbers": [{**{k: v for k, v in n.items() if k != "number"},
                             "label": ("toll-free " if n["toll_free"] else "") + "…" + n["number"][-4:]} for n in ns]}

    @r.post("/api/vtuber/sms/sender")
    async def sms_sender(request: Request):
        """Switch Lumi's sending number (Keychain) and re-point the new number's SMS webhook if the tunnel is up."""
        b = await request.json()
        try:
            n = await asyncio.to_thread(_calls().set_sender, str(b.get("sid", "")))
        except ValueError as e:
            raise HTTPException(400, str(e))
        t = _tunnel()
        if t.status()["status"] == "up" and t.url:
            try:
                t.state["webhook"] = await asyncio.to_thread(t._webhook, t.url)
            except Exception as e:
                t.state["webhook"] = f"failed: {str(e)[:120]}"
        return {"sender": "…" + n["number"][-4:], "toll_free": n["toll_free"], "verification": n["verification"],
                "tunnel": t.status()}

    def _texting_tunnel(step=None) -> dict:
        """Tunnel up + Twilio number's SmsUrl pointing at it (re-pointed even if the tunnel was already up)."""
        t = _tunnel()
        st = t.status()
        if not (st["status"] == "up" and st["running"]):
            if step:
                step("Opening the public URL so your replies reach her", 15)
            t.start(step)
        else:
            try:
                t.state["webhook"] = t._webhook(t.url)
            except Exception as e:
                t.state["webhook"] = f"failed: {str(e)[:120]}"
        st = t.status()
        if "failed" in str(st.get("webhook", "")) or "skipped" in str(st.get("webhook", "")):
            raise RuntimeError(f"couldn't point your Twilio number's SMS webhook here: {st.get('webhook')}")
        return st

    @r.post("/api/vtuber/sms/text-me")
    async def sms_text_me(request: Request):
        """The 'Text me' button: tunnel + SMS webhook ready, then Lumi texts the owner first."""
        try:
            b = await request.json()
        except Exception:
            b = {}
        from . import jobs as _jb
        jid = _jb.current()
        step = (lambda t, p=None: _jb.step(t, p, jid=jid)) if jid else None
        if b.get("dry_run"):
            return await asyncio.to_thread(_sms().text_me, True)
        if not _calls().configured():
            raise HTTPException(400, "add your Twilio settings first (Account SID, auth token, Lumi's number)")
        try:
            best = await asyncio.to_thread(_calls().best_sender)
            if best and not best["current"]:
                await asyncio.to_thread(_calls().set_sender, best["sid"])
            tun = await asyncio.to_thread(_texting_tunnel, step)
            if step:
                step("Lumi is writing you a text", 70)
            pub = _calls()._get("public_url")
            out = await asyncio.to_thread(_sms().text_me, False, pub + "/api/vtuber/calls/sms/status" if pub else "")
            return {**out, "tunnel": tun}
        except (ValueError, RuntimeError) as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/sms/end")
    def sms_end():
        return _sms().end_session()

    @r.get("/api/vtuber/sms/thread")
    async def sms_thread():
        s = _sms()
        await asyncio.to_thread(s.refresh_delivery)
        return {"messages": s.messages(), "status": s.status(), "tunnel": _tunnel().status()}

    @r.get("/api/vtuber/sms/check")
    async def sms_check():
        try:
            out = await asyncio.to_thread(_calls().check_account)
        except Exception as e:
            out = {"auth_ok": False, "problems": [f"couldn't reach Twilio: {str(e)[:120]}"]}
        return {**out, "tunnel": _tunnel().status(), "keychain": {k: v for k, v in _calls().settings().items()
                                                                     if k != "public_url"}}

    def _texting_autostart():
        """A texting session survives restarts: bring the tunnel back (and re-point the webhook) on app start."""
        import time as _t
        _t.sleep(25)
        try:
            if _sms().session()["active"] and _calls().configured():
                _tunnel().ensure()
        except Exception:
            pass
    import threading as _thr
    _thr.Thread(target=_texting_autostart, daemon=True, name="texting-autostart").start()

    @r.get("/api/vtuber/sms")
    def sms_status():
        return _sms().status()

    @r.put("/api/vtuber/sms")
    async def sms_save(request: Request):
        try:
            return _sms().save(await request.json())
        except ValueError as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/sms/forget")
    def sms_forget():
        return {"forgot": _sms().forget_last(), **_sms().status()}

    @r.get("/api/vtuber/filters")
    def filters_get():
        from .filters_file import FiltersFile
        ff = FiltersFile(brain().root)
        return {"filters": ff.data(), "error": ff.error, "path": str(ff.file)}

    @r.put("/api/vtuber/filters")
    async def filters_put(request: Request):
        from .filters_file import FiltersFile
        try:
            return {"filters": FiltersFile(brain().root).save(await request.json())}
        except ValueError as e:
            raise HTTPException(400, str(e))

    def _roam():
        b = brain()
        if getattr(b, "_roam", None) is None:
            from .free_roam import FreeRoam
            b._roam = FreeRoam(b, sr(), _calls())
        return b._roam

    @r.get("/api/vtuber/roam")
    def roam_status():
        return _roam().status()

    @r.post("/api/vtuber/roam/start")
    def roam_start():
        return _roam().start()

    @r.post("/api/vtuber/roam/stop")
    def roam_stop():
        return _roam().stop()

    @r.post("/api/vtuber/roam/suggest")
    async def roam_suggest(request: Request):
        d = await request.json()
        return _roam().suggest(str(d.get("user", "grim"))[:40], str(d.get("text", ""))[:200])

    # ---- creator control ----
    def _creator():
        b = brain()
        if getattr(b, "_creator", None) is None:
            from .creator_control import CreatorControl
            b._creator = CreatorControl(Path(b.root), _creator_actions())
        return b._creator

    def _creator_actions() -> dict:
        def end_stream(_):
            gl = brain().golive()
            if not gl.state.get("live"):
                return "not live"
            import threading as _t
            _t.Thread(target=gl.stop, daemon=True).start()
            return "ending stream"

        def review(url):
            if any(x.get("status") not in ("done", "error", "idle") and x.get("job") for x in sr().sessions.values()):
                return "a review is already running"
            u = url if url.startswith("http") else "https://" + url
            return "reviewing " + _autoreview({"url": u, "max_pages": 60}).get("url", u)

        def call_me(_):
            ph = _creator().settings()["phone"]
            if not ph:
                raise RuntimeError("no creator phone number set")
            gl = brain().golive()
            gl.comp.brb = "BRB - Lumi is on the phone" if gl.state.get("live") else ""
            try:
                c = _calls().start(ph, "Call the creator (grim): he asked you to call. Chat with him warmly.")
            except Exception:
                gl.comp.brb = ""
                raise

            def resume(_c):
                gl.comp.brb = ""
            cl = _calls()
            if not hasattr(cl, "on_end"):
                cl.on_end = {}
            cl.on_end[c["id"]] = resume
            return "calling creator" + (" (stream on BRB, muted)" if gl.comp.brb else "")

        def text_me(msg):
            ph = _creator().settings()["phone"]
            if not ph:
                raise RuntimeError("no creator phone number set")
            _calls().send_sms(ph, msg or "Hi grim, it's Lumi - you asked me to text you.")
            return "texted creator"

        return {"end_stream": end_stream, "review": review, "call_me": call_me, "text_me": text_me,
                "roam_on": lambda _: (_roam().start(), "roam on")[1], "roam_off": lambda _: (_roam().stop(), "roam off")[1],
                "evil_on": lambda _: (brain().set_mode(evil=True), "evil on")[1],
                "evil_off": lambda _: (brain().set_mode(evil=False), "evil off")[1],
                "cohost_on": lambda _: (brain().set_mode(cohost=True), "cohost on")[1],
                "cohost_off": lambda _: (brain().set_mode(cohost=False), "cohost off")[1]}

    ctx._creator_factory = _creator                     # golive.on_chat finds it via brain.ctx (no eager brain)

    # ---- talk mode (collab, consent-based speaker recognition) ----
    def _talk():
        b = brain()
        if getattr(b, "_talk", None) is None:
            from .talk_mode import TalkMode
            from ..cloudsync.secrets import SecretStore
            b._talk = TalkMode(Path(b.root), SecretStore())
        return b._talk

    def _pcm16k(data: bytes, name: str):
        import subprocess
        import tempfile
        import numpy as np
        from .voice import _ffmpeg
        with tempfile.NamedTemporaryFile(suffix=Path(name or "a.wav").suffix or ".wav") as f:
            f.write(data)
            f.flush()
            r = subprocess.run([_ffmpeg(), "-v", "error", "-i", f.name, "-ac", "1", "-ar", "16000", "-f", "f32le", "-"],
                               capture_output=True, timeout=120)
        if r.returncode:
            raise ValueError("couldn't read that audio")
        return np.frombuffer(r.stdout, np.float32)

    @r.get("/api/vtuber/talk")
    def talk_status():
        t = _talk()
        return {**t.state, "people": t.people(), "face_available": t.face_available()}

    @r.post("/api/vtuber/talk/mode")
    async def talk_mode_set(request: Request):
        _talk().state["on"] = bool((await request.json()).get("on"))
        return _talk().state

    @r.post("/api/vtuber/talk/enroll")
    async def talk_enroll(name: str = Form(...), consent: bool = Form(False), creator: bool = Form(False),
                          audio: UploadFile = File(...)):
        try:
            pcm = await asyncio.to_thread(_pcm16k, await audio.read(), audio.filename or "a.wav")
            return await asyncio.to_thread(_talk().enroll, name, pcm, consent, creator)
        except ValueError as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/talk/delete-me")
    async def talk_delete(request: Request):
        return {"deleted": _talk().delete_me(str((await request.json()).get("name", "")))}

    @r.post("/api/vtuber/talk/utterance")
    async def talk_utt(audio: UploadFile = File(...)):
        """One chunk of mic/Discord audio -> who spoke (diarized) + text -> creator voice commands / her reply."""
        data = await audio.read()
        pcm = await asyncio.to_thread(_pcm16k, data, audio.filename or "a.wav")
        segs = await asyncio.to_thread(_talk().diarize, pcm)
        import tempfile
        with tempfile.NamedTemporaryFile(suffix=Path(audio.filename or "a.wav").suffix or ".wav") as f:
            f.write(data)
            f.flush()
            text = await asyncio.to_thread(brain().stt.transcribe, Path(f.name))
        main = max(segs, key=lambda s: s["end"] - s["start"]) if segs else {"name": "unknown", "is_creator": False}
        res = {"segments": segs, "speaker": main["name"], "text": text}
        cc = _creator().on_voice(main, text)
        if cc is not None and not cc.get("ignored"):
            res["command"] = cc
            return res
        if _talk().state.get("on") and text.strip():
            mem = _talk().memory(main["name"]) if main["name"] != "unknown" else []
            brain().chat.push({"user": main["name"], "text": text, "platform": "voice", "memory": mem})
            brain()._ensure_picker()
        return res

    @r.get("/api/vtuber/creator-control")
    def cc_get():
        return {**_creator().settings(), "log": _creator().log(50)}

    @r.put("/api/vtuber/creator-control")
    async def cc_put(request: Request):
        b = await request.json()
        accs = b.get("accounts") or []
        for a in accs:                                    # resolve Twitch user IDs so display names can't spoof
            if a.get("platform") == "twitch" and a.get("username") and not a.get("user_id"):
                try:
                    soc = brain().social()
                    import requests as _rq
                    rr = _rq.get("https://api.twitch.tv/helix/users", params={"login": a["username"].lower()},
                                 headers=soc._twh(), timeout=15)
                    a["user_id"] = ((rr.json().get("data") or [{}])[0]).get("id", "")
                except Exception:
                    pass
        try:
            return _creator().save(b)
        except ValueError as e:
            raise HTTPException(400, str(e))

    @r.get("/api/vtuber/calls/allowlist")
    def allow_get():
        return {"allowlist": _calls().allowlist()}

    @r.post("/api/vtuber/calls/allowlist")
    async def allow_set(request: Request):
        d = await request.json()
        try:
            return {"allowlist": _calls().allow_remove(d["remove"]) if d.get("remove") else _calls().allow_add(str(d.get("number", "")))}
        except ValueError as e:
            raise HTTPException(400, str(e))

    def _tunnel():
        b = brain()
        if getattr(b, "_tunnel", None) is None:
            from .tunnel import Tunnel
            b._tunnel = Tunnel(_calls(), Path(b.root).parent.parent / "runtime" / "bin")
        return b._tunnel

    @r.get("/api/vtuber/calls/tunnel")
    def tunnel_status():
        return _tunnel().status()

    @r.post("/api/vtuber/calls/tunnel/start")
    async def tunnel_start():
        from . import jobs as _jb
        jid = _jb.current()
        step = (lambda t, p=None: _jb.step(t, p, jid=jid)) if jid else None
        try:
            return await asyncio.to_thread(_tunnel().start, step)
        except Exception as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/calls/tunnel/stop")
    async def tunnel_stop():
        return await asyncio.to_thread(_tunnel().stop)

    @r.get("/api/vtuber/calls/{cid}")
    def calls_get(cid: str):
        c = _calls()
        if cid not in c.calls:
            raise HTTPException(404)
        return c.public(cid)

    @r.post("/api/vtuber/calls/{cid}/instruct")
    async def calls_instruct(cid: str, request: Request):
        try:
            return _calls().instruct(cid, (await request.json()).get("text", ""))
        except KeyError:
            raise HTTPException(404)
        except ValueError as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/calls/{cid}/hangup")
    async def calls_hangup(cid: str):
        try:
            return await asyncio.to_thread(_calls().hangup, cid)
        except KeyError:
            raise HTTPException(404)

    @r.post("/api/vtuber/calls/dnc")
    async def calls_dnc(request: Request):
        b = await request.json()
        c = _calls()
        return {"dnc": c.dnc_remove(b["remove"]) if b.get("remove") else c.dnc_add(str(b.get("number", "")), "added by grim")}

    async def _tw(request: Request, cid: str):
        form = dict(await request.form())
        pub = _calls()._get("public_url")
        if request.headers.get("x-lumi-public") and pub:     # came through the tunnel gate: Twilio signed the public URL
            url = pub + request.url.path + ("?" + request.url.query if request.url.query else "")
        else:
            url = str(request.url).split("?")[0] + "?" + request.url.query if request.url.query else str(request.url)
        try:
            return _calls().check(cid, request.query_params.get("k", ""), url, form,
                                  request.headers.get("x-twilio-signature", "")), form
        except PermissionError:
            raise HTTPException(403)

    @r.post("/api/vtuber/calls/twiml/{cid}")
    async def calls_twiml(cid: str, request: Request):
        c, form = await _tw(request, cid)
        if form.get("AnsweredBy", "").startswith("machine"):
            _calls()._end(c, "voicemail - no message left")
            return _xml('<?xml version="1.0" encoding="UTF-8"?><Response><Hangup/></Response>')
        return _xml(await asyncio.to_thread(_calls().opening, c))

    @r.post("/api/vtuber/calls/turn/{cid}")
    async def calls_turn(cid: str, request: Request):
        c, form = await _tw(request, cid)
        return _xml(await asyncio.to_thread(_calls().turn, c, form.get("SpeechResult", "")))

    @r.post("/api/vtuber/calls/status/{cid}")
    async def calls_status(cid: str, request: Request):
        c, form = await _tw(request, cid)
        _calls().on_status(c, form.get("CallStatus", ""))
        return {"ok": True}

    @r.get("/api/vtuber/calls/audio/{cid}/{aid}")
    def calls_audio(cid: str, aid: str, k: str = ""):
        c = _calls()
        try:
            c.check(cid, k)
        except PermissionError:
            raise HTTPException(403)
        if not re.fullmatch(r"[a-f0-9]{12}", aid):
            raise HTTPException(404)
        f = Path(brain().audio_dir) / f"{aid}.wav"
        if not f.exists():
            raise HTTPException(404)
        return FileResponse(f, media_type="audio/wav")

    # ---- job progress (shared progress bar) ----
    @r.get("/api/vtuber/jobs/{jid}")
    def job_get(jid: str):
        from . import jobs as _jb
        j = _jb.board().get(jid)
        if j and j.get("follow"):
            f = _jb.board().get(j["follow"])
            if f:
                j.update({k: f[k] for k in ("progress", "steps", "text", "status", "result") if k in f})
        if not j:
            raise HTTPException(404)
        return j

    @r.get("/api/vtuber/jobs")
    def job_list(active: bool = True):
        from . import jobs as _jb
        js = list(_jb.board().jobs.values())
        return {"jobs": [j for j in js if not active or j["status"] == "running"][-50:]}

    @r.get("/api/vtuber/library/job/{jid}")
    def lib_job(jid: str):
        j = brain().library().jobs.get(jid)
        if not j:
            raise HTTPException(404)
        return j

    # ---- voices ----
    @r.get("/api/vtuber/voices")
    def voices():
        return brain().voices().state()

    @r.get("/api/vtuber/voices/designed")
    def voices_designed():
        from . import voice_design as vd
        return {"designed": brain().voices().state().get("designed"), "presets": vd.PRESETS,
                "samples": vd.SAMPLES, "soft": vd.SOFT, "cold": vd.COLD}

    @r.post("/api/vtuber/voices/design")
    async def voices_design(request: Request):
        """{lumi?: 0..1, evil?: 0..1, apply?: bool, preview?: float} - original designed voices (Kokoro stock
        speakers only). apply=true sets Lumi -> main voice and Evil Lumi -> evil-mode voice in tentari.json."""
        from . import voice_design as vd
        b = await request.json()
        if b.get("preview") is not None:
            return vd.blend(float(b["preview"]))
        d = vd.save_library(brain().voices().root, b.get("lumi"), b.get("evil"))
        if b.get("apply"):
            c = brain().config
            try:
                raw = json.loads(c.file.read_text("utf-8"))
            except Exception:
                raw = {}
            both = vd.apply_to_config({"evil": raw.get("evil") or {}, "voice": brain().persona.get().get("voice")}, d)
            raw["evil"] = both["evil"]
            c.save(raw)                                   # Evil Lumi -> tentari.json evil.voice
            brain().persona.update({"voice": both["voice"]})   # Lumi -> persona voice
        return d

    @r.post("/api/vtuber/voices/take")
    async def voice_take(name: str = Form(...), audio: UploadFile = File(...)):
        data = await audio.read()
        try:
            return await asyncio.to_thread(brain().voices().add_take, name, audio.filename or "take.wav", data)
        except (ValueError, RuntimeError) as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/voices/id")
    async def voice_id(request: Request):
        b = await request.json()
        try:
            return brain().voices().set_voice_id(b.get("name", ""), b.get("voice_id", ""))
        except ValueError as e:
            raise HTTPException(400, str(e))

    @r.post("/api/vtuber/voices/activate")
    async def voice_activate(request: Request):
        try:
            return brain().voices().activate((await request.json()).get("name"))
        except KeyError:
            raise HTTPException(404)

    @r.post("/api/vtuber/voices/xai-key")
    async def voice_key(request: Request):
        k = str((await request.json()).get("key", "")).strip()
        if not re.fullmatch(r"xai-[A-Za-z0-9]{20,}", k):
            raise HTTPException(400, "that doesn't look like an xAI key (xai-...)")
        brain().voices().secrets.set("xai", "api_key", k)
        return {"saved": True}

    return r
