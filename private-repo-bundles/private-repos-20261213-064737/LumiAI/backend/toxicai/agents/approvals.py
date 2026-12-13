"""Approval cards. A risky agent action blocks its run until grim taps Approve / Deny on a card in Lumi Private
(phone or the Mac's Lumi Private page) or on the Mac app's Agents page. Unanswered cards expire as denied."""
from __future__ import annotations

import json
import threading
import time
import uuid

KINDS = {"shell_outside": "Run a shell command outside its sandbox", "delete": "Delete files",
         "overwrite": "Overwrite a file", "purchase": "Buy / pay for something", "send": "Send a message",
         "email": "Send an email", "sms": "Send an SMS", "call": "Make a phone call", "post": "Post publicly",
         "login": "Log in to a site", "credentials": "Touch passwords / keys / tokens", "form": "Submit a web form",
         "pc_control": "Control your mouse & keyboard", "start_agent": "Start an agent", "other": "Risky action"}


class Approvals:
    def __init__(self, store, notify_fn=None):
        self.store = store
        self.notify_fn = notify_fn        # fn(card) -> posts the card to Lumi Private
        self.done_fn = None               # fn(card) -> tells Lumi Private the card was decided
        self._lock = threading.Lock()
        self._ev: dict[str, threading.Event] = {}
        self.cards: dict[str, dict] = {}
        self._load()

    def _file(self):
        return self.store.root / "approvals.jsonl"

    def _load(self):
        try:
            for l in self._file().read_text("utf-8").splitlines()[-400:]:
                c = json.loads(l)
                self.cards[c["id"]] = c
        except (OSError, ValueError):
            pass
        for c in self.cards.values():          # a restart can't resume a blocked run: old pending cards expire
            if c["status"] == "pending":
                c.update(status="expired", decided_at=time.time(), decided_by="restart")

    def _save(self, c):
        with open(self._file(), "a", encoding="utf-8") as f:
            f.write(json.dumps(c, ensure_ascii=False, default=str) + "\n")

    def request(self, agent: dict, run_id: str, kind: str, summary: str, detail: str = "", wait: bool = True,
                timeout: float | None = None, stop_evt: threading.Event | None = None, on_wait=None) -> dict:
        c = {"id": uuid.uuid4().hex[:12], "agent_id": agent["id"], "agent": agent.get("name", agent["id"]),
             "run": run_id, "kind": kind, "kind_label": KINDS.get(kind, kind), "summary": summary[:300],
             "detail": detail[:1500], "created": time.time(), "status": "pending"}
        ev = threading.Event()
        with self._lock:
            self.cards[c["id"]] = c
            self._ev[c["id"]] = ev
        self._save(c)
        self.store.log(agent["id"], "approval", run=run_id, card=c["id"], kind=kind, summary=c["summary"])
        try:
            if self.notify_fn:
                self.notify_fn(c)
        except Exception as e:
            self.store.log(agent["id"], "error", run=run_id, error=f"couldn't post approval card to Lumi Private: {e}")
        if not wait:
            return c
        if on_wait:
            on_wait(c)
        timeout = timeout if timeout is not None else 60 * self.store.settings()["approval_timeout_min"]
        end = time.time() + timeout
        while not ev.wait(1.0):
            if stop_evt is not None and stop_evt.is_set():
                self.decide(c["id"], False, "stopped")
                break
            if time.time() > end:
                self.decide(c["id"], False, "timeout", status="expired")
                break
        return self.cards[c["id"]]

    def decide(self, cid: str, ok: bool, by: str = "grim", status: str | None = None) -> dict:
        with self._lock:
            c = self.cards.get(cid)
            if not c:
                raise ValueError("no such approval card")
            if c["status"] != "pending":
                return c
            c.update(status=status or ("approved" if ok else "denied"), decided_at=time.time(), decided_by=by)
            ev = self._ev.pop(cid, None)
        self._save(c)
        self.store.log(c["agent_id"], "approval_result", run=c["run"], card=cid, status=c["status"], by=by)
        if ev:
            ev.set()
        try:
            if self.done_fn:
                self.done_fn(c)
        except Exception:
            pass
        return c

    def pending(self) -> list[dict]:
        return [c for c in self.cards.values() if c["status"] == "pending"]

    def recent(self, n: int = 30) -> list[dict]:
        return sorted(self.cards.values(), key=lambda c: -c["created"])[:n]

    def deny_all(self, by: str = "kill switch"):
        for c in list(self.pending()):
            self.decide(c["id"], False, by)
