"""Job entry points. Each decides Local GPU vs Cloud based on Settings -> Compute."""
from __future__ import annotations

import time
import zipfile
from pathlib import Path

from .metadata import read_sidecar, write_sidecar

MODEL_SETTING_KEYS = ("image_model", "general_image_model", "ip_adapter_repo", "controlnet_sketch_model",
                      "video_base_model", "motion_adapter", "tagger_model", "music_model", "sfx_model",
                      "chat_model", "negative_prompt")


def use_cloud(ctx, kind: str) -> bool:
    s = ctx.settings
    return s.compute_backend == "cloud" and kind in s.cloud_jobs


def _cloud_run(ctx, rep, task: str, params: dict, files: list[Path]) -> dict:
    from .cloud import get_backend

    s = ctx.settings
    backend = get_backend(s)
    out_dir = ctx.paths.outputs / time.strftime("%Y-%m-%d")
    settings = {k: getattr(s, k) for k in MODEL_SETTING_KEYS}
    res = backend.run(task, params, files, settings, out_dir, rep)
    for p in map(Path, res["outputs"]):
        if p.suffix == ".json":
            continue
        if read_sidecar(p) is None:     # providers like Replicate don't return metadata: write our own
            write_sidecar(p, "video" if p.suffix in (".mp4", ".gif", ".webm") else "image",
                          prompt=params.get("prompt"), negative_prompt=params.get("negative"),
                          seed=params.get("seed"), model=f"{s.cloud_provider}:{s.cloud_endpoint}",
                          compute="cloud", references=[f.name for f in files], frames=[])
        if task in ("image", "video"):
            ctx.db.add_output(str(p), task, params.get("prompt", ""), read_sidecar(p) or {})
    return res


def start_generate(ctx, kind: str, params: dict, ref_paths: list[Path], kinds: dict[str, str]):
    title = f"{kind}: {params.get('prompt', '')[:60] or '(from references)'}"

    def work(rep):
        if use_cloud(ctx, kind):
            return _cloud_run(ctx, rep, kind, params, ref_paths)
        from .media import load_references
        rep.stage("reading references", len(ref_paths))
        tagger = ctx.tagger() if ref_paths else None
        refs = load_references(ref_paths, kinds, max_video_frames=max(16, ctx.settings.video_frames), tagger=tagger)
        rep(len(ref_paths))
        ctx.free_vram(keep=kind)
        common = {k: params.get(k) for k in ("seed", "steps", "guidance", "ref_strength") if params.get(k) is not None}
        if kind == "image":
            extra = {k: params[k] for k in ("count", "width", "height", "sketch_strength") if params.get(k) is not None}
            # per-tab model switcher: Image tab (general) or Anime tab (Toxic AI); explicit params.model wins
            from .lumi import catalog
            tab = params.get("tab") or ("image" if params.get("pipeline") == "general" else "anime")
            spec = catalog.resolve(ctx, ctx.lumi(), tab, params.get("model") or None)
            rep.log(f"model: {spec['label']}")
            return ctx.image_generator().generate(rep, params.get("prompt", ""), params.get("negative", ""), refs,
                                                  model_override=spec["path"],
                                                  lora_override=spec.get("lora") or ("none" if spec["kind"] == "lumi"
                                                                                     else None),
                                                  model_label=spec.get("version") or spec.get("repo"), **common, **extra)
        extra = {k: params[k] for k in ("frames", "fps", "width", "height", "motion_strength") if params.get(k) is not None}
        return ctx.video_generator().generate(rep, params.get("prompt", ""), params.get("negative", ""), refs,
                                              **common, **extra)

    return ctx.jobs.submit(kind, title, work)


