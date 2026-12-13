"""The Approvals queue for agents' social accounts, and the code that decides what needs grim.

Rules (enforced here, not in the UI):
  * browse / follow / like run right away and are logged.
  * post and reply wait for grim, unless the agent's "auto-approve posts" toggle is on AND the account has
    already made its first public post. The first post on any account always waits.
  * dm, go_live and outreach invites always wait. auto-approve never covers them.
  * a phone / 2FA / captcha step pauses the account and adds a "needs you" item.
Everything lands in the agent's activity log (log.jsonl) and the global actions.jsonl.
"""
from __future__ import annotations

import json
import threading
import time
import uuid

from .driver import NeedsHuman, RateLimited
from .sites import site

INSTANT = ("browse", "follow", "like")
POSTS = ("post", "reply")
ALWAYS_ASK = ("dm", "go_live", "outreach_dm")
KINDS = INSTANT + POSTS + ALWAYS_ASK + ("human_step",)
LABELS = {"post": "Post", "reply": "Reply", "dm": "Direct message", "go_live": "Go live",
          "outreach_dm": "Outreach invite", "human_step": "Needs you"}


class SocialQueue:
    def __init__(self, store, profiles, driver_factory=None, outreach=None):
        self.store, self.profiles = store, profiles
        self.driver_factory = driver_factory     # fn(agent_id) -> driver
        self.outreach = outreach                 # set by the service so outreach_dm goes through its rules
        self._drivers: dict[str, object] = {}
        self._lock = threading.RLock()
        self.items: dict[str, dict] = {}
        self._load()

    # ---------- persistence ----------
    def _file(self):
        return self.store.root / "social_queue.json"

    def _load(self):
        try:
            for it in json.loads(self._file().read_text("utf-8")):
                self.items[it["id"]] = it
        except (OSError, ValueError):
            pass

    def _save(self):
        with self._lock:
            keep = sorted(self.items.values(), key=lambda i: -i["created"])[:500]
            tmp = self._file().with_suffix(".tmp")
            tmp.write_text(json.dumps(keep, indent=1, ensure_ascii=False), "utf-8")
            tmp.replace(self._file())

    def driver(self, aid: str):
        with self._lock:
            if aid not in self._drivers:
                if self.driver_factory is None:
                    from .driver import PlaywrightDriver
                    self._drivers[aid] = PlaywrightDriver(aid)
                else:
                    self._drivers[aid] = self.driver_factory(aid)
            return self._drivers[aid]

    def log(self, aid, action, platform="", **kw):
        return self.store.log(aid, "social", action=action, platform=platform, **kw)

    # ---------- gating ----------
    def needs_approval(self, aid: str, platform: str, kind: str) -> tuple[bool, str]:
        if kind in INSTANT:
            return False, "instant"
        if kind in ALWAYS_ASK or kind == "human_step":
            return True, "always asks grim"
        if kind in POSTS:
            prof = self.profiles.get(aid)
            if not prof["sites"][platform].get("posted_once"):
                return True, "first post on this account"
            if prof.get("auto_approve_posts"):
                return False, "auto-approve posts is on"
            return True, "auto-approve posts is off"
        raise ValueError(f"unknown social action {kind!r}")

    def submit(self, aid: str, platform: str, kind: str, text: str = "", target: str = "", meta: dict | None = None,
               by: str = "agent") -> dict:
        if kind not in KINDS:
            raise ValueError(f"unknown social action {kind!r}")
        site(platform)
        prof = self.profiles.get(aid)
        s = prof["sites"][platform]
        if kind != "human_step":
            if not s["enabled"]:
                raise ValueError(f"{platform} is off for this agent")
            if s["status"] != "active":
                raise ValueError(f"{platform} account isn't active yet ({s['status']})")
        ask, why = self.needs_approval(aid, platform, kind)
        a = self.store.get(aid) or {"id": aid, "name": aid}
        it = {"id": uuid.uuid4().hex[:12], "agent_id": aid, "agent": a.get("name", aid), "platform": platform,
              "kind": kind, "kind_label": LABELS.get(kind, kind), "text": str(text or "")[:2200],
              "target": str(target or "")[:500], "meta": dict(meta or {}), "created": time.time(),
              "status": "pending" if ask else "approved", "reason": why, "by": by}
        if not ask:
            it["decided_by"] = "rule"
        with self._lock:
            self.items[it["id"]] = it
        self.log(aid, "queued" if ask else "auto", platform, item=it["id"], kind=kind, reason=why,
                 text=it["text"][:200], target=it["target"])
        self._save()
        if not ask:
            self._execute(it)
        return dict(it)

    def pending(self) -> list[dict]:
        return sorted((dict(i) for i in self.items.values() if i["status"] in ("pending", "needs_human")),
                      key=lambda i: i["created"])

    def recent(self, n=60) -> list[dict]:
        return [dict(i) for i in sorted(self.items.values(), key=lambda i: -i["created"])[:n]]

    def edit(self, iid: str, text: str) -> dict:
        with self._lock:
            it = self._get(iid)
            if it["status"] != "pending":
                raise ValueError("only pending items can be edited")
            text = str(text or "")[:2200]
            if it["kind"] == "outreach_dm" and self.outreach is not None:
                text = self.outreach.refinalize(it, text)      # an edit can't drop the AI disclosure / opt-out
            it["text"] = text
            it["edited"] = time.time()
        self._save()
        return dict(it)

    def _get(self, iid):
        it = self.items.get(iid)
        if not it:
            raise KeyError("no such approval")
        return it

    def decide(self, iid: str, approve: bool, by: str = "grim") -> dict:
        with self._lock:
            it = self._get(iid)
            if it["status"] not in ("pending", "needs_human"):
                return dict(it)
            it.update(status="approved" if approve else "denied", decided_by=by, decided_at=time.time())
        self.log(it["agent_id"], "approved" if approve else "denied", it["platform"], item=iid, kind=it["kind"], by=by)
        self._save()
        if approve:
            if it["kind"] == "outreach_dm":
                if self.outreach is None:
                    raise RuntimeError("outreach is not available")
                self.outreach.on_draft_approved(it)
            elif it["kind"] == "human_step":
                it["status"] = "done"
                self._save()
            else:
                self._execute(it)
        elif it["kind"] == "outreach_dm" and self.outreach is not None:
            self.outreach.on_draft_denied(it)
        return dict(it)

    # ---------- execution ----------
    def _execute(self, it: dict) -> dict:
        aid, p, kind = it["agent_id"], it["platform"], it["kind"]
        drv = self.driver(aid)
        try:
            if kind == "post":
                r = drv.post(p, it["text"], ai_label=True)
            elif kind == "reply":
                r = drv.reply(p, it["target"], it["text"], ai_label=True)
            elif kind == "dm" or kind == "outreach_dm":
                r = drv.dm(p, it["target"], it["text"])
            elif kind == "go_live":
                r = drv.go_live(p)
            elif kind == "browse":
                r = drv.browse(p, it["target"])
            elif kind == "follow":
                r = drv.follow(p, it["target"])
            elif kind == "like":
                r = drv.like(p, it["target"])
            else:
                raise ValueError(kind)
        except NeedsHuman as e:
            it.update(status="needs_human", needs=e.step)
            self.profiles.set_site(aid, p, status="needs_human", needs=e.step)
            self.log(aid, "needs_human", p, item=it["id"], step=e.step)
            self._save()
            return dict(it)
        except RateLimited as e:
            it.update(status="rate_limited", error=str(e)[:200], retry_after=time.time() + 3600)
            self.log(aid, "rate_limited", p, item=it["id"])
            self._save()
            return dict(it)
        except Exception as e:
            it.update(status="failed", error=f"{type(e).__name__}: {e}"[:300])
            self.log(aid, "failed", p, item=it["id"], kind=kind, error=it["error"])
            self._save()
            return dict(it)
        r = r or {}
        ok = bool(r.get("ok", True))
        if r.get("needs_human"):
            it.update(status="needs_human", needs=r["needs_human"], detail=r.get("detail", ""))
        else:
            it.update(status="sent" if ok else "failed", done_at=time.time(), result=str(r.get("detail") or "")[:300])
        if r.get("text"):
            it["observed"] = str(r["text"])[:3000]
        if ok and kind in POSTS:
            self.profiles.set_site(aid, p, posted_once=True)
        self.log(aid, "done" if ok else "failed", p, item=it["id"], kind=kind, status=it["status"],
                 text=it["text"][:200], target=it["target"])
        self._save()
        return dict(it)

    # ---------- agent-driven sign-up ----------
    def agent_signup(self, aid: str, p: str) -> dict:
        """The agent fills the site's own sign-up form in an ephemeral session. Human steps pause and ask grim."""
        prof = self.profiles.get(aid)
        if not prof["sites"][p]["enabled"]:
            raise ValueError(f"turn on {site(p)['name']} for this agent first")
        drv = self.driver(aid)
        if not getattr(drv, "ephemeral", False):
            raise RuntimeError("sign-up needs a private, ephemeral session")
        creds = self.profiles.signup_identity(aid, p)
        try:
            drv.signup(p, prof, creds)
        except NeedsHuman as e:
            self.profiles.set_site(aid, p, status="needs_human", needs=e.step)
            self.log(aid, "needs_human", p, step=e.step, during="signup")
            return self.submit(aid, p, "human_step", text=f"{site(p)['name']} sign-up needs your {e.step} step",
                               meta={"step": e.step, "during": "signup"}, by="driver")
        finally:
            creds = None  # noqa: F841 - used once, never stored outside the Keychain
        self.profiles.mark_active(aid, p)
        lab = drv.set_ai_label(p) or {}
        if lab.get("needs_human"):
            self.profiles.set_site(aid, p, ai_label="pending")
            return self.submit(aid, p, "human_step", text=f"Turn on the AI label: {lab.get('detail', '')}",
                               meta={"step": "ai_label"}, by="driver")
        if site(p).get("ai_label") and site(p)["ai_label"]["scope"] == "account":
            self.profiles.set_site(aid, p, ai_label="on")
        return {"platform": p, "status": "active"}
