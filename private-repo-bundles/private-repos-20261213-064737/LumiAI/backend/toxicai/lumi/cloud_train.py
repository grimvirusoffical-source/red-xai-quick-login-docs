"""Entry point used by the free Colab / Kaggle notebooks: unzip a LumiAI cloud job, run the SAME trainer code as
the desktop app, then write <Family>-cloud-<date>.zip (model.json + artifacts) to import back on your PC.
Resumable: point run_root at Google Drive (Colab) or /kaggle/working and re-run after a disconnect."""
from __future__ import annotations

import json
import sys
import time
import zipfile
from pathlib import Path

from ..jobs import EtaEstimator
from .families import family
from .registry import SCHEMA
from .runs import TrainingRun, run_training


class ConsoleProgress:
    def __init__(self, every: float = 3.0):
        self.name, self.total, self.done = "", 0, 0
        self.every, self._last = every, 0.0
        self._eta = EtaEstimator()

    def stage(self, name, total=0, start=0):
        self.name, self.total, self.done = name, total, start
        self._eta = EtaEstimator()
        self._eta.update(start, total)
        print(f"\n== {name}", flush=True)

    def __call__(self, done, total=None):
        if total is not None:
            self.total = total
        self.done = done
        eta = self._eta.update(done, self.total)
        now = time.time()
        if now - self._last >= self.every or (self.total and done >= self.total):
            self._last = now
            pct = 100 * done / self.total if self.total else 0
            bar = "#" * int(pct / 4)
            e = f"{int(eta // 3600)}h{int(eta % 3600 // 60):02d}m{int(eta % 60):02d}s" if eta is not None else "estimating"
            print(f"\r[{bar:<25}] {pct:5.1f}% {done}/{self.total} ETA {e}   ", end="", flush=True)

    def log(self, m):
        print(f"\n{m}", flush=True)

    def check(self):
        pass


def fetch_base(repo: str, fam: str) -> str:
    """Download only the files LumiAI needs (fp16 diffusers folders, safetensors) into the HF cache."""
    from huggingface_hub import snapshot_download

    from ..models import ModelSpec, plan
    files = [f["rfilename"] for f in plan(ModelSpec(repo, "", repo), repo)]
    return snapshot_download(repo, allow_patterns=files)


def main(job_dir: str, out_dir: str | None = None, run_root: str | None = None) -> Path:
    job_dir = Path(job_dir)
    job = json.loads((job_dir / "job.json").read_text("utf-8"))
    out = Path(out_dir or job_dir)
    out.mkdir(parents=True, exist_ok=True)
    rep = ConsoleProgress()
    f = family(job["family"])
    b = f.base(job["base"])
    cfg = dict(job["config"])
    try:
        import torch
        gpu = torch.cuda.get_device_name(0) if torch.cuda.is_available() else "cpu"
        vram = torch.cuda.get_device_properties(0).total_memory / 1024 ** 3 if torch.cuda.is_available() else 0
    except Exception:
        gpu, vram = "cpu", 0
    print(f"LumiAI cloud trainer: {f.name} on {b.label}, GPU {gpu} ({vram:.0f} GB)")
    if f.name == "LumiImageGen" and cfg.get("method") == "full" and vram < 23:
        print("Full UNet fine-tune needs >=24 GB; this GPU is smaller -> training a LoRA instead.")
        cfg["method"] = "lora"

    if job.get("parent_artifact"):
        cfg["init_lora" if f.name == "LumiImageGen" else "init_adapter"] = str(job_dir / "parent" / job["parent_artifact"])
        cfg["parent"] = job.get("parent", "")
        print(f"incremental: continuing from {job.get('parent')}")
    rid = "cloud-" + (job.get("dataset", {}).get("hash") or "job") + "-" + f.name
    root = Path(run_root or (job_dir / "runs"))
    root.mkdir(parents=True, exist_ok=True)
    if (root / rid / "run.json").exists():
        run = TrainingRun.load(root, rid)
        print(f"resuming {rid} at step {run.data.get('step')}")
    else:
        (root / rid).mkdir(parents=True)
        run = TrainingRun(root / rid, {"id": rid, "family": f.name, "base": b.key, "config": cfg,
                                       "dataset": job.get("dataset", {}), "where": "cloud", "status": "pending",
                                       "step": 0, "total_steps": int(cfg.get("steps", 0)), "checkpoint": "",
                                       "losses": [], "created": time.time(), "updated": time.time(), "result": "",
                                       "error": "", "seconds": 0.0})
        run.save()

    base_path = fetch_base(b.repo, f.name)
    data = job_dir / "data"
    if f.name == "LumiAudio":
        from .train_audio import MusicGenLoraTrainer
        items = [(str(p), p.with_suffix(".txt").read_text("utf-8")) for p in sorted((data / "audio").glob("*.wav"))]
        trainer = MusicGenLoraTrainer(base_path, items, cfg, low_vram=vram < 10)
    elif f.name == "LumiImageGen":
        from .train_image import SdxlTrainer
        items = [(str(p), p.with_suffix(".txt").read_text("utf-8")) for p in sorted((data / "images").iterdir())
                 if p.suffix != ".txt"]
        trainer = SdxlTrainer(base_path, items, cfg, vram)
    else:
        from .train_chat import QLoraTrainer
        trainer = QLoraTrainer(base_path, data / "train.jsonl", data / "eval.jsonl", cfg)
        orig = trainer.export
        trainer.export = lambda o, r: orig(o, r, tools_dir=job_dir / "tools", quant=cfg.get("quant"))

    result = {}

    class _V:
        name = f"{f.name}-cloud"

    def register(exp, run):
        stamp = time.strftime("%Y%m%d-%H%M%S")
        zp = out / f"{f.name}-cloud-{stamp}.zip"
        arts = []
        with zipfile.ZipFile(zp, "w", zipfile.ZIP_STORED) as z:
            for kind, p in exp["files"].items():
                p = Path(p)
                if p.is_dir():
                    for q in p.rglob("*"):
                        if q.is_file():
                            z.write(q, f"{p.name}/{q.relative_to(p).as_posix()}")
                    size = sum(q.stat().st_size for q in p.rglob("*") if q.is_file())
                else:
                    z.write(p, p.name)
                    size = p.stat().st_size
                arts.append({"kind": kind, "path": p.name, "bytes": size})
            meta = {"schema": SCHEMA, "name": f"{f.name}-cloud", "family": f.name, "version": 0, "base": b.key,
                    "base_repo": b.repo, "base_license": b.license, "non_commercial": b.non_commercial,
                    "method": exp.get("method", "lora"), "artifacts": arts, "dataset": job.get("dataset", {}),
                    "metrics": exp.get("metrics", {}),
                    "training": {k: v for k, v in cfg.items() if not k.startswith("init_")}, "compute": f"cloud:{gpu}",
                    "notes": "trained with the LumiAI free-cloud notebook", "parent": job.get("parent", ""),
                    "created": time.strftime("%Y-%m-%dT%H:%M:%S%z")}
            z.writestr("model.json", json.dumps(meta, indent=2, ensure_ascii=False))
        result["zip"] = zp
        return _V()

    run_training(rep, run, trainer, register, checkpoint_every=int(cfg.get("checkpoint_every", 100)))
    print(f"\nDONE -> {result['zip']}  ({result['zip'].stat().st_size / 1e6:.1f} MB). Download it and use "
          f"LumiAI Models -> Import model zip.")
    return result["zip"]


if __name__ == "__main__":
    main(*sys.argv[1:])