def start_crawl(ctx, overrides: dict):
    """Legacy Wikimedia/Danbooru crawl OR Red-XAI-Hunt full-site crawl (engine=hunt)."""
    s = ctx.settings
    engine = (overrides.get("engine") or "hunt").lower()
    if engine == "hunt":
        seed = overrides.get("url") or (s.crawl_seed_urls[0] if s.crawl_seed_urls else "")
        if not seed:
            raise ValueError("Red-XAI-Hunt needs a seed URL (Crawl tab → site URL)")
        cfg = {
            "url": seed,
            "scope": overrides.get("scope") or s.hunt_scope,
            "max_depth": int(overrides.get("max_depth") or s.hunt_max_depth),
            "max_pages": int(overrides.get("max_pages") or s.hunt_max_pages),
            "concurrency": int(overrides.get("concurrency") or s.hunt_concurrency),
            "rate": float(overrides.get("rate") or s.crawl_rate_per_host),
            "resume": bool(overrides.get("resume", True)),
            "playwright": bool(overrides.get("playwright", s.hunt_playwright)),
            "train": overrides.get("train"),
        }

        def work(rep):
            from .hunt import run_hunt, import_manifest
            out = ctx.paths.hunt / time.strftime("%Y%m%d_%H%M%S")
            result = run_hunt(rep, seed_url=cfg["url"], out_dir=out, scope=cfg["scope"],
                              max_depth=cfg["max_depth"], max_pages=cfg["max_pages"],
                              concurrency=cfg["concurrency"], rate=cfg["rate"], resume=cfg["resume"],
                              use_playwright=cfg["playwright"], user_agent=s.crawl_user_agent)
            rep.stage("importing into library")
            imported = import_manifest(ctx, out, train=cfg["train"])
            return {**result, **imported, "engine": "red-xai-hunt"}

        return ctx.jobs.submit("crawl", f"Red-XAI-Hunt {cfg['url'][:60]}", work)

    cfg = {"sources": s.crawl_sources, "queries": s.crawl_queries, "danbooru_tags": s.crawl_danbooru_tags,
           "seed_urls": s.crawl_seed_urls, "max_images": s.crawl_max_images}
    cfg.update({k: v for k, v in overrides.items() if k in cfg and v not in (None, "")})

    def work(rep):
        if use_cloud(ctx, "crawl"):
            res = _cloud_run(ctx, rep, "crawl", cfg, [])
            return import_cloud_dataset(ctx, [Path(p) for p in res["outputs"]]) | {"backend": res["backend"]}
        from .crawler import Crawler
        cr = Crawler(ctx.db, ctx.paths.dataset_images, user_agent=s.crawl_user_agent,
                     rate_per_host=s.crawl_rate_per_host, safe_only=s.crawl_safe_only, tagger=ctx.tagger())
        return cr.run(rep, cfg["sources"], cfg["queries"], cfg["danbooru_tags"], cfg["seed_urls"], int(cfg["max_images"]))

    return ctx.jobs.submit("crawl", f"crawl ({cfg['max_images']} images)", work)


def import_cloud_dataset(ctx, files: list[Path]) -> dict:
    """Cloud crawl returns images (+sidecars): move them into the local dataset and index them."""
    import hashlib
    added = 0
    for p in files:
        if p.suffix == ".json" or not p.exists():
            continue
        sc = read_sidecar(p) or {}
        sha = hashlib.sha256(p.read_bytes()).hexdigest()
        if ctx.db.has_sha(sha):
            continue
        dest = ctx.paths.dataset_images / sc.get("source", "cloud") / sha[:2] / f"{sha}{p.suffix}"
        dest.parent.mkdir(parents=True, exist_ok=True)
        p.replace(dest)
        side = p.with_suffix(p.suffix + ".json")
        if side.exists():
            side.replace(dest.with_suffix(dest.suffix + ".json"))
        ctx.db.add_image(sha256=sha, path=str(dest), source=sc.get("source", "cloud"),
                         source_url=sc.get("source_url", ""), license=sc.get("license", ""),
                         author=sc.get("author", ""), tags=sc.get("tags", []), caption=sc.get("caption", ""),
                         width=sc.get("width"), height=sc.get("height"), rating=sc.get("rating", ""))
        added += 1
    return {"saved": added}


def dataset_zip(ctx) -> Path:
    from .training.dataset import build_training_set
    items = build_training_set(ctx.db)
    out = ctx.paths.root / "dataset_upload.zip"
    with zipfile.ZipFile(out, "w", zipfile.ZIP_STORED) as z:
        for i, it in enumerate(items):
            z.write(it.path, f"{i:06d}{it.path.suffix}")
            z.writestr(f"{i:06d}.txt", it.caption)
    return out


def start_train(ctx, overrides: dict):
    s = ctx.settings
    name = overrides.get("name") or time.strftime("toxic_lora_%Y%m%d_%H%M")
    cfg = {"name": name, "steps": int(overrides.get("steps") or s.train_steps),
           "rank": int(overrides.get("rank") or s.train_rank), "lr": float(overrides.get("lr") or s.train_lr),
           "resolution": int(overrides.get("resolution") or s.train_resolution),
           "batch": int(overrides.get("batch") or s.train_batch), "trigger": overrides.get("trigger") or "toxicstyle"}

    def work(rep):
        if use_cloud(ctx, "train"):
            rep.stage("packing dataset for upload")
            res = _cloud_run(ctx, rep, "train", cfg, [dataset_zip(ctx)])
            for p in map(Path, res["outputs"]):
                if p.suffix == ".safetensors":
                    p.replace(ctx.paths.loras / p.name)
            return res
        ctx.free_vram()
        from .training.lora import train_lora
        return train_lora(ctx, rep, **cfg)

    return ctx.jobs.submit("train", f"train LoRA {name} ({cfg['steps']} steps)", work)


def start_download(ctx, keys: list[str]):
    from .models import REGISTRY, download

    specs = [m for m in REGISTRY if not keys or m.key in keys]

    def work(rep):
        done = []
        for m in specs:
            repo = getattr(ctx.settings, m.setting)
            download(m, repo, ctx.paths.models, rep)
            done.append(repo)
            rep.log(f"ready: {repo}")
        return {"downloaded": done}

    return ctx.jobs.submit("download", f"download {len(specs)} model(s)", work)


