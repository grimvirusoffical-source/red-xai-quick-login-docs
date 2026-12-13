"""Per-agent social profiles (the Socials tab).

Only non-secret profile data is written to ``<agents root>/<agent id>/socials.json``. Logins live in the macOS
Keychain (service LumiAI, ``agent-social:<agent>:<site>``) through the existing SecretStore helper and are never
returned by the API, logged or written to JSON. Sign-up uses the stored sign-up identity (``site-login:default``)
with a per-account plus-address, so no agent ever uses grim's own accounts.
"""
from __future__ import annotations

import json
import re
import threading
import time
from pathlib import Path

from .sites import AI_BIO_TAG, ORDER, SITES, site

HANDLE = re.compile(r"^[A-Za-z0-9_.]{2,30}$")
SITE_STATES = ("off", "not_signed_up", "signup_opened", "needs_human", "active")


def ensure_bio(bio: str) -> str:
    bio = re.sub(r"\s+", " ", str(bio or "")).strip()
    if AI_BIO_TAG.lower() not in bio.lower():
        bio = (bio + " · " if bio else "") + AI_BIO_TAG
    if len(bio) > 160:
        keep = 160 - len(AI_BIO_TAG) - 3
        bio = bio.replace(AI_BIO_TAG, "").strip(" ·")[:keep].rstrip() + " · " + AI_BIO_TAG
    return bio


def default_profile(agent: dict) -> dict:
    name = (agent.get("name") or "Lumi agent")[:50]
    handle = re.sub(r"[^a-z0-9_]", "", name.lower().replace(" ", "_"))[:20] or "lumi_agent"
    return {"display_name": name, "handle": handle, "bio": ensure_bio(""), "avatar": "",
            "auto_approve_posts": False,
            "sites": {p: {"enabled": False, "status": "off", "needs": "", "posted_once": False,
                          "ai_label": "pending"} for p in ORDER}}


