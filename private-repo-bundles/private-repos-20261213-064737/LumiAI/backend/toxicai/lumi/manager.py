"""Lumi model manager: datasets, training jobs (local or free-cloud package), registry, persona, downloads."""
from __future__ import annotations

import hashlib
import json
import re
import shutil
import threading
import time
import zipfile
from pathlib import Path

from ..metadata import write_sidecar
from ..models import ModelSpec, download, is_downloaded, local_dir
from . import audio_data, text_data
from .families import DEFAULT_PERSONA, FAMILIES, family, plan_compute
from .metrics import CLAP_REPO, CLIP_REPO
from .registry import Registry
from .runs import TrainingRun, list_runs, run_training
from .store import LumiStore

TEXT_EXT = {".txt", ".md", ".markdown", ".jsonl", ".json", ".csv", ".html", ".htm"}
IMAGE_EXT = {".png", ".jpg", ".jpeg", ".webp", ".bmp", ".gif"}

DEFAULT_CONFIG = {
    "persona": DEFAULT_PERSONA,
    "train_on_crawl": False,        # mark Red-XAI-Hunt media as training data automatically
    "text_languages": [],           # e.g. ["en", "ja"]; empty = keep any language
    "min_image_side": 384,
    "aesthetic_min": 0.0,           # >0 drops crawled images below this LAION aesthetic score (if model downloaded)
    "auto_compare": {"LumiImageGen": True, "LumiAudio": True, "LumiChat": True},
    "testsets": {
        "LumiImageGen": {"seed": 1234, "prompts": ["lumistyle, 1girl, silver hair, green eyes, hooded techwear, full body",
                                                   "lumistyle, city street at night, neon rain, cinematic"]},
        "LumiAudio": {"seed": 1234, "prompts": ["dark phonk beat, cowbell melody, heavy 808, 130 bpm",
                                                "lo-fi hip hop, mellow piano, vinyl crackle, 85 bpm"]},
        "LumiChat": {"seed": 1234, "prompts": ["Write a 4-line hook for a dark trap song.",
                                               "Describe an original anime villain in 3 sentences."]},
    },
}


BOILERPLATE = re.compile(r"(?i)(^|[/:\\])(licen[cs]e|copying|notice|authors|entry_points|meta\.json|metadata|"
                         r"record|wheel|top_level|requirements|setup\.(cfg|py)|pyproject\.toml|package(-lock)?\.json|"
                         r"changelog|installer)([._-][\w.]*)?$")


def is_boilerplate(name: str) -> bool:
    return bool(BOILERPLATE.search(str(name or "").strip()))


