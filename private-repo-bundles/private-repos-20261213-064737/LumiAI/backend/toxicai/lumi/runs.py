"""Resumable training runs. A run lives in data/lumi/runs/<id>/run.json and survives app restarts; the harness
checkpoints every N steps and on cancel, so 'Resume' continues from the last checkpoint with a fresh ETA."""
from __future__ import annotations

import json
import math
import shutil
import time
import uuid
from pathlib import Path
from typing import Protocol

from ..jobs import JobCancelled

LIVE = ("running",)
RESUMABLE = ("paused", "interrupted", "error")


class Trainer(Protocol):
    total_steps: int

    def prepare(self, rep) -> None: ...                 # load models, cache data
    def train_step(self, step: int) -> float: ...       # one optimizer step, returns loss
    def save_checkpoint(self, path: Path) -> None: ...
    def load_checkpoint(self, path: Path) -> None: ...
    def export(self, out_dir: Path, rep) -> dict: ...   # -> {"files": {kind: path}, "metrics": {...}, "method": str}
    def close(self) -> None: ...


class TrainingRun:
    def __init__(self, path: Path, data: dict):
        self.path = Path(path)
        self.data = data

    # ---------- persistence
    @classmethod
    def create(cls, root: Path, family: str, base: str, config: dict, dataset: dict, where: str = "local") -> "TrainingRun":
        rid = time.strftime("%Y%m%d-%H%M%S-") + uuid.uuid4().hex[:6]
        p = Path(root) / rid
        p.mkdir(parents=True)
        run = cls(p, {"id": rid, "family": family, "base": base, "config": config, "dataset": dataset, "where": where,
                      "status": "pending", "step": 0, "total_steps": int(config.get("steps") or 0), "checkpoint": "",
                      "losses": [], "created": time.time(), "updated": time.time(), "result": "", "error": "",
                      "seconds": 0.0})
        run.save()
        return run

    @classmethod
    def load(cls, root: Path, rid: str) -> "TrainingRun":
        p = Path(root) / rid
        return cls(p, json.loads((p / "run.json").read_text("utf-8")))

    def save(self) -> None:
        self.data["updated"] = time.time()
        tmp = self.path / "run.json.tmp"
        tmp.write_text(json.dumps(self.data, indent=2), "utf-8")
        tmp.replace(self.path / "run.json")

    @property
    def id(self) -> str:
        return self.data["id"]

    @property
    def status(self) -> str:
        return self.data["status"]

    @property
    def checkpoint_dir(self) -> Path | None:
        c = self.data.get("checkpoint")
        return self.path / c if c and (self.path / c).exists() else None

    def to_dict(self) -> dict:
        d = dict(self.data)
        d["losses"] = d["losses"][-200:]
        d["percent"] = round(100 * d["step"] / d["total_steps"], 1) if d.get("total_steps") else 0
        d["resumable"] = d["status"] in RESUMABLE
        return d


def list_runs(root: Path, live_ids: set[str] | None = None) -> list[TrainingRun]:
    """Runs marked 'running' whose job is no longer alive (app closed / crashed) are reported as 'interrupted'."""
    out = []
    root = Path(root)
    if not root.exists():
        return out
    for p in sorted(root.iterdir(), reverse=True):
        if (p / "run.json").exists():
            try:
                r = TrainingRun(p, json.loads((p / "run.json").read_text("utf-8")))
            except (json.JSONDecodeError, OSError):
                continue
            if r.status in LIVE + ("pending",) and (live_ids is None or r.id not in live_ids):
                r.data["status"] = "interrupted"
                r.save()
            out.append(r)
    return out


def _smooth(losses: list[float], n: int = 50) -> list[float]:
    return [round(sum(losses[i:i + n]) / len(losses[i:i + n]), 5) for i in range(0, len(losses), n)]


GATE = None   # optional callable -> reason string while training must wait (live stream, memory pressure), else None


def _wait_gate(rep, run: TrainingRun) -> None:
    """Never train during a live stream; back off when the Mac is short on memory so the app doesn't crash."""
    if GATE is None:
        return
    waited = False
    while True:
        try:
            why = GATE()
        except Exception:
            why = None
        if not why:
            break
        if not waited:
            run.data["waiting"] = why
            run.save()
            rep.log(f"waiting: {why}")
            waited = True
        rep.check()
        time.sleep(15)
    if waited:
        run.data["waiting"] = ""
        run.save()