def start_retag(ctx):
    """Run the WD14 tagger over the whole dataset (adds visual tags to crawled metadata)."""
    def work(rep):
        tagger = ctx.tagger()
        if tagger is None:
            raise RuntimeError("Tagger not available: download the 'tagger' model in Settings first.")
        from PIL import Image
        rows = ctx.db.images(limit=10**7)
        rep.stage("tagging dataset", len(rows))
        for i, row in enumerate(rows):
            try:
                tags, cap = tagger(Image.open(row["path"]).convert("RGB"))
                merged = list(dict.fromkeys(tags + row["tags"]))
                ctx.db.update_tags(row["id"], merged, row["caption"] or cap)
            except Exception as e:
                rep.log(f"skip {row['path']}: {e}")
            rep(i + 1)
        return {"tagged": len(rows)}

    return ctx.jobs.submit("tag", "tag dataset (WD14)", work)


def system_info(ctx) -> dict:
    from . import __version__
    from .models import REGISTRY, is_downloaded
    hw = ctx.hw
    return {"hardware": hw.to_dict(), "data_dir": str(ctx.paths.root), "version": __version__,
            "models": [{"key": m.key, "label": m.label, "repo": getattr(ctx.settings, m.setting), "license": m.license,
                        "needed_for": m.needed_for,
                        "downloaded": is_downloaded(ctx.paths.models, getattr(ctx.settings, m.setting))}
                       for m in REGISTRY],
            "dataset": {"images": ctx.db.count_images(), "training": ctx.db.count_images(True),
                        "top_tags": ctx.db.tag_stats(30)},
            "loras": sorted(p.name for p in ctx.paths.loras.glob("*.safetensors")),
            "compute_backend": ctx.settings.compute_backend}


def import_user_refs(ctx, paths: list[Path]) -> dict:
    """The user's own pictures/drawings become LoRA training data (tagged by WD14 when available)."""
    import hashlib
    import shutil
    from PIL import Image

    tagger = ctx.tagger()
    added = 0
    for p in paths:
        data = p.read_bytes()
        sha = hashlib.sha256(data).hexdigest()
        if ctx.db.has_sha(sha):
            continue
        img = Image.open(p).convert("RGB")
        tags, caption = (tagger(img) if tagger else ([], ""))
        dest = ctx.paths.dataset_images / "user" / sha[:2] / f"{sha}{p.suffix.lower()}"
        dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(p, dest)
        write_sidecar(dest, "dataset_image", source="user", license="own work", tags=tags, caption=caption,
                      width=img.width, height=img.height, original_name=p.name)
        ctx.db.add_image(sha256=sha, path=str(dest), source="user", license="own work", tags=tags, caption=caption,
                         width=img.width, height=img.height, use_for_training=True)
        added += 1
    return {"added": added, "tagged": tagger is not None}


def start_audio(ctx, params: dict, reference: Path | None = None):
    title = f"audio/{params.get('kind','music')}: {(params.get('prompt') or '')[:50]}"

    def work(rep):
        if use_cloud(ctx, "audio"):
            return _cloud_run(ctx, rep, "audio", params, [])
        from .lumi import catalog
        kind = params.get("kind") or "music"
        spec = catalog.resolve(ctx, ctx.lumi(), "sfx" if kind == "sfx" else "music", params.get("model") or None)
        ctx.free_vram(keep="audio")
        fmts = tuple(params.get("formats") or ("wav",))
        return ctx.audio_generator().generate(
            rep, params.get("prompt", ""), kind=kind, duration=float(params.get("duration") or 8.0),
            seed=params.get("seed"), guidance=params.get("guidance"), spec=spec, bpm=params.get("bpm") or None,
            key=params.get("key") or None, reference=reference, stems=bool(params.get("stems")), formats=fmts,
            bpm_lock=bool(params.get("bpm_lock")))

    return ctx.jobs.submit("audio", title, work)


def start_chat(ctx, params: dict):
    messages = params.get("messages") or []
    if not messages and params.get("prompt"):
        messages = [{"role": "user", "content": params["prompt"]}]
    title = f"chat: {(messages[-1].get('content') if messages else '')[:50]}"

    def work(rep):
        ctx.free_vram(keep="chat")
        result = ctx.chat_engine().chat(
            rep, messages, use_rag=bool(params.get("use_rag", True)),
            max_tokens=int(params.get("max_tokens") or 512), model_id=params.get("model") or None)
        ctx.db.add_chat("user", messages[-1]["content"] if messages else "")
        ctx.db.add_chat("assistant", result.get("text", ""), meta={"sources": result.get("sources"),
                                                                    "model": result.get("model")})
        return result

    return ctx.jobs.submit("chat", title, work)
