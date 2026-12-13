"""Agent manager: create / list / stop / delete, a work queue that respects the LLM lock, and a scheduler."""
from __future__ import annotations

import queue
import re
import threading
import time
from pathlib import Path

from .approvals import Approvals
from .store import ALL_TOOLS, DEFAULT_TOOLS, Store, agents_root, _valid_model
from . import llm, runner


class Manager:
    def __init__(self, ctx, fake_llm=None):
        self.ctx = ctx
        self.store = Store(agents_root(ctx))
        self.fake_llm = fake_llm
        self.approvals = Approvals(self.store, notify_fn=self._card_to_private, )
        self.approvals.done_fn = self._card_done
        self.q: queue.Queue = queue.Queue()
        self._stops: dict[str, threading.Event] = {}
        self._lock = threading.Lock()
        self._started = False
        try:
            self.brain_root = Path(ctx.vtuber().root)
        except Exception:
            self.brain_root = Path(ctx.paths.root) / "vtuber"

    # ---------- lifecycle ----------
    def start(self):
        if self._started:
            return
        self._started = True
        llm.install_priority_lock()
        from .. import feature_guard as fg
        fg.supervise("agents.worker", self._worker_loop)
        fg.supervise("agents.scheduler", self._scheduler_loop)

    def status(self) -> dict:
        s = self.store.settings()
        return {"kill": s["kill"], "pc_control": s["pc_control"], "model": s["model"],
                "queue": self.q.qsize(), "running": sum(1 for a in self.store.list() if a.get("status") == "running"),
                "agents": len(self.store.list()), "pending_approvals": len(self.approvals.pending()),
                "models": llm.model_options(self.ctx)}

    # ---------- CRUD ----------
    def create(self, name: str, goal: str, instructions: str = "", tools=None, schedule=None,
               model: str | None = None, parent: str = "", depth: int = 0, source: str = "user",
               max_steps: int | None = None) -> dict:
        s = self.store.settings()
        if s["kill"]:
            raise RuntimeError("kill switch is on — turn it off on the Agents page first")
        if len(self.store.list()) >= s["max_agents"]:
            raise RuntimeError(f"agent limit ({s['max_agents']}) reached")
        if depth > s["max_depth"]:
            raise RuntimeError(f"sub-agent depth limit ({s['max_depth']}) reached")
        if parent:
            kids = [a for a in self.store.list() if a.get("parent") == parent]
            if len(kids) >= s["max_children"]:
                raise RuntimeError(f"this agent already has {s['max_children']} children")
        tools = [t for t in (tools if tools is not None else DEFAULT_TOOLS) if t in ALL_TOOLS]
        # PC tools require the global toggle; still listed so grim can enable them later
        sched = _norm_sched(schedule)
        a = {
            "id": self.store.new_id(name or "agent"),
            "name": (name or "agent").strip()[:60],
            "goal": (goal or "").strip()[:2000],
            "instructions": (instructions or "").strip()[:2000],
            "tools": tools,
            "schedule": sched,
            "model": _valid_model(model or s["model"]),
            "parent": parent or "",
            "depth": int(depth),
            "source": source,
            "status": "idle",
            "status_detail": "",
            "created": time.time(),
            "runs": 0,
            "max_steps": max_steps or s["max_steps"],
            "next_run": runner._next_run(sched) if sched.get("kind") in ("interval", "daily") else 0,
        }
        if not a["goal"]:
            raise ValueError("goal is required")
        self.store.put(a)
        self.store.log(a["id"], "created", source=source, goal=a["goal"][:200])
        self.store.workspace(a["id"])
        return a

    def delete(self, aid: str) -> bool:
        self.stop(aid)
        ok = self.store.delete(aid)
        return ok

    def stop(self, aid: str) -> bool:
        a = self.store.get(aid)
        if not a:
            return False
        self.store.update(aid, status="stopping", status_detail="stop requested")
        ev = self._stops.get(aid)
        if ev:
            ev.set()
        return True

    def stop_all(self):
        self.store.save_settings({"kill": True})
        self.approvals.deny_all("kill switch")
        for a in self.store.list():
            if a.get("status") in ("running", "queued"):
                self.stop(a["id"])

    def enqueue(self, aid: str, reason: str = "manual") -> dict:
        a = self.store.get(aid)
        if not a:
            raise ValueError("no such agent")
        if self.store.settings()["kill"]:
            raise RuntimeError("kill switch is on")
        if a.get("status") in ("running", "queued"):
            return a
        self.store.update(aid, status="queued", status_detail=f"queued ({reason})", last_reason=reason)
        self.q.put((aid, reason))
        return self.store.get(aid)

    # ---------- worker / scheduler ----------
    def _worker_loop(self):
        while True:
            try:
                aid, reason = self.q.get(timeout=2)
            except queue.Empty:
                continue
            a = self.store.get(aid)
            if not a or self.store.settings()["kill"]:
                if a:
                    self.store.update(aid, status="idle", status_detail="skipped (kill switch)")
                continue
            ev = threading.Event()
            with self._lock:
                self._stops[aid] = ev
            try:
                runner.run_once(self, a, reason=reason, stop_evt=ev)
            except Exception as e:
                self.store.update(aid, status="error", last_error=str(e)[:300], status_detail=str(e)[:200])
                self.store.log(aid, "error", error=str(e)[:300])
            finally:
                with self._lock:
                    self._stops.pop(aid, None)

    def _scheduler_loop(self):
        while True:
            time.sleep(15)
            if self.store.settings()["kill"]:
                continue
            now = time.time()
            for a in self.store.list():
                if a.get("status") in ("running", "queued", "stopping"):
                    continue
                nxt = float(a.get("next_run") or 0)
                if nxt and nxt <= now:
                    try:
                        self.enqueue(a["id"], reason=f"schedule:{a.get('schedule',{}).get('kind')}")
                    except Exception:
                        pass

    def on_trigger(self, name: str, detail: str = ""):
        if self.store.settings()["kill"]:
            return
        for a in self.store.list():
            sch = a.get("schedule") or {}
            if sch.get("kind") == "trigger" and sch.get("event") == name:
                try:
                    self.enqueue(a["id"], reason=f"trigger:{name}:{detail[:40]}")
                except Exception:
                    pass

    # ---------- notify / private cards ----------
    def notify_text(self, text: str):
        text = (text or "").strip()[:500]
        if not text:
            return
        try:
            from ..vtuber.private_api import get_lp
            lp = get_lp(self.ctx)
            m = lp.add("lumi", "text", text, via="agent")
            lp.push({"t": "notify", "title": "Lumi Agent", "body": text[:120]})
            lp.push({"t": "msg", "m": m})
        except Exception:
            pass
        # also a local macOS notification when possible
        try:
            import subprocess
            subprocess.run(["osascript", "-e",
                            f'display notification "{_as_esc(text[:120])}" with title "Lumi Agent"'],
                           capture_output=True, timeout=5)
        except Exception:
            pass

    def _card_to_private(self, card: dict):
        body = (f"⚠️ Approval needed — agent «{card['agent']}» wants to: {card['kind_label']}\n"
                f"{card['summary']}\n"
                f"Open Agents in LumiAI (or reply in Lumi Private) to Approve / Deny. Card {card['id']}.")
        try:
            from ..vtuber.private_api import get_lp
            lp = get_lp(self.ctx)
            m = lp.add("lumi", "text", body, kind="text", approval=card["id"], via="agent-approval")
            lp.push({"t": "approval", "card": card})
            lp.push({"t": "notify", "title": "Lumi needs approval", "body": card["summary"][:120]})
            lp.push({"t": "msg", "m": m})
        except Exception as e:
            self.store.log(card["agent_id"], "error", error=f"approval notify: {e}")

    def _card_done(self, card: dict):
        try:
            from ..vtuber.private_api import get_lp
            lp = get_lp(self.ctx)
            lp.push({"t": "approval_result", "card": card})
            lp.add("lumi", "text",
                   f"Approval {card['id']}: {card['status']} ({card.get('decided_by','')}). "
                   f"Agent «{card['agent']}» — {card['summary'][:120]}",
                   via="agent-approval")
        except Exception:
            pass


def _norm_sched(s) -> dict:
    s = s or {"kind": "manual"}
    if isinstance(s, str):
        s = {"kind": s}
    kind = s.get("kind") or "manual"
    if kind == "once":
        return {"kind": "once"}
    if kind == "interval":
        return {"kind": "interval", "every_sec": max(60, int(s.get("every_sec") or 3600))}
    if kind == "daily":
        return {"kind": "daily", "at": str(s.get("at") or "09:00")}
    if kind == "trigger":
        ev = s.get("event") or "private_message"
        return {"kind": "trigger", "event": ev}
    return {"kind": "manual"}


def _as_esc(s: str) -> str:
    return s.replace("\\", "\\\\").replace('"', '\\"')


_MGR = {}


def get_manager(ctx) -> Manager:
    m = _MGR.get(id(ctx))
    if m is None:
        m = _MGR[id(ctx)] = Manager(ctx)
        try:
            m.start()
        except Exception:
            pass
    return m
