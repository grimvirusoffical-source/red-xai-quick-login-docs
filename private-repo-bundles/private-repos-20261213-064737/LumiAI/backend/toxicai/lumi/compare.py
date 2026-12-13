"""Compare mode + history: the same prompt and seed on 2-4 models side by side, saved as a record
(data/lumi/compare/<id>/compare.json + copied outputs + sidecars) with cheap objective metrics
(CLIP score for images, CLAP score for audio, perplexity on held-out crawled text for chat)."""
from __future__ import annotations

import json
import shutil
import time
import uuid
from pathlib import Path

from ..metadata import read_sidecar, write_sidecar
from ..models import is_downloaded, local_dir
from . import catalog
from .metrics import CLAP_REPO, CLIP_REPO, ClipScorer, mean_or_none

TAB_KIND = {"image": "image", "anime": "image", "video": "video", "music": "audio", "sfx": "audio", "chat": "chat"}


def generate_once(ctx, lumi, tab: str, spec: dict, prompt: str, seed: int, params: dict, rep) -> dict:
    """Run one generation on an explicit model spec. Returns {"outputs": [paths], "text": str|None}."""
    if tab in ("image", "anime"):
        ctx.free_vram(keep="image")
        p = {k: params[k] for k in ("width", "height", "steps", "guidance") if params.get(k)}
        return ctx.image_generator().generate(rep, prompt, params.get("negative", ""), [], seed=seed, count=1,
                                              model_override=spec["path"], lora_override=spec.get("lora") or "none",
                                              model_label=spec.get("version") or spec.get("repo"), **p)
    if tab == "video":
        ctx.free_vram(keep="video")
        return ctx.video_generator().generate(rep, prompt, params.get("negative", ""), [], seed=seed)
    if tab in ("music", "sfx"):
        ctx.free_vram(keep="audio")
        return ctx.audio_generator().generate(rep, prompt, kind="sfx" if tab == "sfx" else params.get("kind", "music"),
                                              duration=float(params.get("duration") or 8), seed=seed, spec=spec)
    ctx.free_vram(keep="chat")
    res = ctx.chat_engine().chat(rep, [{"role": "user", "content": prompt}], use_rag=False,
                                 max_tokens=int(params.get("max_tokens") or 256), gguf=spec["gguf"],
                                 persona=spec.get("persona", False), seed=seed, temperature=0.7)
    return {"outputs": [], "text": res.get("text", "")}


class Scorers:
    def __init__(self, ctx, lumi):
        self.ctx, self.lumi = ctx, lumi
        self._clip = None

    def clip(self):
        if self._clip is None and is_downloaded(self.ctx.paths.models, CLIP_REPO):
            self._clip = ClipScorer(local_dir(self.ctx.paths.models, CLIP_REPO))
        return self._clip

    def score(self, kind: str, path: Path, prompt: str) -> dict:
        try:
            if kind == "image" and self.clip():
                return {"clip_score": self.clip().score(path, prompt)}
            if kind == "audio" and self.lumi.clap():
                from .audio_data import SR, decode_audio
                return {"clap_score": self.lumi.clap().score(decode_audio(path, SR), SR, prompt)}
        except Exception as e:
            return {"metric_error": str(e)[:200]}
        return {}


