"""Fault isolation: one broken feature must never take the app down.

- mount(parent, name, factory): imports/builds a feature router inside try/except. On failure the error is logged,
  recorded in MODULES and a tiny fallback router answers that feature's prefix with 503 + the reason, so the UI can
  show a per-feature error while everything else keeps working.
- supervise(name, fn): runs a background loop in a daemon thread and restarts it (with backoff) if it crashes.
- status(): what /api/health reports per module.
"""
from __future__ import annotations

import logging
import threading
import time
import traceback

log = logging.getLogger("lumiai.features")
MODULES: dict[str, dict] = {}
_lock = threading.Lock()


def _set(name: str, **kw):
    with _lock:
        MODULES.setdefault(name, {"name": name, "status": "ok", "error": "", "since": time.time(), "errors": 0}).update(kw)


def mount(parent, name: str, factory, prefix: str | None = None) -> bool:
    try:
        parent.include_router(factory())
        _set(name, status="ok", error="")
        return True
    except Exception as e:
        reason = f"{type(e).__name__}: {e}"[:300]
        log.error("feature %s failed to load: %s\n%s", name, reason, traceback.format_exc())
        _set(name, status="failed", error=reason)
        if prefix:
            from fastapi import APIRouter, HTTPException
            fr = APIRouter()

            @fr.api_route(prefix.rstrip("/") + "/{rest:path}", methods=["GET", "POST", "PUT", "DELETE"])
            def _down(rest: str = ""):
                raise HTTPException(503, f"{name} is unavailable: {reason}")
            parent.include_router(fr)
        return False


def note_error(name: str, err: str):
    with _lock:
        m = MODULES.setdefault(name, {"name": name, "status": "ok", "error": "", "since": time.time(), "errors": 0})
        m["errors"] = m.get("errors", 0) + 1
        m["last_error"] = err[:300]
        m["last_error_at"] = time.time()


def supervise(name: str, fn, *, max_backoff: float = 60.0) -> threading.Thread:
    def run():
        delay = 1.0
        while True:
            try:
                _set(name, status="ok")
                fn()
                return                                    # clean exit
            except Exception as e:
                note_error(name, f"{type(e).__name__}: {e}")
                _set(name, status="restarting")
                log.error("task %s crashed, restarting in %.0fs: %s", name, delay, e)
                time.sleep(delay)
                delay = min(max_backoff, delay * 2)
    t = threading.Thread(target=run, name=f"sup-{name}", daemon=True)
    t.start()
    return t


def status() -> dict:
    with _lock:
        mods = [dict(m) for m in MODULES.values()]
    return {"ok": all(m["status"] == "ok" for m in mods), "modules": sorted(mods, key=lambda m: m["name"])}
