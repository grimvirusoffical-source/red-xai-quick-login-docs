"""HTTP API for Lumi models: /api/lumi/* (models, versions, datasets, training, runs, switcher, compare, history)."""
from __future__ import annotations

import json
import re
import time
import uuid
from pathlib import Path

from fastapi import APIRouter, File, Form, HTTPException, Request, UploadFile
from fastapi.responses import FileResponse

from . import catalog, compare
from .families import FAMILIES

MAX_UPLOAD = 2 * 1024 ** 3


def router(ctx) -> APIRouter:
    r = APIRouter(prefix="/api/lumi")

    def lumi():
        return ctx.lumi()

    def bad(e: Exception):
        raise HTTPException(400, str(e))

    async def save(files: list[UploadFile], sub: str) -> list[Path]:
        folder = ctx.paths.uploads / sub / time.strftime("%Y-%m-%d") / uuid.uuid4().hex[:8]
        folder.mkdir(parents=True, exist_ok=True)
        out = []
        for f in files:
            name = re.sub(r"[^A-Za-z0-9._-]", "_", Path(f.filename or "file").name)[:120]
            p = folder / name
            size = 0
            with open(p, "wb") as fh:
                while chunk := await f.read(1 << 20):
                    size += len(chunk)
                    if size > MAX_UPLOAD:
                        raise HTTPException(400, f"{name} is larger than 2 GB")
                    fh.write(chunk)
            out.append(p)
        return out

    @r.get("/models")
    def models():
        L = lumi()
        hw = ctx.hw.to_dict()
        stats = L.dataset_stats()
        fams = []
        for name, f in FAMILIES.items():
            act = L.registry.active(name)
            fams.append({**f.to_dict(), "versions": [v.to_dict() for v in reversed(L.registry.versions(name))],
                         "active": act.name if act else "", "dataset": stats[name],
                         "plan": L.plan(name), "next_version": f"{name}-v{L.registry.next_version(name)}"})
        return {"families": fams, "hardware": hw, "runs": L.runs(), "downloads": L.downloadables(),
                "config": L.config(), "rejected": L.store.reject_counts()}

    @r.post("/models/{family}/active")
    async def set_active(family: str, request: Request):
        try:
            lumi().registry.set_active(family, (await request.json()).get("name") or None)
        except ValueError as e:
            bad(e)
        return {"ok": True}

    @r.delete("/models/version/{name}")
    def delete_version(name: str):
        return {"deleted": lumi().registry.delete(name)}

    @r.post("/plan")
    async def plan(request: Request):
        b = await request.json()
        try:
            return lumi().plan(b.get("family"), b.get("base"), b.get("config") or {}, b.get("where") or "auto")
        except ValueError as e:
            bad(e)

    @r.post("/train")
    async def train(request: Request):
        b = await request.json()
        try:
            return lumi().start_train(b.get("family", ""), b)
        except (ValueError, RuntimeError) as e:
            bad(e)

    @r.get("/runs")
    def runs():
        return lumi().runs()

    @r.post("/runs/{run_id}/resume")
    def resume(run_id: str):
        try:
            return lumi().resume(run_id)
        except (ValueError, FileNotFoundError) as e:
            bad(e)

    @r.post("/datasets/upload")
    async def upload(files: list[UploadFile] = File(...)):
        paths = await save(files, "lumi")
        return lumi().ingest_files(paths)

    @r.get("/datasets")
    def datasets(limit: int = 60):
        L = lumi()
        clips = L.store.clips(limit=limit)
        for c in clips:
            try:
                c["url"] = "/files/lumi/" + Path(c["path"]).relative_to(L.root).as_posix()
            except ValueError:
                c["url"] = ""
        return {"stats": L.dataset_stats(), "clips": clips, "docs": L.store.docs(limit=limit)[-limit:]}

    @r.post("/datasets/clips/{clip_id}/training")
    async def clip_toggle(clip_id: int, request: Request):
        lumi().store.set_clip_training(clip_id, bool((await request.json()).get("use", True)))
        return {"ok": True}

    @r.post("/download")
    async def download(request: Request):
        try:
            return lumi().start_download((await request.json()).get("repos") or []).to_dict()
        except ValueError as e:
            bad(e)

    @r.post("/models/import")
    async def import_zip(file: UploadFile = File(...)):
        p = (await save([file], "imports"))[0]
        try:
            return lumi().import_model_zip(p).to_dict()
        except (ValueError, KeyError) as e:
            bad(e)

    @r.post("/image/merge")
    async def merge(request: Request):
        """{"items": [{"lora": "LumiImageGen-v2", "weight": 0.8}, ...], "base": "animagine-xl-3.1"}"""
        b = await request.json()
        L = lumi()
        items = []
        for it in b.get("items") or []:
            v = L.registry.get(it.get("lora", ""))
            if not v or v.family != "LumiImageGen" or not v.artifact("lora"):
                bad(ValueError(f"{it.get('lora')} is not a LumiImageGen LoRA version"))
            items.append((v, float(it.get("weight", 1.0))))
        if not items:
            bad(ValueError("choose at least one LumiImageGen LoRA version"))
        fam = FAMILIES["LumiImageGen"]
        base = fam.base(b.get("base") or items[0][0].meta["base"])

        def work(rep):
            from .train_image import merge_loras
            repo = base.repo
            from ..models import is_downloaded
            if base.key == "animagine-xl-3.1" and not is_downloaded(ctx.paths.models, repo):
                repo = ctx.settings.image_model
            out = L.root / "runs" / f"merge-{time.strftime('%Y%m%d-%H%M%S')}"
            merge_loras(L.base_path(repo, "LumiImageGen"), [(v.artifact("lora"), w) for v, w in items], out, rep)
            mv = L.registry.register("LumiImageGen", base=base.key, base_repo=base.repo, method="merged",
                                     files={"checkpoint": out},
                                     dataset={"merged_from": [v.name for v, _ in items],
                                              "items": sum(v.meta.get("dataset", {}).get("items") or 0 for v, _ in items)},
                                     metrics={}, training={"merge": [[v.name, w] for v, w in items]},
                                     compute=f"local:{ctx.hw.gpu_name}", base_license=base.license,
                                     non_commercial=base.non_commercial, extra={"parent": items[0][0].name})
            L.after_train(mv.name)
            return {"model": mv.name}

        return ctx.jobs.submit("train", f"merge {len(items)} LoRA(s) -> LumiImageGen", work).to_dict()

    @r.get("/config")
    def get_config():
        return lumi().config()

    @r.put("/config")
    async def put_config(request: Request):
        try:
            return lumi().update_config(await request.json())
        except ValueError as e:
            bad(e)

    # ---------------- per-tab model switcher
    @r.get("/switcher/{tab}")
    def switcher(tab: str):
        if tab not in catalog.TABS:
            raise HTTPException(404, "unknown tab")
        return {"tab": tab, "options": catalog.options(ctx, lumi(), tab),
                "selected": catalog.get_selection(ctx, lumi(), tab)}

    @r.put("/switcher/{tab}")
    async def set_switcher(tab: str, request: Request):
        try:
            return {"selected": catalog.set_selection(ctx, lumi(), tab, (await request.json()).get("model", ""))}
        except ValueError as e:
            bad(e)

    # ---------------- audio (multipart: params JSON + optional reference audio)
    @r.post("/audio")
    async def audio(params: str = Form("{}"), reference: UploadFile | None = File(default=None)):
        try:
            p = json.loads(params or "{}")
        except json.JSONDecodeError:
            bad(ValueError("params must be JSON"))
        if not (p.get("prompt") or "").strip():
            bad(ValueError("prompt required"))
        ref = (await save([reference], "refs"))[0] if reference is not None and reference.filename else None
        from .. import services
        return services.start_audio(ctx, p, ref).to_dict()

    # ---------------- compare + history
    @r.post("/compare")
    async def do_compare(request: Request):
        b = await request.json()
        try:
            return compare.start_compare(ctx, lumi(), b.get("tab", ""), b.get("models") or [], b.get("prompt", ""),
                                         b.get("seed"), b.get("params") or {}).to_dict()
        except ValueError as e:
            bad(e)

    @r.get("/compare")
    def compares(limit: int = 50):
        return compare.list_compares(lumi(), limit)

    # ---- Training overview (real metrics only; nothing is estimated except the ETA of a running run) ----
    TARGETS = {   # "first standalone version" criteria per model
        "LumiChat": {"data": ("curated training docs", 500), "heldout": 50, "beat": "held-out perplexity <= 90% of base",
                     "artifact": ("gguf",), "artifact_label": "merged adapter exported to GGUF (runs offline)"},
        "LumiImageGen": {"data": ("curated training images", 300), "beat": "mean CLIP score >= base + 0.01 on test prompts",
                         "artifact": ("merged", "checkpoint", "full"), "artifact_label": "merged SDXL .safetensors checkpoint"},
        "LumiAudio": {"data": ("seconds of curated audio", 3600), "beat": "mean CLAP score >= base + 0.01 on test prompts",
                      "artifact": ("merged", "checkpoint", "full"), "artifact_label": "merged MusicGen .safetensors"},
    }

    # ---------------------------------------------------------------- Train in cloud (LumiChat-v2+, Vertex AI)
    def cloud():
        from .cloud_pipeline import pipeline
        return pipeline(ctx)

    import threading as _th
    _t = _th.Timer(20, lambda: cloud())
    _t.daemon = True
    _t.start()          # resume a cloud run that was in flight when the backend restarted

    @r.get("/cloud/status")
    def cloud_status():
        try:
            return cloud().status()
        except Exception as e:
            return {"stage": "unavailable", "error": f"{type(e).__name__}: {e}"[:300], "stages": [], "active": False}

    @r.post("/cloud/train")
    async def cloud_train(request: Request):
        try:
            body = await request.json()
        except Exception:
            body = {}
        allowed = {"epochs", "stream_repeat", "vm", "region", "zone"}
        try:
            return cloud().start({k: v for k, v in (body or {}).items() if k in allowed})
        except Exception as e:
            bad(e)

    @r.post("/cloud/cancel")
    def cloud_cancel():
        return cloud().cancel()

    @r.post("/cloud/install")
    def cloud_install():
        try:
            return cloud().install_again()
        except Exception as e:
            bad(e)

    @r.get("/training/overview")
    def training_overview():
        L = lumi()
        st = L.dataset_stats()
        runs = L.runs()
        out = []
        for fam, tg in TARGETS.items():
            have = {"LumiChat": st["LumiChat"]["training"], "LumiImageGen": st["LumiImageGen"]["training"],
                    "LumiAudio": st["LumiAudio"]["seconds"]}[fam] or 0
            vers = L.registry.versions(fam)
            try:
                h = compare.history(ctx, L, fam)
            except Exception:
                h = {"versions": [], "base_perplexity": {}}
            trend = [{"name": v["name"], "t": v.get("created"),
                      "score": v.get("heldout_perplexity") or v.get("eval_perplexity") if fam == "LumiChat"
                      else v.get("mean_compare_score")} for v in h.get("versions", [])]
            cur = next((x for x in runs if x.get("family") == fam and x.get("status") in ("running", "pending", "queued")), None)
            last = next((x for x in runs if x.get("family") == fam), None)
            # milestone checks (each is a real yes/no)
            checks = [{"label": f"dataset >= {tg['data'][1]} {tg['data'][0]}", "ok": have >= tg["data"][1],
                       "value": have, "target": tg["data"][1]}]
            if fam == "LumiChat":
                ho = st["LumiChat"]["heldout"] or 0
                checks.append({"label": f"held-out test set >= {tg['heldout']} docs", "ok": ho >= tg["heldout"],
                               "value": ho, "target": tg["heldout"]})
            checks.append({"label": "at least one trained version", "ok": bool(vers), "value": len(vers), "target": 1})
            beat = False
            if trend and trend[-1]["score"] is not None:
                if fam == "LumiChat":
                    bp = next(iter(h.get("base_perplexity", {}).values()), None)
                    beat = bool(bp) and trend[-1]["score"] <= 0.9 * bp
                else:
                    bs = [e["metrics"].get("clip_score", e["metrics"].get("clap_score")) for c in h.get("compares", [])
                          for e in c.get("entries", []) if str(e.get("model", "")).startswith("base:")]
                    bs = [b for b in bs if b is not None]
                    beat = bool(bs) and trend[-1]["score"] >= sum(bs) / len(bs) + 0.01
            checks.append({"label": tg["beat"], "ok": beat})
            art = any(v.artifact(k) for v in vers for k in tg["artifact"])
            checks.append({"label": tg["artifact_label"], "ok": art})
            out.append({"family": fam, "dataset": {"have": have, "target": tg["data"][1], "unit": tg["data"][0],
                                                   "detail": st.get(fam)},
                        "current_run": cur and {**{k: cur.get(k) for k in ("id", "status", "step", "total_steps", "percent",
                                                                         "seconds", "created", "losses", "waiting")},
                                                "epoch": cur.get("epoch"),
                                                "eta_seconds": round(cur["seconds"] / cur["step"] * (cur["total_steps"] - cur["step"]))
                                                if cur.get("step") and cur.get("seconds") and cur.get("total_steps") else None},
                        "last_run": last and {k: last.get(k) for k in ("id", "status", "created", "updated", "error")},
                        "versions": len(vers), "trend": trend,
                        "plan": L.plan(fam).get("where"), "plan_reason": L.plan(fam).get("reason"),
                        "milestone": {"done": sum(c["ok"] for c in checks), "of": len(checks), "checks": checks}})
        out.append({"family": "Anime/Video", "missing": True,
                    "note": "No anime/video model exists yet. Anime stills come from LumiImageGen on the Animagine "
                            "base; there is no video model family to train."})
        cloud = sorted(p.name for p in (L.root / "cloud_jobs").glob("*.zip")) if (L.root / "cloud_jobs").exists() else []
        return {"models": out, "cloud_packages_waiting": cloud}

    @r.get("/history/{family}")
    def hist(family: str):
        try:
            return compare.history(ctx, lumi(), family)
        except ValueError as e:
            bad(e)

    @r.post("/evaluate/{family}")
    async def evaluate(family: str):
        L = lumi()
        vers = [v.name for v in L.registry.versions(family)]
        if not vers:
            bad(ValueError(f"no {family} versions yet"))
        if family.lower() == "lumichat":
            return ctx.jobs.submit("train", "LumiChat perplexity eval",
                                   lambda rep: compare.evaluate_chat(ctx, L, vers, rep)).to_dict()
        return compare.start_suite(ctx, L, family if family in FAMILIES else
                                   next(k for k in FAMILIES if k.lower() == family.lower()), newest=vers[-1]).to_dict()

    return r


def file_routes(app, ctx):
    @app.get("/files/lumi/{rel:path}")
    def lumi_file(rel: str):
        root = ctx.lumi().root.resolve()
        p = (root / rel).resolve()
        if root not in p.parents or not p.is_file():
            raise HTTPException(404)
        return FileResponse(p)