def run_training(rep, run: TrainingRun, trainer: Trainer, register, checkpoint_every: int = 200) -> dict:
    """Generic loop: prepare -> (resume) -> steps with progress/ETA -> checkpoint -> export -> register.
    register(export: dict, run: TrainingRun) -> ModelVersion-like with .name"""
    run.data.update(status="running", error="")
    run.save()
    started = time.time()
    try:
        rep.stage(f"{run.data['family']}: preparing (loading base model, caching dataset)")
        trainer.prepare(rep)
        total = int(trainer.total_steps)
        run.data["total_steps"] = total
        start = 0
        ck = run.checkpoint_dir
        if ck is not None and (ck / "step.txt").exists():
            trainer.load_checkpoint(ck)
            start = int((ck / "step.txt").read_text())
            rep.log(f"resumed from checkpoint at step {start}/{total}")
        run.data["losses"] = run.data["losses"][:start]
        run.data["step"] = start
        rep.stage(f"{run.data['family']}: training", total, start=start)
        for step in range(start, total):
            rep.check()
            _wait_gate(rep, run)
            loss = float(trainer.train_step(step))
            thr = float(run.data.get("config", {}).get("throttle_s") or 0)
            if thr > 0:
                time.sleep(thr)          # leave CPU/GPU headroom for the app
            if not math.isfinite(loss):
                raise FloatingPointError(f"loss became {loss} at step {step + 1}; lower the learning rate")
            run.data["losses"].append(round(loss, 5))
            run.data["step"] = step + 1
            rep(step + 1)
            if (step + 1) % 25 == 0:
                recent = run.data["losses"][-25:]
                rep.log(f"step {step + 1}/{total} loss {sum(recent) / len(recent):.4f}")
                run.save()
            if checkpoint_every and (step + 1) % checkpoint_every == 0 and step + 1 < total:
                _checkpoint(run, trainer)
    except (JobCancelled, KeyboardInterrupt):
        if run.data.get("step"):
            _checkpoint(run, trainer)
        run.data["status"] = "paused"
        run.data["seconds"] += time.time() - started
        run.save()
        trainer.close()
        raise
    except Exception as e:
        run.data.update(status="error", error=f"{type(e).__name__}: {e}")
        run.data["seconds"] += time.time() - started
        run.save()
        trainer.close()
        raise
    run.data["seconds"] += time.time() - started
    rep.stage(f"{run.data['family']}: exporting")
    out = run.path / "export"
    if out.exists():
        shutil.rmtree(out)
    out.mkdir()
    try:
        exp = trainer.export(out, rep)
    finally:
        trainer.close()
    losses = run.data["losses"]
    exp.setdefault("metrics", {})
    exp["metrics"].update({"steps": run.data["step"], "final_loss": round(sum(losses[-50:]) / max(1, len(losses[-50:])), 5)
                           if losses else None, "loss_curve": _smooth(losses), "train_seconds": round(run.data["seconds"], 1)})
    mv = register(exp, run)
    run.data.update(status="done", result=mv.name)
    run.save()
    ck = run.path / "checkpoint"
    if ck.exists():
        shutil.rmtree(ck, ignore_errors=True)       # adapters are in the registry now; free disk
    return {"model": mv.name, "steps": run.data["step"], "final_loss": exp["metrics"]["final_loss"],
            "seconds": round(run.data["seconds"], 1), "run": run.id}


def _checkpoint(run: TrainingRun, trainer: Trainer) -> None:
    tmp = run.path / "checkpoint.tmp"
    if tmp.exists():
        shutil.rmtree(tmp)
    tmp.mkdir()
    trainer.save_checkpoint(tmp)
    (tmp / "step.txt").write_text(str(run.data["step"]))
    final = run.path / "checkpoint"
    if final.exists():
        shutil.rmtree(final)
    tmp.rename(final)
    run.data["checkpoint"] = "checkpoint"
    run.save()
