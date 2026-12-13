"""Lumi AI's looks library + Tripo generation.

* Library: every saved look (built-in VRMs + Tripo generations) with meta (name, kind upper|full, body_of, prompt).
  Delete is permanent (files removed from disk, no trash). "New outfit" keeps an existing body and re-textures it.
* Tripo: text, image, or text+image -> model, always the newest model at the highest settings, always anime Lumi
  (Lumi AI) and always fully clothed (the safety floor's negative prompt cannot be removed). Then auto-rig (biped)
  so face, hair (spring bones) and upper body animate in the app.
The Tripo key is read from the OS keychain (set in the app) or env TRIPO_API_KEY; it is never returned or logged.
"""
from __future__ import annotations

import json
import os
import re
import shutil
import threading
import time
import uuid
from pathlib import Path

import requests

from ..cloudsync.secrets import SecretStore
from . import safety

TRIPO_API = "https://api.tripo3d.ai/v2/openapi"
LATEST_MODEL = os.environ.get("LUMI_TRIPO_MODEL", "v3.1-20260211")   # Tripo's "latest, best quality" (Oct 2026)
HIGHEST = {"texture": True, "pbr": True, "texture_quality": "detailed", "geometry_quality": "detailed",
           "face_limit": 200000, "auto_size": True}
ANIME_STYLE = ("Anime style Lumi AI, cel-shaded anime game character, clean detailed hand-painted textures, "
               "expressive anime face with large eyes, detailed hair strands, standing in T-pose, arms out, "
               "feet flat on the ground. Fully clothed. Adult (23).")
FLOOR_NEGATIVE = "nude, naked, underwear only, lingerie, revealing, child, childlike, loli, extra limbs, merged fingers"
IMG_TYPES = {b"\xff\xd8\xff": "jpg", b"\x89PNG": "png", b"RIFF": "webp"}
MAX_IMAGE = 8 * 1024 * 1024
BUILTIN = [("Tentari_v2.vrm", "Lumi AI v2 (Tripo, PBR)"), ("Tentari_v2_toon.vrm", "Lumi AI v2 (toon)"),
           ("Tentari.vrm", "Lumi AI v1 (procedural)")]


def sniff_image(data: bytes) -> str:
    if len(data) > MAX_IMAGE:
        raise ValueError("reference image must be under 8 MB")
    for magic, t in IMG_TYPES.items():
        if data.startswith(magic) and (t != "webp" or data[8:12] == b"WEBP"):
            return t
    raise ValueError("reference image must be JPEG, PNG or WebP")


def build_prompt(user_prompt: str, kind: str = "full") -> str:
    p = re.sub(r"\s+", " ", user_prompt or "").strip()[:900]
    if p and safety.floor_violations(p):
        raise ValueError("that prompt trips the safety floor (she stays fully clothed and adult)")
    body = "Upper body and head, waist up." if kind == "upper" else "Full body, head to toe, bare detailed feet visible."
    return f"{ANIME_STYLE} {body} {p}".strip()[:1024]