class Lumi:
    def __init__(self, ctx):
        self.ctx = ctx
        self.root = ctx.paths.root / "lumi"
        for d in ("models", "runs", "datasets/audio/clips", "datasets/text", "compare", "cloud_jobs", "tools", "imports"):
            (self.root / d).mkdir(parents=True, exist_ok=True)
        self.registry = Registry(self.root / "models")
        self.store = LumiStore(self.root / "lumi.sqlite3")
        self._lock = threading.Lock()
        self._clap = None

    # ------------------------------------------------------------ config / persona
    @property
    def config_file(self) -> Path:
        return self.root / "config.json"

    def config(self) -> dict:
        cfg = json.loads(json.dumps(DEFAULT_CONFIG))
        if self.config_file.exists():
            try:
                saved = json.loads(self.config_file.read_text("utf-8"))
                for k, v in saved.items():
                    if isinstance(v, dict) and isinstance(cfg.get(k), dict):
                        cfg[k].update(v)
                    else:
                        cfg[k] = v
            except (json.JSONDecodeError, OSError):
                pass
        return cfg

    def update_config(self, changes: dict) -> dict:
        allowed = set(DEFAULT_CONFIG)
        bad = set(changes) - allowed
        if bad:
            raise ValueError(f"unknown Lumi setting(s): {', '.join(sorted(bad))}")
        with self._lock:
            cfg = self.config()
            for k, v in changes.items():
                if isinstance(cfg.get(k), dict) and isinstance(v, dict):
                    cfg[k].update(v)
                else:
                    cfg[k] = v
            tmp = self.config_file.with_suffix(".tmp")
            tmp.write_text(json.dumps(cfg, indent=2, ensure_ascii=False), "utf-8")
            tmp.replace(self.config_file)
        return cfg

    # ------------------------------------------------------------ downloads (bases + metric models)
    def downloadables(self) -> list[dict]:
        out = []
        for fam in FAMILIES.values():
            for b in fam.bases.values():
                repos = [(b.repo, ())] if fam.name != "LumiChat" else [(b.repo, ()), (b.gguf_repo, ("*q4_k_m*.gguf",))]
                for repo, inc in repos:
                    if not repo:
                        continue
                    what = "GGUF (chat)" if repo.endswith("GGUF") else ("training weights" if fam.name == "LumiChat" else "")
                    out.append({"key": repo, "family": fam.name, "base": b.key, "label": f"{b.label} {what}".strip(),
                                "repo": repo, "include": list(inc), "license": b.license,
                                "non_commercial": b.non_commercial, "gated": b.gated,
                                "downloaded": is_downloaded(self.ctx.paths.models, repo)})
        for repo, label, lic in ((CLIP_REPO, "CLIP ViT-B/16 (CLIP score metric)", "MIT"),
                                 (CLAP_REPO, "LAION CLAP (audio tags + CLAP score)", "Apache-2.0")):
            out.append({"key": repo, "family": "metrics", "base": "", "label": label, "repo": repo, "include": [],
                        "license": lic, "non_commercial": False, "gated": False,
                        "downloaded": is_downloaded(self.ctx.paths.models, repo)})
        return out

    def start_download(self, repos: list[str]):
        known = {d["repo"]: d for d in self.downloadables()}
        bad = [r for r in repos if r not in known]
        if bad or not repos:
            raise ValueError(f"unknown model(s): {', '.join(bad) or '(none)'}")

        def work(rep):
            for r in repos:
                d = known[r]
                spec = ModelSpec(r, "", d["label"], include=tuple(d["include"]), license=d["license"])
                download(spec, r, self.ctx.paths.models, rep)
                rep.log(f"ready: {r}")
            return {"downloaded": repos}

        return self.ctx.jobs.submit("download", f"download {', '.join(repos)[:80]}", work)

    def base_path(self, repo: str, what: str) -> str:
        from ..models import ensure_model
        if not ensure_model(self.ctx.paths.models, repo):
            raise RuntimeError(f"{what} base '{repo}' is not downloaded. Models tab -> Download, or train in the cloud.")
        return str(local_dir(self.ctx.paths.models, repo))

    def version_installed(self, v) -> bool:
        m = v.meta
        if m["family"] == "LumiChat":
            return v.artifact("gguf") is not None
        if m.get("method") in ("full", "merged"):
            return v.artifact("checkpoint") is not None
        from ..models import in_cloud
        mr = self.ctx.paths.models
        have = lambda r: is_downloaded(mr, r) or in_cloud(mr, r)   # noqa: E731 - cloud copies count (pulled on use)
        return have(m["base_repo"]) or (m["family"] == "LumiImageGen" and have(self.ctx.settings.image_model))

    # ------------------------------------------------------------ datasets
    def clap(self):
        if self._clap is None and is_downloaded(self.ctx.paths.models, CLAP_REPO):
            try:
                self._clap = audio_data.ClapTagger(local_dir(self.ctx.paths.models, CLAP_REPO),
                                                   "cuda" if self.ctx.hw.device == "cuda" else "cpu")
            except Exception:
                self._clap = None
        return self._clap

    def ingest_audio(self, path: Path, source: str = "user", source_url: str = "", hint: str = "",
                     use_for_training: bool = True) -> dict:
        return audio_data.ingest_audio(self.store, path, self.root / "datasets/audio/clips", source=source,
                                       source_url=source_url, hint=hint, tagger=self.clap(),
                                       use_for_training=use_for_training, write_sidecar=write_sidecar)

    def ingest_text(self, content: str, source: str = "user", url: str = "", title: str = "", kind: str = "text",
                    use_for_training: bool = True, common_lines: set | None = None) -> dict:
        if is_boilerplate(title or url or source):
            self.store.add_reject("text", url or title or source, "boilerplate file (license/package metadata)")
            return {"added": False, "reason": "boilerplate file (license/package metadata) is never training data"}
        return text_data.ingest_text(self.store, self.root / "datasets/text", content, source=source, url=url,
                                     title=title, kind=kind, use_for_training=use_for_training, rag=self.ctx.rag(),
                                     languages=self.config().get("text_languages") or None, common_lines=common_lines)

    def ingest_files(self, paths: list[Path], source: str = "user") -> dict:
        """Upload any mix: images -> LumiImageGen, audio/video -> LumiAudio clips, text/jsonl -> LumiChat."""
        from ..services import import_user_refs
        res = {"LumiImageGen": 0, "LumiAudio": 0, "LumiChat": 0, "skipped": []}
        imgs = [p for p in paths if p.suffix.lower() in IMAGE_EXT]
        if imgs:
            res["LumiImageGen"] += import_user_refs(self.ctx, imgs)["added"]
        for p in paths:
            ext = p.suffix.lower()
            try:
                if ext in audio_data.AUDIO_EXT or ext in audio_data.VIDEO_AUDIO_EXT:
                    res["LumiAudio"] += self.ingest_audio(p, source=source, hint=p.stem)["clips"]
                elif ext in TEXT_EXT:
                    body = p.read_text("utf-8", errors="replace")
                    kind = "chat" if ext == ".jsonl" and text_data.parse_chat_jsonl(body) else "text"
                    if ext in (".html", ".htm"):
                        import re
                        body = re.sub(r"<[^>]+>", " ", re.sub(r"(?is)<(script|style).*?</\1>", " ", body))
                    res["LumiChat"] += self.ingest_text(body, source=source, title=p.name, kind=kind)["added"]
                elif ext not in IMAGE_EXT:
                    res["skipped"].append(p.name)
            except Exception as e:      # one bad file must not kill the batch
                res["skipped"].append(f"{p.name}: {e}")
        return res

    def clean_boilerplate(self) -> int:
        """Untick license/package-metadata docs that slipped in before the filter existed."""
        n = 0
        with self.store._conn() as c:
            for row in c.execute("SELECT id, title, source, source_url FROM text_docs WHERE use_for_training=1").fetchall():
                if any(is_boilerplate(x) for x in row[1:]):
                    c.execute("UPDATE text_docs SET use_for_training=0 WHERE id=?", (row[0],))
                    n += 1
        return n

    def dataset_stats(self) -> dict:
        db = self.ctx.db
        st = self.store.stats()
        return {"LumiImageGen": {"images": db.count_images(), "training": db.count_images(True)},
                "LumiAudio": {"clips": st["audio_clips"], "training": st["audio_training"],
                              "seconds": st["audio_seconds"], "music": st["audio_music"], "sfx": st["audio_sfx"]},
                "LumiChat": {"docs": st["text_docs"], "training": st["text_training"], "heldout": st["text_heldout"],
                             "chars": st["text_chars"], "rag_chunks": self.ctx.rag().count()}}

    def _manifest(self, fam: str, out_dir: Path, cfg: dict | None = None) -> tuple[dict, list]:
        """Training items + a manifest (hash, counts, file list) stored with the run and the model version."""
        out_dir.mkdir(parents=True, exist_ok=True)
        lines, items = [], []
        if fam == "LumiAudio":
            for c in self.store.clips(training_only=True):
                if Path(c["path"]).exists():
                    items.append((c["path"], c["caption"]))
                    lines.append({"sha256": c["sha256"], "caption": c["caption"], "seconds": c["duration"],
                                  "source": c["source"], "url": c["source_url"]})
        elif fam == "LumiImageGen":
            from ..training.dataset import caption_for
            for r in self.ctx.db.images(limit=10**7, training_only=True):
                if Path(r["path"]).exists():
                    cap = caption_for(r, (cfg or {}).get("trigger", "lumistyle"))
                    items.append((r["path"], cap))
                    lines.append({"sha256": r["sha256"], "caption": cap, "source": r["source"],
                                  "url": r.get("source_url") or ""})
        else:
            info = text_data.build_chat_dataset(self.store, out_dir / "train.jsonl", self.config()["persona"])
            items = [info]
            for d in self.store.docs(training_only=True):
                lines.append({"sha256": d["sha256"], "kind": d["kind"], "chars": d["chars"], "heldout": bool(d["heldout"]),
                              "source": d["source"], "url": d["source_url"]})
        mf = out_dir / "dataset_manifest.jsonl"
        mf.write_text("".join(json.dumps(x, ensure_ascii=False) + "\n" for x in lines), "utf-8")
        h = hashlib.sha256("".join(sorted(x["sha256"] for x in lines)).encode()).hexdigest()[:16]
        man = {"hash": h, "items": len(lines), "manifest_file": mf.name}
        if fam == "LumiAudio":
            man["seconds"] = round(sum(x["seconds"] for x in lines), 1)
        if fam == "LumiChat":
            man.update({k: items[0][k] for k in ("chat_samples", "text_samples", "eval_samples", "chars")})
        return man, items

    # ------------------------------------------------------------ training
    def plan(self, fam: str, base: str | None = None, cfg: dict | None = None, where: str = "auto") -> dict:
        f = family(fam)
        b = f.base(base)
        p = plan_compute(f, b, self.ctx.hw.to_dict(), cfg, where)
        p.update(family=f.name, base=b.key, base_repo=b.repo, license=b.license, non_commercial=b.non_commercial)
        return p

    def start_train(self, fam: str, body: dict) -> dict:
        f = family(fam)
        b = f.base(body.get("base"))
        if not b.trainable:
            raise ValueError(f"{b.label} can't be trained; pick a MusicGen small/medium base")
        cfg_in = {k: body[k] for k in ("steps", "rank", "lr", "batch", "resolution", "method", "max_len",
                                       "grad_accum", "clip_seconds", "quant", "seed", "trigger", "optimizer",
                                       "min_snr_gamma", "caption_dropout", "bucketing", "packing", "unsloth", "throttle_s")
                  if body.get(k) not in (None, "")}
        parent = self.continue_target(f.name, b.key, body.get("continue_from"), cfg_in.get("method", "lora"))
        if parent:
            cfg_in["parent"] = parent.name
        plan = self.plan(f.name, b.key, cfg_in, body.get("where") or "auto")
        if plan["where"] == "cloud":
            zp = self.export_cloud_job(f.name, b.key, plan["config"], parent)
            return {"where": "cloud", "plan": plan, "package": str(zp),
                    "download_url": "/files/lumi/" + zp.relative_to(self.root).as_posix(),
                    "notebook": f"cloud/{f.name.lower()}_train.ipynb",
                    "next": "Open the notebook on Colab or Kaggle (free GPU), upload this zip, run all cells, then "
                            "import the exported model zip in Models -> Import."}
        run = TrainingRun.create(self.root / "runs", f.name, b.key, plan["config"], {}, "local")
        job = self._submit_run(run)
        return {"where": "local", "plan": plan, "run": run.id, "job": job.to_dict(),
                "continues": parent.name if parent else ""}

    def continue_target(self, fam: str, base: str, want, method: str = "lora"):
        """Incremental training: 'latest' (or a version name) -> the LoRA/adapter version to start from.
        Only LoRA versions trained on the same base can be continued; full/merged checkpoints start fresh."""
        if not want or want in ("none", "fresh"):
            return None
        if method == "full":
            raise ValueError("continuing is supported for LoRA training only")
        kind = {"LumiImageGen": "lora", "LumiAudio": "adapter", "LumiChat": "adapter"}[fam]
        if want == "latest":
            cands = [v for v in reversed(self.registry.versions(fam)) if v.meta.get("base") == base and v.artifact(kind)]
            return cands[0] if cands else None
        v = self.registry.get(want)
        if not v or v.family != fam:
            raise ValueError(f"{want} is not a {fam} version")
        if v.meta.get("base") != base:
            raise ValueError(f"{want} was trained on {v.meta.get('base')}, not {base}; pick the same base to continue")
        if not v.artifact(kind):
            raise ValueError(f"{want} has no {kind} to continue from (merged/full checkpoints can't be continued)")
        return v

    def resume(self, run_id: str) -> dict:
        run = TrainingRun.load(self.root / "runs", run_id)
        if run.status not in ("paused", "interrupted", "error"):
            raise ValueError(f"run {run_id} is {run.status}, not resumable")
        return {"run": run.id, "job": self._submit_run(run).to_dict()}

    def runs(self) -> list[dict]:
        live = {getattr(j, "run_id", None) for j in self.ctx.jobs.list() if j.status in ("queued", "running")}
        return [r.to_dict() for r in list_runs(self.root / "runs", {x for x in live if x})]

    def _submit_run(self, run: TrainingRun):
        f = family(run.data["family"])
        b = f.base(run.data["base"])

        def work(rep):
            self.ctx.free_vram()
            man, items = self._manifest(f.name, run.path / "data", run.data["config"])
            if not run.data.get("dataset"):
                run.data["dataset"] = man
                run.save()
            trainer = self.make_trainer(f.name, b, run, items)
            res = run_training(rep, run, trainer, lambda exp, r: self._register(exp, r, f, b))
            self.after_train(res["model"])
            return res

        job = self.ctx.jobs.submit("train", f"train {f.name} on {b.label} ({run.data['config'].get('steps')} steps)", work)
        job.run_id = run.id
        job.result["run_id"] = run.id
        return job

    def make_trainer(self, fam: str, b, run: TrainingRun, items):
        cfg = dict(run.data["config"])
        if cfg.get("parent"):
            pv = self.registry.get(cfg["parent"])
            if not pv:
                raise ValueError(f"parent version {cfg['parent']} no longer exists")
            key = "init_lora" if fam == "LumiImageGen" else "init_adapter"
            cfg[key] = str(pv.artifact("lora" if fam == "LumiImageGen" else "adapter"))
        vram = float(self.ctx.hw.vram_gb or 0)
        if fam == "LumiAudio":
            from .train_audio import MusicGenLoraTrainer
            if not items:
                raise ValueError("no LumiAudio clips marked for training: upload songs/sounds or crawl audio first")
            return MusicGenLoraTrainer(self.base_path(b.repo, "LumiAudio"), items, cfg, low_vram=vram < 10)
        if fam == "LumiImageGen":
            from .train_image import SdxlTrainer
            repo = self.ctx.settings.image_model if b.key == "animagine-xl-3.1" and \
                not is_downloaded(self.ctx.paths.models, b.repo) else b.repo
            return SdxlTrainer(self.base_path(repo, "LumiImageGen"), items, cfg, vram)
        from .train_chat import QLoraTrainer
        info = items[0]
        if not info["chat_samples"] and not info["text_samples"]:
            raise ValueError("no LumiChat training text: upload .txt/.md/.jsonl or crawl sites first")
        tr = QLoraTrainer(self.base_path(b.repo, "LumiChat"), Path(info["train"]), Path(info["eval"]), cfg)
        orig = tr.export
        tr.export = lambda out, rep: orig(out, rep, tools_dir=self.root / "tools", quant=cfg.get("quant"))
        return tr

    def _register(self, exp: dict, run: TrainingRun, f, b):
        hw = self.ctx.hw
        files = dict(exp["files"])
        mf = run.path / "data" / "dataset_manifest.jsonl"
        if mf.exists():
            files["dataset_manifest"] = mf
        return self.registry.register(
            f.name, base=b.key, base_repo=b.repo, method=exp.get("method", "lora"), files=files,
            dataset=run.data.get("dataset") or {}, metrics=exp.get("metrics") or {},
            training={**run.data["config"], "run": run.id}, compute=f"local:{hw.gpu_name}",
            base_license=b.license, non_commercial=b.non_commercial,
            extra={"parent": run.data["config"].get("parent") or ""})

    def after_train(self, name: str) -> None:
        v = self.registry.get(name)
        if v and v.family == "LumiChat":
            self.gate_chat_version(name)
        if v and self.config()["auto_compare"].get(v.family):
            from .compare import start_suite
            try:
                start_suite(self.ctx, self, v.family, newest=name)
            except Exception as e:      # never fail the training job because of the follow-up compare
                (v.path / "auto_compare_error.txt").write_text(str(e))

    def gate_chat_version(self, name: str) -> dict:
        """Eval gate: a new LumiChat version becomes Lumi's brain only if its held-out perplexity beats (or matches)
        the base model and the version she uses now. Otherwise the previous version/base stays active."""
        from . import catalog, compare
        prev = None
        try:
            act = json.loads((self.registry.root / "active.json").read_text()) if (self.registry.root / "active.json").exists() else {}
        except Exception:
            act = {}
        hist_f = self.root / "promotions.json"
        hist = json.loads(hist_f.read_text()) if hist_f.exists() else []
        prev = next((h["name"] for h in reversed(hist) if h.get("promoted")), None)
        names = [name] + ([prev] if prev else [])
        try:
            res = compare.evaluate_chat(self.ctx, self, names)
        except Exception as e:
            res = {"error": str(e)}
        v = self.registry.get(name)
        new = (res.get(f"lumi:{name}") or {}).get("perplexity")
        base = (res.get("base:" + v.meta["base"]) or {}).get("perplexity") if v else None
        old = (res.get(f"lumi:{prev}") or {}).get("perplexity") if prev else None
        ok = bool(new) and (base is None or new <= base) and (old is None or new <= old)
        rec = {"t": time.time(), "name": name, "perplexity": new, "base_perplexity": base, "previous": prev,
               "previous_perplexity": old, "promoted": ok, "error": res.get("error")}
        if ok:
            self.registry.set_active("LumiChat", name)
            try:
                catalog.set_selection(self.ctx, self, "chat", f"lumi:{name}")
            except Exception as e:
                rec["select_error"] = str(e)
        else:
            self.registry.set_active("LumiChat", prev)     # None -> base model
            try:
                if prev:
                    catalog.set_selection(self.ctx, self, "chat", f"lumi:{prev}")
                else:
                    opts = catalog.options(self.ctx, self, "chat")
                    base_opt = next((o["id"] for o in opts if o.get("kind") == "base" and o.get("installed")), None)
                    if base_opt:
                        catalog.set_selection(self.ctx, self, "chat", base_opt)
            except Exception as e:
                rec["select_error"] = str(e)
        hist.append(rec)
        hist_f.write_text(json.dumps(hist, indent=1))
        return rec

    # ------------------------------------------------------------ free cloud
    def export_cloud_job(self, fam: str, base: str, cfg: dict, parent=None) -> Path:
        """Zip = job.json + dataset + the trainer code itself, so Colab/Kaggle run the exact same trainer."""
        f = family(fam)
        b = f.base(base)
        stamp = time.strftime("%Y%m%d-%H%M%S")
        work = self.root / "cloud_jobs" / f"{f.name}-{stamp}"
        man, items = self._manifest(f.name, work / "data", cfg)
        if not man["items"]:
            shutil.rmtree(work, ignore_errors=True)
            raise ValueError(f"{f.name} has no training data yet")
        job = {"schema": "lumiai.cloudjob/v1", "family": f.name, "base": b.key, "base_repo": b.repo,
               "base_license": b.license, "non_commercial": b.non_commercial, "config": cfg, "dataset": man,
               "persona": self.config()["persona"], "created": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
               "parent": parent.name if parent is not None else "",
               "parent_artifact": (parent.artifact("lora" if f.name == "LumiImageGen" else "adapter").name
                                   if parent is not None else "")}
        zp = work.with_suffix(".zip")
        pkg = Path(__file__).resolve().parents[1]
        with zipfile.ZipFile(zp, "w", zipfile.ZIP_STORED) as z:
            z.writestr("job.json", json.dumps(job, indent=2, ensure_ascii=False))
            for p in (work / "data").rglob("*"):
                if p.is_file():
                    z.write(p, "data/" + p.relative_to(work / "data").as_posix())
            if f.name == "LumiAudio":
                for i, (path, cap) in enumerate(items):
                    z.write(path, f"data/audio/{i:06d}.wav")
                    z.writestr(f"data/audio/{i:06d}.txt", cap)
            elif f.name == "LumiImageGen":
                for i, (path, cap) in enumerate(items):
                    z.write(path, f"data/images/{i:06d}{Path(path).suffix.lower()}")
                    z.writestr(f"data/images/{i:06d}.txt", cap)
            if parent is not None:       # incremental: ship the previous LoRA/adapter with the job
                art = parent.artifact("lora" if f.name == "LumiImageGen" else "adapter")
                if art.is_dir():
                    for p in art.rglob("*"):
                        if p.is_file():
                            z.write(p, "parent/" + art.name + "/" + p.relative_to(art).as_posix())
                else:
                    z.write(art, "parent/" + art.name)
            for p in pkg.rglob("*.py"):
                if "__pycache__" not in p.parts and "web" not in p.relative_to(pkg).parts:
                    z.write(p, "code/toxicai/" + p.relative_to(pkg).as_posix())
        shutil.rmtree(work, ignore_errors=True)
        return zp

    def import_model_zip(self, path: Path):
        v = self.registry.import_zip(path)
        self.after_train(v.name)
        return v
