"""Background job manager with real progress + ETA (based on measured throughput)."""
from __future__ import annotations

import threading
import time
import traceback
import uuid
from dataclasses import dataclass, field
from typing import Any, Callable


class JobCancelled(Exception):
    pass


class EtaEstimator:
    """Exponential moving average of seconds-per-unit; ETA = remaining units * rate."""

    def __init__(self, alpha: float = 0.3, clock: Callable[[], float] = time.monotonic):
        self.alpha = alpha
        self.clock = clock
        self._last_t: float | None = None
        self._last_done = 0.0
        self.rate: float | None = None   # seconds per unit

    def update(self, done: float, total: float) -> float | None:
        now = self.clock()
        if self._last_t is None:
            self._last_t, self._last_done = now, done
            return None
        d_units = done - self._last_done
        if d_units > 0:
            inst = (now - self._last_t) / d_units
            self.rate = inst if self.rate is None else self.alpha * inst + (1 - self.alpha) * self.rate
            self._last_t, self._last_done = now, done
        if self.rate is None or total <= 0:
            return None
        return max(0.0, (total - done) * self.rate)


@dataclass
class Job:
    id: str
    kind: str
    title: str
    status: str = "queued"          # queued | running | done | error | cancelled
    stage: str = ""
    done: float = 0
    total: float = 0
    eta_seconds: float | None = None
    started_at: float | None = None
    finished_at: float | None = None
    error: str = ""
    result: dict[str, Any] = field(default_factory=dict)
    log: list[str] = field(default_factory=list)
    _cancel: threading.Event = field(default_factory=threading.Event, repr=False)
    _eta: EtaEstimator = field(default_factory=EtaEstimator, repr=False)
    _stage_key: str = field(default="", repr=False)

    @property
    def percent(self) -> float:
        return round(100.0 * self.done / self.total, 1) if self.total else 0.0

    def to_dict(self) -> dict[str, Any]:
        elapsed = None
        if self.started_at:
            elapsed = (self.finished_at or time.time()) - self.started_at
        return {"id": self.id, "kind": self.kind, "title": self.title, "status": self.status, "stage": self.stage,
                "done": self.done, "total": self.total, "percent": self.percent, "eta_seconds": self.eta_seconds,
                "elapsed_seconds": elapsed, "error": self.error, "result": self.result, "log": self.log[-50:]}


class ProgressReporter:
    """Handed to workers. Calling it updates progress; it also raises JobCancelled when cancel was requested."""

    def __init__(self, job: Job):
        self.job = job

    def stage(self, name: str, total: float = 0, start: float = 0) -> None:
        """start > 0 when resuming (e.g. training from a checkpoint) so the ETA baseline isn't skewed."""
        self.check()
        self.job.stage = name
        self.job.total = total
        self.job.done = start
        self.job.eta_seconds = None
        self.job._eta = EtaEstimator()
        self.job._eta.update(start, total)
        self.log(name)

    def __call__(self, done: float, total: float | None = None) -> None:
        self.check()
        if total is not None:
            self.job.total = total
        self.job.done = min(done, self.job.total) if self.job.total else done
        self.job.eta_seconds = self.job._eta.update(self.job.done, self.job.total)

    def advance(self, n: float = 1) -> None:
        self(self.job.done + n)

    def log(self, msg: str) -> None:
        self.job.log.append(f"[{time.strftime('%H:%M:%S')}] {msg}")

    def check(self) -> None:
        if self.job._cancel.is_set():
            raise JobCancelled()

    @property
    def cancelled(self) -> bool:
        return self.job._cancel.is_set()


class JobManager:
    """Runs GPU jobs one at a time (single VRAM pool) and light jobs (crawl/download) in parallel."""

    GPU_KINDS = {"image", "video", "train", "tag"}

    def __init__(self):
        self.jobs: dict[str, Job] = {}
        self._gpu_lock = threading.Lock()
        self._lock = threading.Lock()

    def submit(self, kind: str, title: str, fn: Callable[[ProgressReporter], dict | None]) -> Job:
        job = Job(id=uuid.uuid4().hex[:12], kind=kind, title=title)
        with self._lock:
            self.jobs[job.id] = job
        threading.Thread(target=self._run, args=(job, fn), daemon=True, name=f"job-{job.id}").start()
        return job

    def _run(self, job: Job, fn: Callable[[ProgressReporter], dict | None]) -> None:
        rep = ProgressReporter(job)
        lock = self._gpu_lock if job.kind in self.GPU_KINDS else None
        try:
            if lock:
                job.stage = "waiting for GPU"
                while not lock.acquire(timeout=0.5):
                    rep.check()
            job.status = "running"
            job.started_at = time.time()
            result = fn(rep)
            job.result = result or {}
            job.done = job.total if job.total else job.done
            job.eta_seconds = 0
            job.status = "done"
        except JobCancelled:
            job.status = "cancelled"
        except Exception as exc:  # surface to UI
            job.status = "error"
            job.error = f"{type(exc).__name__}: {exc}"
            job.log.append(traceback.format_exc())
        finally:
            job.finished_at = time.time()
            if lock and lock.locked():
                try:
                    lock.release()
                except RuntimeError:
                    pass

    def cancel(self, job_id: str) -> bool:
        job = self.jobs.get(job_id)
        if not job or job.status in ("done", "error", "cancelled"):
            return False
        job._cancel.set()
        return True

    def get(self, job_id: str) -> Job | None:
        return self.jobs.get(job_id)

    def list(self) -> list[Job]:
        return sorted(self.jobs.values(), key=lambda j: j.started_at or 1e18, reverse=True)

    def wait(self, job_id: str, timeout: float = 30) -> Job:
        end = time.time() + timeout
        job = self.jobs[job_id]
        while job.status in ("queued", "running") and time.time() < end:
            time.sleep(0.02)
        return job