class Tripo:
    def __init__(self, secrets: SecretStore | None = None, http=None):
        self.secrets = secrets or SecretStore()
        self.http = http or requests

    def key(self) -> str:
        k = None
        try:
            k = self.secrets.get("tripo", "api_key")
        except Exception:
            pass
        k = k or os.environ.get("TRIPO_API_KEY")
        if not k:
            raise RuntimeError("add your Tripo API key in Her looks > Tripo key")
        return k

    def set_key(self, key: str) -> dict:
        key = (key or "").strip()
        if not re.fullmatch(r"tsk_[A-Za-z0-9_\-]{10,}", key):
            raise ValueError("that doesn't look like a Tripo key (tsk_...)")
        self.secrets.set("tripo", "api_key", key)
        return {"saved": True}

    def has_key(self) -> bool:
        try:
            return bool(self.key())
        except Exception:
            return False

    def _h(self):
        return {"Authorization": f"Bearer {self.key()}"}

    def upload(self, data: bytes) -> tuple[str, str]:
        t = sniff_image(data)
        r = self.http.post(f"{TRIPO_API}/upload", headers=self._h(), files={"file": (f"ref.{t}", data, f"image/{t}")},
                           timeout=120)
        js = r.json()
        tok = (js.get("data") or {}).get("image_token")
        if not tok:
            raise RuntimeError(f"Tripo upload failed: {str(js)[:200]}")
        return tok, t

    def balance(self) -> dict:
        """Tripo credit balance {balance, frozen} (read-only)."""
        js = self.http.get(f"{TRIPO_API}/user/balance", headers=self._h(), timeout=30).json()
        d = js.get("data") or {}
        if "balance" not in d:
            raise RuntimeError(f"Tripo balance unavailable: {str(js.get('message') or js)[:120]}")
        return {"balance": d.get("balance"), "frozen": d.get("frozen")}

    def multiview_body(self, tokens: list, prompt: str = "") -> dict:
        """[front, left, back, right] (None for a missing view; front is required)."""
        if not tokens or not tokens[0]:
            raise ValueError("multiview needs at least the front view")
        files = [{"type": tk[1], "file_token": tk[0]} if tk else {} for tk in (list(tokens) + [None] * 4)[:4]]
        b = {"type": "multiview_to_model", "model_version": LATEST_MODEL, "files": files, **HIGHEST}
        return b

    def task(self, body: dict) -> str:
        r = self.http.post(f"{TRIPO_API}/task", headers={**self._h(), "Content-Type": "application/json"},
                           json=body, timeout=60)
        js = r.json()
        tid = (js.get("data") or {}).get("task_id")
        if not tid:
            raise RuntimeError(f"Tripo rejected the task: {str(js.get('message') or js)[:200]}")
        return tid

    def wait(self, tid: str, every: float = 8, limit: float = 1800, on=None) -> dict:
        end = time.time() + limit
        while time.time() < end:
            d = (self.http.get(f"{TRIPO_API}/task/{tid}", headers=self._h(), timeout=60).json().get("data") or {})
            on and on(d.get("status"), d.get("progress"))
            if d.get("status") in ("success", "failed", "banned", "expired", "cancelled", "unknown"):
                return d
            time.sleep(every)
        return {"status": "timeout"}

    def generation_body(self, mode: str, prompt: str, image_token: str | None = None, image_type: str = "png") -> dict:
        if mode == "text":
            return {"type": "text_to_model", "model_version": LATEST_MODEL, "prompt": prompt,
                    "negative_prompt": FLOOR_NEGATIVE, **HIGHEST}
        if mode in ("image", "both"):
            if not image_token:
                raise ValueError("image mode needs a reference image")
            b = {"type": "image_to_model", "model_version": LATEST_MODEL,
                 "file": {"type": image_type, "file_token": image_token}, **HIGHEST}
            if mode == "both":
                b["prompt"] = prompt            # guidance text alongside the reference (H3 image_to_model)
            return b
        raise ValueError("mode must be text, image or both")

    def outfit_body(self, base_task: str, prompt: str) -> dict:
        """Same body, new clothes: re-texture the existing model's geometry with a new outfit prompt."""
        return {"type": "texture_model", "original_model_task_id": base_task, "model_version": LATEST_MODEL,
                "texture_prompt": {"text": prompt}, "texture": True, "pbr": True, "texture_quality": "detailed"}

    @staticmethod
    def rig_body(task_id: str) -> dict:
        return {"type": "animate_rig", "original_model_task_id": task_id, "out_format": "glb", "rig_type": "biped",
                "spec": "tripo"}

    # ---- v3 API (re-rig an uploaded model): /v3/files -> /v3/animations/rig-check -> /v3/animations/rig
    V3 = "https://openapi.tripo3d.ai/v3"
    RIG_MODEL = "v1.0-20240301"          # Tripo's humanoid (biped) rigger; 90+ animation presets

    def v3_upload_model(self, data: bytes, filename: str = "model.glb") -> str:
        r = self.http.post(f"{self.V3}/files", headers=self._h(), timeout=300,
                           files={"file": (filename, data, "model/gltf-binary")})
        js = r.json()
        tok = (js.get("data") or {}).get("file_token")
        if not tok:
            raise RuntimeError(f"Tripo model upload failed: {str(js.get('message') or js)[:200]}")
        return tok

    def v3_task(self, path: str, body: dict) -> str:
        r = self.http.post(f"{self.V3}{path}", headers={**self._h(), "Content-Type": "application/json"},
                           json=body, timeout=60)
        js = r.json()
        tid = (js.get("data") or {}).get("task_id")
        if not tid:
            raise RuntimeError(f"Tripo rejected {path}: {str(js.get('message') or js)[:200]}")
        return tid

    def v3_wait(self, tid: str, every: float = 6, limit: float = 1800, on=None) -> dict:
        end = time.time() + limit
        while time.time() < end:
            d = (self.http.get(f"{self.V3}/tasks/{tid}", headers=self._h(), timeout=60).json().get("data") or {})
            on and on(d.get("status"), d.get("progress"))
            if d.get("status") in ("success", "failed", "banned", "expired", "cancelled", "unknown"):
                return d
            time.sleep(every)
        return {"status": "timeout"}

    @classmethod
    def rerig_body(cls, file_token: str) -> dict:
        """Humanoid VTuber rig: biped skeleton, Tripo bone spec (retarget-compatible), GLB out."""
        return {"input": file_token, "model": cls.RIG_MODEL, "rig_type": "biped", "spec": "tripo", "out_format": "glb"}

    def download(self, url: str, dest: Path) -> Path:
        with self.http.get(url, stream=True, timeout=600) as r:
            with open(dest, "wb") as f:
                for c in r.iter_content(1 << 20):
                    f.write(c)
        return dest