def run_compare(ctx, lumi, tab: str, model_ids: list[str], prompt: str, seed: int, params: dict, rep,
                suite: str = "", scorers: Scorers | None = None) -> dict:
    if tab not in TAB_KIND:
        raise ValueError(f"unknown tab {tab!r}")
    if not 2 <= len(model_ids) <= 4:
        raise ValueError("compare 2 to 4 models")
    if not prompt.strip():
        raise ValueError("prompt required")
    cid = time.strftime("%Y%m%d-%H%M%S-") + uuid.uuid4().hex[:6]
    folder = lumi.root / "compare" / cid
    folder.mkdir(parents=True)
    kind = TAB_KIND[tab]
    scorers = scorers or Scorers(ctx, lumi)
    entries = []
    for i, mid in enumerate(model_ids):
        rep.log(f"compare {i + 1}/{len(model_ids)}: {mid}")
        e = {"model": mid, "label": mid.split(":", 1)[-1], "outputs": [], "sidecars": [], "metrics": {}, "error": ""}
        t0 = time.time()
        try:
            spec = catalog.resolve(ctx, lumi, tab, mid)
            e["label"] = spec["label"]
            e["non_commercial"] = spec.get("non_commercial", False)
            res = generate_once(ctx, lumi, tab, spec, prompt, seed, params, rep)
            if res.get("text") is not None and kind == "chat":
                tp = folder / f"{i}_{_safe(e['label'])}.txt"
                tp.write_text(res["text"], "utf-8")
                write_sidecar(tp, "compare_text", model=mid, prompt=prompt, seed=seed)
                e["text"] = res["text"]
                e["outputs"].append(tp.name)
            for p in map(Path, res.get("outputs") or []):
                if p.suffix == ".json" or not p.exists():
                    continue
                dest = folder / f"{i}_{_safe(e['label'])}{p.suffix}"
                shutil.copy2(p, dest)
                sc = read_sidecar(p) or {}
                write_sidecar(dest, f"compare_{kind}", **{k: v for k, v in sc.items()
                                                          if k not in ("schema", "kind", "file", "created", "sha256", "bytes")},
                              compare_model=mid)
                e["outputs"].append(dest.name)
                e["sidecars"].append(dest.name + ".json")
                e["metrics"].update(scorers.score(kind, dest, prompt))
        except Exception as ex:
            e["error"] = f"{type(ex).__name__}: {ex}"[:500]
        e["seconds"] = round(time.time() - t0, 2)
        entries.append(e)
    rec = {"schema": "lumiai.compare/v1", "id": cid, "created": time.strftime("%Y-%m-%dT%H:%M:%S%z"), "tab": tab,
           "kind": kind, "prompt": prompt, "seed": seed, "params": params, "suite": suite, "entries": entries}
    (folder / "compare.json").write_text(json.dumps(rec, indent=2, ensure_ascii=False), "utf-8")
    return rec


def _safe(s: str) -> str:
    return "".join(c if c.isalnum() or c in "-_." else "_" for c in s)[:60]


def start_compare(ctx, lumi, tab: str, model_ids: list[str], prompt: str, seed: int | None, params: dict | None = None):
    import random
    seed = int(seed) if seed not in (None, "", -1) else random.randint(0, 2**31 - 1)
    for mid in model_ids:      # validate before queueing
        if mid not in {o["id"] for o in catalog.options(ctx, lumi, tab)}:
            raise ValueError(f"{mid!r} is not a {tab} model")
    if not 2 <= len(model_ids) <= 4:
        raise ValueError("compare 2 to 4 models")

    def work(rep):
        rep.stage(f"compare {len(model_ids)} models", len(model_ids))
        return run_compare(ctx, lumi, tab, model_ids, prompt, seed, params or {}, rep)

    return ctx.jobs.submit("image", f"compare ({tab}): {prompt[:50]}", work)


def suite_models(lumi, fam: str, newest: str) -> list[tuple[str, list[str]]]:
    """Scheduled compare after training: newest vs previous version vs base, per family tab."""
    v = lumi.registry.get(newest)
    vers = [x for x in lumi.registry.versions(fam) if x.version < v.version]
    prev = [f"lumi:{vers[-1].name}"] if vers else []
    if fam == "LumiImageGen":
        tab = "anime" if v.meta["base"] == "animagine-xl-3.1" else "image"
        return [(tab, [f"lumi:{newest}"] + prev + [f"base:{v.meta['base']}"])]
    if fam == "LumiAudio":
        return [("music", [f"lumi:{newest}"] + prev + [f"base:{v.meta['base']}"])]
    base = "base:" + v.meta["base"]
    return [("chat", [f"lumi:{newest}"] + prev + [base])]


def start_suite(ctx, lumi, fam: str, newest: str):
    """Re-run the saved test prompts on newest vs previous vs base; LumiChat also gets held-out perplexity."""
    ts = lumi.config()["testsets"].get(fam) or {}
    prompts, seed = ts.get("prompts") or [], int(ts.get("seed", 1234))
    plan = suite_models(lumi, fam, newest)
    suite = f"auto:{newest}"

    def work(rep):
        out = {"compares": [], "suite": suite}
        rep.stage(f"auto-compare {newest}", sum(len(p) for _ in plan for p in [prompts]) or 1)
        done = 0
        for tab, ids in plan:
            ids = [i for i in ids if i in {o["id"] for o in catalog.options(ctx, lumi, tab)}]
            if len(ids) >= 2:
                for pr in prompts:
                    out["compares"].append(run_compare(ctx, lumi, tab, ids[:4], pr, seed, {}, rep, suite=suite)["id"])
                    done += 1
                    rep(done)
        if fam == "LumiChat":
            out["perplexity"] = evaluate_chat(ctx, lumi, [newest], rep)
        return out

    return ctx.jobs.submit("image", f"auto-compare {newest}", work)