class Profiles:
    def __init__(self, store, secrets=None, opener=None):
        self.store = store
        self._secrets = secrets
        self.opener = opener            # fn(url) -> dict; default toxicai.private_browser.open_login
        self._lock = threading.RLock()

    @property
    def secrets(self):
        if self._secrets is None:
            from ..cloudsync.secrets import SecretStore
            self._secrets = SecretStore()
        return self._secrets

    def _file(self, aid: str) -> Path:
        return self.store.dir(aid) / "socials.json"

    def get(self, aid: str) -> dict:
        a = self.store.get(aid)
        if not a:
            raise ValueError("no such agent")
        base = default_profile(a)
        try:
            saved = json.loads(self._file(aid).read_text("utf-8"))
        except (OSError, ValueError):
            saved = {}
        out = {**base, **{k: v for k, v in saved.items() if k in base and k != "sites"}}
        out["sites"] = {p: {**base["sites"][p], **(saved.get("sites") or {}).get(p, {})} for p in ORDER}
        out["auto_approve_posts"] = bool(out.get("auto_approve_posts"))
        return out

    def public(self, aid: str) -> dict:
        p = self.get(aid)
        for k, s in p["sites"].items():
            s["name"] = SITES[k]["name"]
            s["has_login"] = self.has_login(aid, k)
            s["ai_label_info"] = SITES[k]["ai_label"]
            s["profile_url"] = SITES[k]["profile"].format(handle=p["handle"]) if SITES[k]["profile"] else ""
        return {"agent_id": aid, **p}

    def _put(self, aid: str, prof: dict) -> dict:
        with self._lock:
            f = self._file(aid)
            tmp = f.with_suffix(".tmp")
            tmp.write_text(json.dumps(prof, indent=1), "utf-8")
            tmp.replace(f)
        return prof

    def update(self, aid: str, patch: dict) -> dict:
        with self._lock:
            prof = self.get(aid)
            patch = patch or {}
            if "display_name" in patch:
                prof["display_name"] = str(patch["display_name"] or "").strip()[:50]
            if "handle" in patch:
                h = str(patch["handle"] or "").strip().lstrip("@")
                if h and not HANDLE.match(h):
                    raise ValueError("handle: 2-30 letters, numbers, _ or .")
                prof["handle"] = h
            if "bio" in patch:
                prof["bio"] = ensure_bio(patch["bio"])
            if "avatar" in patch:
                av = str(patch["avatar"] or "")
                if av and (("/" in av) or ("\\" in av) or av.startswith(".") or
                           not re.search(r"\.(png|jpe?g|webp)$", av, re.I)):
                    raise ValueError("avatar must be an image file name in the agent's workspace")
                prof["avatar"] = av
            if "auto_approve_posts" in patch:
                prof["auto_approve_posts"] = bool(patch["auto_approve_posts"])
            for p, on in (patch.get("sites") or {}).items():
                site(p)
                s = prof["sites"][p]
                s["enabled"] = bool(on.get("enabled") if isinstance(on, dict) else on)
                if s["enabled"] and s["status"] == "off":
                    s["status"] = "not_signed_up"
                if not s["enabled"] and s["status"] == "not_signed_up":
                    s["status"] = "off"
            self._put(aid, prof)
            self.store.log(aid, "social", action="profile_update", fields=sorted(k for k in patch if k != "sites"),
                           sites={k: bool(v.get("enabled") if isinstance(v, dict) else v)
                                  for k, v in (patch.get("sites") or {}).items()})
            return prof

    def set_site(self, aid: str, p: str, **kw) -> dict:
        with self._lock:
            prof = self.get(aid)
            prof["sites"][p].update(kw)
            self._put(aid, prof)
            return prof["sites"][p]

    # ---------- Keychain ----------
    @staticmethod
    def cred_id(aid: str, p: str) -> str:
        return f"agent-social:{aid}:{p}"

    def has_login(self, aid: str, p: str) -> bool:
        try:
            return bool(self.secrets.get(self.cred_id(aid, p), "username"))
        except Exception:
            return False

    def signup_identity(self, aid: str, p: str) -> dict:
        """The stored sign-up identity, plus-addressed per agent and site. Saved to the Keychain once."""
        cid = self.cred_id(aid, p)
        u, pw = self.secrets.get(cid, "username"), self.secrets.get(cid, "password")
        if u and pw:
            return {"username": u, "password": pw}
        from ..vtuber.site_review import DEFAULT_CRED, DEFAULT_EMAIL
        base = self.secrets.get(DEFAULT_CRED, "username") or DEFAULT_EMAIL
        pw = self.secrets.get(DEFAULT_CRED, "password")
        if not pw:
            raise ValueError("no stored sign-up password in the Keychain (site-login:default); add it in Settings")
        local, _, domain = base.partition("@")
        tag = re.sub(r"[^a-z0-9]", "", f"{aid}{p}".lower())[:24]
        u = f"{local.split('+')[0]}+{tag}@{domain}"
        self.secrets.set(cid, "username", u)
        self.secrets.set(cid, "password", pw)
        return {"username": u, "password": pw}

    def forget_login(self, aid: str, p: str) -> None:
        for f in ("username", "password"):
            self.secrets.delete(self.cred_id(aid, p), f)

    # ---------- sign-up ----------
    def open_signup(self, aid: str, p: str) -> dict:
        """Open the site's own sign-up page in a private window (incognito / InPrivate / ephemeral Electron)."""
        spec = site(p)
        prof = self.get(aid)
        if not prof["sites"][p]["enabled"]:
            raise ValueError(f"turn on {spec['name']} for this agent first")
        from .. import private_browser
        opener = self.opener or private_browser.open_login
        res = opener(spec["signup"])
        self.set_site(aid, p, status="signup_opened", needs="")
        self.store.log(aid, "social", action="signup_opened", platform=p, mode=res.get("mode"),
                       via=res.get("via") or res.get("browser") or "")
        return {"platform": p, "url": spec["signup"], **{k: v for k, v in res.items() if k != "argv"}}

    def mark_active(self, aid: str, p: str) -> dict:
        lab = SITES[p]["ai_label"]
        s = self.set_site(aid, p, status="active", needs="",
                          ai_label="none" if not lab else ("per_post" if lab["scope"] == "post" else "pending"))
        self.store.log(aid, "social", action="signed_up", platform=p)
        return s