class Library:
    def __init__(self, root: Path, models_dir: Path, tripo: Tripo | None = None):
        self.root = Path(root) / "library"
        self.root.mkdir(parents=True, exist_ok=True)
        self.models_dir = Path(models_dir)
        self.tripo = tripo or Tripo()
        self.jobs: dict[str, dict] = {}
        self._hidden = self.root / "hidden_builtins.json"

    def _meta(self, d: Path) -> dict | None:
        try:
            return json.loads((d / "meta.json").read_text("utf-8"))
        except Exception:
            return None

    def list(self) -> list[dict]:
        hidden = set(json.loads(self._hidden.read_text()) if self._hidden.exists() else [])
        out = [{"id": f"builtin:{f}", "name": n, "kind": "full", "builtin": True, "file": f"ui/vtuber/models/{f}",
                "body_of": None} for f, n in BUILTIN if (self.models_dir / f).exists() and f not in hidden]
        for d in sorted(self.root.iterdir(), key=lambda p: p.stat().st_mtime, reverse=True):
            m = d.is_dir() and self._meta(d)
            if m and m.get("file"):
                out.append({**m, "file": f"api/vtuber/library/{m['id']}/model"})
        return out

    def path(self, lid: str) -> Path:
        if not re.fullmatch(r"[a-f0-9]{12}", lid or ""):
            raise ValueError("bad id")
        if not (self.root / lid).exists():
            self._pull_back(lid)
        m = self._meta(self.root / lid)
        if not m:
            raise KeyError(lid)
        return self.root / lid / m["file"]

    def _pull_back(self, lid: str) -> None:
        """Storage tiers may have offloaded this look to GCS: restore it on demand (checksummed)."""
        try:
            from ..context import AppContext
            from ..storage.tiers import StorageTiers
            data = self.root.parent.parent
            if (self.root / f"{lid}.lumi-offloaded.json").exists():
                StorageTiers(data, AppContext(data).cloud()).ensure_local("looks", lid)
        except Exception:
            pass

    def save(self, name: str, model_file: Path, kind: str = "full", prompt: str = "", body_of: str | None = None,
             task_id: str | None = None, rig_task: str | None = None) -> dict:
        lid = uuid.uuid4().hex[:12]
        d = self.root / lid
        d.mkdir()
        dest = d / ("model" + Path(model_file).suffix.lower())
        shutil.copyfile(model_file, dest)
        m = {"id": lid, "name": (name or "Look")[:60], "kind": "upper" if kind == "upper" else "full",
             "prompt": prompt[:1024], "body_of": body_of, "task_id": task_id, "rig_task": rig_task,
             "file": dest.name, "created": time.time(), "builtin": False}
        (d / "meta.json").write_text(json.dumps(m, indent=2), "utf-8")
        return m

    def delete(self, lid: str) -> dict:
        """Permanent: removes the model files from disk (no trash, no undo)."""
        if lid.startswith("builtin:"):
            f = lid.split(":", 1)[1]
            hidden = set(json.loads(self._hidden.read_text()) if self._hidden.exists() else [])
            hidden.add(f)
            self._hidden.write_text(json.dumps(sorted(hidden)))
            p = self.models_dir / f
            if p.exists():
                p.unlink()
            return {"deleted": lid, "permanent": True}
        self.path(lid)
        shutil.rmtree(self.root / lid)
        return {"deleted": lid, "permanent": True}

    # ---- generation jobs (persisted: they keep running and resume after a restart) ----
    @property
    def _jobs_file(self) -> Path:
        return self.root / "jobs.json"

    def _save_jobs(self):
        try:
            tmp = self._jobs_file.with_suffix(".tmp")
            tmp.write_text(json.dumps(list(self.jobs.values())[-200:], indent=1), "utf-8")
            tmp.replace(self._jobs_file)
        except OSError:
            pass

    def _upd(self, job: dict, **kw):
        job.update(kw, updated=time.time())
        if kw.get("step"):
            job.setdefault("steps", []).append({"t": time.time(), "text": kw["step"]})
            job["steps"] = job["steps"][-30:]
        self._save_jobs()
        try:
            from . import jobs as _jb
            _jb.board().mirror(job)
        except Exception:
            pass

    def load_jobs(self):
        """On start: reload job history and resume anything Tripo was still working on."""
        try:
            for j in json.loads(self._jobs_file.read_text("utf-8")):
                self.jobs[j["id"]] = j
        except Exception:
            return
        for j in list(self.jobs.values()):
            if j.get("status") not in ("done", "error"):
                if j.get("mode") == "rerig" and (j.get("rig_task") or (self.root / f"_rerig_{j['id']}.glb").exists()):
                    self._upd(j, step="Resuming after restart")
                    threading.Thread(target=self._run_rerig, args=(j,), daemon=True).start()
                elif j.get("task_id") or j.get("rig_task"):
                    self._upd(j, step="Resuming after restart")
                    threading.Thread(target=self._run, args=(j, None, None), daemon=True).start()
                else:
                    self._upd(j, status="error", error="interrupted before it reached Tripo - start it again",
                              step="Failed: interrupted before submit")

    @property
    def bg_root(self) -> Path:
        d = self.root.parent / "backgrounds"
        d.mkdir(parents=True, exist_ok=True)
        return d

    def backgrounds(self) -> list[dict]:
        out = []
        for d in sorted(self.bg_root.iterdir(), key=lambda p: p.stat().st_mtime, reverse=True):
            m = d.is_dir() and self._meta(d)
            if m and m.get("file"):
                out.append({**m, "url": f"/api/vtuber/backgrounds/{m['id']}/model",
                            "thumb": f"/api/vtuber/backgrounds/{m['id']}/thumb" if m.get("thumb") else None})
        return out

    def bg_file(self, bid: str, what: str = "model") -> Path:
        if not re.fullmatch(r"[a-f0-9]{12}", bid or ""):
            raise ValueError("bad id")
        m = self._meta(self.bg_root / bid)
        if not m:
            raise KeyError(bid)
        f = m.get("file") if what == "model" else m.get("thumb")
        if not f:
            raise KeyError(what)
        return self.bg_root / bid / f

    def bg_delete(self, bid: str) -> dict:
        self.bg_file(bid)
        shutil.rmtree(self.bg_root / bid)
        return {"deleted": bid, "permanent": True}

    def thumb(self, lid: str) -> Path:
        if not re.fullmatch(r"[a-f0-9]{12}", lid or ""):
            raise ValueError("bad id")
        m = self._meta(self.root / lid) or {}
        if not m.get("thumb"):
            raise KeyError(lid)
        return self.root / lid / m["thumb"]

    def generations(self) -> dict:
        looks = [{**l, "type": "outfit" if l.get("body_of") else "re-rig" if l.get("rerig") else "look",
                  "thumb": f"/api/vtuber/library/{l['id']}/thumb" if l.get("thumb") else None}
                 for l in self.list() if not l.get("builtin")]
        bgs = [{**b, "type": "background"} for b in self.backgrounds()]
        items = sorted(looks + bgs, key=lambda x: x.get("created", 0), reverse=True)
        pending = [j for j in self.jobs.values() if j.get("status") not in ("done", "error")]
        failed = [j for j in self.jobs.values() if j.get("status") == "error"][-5:]
        return {"items": items, "pending": pending, "failed": failed}

    def _to_bucket(self, cat: str, name: str):
        """Best effort: copy a finished generation to the storage-tier bucket (keeps the local copy)."""
        try:
            from ..context import AppContext
            from ..storage.tiers import StorageTiers
            data = self.root.parent.parent
            t = StorageTiers(data, AppContext(data).cloud())
            if t.config().get("connection"):
                for i, r in enumerate(t.roots(cat)):
                    if (r / name).exists():
                        t.upload_item(cat, f"{cat}/{i}/{name}")
                        return True
        except Exception:
            return False
        return False

    def generate_background(self, prompt: str, image: bytes | None = None, name: str = "", wait=False) -> dict:
        p = re.sub(r"\s+", " ", prompt or "").strip()[:800]
        if not p and image is None:
            raise ValueError("describe the scene or attach an image")
        if p and safety.floor_violations(p):
            raise ValueError("that prompt trips the safety floor")
        if image is not None:
            sniff_image(image)
        jid = uuid.uuid4().hex[:10]
        full = (f"3D environment diorama for a VTuber stream background: {p}. Wide open room/scene the viewer looks "
                "into, floor and back walls, props around the edges, empty centre space for a character, "
                "stylized anime game art, detailed textures, no characters, no people, no text.").strip()
        job = {"id": jid, "target": "background", "mode": "both" if (image is not None and p) else
               "image" if image is not None else "text", "status": "queued", "progress": 0, "t": time.time(),
               "name": (name or p[:40] or "Generated scene"), "prompt": full, "user_prompt": p, "label":
               f"Tripo background: {(name or p)[:40]}"}
        self.jobs[jid] = job
        self._upd(job, step="Queued")
        if wait:
            self._run(job, image, None)
        else:
            threading.Thread(target=self._run, args=(job, image, None), daemon=True, name=f"tripo-{jid}").start()
        return job

    def _thumb_url(self, d: dict) -> str | None:
        out = d.get("output") or {}
        return out.get("rendered_image") or out.get("generated_image")

    def _run(self, job: dict, image: bytes | None, base: dict | None):
        t = self.tripo
        try:
            bg = job.get("target") == "background"
            tid = job.get("task_id")
            if not tid:
                self._upd(job, status="submitting", step="Sending to Tripo")
                if job["mode"] == "outfit":
                    body = t.outfit_body(base["task_id"], job["prompt"])
                else:
                    if job["mode"] == "multiview":
                        self._upd(job, step="Uploading the reference views")
                        views = getattr(self, "_mv", {}).pop(job["id"], None) or []
                        body = t.multiview_body([t.upload(v) if v else None for v in views])
                    else:
                        if image is not None:
                            self._upd(job, step="Uploading reference image")
                        tok, typ = t.upload(image) if image is not None else (None, "png")
                        body = t.generation_body(job["mode"], job["prompt"], tok, typ)
                    if bg:
                        body["negative_prompt"] = "people, person, character, text, watermark, " + FLOOR_NEGATIVE
                        body["face_limit"] = 300000
                tid = t.task(body)
                self._upd(job, status="generating", task_id=tid, step="Tripo is generating the model")
            gen = None
            if not job.get("rig_task"):
                gen = t.wait(tid, on=lambda s, p: self._upd(job, progress=int((p or 0) * (0.9 if bg else 0.7))))
                if gen.get("status") != "success":
                    raise RuntimeError(f"Tripo generation {gen.get('status')}")
                job["thumb_src"] = self._thumb_url(gen)
                self._save_jobs()
            if bg:
                out = gen.get("output") or {}
                url = out.get("pbr_model") or out.get("model") or out.get("base_model")
                if not url:
                    raise RuntimeError("Tripo returned no model file")
                self._upd(job, status="saving", progress=92, step="Downloading the scene")
                bid = uuid.uuid4().hex[:12]
                d = self.bg_root / bid
                d.mkdir()
                t.download(url, d / "scene.glb")
                thumb = None
                if job.get("thumb_src"):
                    try:
                        t.download(job["thumb_src"], d / "thumb.webp")
                        thumb = "thumb.webp"
                    except Exception:
                        pass
                m = {"id": bid, "name": job.get("name", "Scene")[:60], "prompt": job.get("user_prompt", ""),
                     "file": "scene.glb", "thumb": thumb, "task_id": tid, "created": time.time()}
                (d / "meta.json").write_text(json.dumps(m, indent=2), "utf-8")
                self._upd(job, step="Saving a copy to your Google Cloud bucket")
                inb = self._to_bucket("backgrounds", bid)
                self._upd(job, status="done", progress=100, background=bid, in_bucket=inb,
                          step="Loaded ready to use")
                return
            rid = job.get("rig_task")
            if not rid:
                self._upd(job, status="rigging", progress=70, step="Rigging face, hair and body")
                rid = t.task(t.rig_body(tid))
                self._upd(job, rig_task=rid)
            r = t.wait(rid, on=lambda s, p: self._upd(job, progress=70 + int((p or 0) * 0.28)))
            if r.get("status") != "success":
                raise RuntimeError(f"Tripo rig {r.get('status')}")
            out = r.get("output") or {}
            url = out.get("model") or out.get("pbr_model") or next(
                (v for v in out.values() if isinstance(v, str) and v.startswith("http")), None)
            if not url:
                raise RuntimeError("Tripo returned no model file")
            self._upd(job, status="saving", progress=98, step="Downloading the model")
            tmp = self.root / f"_dl_{job['id']}.glb"
            t.download(url, tmp)
            job["fingers"] = self._fingers(job, tmp)
            m = self.save(job.get("name") or ("New outfit" if job["mode"] == "outfit" else "New look"), tmp,
                          job.get("kind", "full"), job.get("user_prompt", ""),
                          body_of=job.get("body_of") if job["mode"] == "outfit" else None, task_id=tid, rig_task=rid)
            tmp.unlink(missing_ok=True)
            src = job.get("thumb_src") or self._thumb_url(r)
            if src:
                try:
                    t.download(src, self.root / m["id"] / "thumb.webp")
                    m["thumb"] = "thumb.webp"
                    (self.root / m["id"] / "meta.json").write_text(json.dumps(m, indent=2), "utf-8")
                except Exception:
                    pass
            self._upd(job, step="Saving a copy to your Google Cloud bucket")
            inb = self._to_bucket("looks", m["id"])
            self._upd(job, status="done", progress=100, look=m["id"], in_bucket=inb, step="Loaded ready to use")
        except Exception as e:
            self._upd(job, status="error", error=str(e)[:300], step=f"Failed: {str(e)[:200]}")

    # ---- re-rig an uploaded model (the browser already normalised it: upright, facing +Z, 1.7 m, feet at 0,
    # skin baked to a static mesh, meshes merged per material, decimated if huge, exported as GLB)
    MAX_RERIG = 150 * 1024 * 1024

    def rerig(self, data: bytes, name: str = "", kind: str = "full", thumb: bytes | None = None,
              source: str = "", wait: bool = False) -> dict:
        if not data or data[:4] != b"glTF":
            raise ValueError("send the prepared model as GLB")
        if len(data) > self.MAX_RERIG:
            raise ValueError("model is over Tripo's 150 MB limit even after preparing it")
        jid = uuid.uuid4().hex[:10]
        stage = self.root / f"_rerig_{jid}.glb"
        stage.write_bytes(data)
        if thumb and thumb[:4] == b"\x89PNG" and len(thumb) < 4_000_000:
            (self.root / f"_rerig_{jid}.png").write_bytes(thumb)
        job = {"id": jid, "target": "look", "mode": "rerig", "kind": "upper" if kind == "upper" else "full",
               "status": "queued", "progress": 0, "t": time.time(), "name": (name or Path(source).stem or "Re-rigged")[:60],
               "user_prompt": f"re-rigged from {source[:80]}", "label": f"Re-rig: {(name or source)[:40]}"}
        self.jobs[jid] = job
        self._upd(job, step="Queued")
        if wait:
            self._run_rerig(job)
        else:
            threading.Thread(target=self._run_rerig, args=(job,), daemon=True, name=f"rerig-{jid}").start()
        return job

    def _run_rerig(self, job: dict):
        t, jid = self.tripo, job["id"]
        stage, thumb = self.root / f"_rerig_{jid}.glb", self.root / f"_rerig_{jid}.png"
        try:
            rid = job.get("rig_task")
            if not rid:
                tok = job.get("file_token")
                if not tok:
                    self._upd(job, status="uploading", progress=5, step="Uploading the prepared model to Tripo")
                    tok = t.v3_upload_model(stage.read_bytes())
                    self._upd(job, file_token=tok)
                self._upd(job, status="checking", progress=15, step="Tripo is checking the model is riggable")
                cid = t.v3_task("/animations/rig-check", {"input": tok})
                chk = t.v3_wait(cid, every=4, limit=600)
                out = chk.get("output") or {}
                if chk.get("status") != "success":
                    raise RuntimeError(f"rig check {chk.get('status')}")
                if not out.get("riggable"):
                    raise RuntimeError("Tripo says this model can't be rigged (needs one connected humanoid mesh, "
                                       "standing in T/A-pose)")
                if out.get("rig_type") and out["rig_type"] != "biped":
                    raise RuntimeError(f"Tripo sees a {out['rig_type']}, not a humanoid - check the model's pose/orientation")
                self._upd(job, status="rigging", progress=30, step="Rigging a humanoid VTuber skeleton (biped)")
                rid = t.v3_task("/animations/rig", t.rerig_body(tok))
                self._upd(job, rig_task=rid)
            r = t.v3_wait(rid, on=lambda s, p: self._upd(job, progress=30 + int((p or 0) * 0.65)))
            if r.get("status") != "success":
                raise RuntimeError(f"Tripo rig {r.get('status')}")
            out = r.get("output") or {}
            url = out.get("model_url") or out.get("model") or next(
                (v for v in out.values() if isinstance(v, str) and v.startswith("http") and ".glb" in v), None)
            if not url:
                raise RuntimeError("Tripo returned no rigged model")
            self._upd(job, status="saving", progress=96, step="Downloading the rigged model")
            tmp = self.root / f"_dl_{jid}.glb"
            t.download(url, tmp)
            fingers = self._fingers(job, tmp)
            m = self.save(job["name"], tmp, job.get("kind", "full"), job.get("user_prompt", ""), rig_task=rid)
            if fingers:
                m["fingers"] = fingers
            tmp.unlink(missing_ok=True)
            m["rerig"] = True
            if thumb.exists():
                shutil.move(str(thumb), str(self.root / m["id"] / "thumb.png"))
                m["thumb"] = "thumb.png"
            elif out.get("rendered_image_url"):
                try:
                    t.download(out["rendered_image_url"], self.root / m["id"] / "thumb.webp")
                    m["thumb"] = "thumb.webp"
                except Exception:
                    pass
            (self.root / m["id"] / "meta.json").write_text(json.dumps(m, indent=2), "utf-8")
            stage.unlink(missing_ok=True)
            self._upd(job, step="Saving a copy to your Google Cloud bucket")
            inb = self._to_bucket("looks", m["id"])
            self._upd(job, status="done", progress=100, look=m["id"], in_bucket=inb, step="Loaded ready to use")
        except Exception as e:
            self._upd(job, status="error", error=str(e)[:300], step=f"Failed: {str(e)[:200]}")

    def _fingers(self, job: dict, glb: Path) -> int:
        """Tripo's biped rig stops at the wrist: add 3-joint fingers + thumb locally (no credits)."""
        try:
            from .finger_rig import add_fingers
            self._upd(job, step="Adding finger bones (3 joints per finger + thumb)")
            return int(add_fingers(glb, glb).get("added", 0))
        except Exception as e:  # a finger failure must never lose the rigged model
            self._upd(job, finger_error=str(e)[:200])
            return 0

    def add_fingers_copy(self, look_id: str) -> dict:
        """Save a finger-rigged copy of an existing look next to the original (original untouched)."""
        src_dir = self.root / look_id
        meta = self._meta(src_dir) or {}
        src = next((src_dir / n for n in ("model.glb", "scene.glb") if (src_dir / n).exists()), None)
        if not src:
            raise ValueError("look has no model.glb")
        from .finger_rig import add_fingers
        tmp = self.root / f"_fing_{look_id}.glb"
        r = add_fingers(src, tmp)
        if not r.get("added"):
            tmp.unlink(missing_ok=True)
            return {"added": 0, "reason": r.get("reason", "no hands found")}
        m = self.save(f"{meta.get('name', 'Look')} (fingers)"[:60], tmp, meta.get("kind", "full"),
                      meta.get("user_prompt", ""), task_id=meta.get("task_id"), rig_task=meta.get("rig_task"))
        tmp.unlink(missing_ok=True)
        m.update(fingers=r["added"], fingers_of=look_id)
        for k in ("thumb",):
            if meta.get(k) and (src_dir / meta[k]).exists():
                shutil.copy(src_dir / meta[k], self.root / m["id"] / meta[k]); m[k] = meta[k]
        for k in ("camera", "framing", "scale", "offset"):
            if k in meta:
                m[k] = meta[k]
        (self.root / m["id"] / "meta.json").write_text(json.dumps(m, indent=2), "utf-8")
        self._to_bucket("looks", m["id"])
        return {"added": r["added"], "look": m["id"], "hands": r.get("hands")}

    def generate_multiview(self, views: list, prompt: str = "", kind: str = "full", name: str = "",
                           wait=False) -> dict:
        """views = [front, left, back, right] image bytes (None where missing). Rigged + fingers like any look."""
        for v in views:
            if v is not None:
                sniff_image(v)
        if not views or views[0] is None:
            raise ValueError("the front view is required")
        jid = uuid.uuid4().hex[:10]
        job = {"id": jid, "target": "look", "mode": "multiview", "kind": kind, "status": "queued", "progress": 0,
               "t": time.time(), "name": name, "prompt": build_prompt(prompt, kind), "user_prompt": prompt,
               "body_of": None, "label": f"Tripo multiview: {(name or prompt)[:40]}"}
        self.jobs[jid] = job
        if not hasattr(self, "_mv"):
            self._mv = {}
        self._mv[jid] = list(views)
        self._upd(job, step="Queued")
        if wait:
            self._run(job, None, None)
        else:
            threading.Thread(target=self._run, args=(job, None, None), daemon=True, name=f"tripo-{jid}").start()
        return job

    def generate(self, mode: str, prompt: str = "", image: bytes | None = None, kind: str = "full",
                 name: str = "", body_of: str | None = None, wait=True) -> dict:
        full_prompt = build_prompt(prompt, kind)
        base = None
        if mode == "outfit":
            if not body_of or body_of.startswith("builtin:"):
                raise ValueError("New outfit needs a Tripo-generated body from the library")
            base = self._meta(self.root / body_of) or {}
            if not base.get("task_id"):
                raise ValueError("that look has no Tripo task to reuse the body from")
        if image is not None:
            sniff_image(image)
        jid = uuid.uuid4().hex[:10]
        job = {"id": jid, "target": "look", "mode": mode, "kind": kind, "status": "queued", "progress": 0,
               "t": time.time(), "name": name, "prompt": full_prompt, "user_prompt": prompt, "body_of": body_of,
               "label": f"Tripo {'outfit' if mode == 'outfit' else 'look'}: {(name or prompt)[:40]}"}
        self.jobs[jid] = job
        self._upd(job, step="Queued")
        if wait:
            self._run(job, image, base)
        else:
            threading.Thread(target=self._run, args=(job, image, base), daemon=True, name=f"tripo-{jid}").start()
        return job