def heldout_texts(lumi, limit: int = 40) -> list[str]:
    texts = []
    for d in lumi.store.docs(heldout=True, limit=limit):
        p = Path(d["path"])
        if p.exists():
            texts.append(p.read_text("utf-8", errors="replace")[:6000])
    return texts


def evaluate_chat(ctx, lumi, names: list[str], rep=None, include_base: bool = True) -> dict:
    """Perplexity on the frozen held-out crawled-text split; cached per model in data/lumi/evals.json."""
    from .train_chat import gguf_perplexity
    texts = heldout_texts(lumi)
    if not texts:
        return {"error": "no held-out text yet (about 1 in 20 ingested documents is held out automatically)"}
    cache_f = lumi.root / "evals.json"
    cache = json.loads(cache_f.read_text("utf-8")) if cache_f.exists() else {}
    import hashlib
    key = str(len(texts)) + ":" + hashlib.sha256("".join(t[:256] for t in texts).encode()).hexdigest()[:12]
    ids = [f"lumi:{n}" for n in names]
    if include_base:
        for n in names:
            v = lumi.registry.get(n)
            if v:
                ids.append("base:" + v.meta["base"])
    res = {}
    for mid in dict.fromkeys(ids):
        ck = f"{mid}|{key}"
        if ck in cache:
            res[mid] = cache[ck]
            continue
        try:
            spec = catalog.resolve(ctx, lumi, "chat", mid)
            if rep:
                rep.log(f"perplexity: {mid}")
            ctx.free_vram()
            r = gguf_perplexity(Path(spec["gguf"]), texts, n_gpu_layers=-1 if ctx.hw.device == "cuda" else 0)
        except Exception as e:
            r = {"error": str(e)[:300]}
        res[mid] = cache[ck] = {**r, "heldout_docs": len(texts), "at": time.strftime("%Y-%m-%dT%H:%M:%S%z")}
    cache_f.write_text(json.dumps(cache, indent=2), "utf-8")
    return res


def list_compares(lumi, limit: int = 200) -> list[dict]:
    out = []
    root = lumi.root / "compare"
    for d in sorted(root.iterdir(), reverse=True) if root.exists() else []:
        f = d / "compare.json"
        if f.exists():
            try:
                out.append(json.loads(f.read_text("utf-8")))
            except json.JSONDecodeError:
                continue
        if len(out) >= limit:
            break
    return out


def history(ctx, lumi, fam: str) -> dict:
    """Per Lumi model: version, date, training data size, training metrics, eval metrics and comparisons."""
    from .families import family
    f = family(fam)
    tabs = {k for k, v in catalog.TAB_FAMILY.items() if v == f.name}
    comps = [c for c in list_compares(lumi) if c["tab"] in tabs]
    evals_f = lumi.root / "evals.json"
    evals = json.loads(evals_f.read_text("utf-8")) if evals_f.exists() else {}
    rows = []
    for v in lumi.registry.versions(f.name):
        mid = f"lumi:{v.name}"
        scores = [e["metrics"].get("clip_score", e["metrics"].get("clap_score"))
                  for c in comps for e in c["entries"] if e["model"] == mid]
        ppl = [x.get("perplexity") for k, x in evals.items() if k.startswith(mid + "|")]
        rows.append({"name": v.name, "version": v.version, "created": v.meta.get("created"), "base": v.meta.get("base"),
                     "method": v.meta.get("method"), "compute": v.meta.get("compute"),
                     "dataset_items": v.meta.get("dataset", {}).get("items"),
                     "dataset_seconds": v.meta.get("dataset", {}).get("seconds"),
                     "dataset_chars": v.meta.get("dataset", {}).get("chars"),
                     "final_loss": v.meta.get("metrics", {}).get("final_loss"),
                     "eval_perplexity": v.meta.get("metrics", {}).get("eval_perplexity"),
                     "mean_compare_score": mean_or_none(scores), "heldout_perplexity": ppl[-1] if ppl else None,
                     "compares": [c["id"] for c in comps if any(e["model"] == mid for e in c["entries"])]})
    base_ppl = {k.split("|")[0]: x.get("perplexity") for k, x in evals.items() if k.startswith("base:")}
    return {"family": f.name, "versions": rows, "base_perplexity": base_ppl,
            "metric": {"LumiImageGen": "CLIP score", "LumiAudio": "CLAP score", "LumiChat": "perplexity (lower = better)"}[f.name],
            "compares": comps[:30]}
