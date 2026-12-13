"""Job progress board shared by every action button in the Lumi AI pages.

The UI sends `X-Lumi-Job: <id>` (+ `X-Lumi-Label`) with an action request and polls `GET /api/vtuber/jobs/<id>`
for step-by-step status while the request runs. Backend code reports steps with `step("...")`; the current job is
carried by a contextvar (copied into asyncio.to_thread workers) or set explicitly with `bind()` for executor
threads. Final text is always "Loaded ready to use" on success or "Failed: <reason>" on failure.
Async actions (crawl, Tripo, uploads) call `keep_open()` so the request returning doesn't finish the job.
"""
from __future__ import annotations

import contextvars
import re
import threading
import time

OK_TEXT = "Loaded ready to use"
_cur: contextvars.ContextVar = contextvars.ContextVar("lumi_job", default=None)


class Board:
    def __init__(self):
        self.jobs: dict[str, dict] = {}
        self.lock = threading.Lock()

    def create(self, jid: str, label: str = "", kind: str = "") -> dict:
        jid = re.sub(r"[^A-Za-z0-9_\-]", "", jid or "")[:40] or str(int(time.time() * 1000))
        with self.lock:
            j = self.jobs.get(jid) or {"id": jid, "label": label[:80], "kind": kind, "status": "running",
                                       "progress": 0, "steps": [], "t": time.time(), "async": False}
            self.jobs[jid] = j
            if len(self.jobs) > 300:
                for k in sorted(self.jobs, key=lambda k: self.jobs[k]["t"])[:100]:
                    self.jobs.pop(k, None)
        return j

    def get(self, jid: str) -> dict | None:
        return self.jobs.get(jid)

    def step(self, jid: str, text: str, progress: int | None = None):
        j = self.jobs.get(jid)
        if not j or j["status"] != "running":
            return
        j["steps"].append({"t": time.time(), "text": str(text)[:200]})
        j["steps"] = j["steps"][-40:]
        j["text"] = str(text)[:200]
        if progress is not None:
            j["progress"] = max(j["progress"], min(99, int(progress)))
        else:
            j["progress"] = min(95, j["progress"] + max(2, (95 - j["progress"]) // 5))
        j["updated"] = time.time()

    def finish(self, jid: str, ok: bool = True, reason: str = "", result=None):
        j = self.jobs.get(jid)
        if not j or j["status"] != "running":
            return
        j["status"] = "done" if ok else "error"
        j["progress"] = 100 if ok else j["progress"]
        j["text"] = OK_TEXT if ok else f"Failed: {reason[:240] or 'unknown error'}"
        j["steps"].append({"t": time.time(), "text": j["text"]})
        if result is not None:
            j["result"] = result
        j["updated"] = time.time()

    def mirror(self, tj: dict):
        """A Library (Tripo) job is also visible here under the same id."""
        j = self.jobs.get(tj["id"]) or self.create(tj["id"], tj.get("label", "Tripo generation"), "tripo")
        j["async"] = True
        j["progress"] = int(tj.get("progress") or 0)
        steps = tj.get("steps") or []
        j["steps"] = steps[-40:]
        j["text"] = steps[-1]["text"] if steps else tj.get("status", "")
        if tj.get("status") == "done":
            j["status"], j["text"], j["progress"] = "done", OK_TEXT, 100
        elif tj.get("status") == "error":
            j["status"], j["text"] = "error", f"Failed: {tj.get('error', '')}"
        j["result"] = {k: tj[k] for k in ("look", "background") if k in tj}


_board = Board()


def board() -> Board:
    return _board


def current() -> str | None:
    return _cur.get()


def bind(jid: str | None):
    return _cur.set(jid)


def step(text: str, progress: int | None = None, jid: str | None = None):
    jid = jid or _cur.get()
    if jid:
        _board.step(jid, text, progress)


def keep_open(jid: str | None = None) -> str | None:
    jid = jid or _cur.get()
    j = _board.get(jid) if jid else None
    if j:
        j["async"] = True
    return jid


def finish(ok: bool = True, reason: str = "", jid: str | None = None, result=None):
    jid = jid or _cur.get()
    if jid:
        _board.finish(jid, ok, reason, result)


def install(app, router_factory=None):
    """Middleware: header X-Lumi-Job -> job for this request; finished on response unless keep_open() was called."""
    from starlette.middleware.base import BaseHTTPMiddleware

    class Mw(BaseHTTPMiddleware):
        async def dispatch(self, request, call_next):
            jid = request.headers.get("x-lumi-job")
            if not jid:
                return await call_next(request)
            j = _board.create(jid, request.headers.get("x-lumi-label", request.url.path), request.url.path)
            tok = _cur.set(j["id"])
            _board.step(j["id"], "Starting", 3)
            try:
                resp = await call_next(request)
            except Exception as e:
                _board.finish(j["id"], False, str(e))
                raise
            finally:
                _cur.reset(tok)
            if resp.status_code >= 400:
                reason = ""
                try:
                    body = b"".join([c async for c in resp.body_iterator])
                    import json as _json
                    reason = str((_json.loads(body or b"{}") or {}).get("detail", ""))[:240]
                    from starlette.responses import Response
                    resp = Response(body, status_code=resp.status_code, headers=dict(resp.headers),
                                    media_type=resp.media_type)
                except Exception:
                    pass
                _board.finish(j["id"], False, reason or f"HTTP {resp.status_code}")
            elif not j.get("async"):
                _board.finish(j["id"], True)
            return resp

    app.add_middleware(Mw)
