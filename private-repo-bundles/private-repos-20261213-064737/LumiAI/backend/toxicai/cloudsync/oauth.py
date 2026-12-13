"""OAuth 2.0 desktop flow (authorization code + PKCE, loopback redirect to the local LumiAI backend).
grim supplies his own OAuth client ID (and for Google desktop clients the non-confidential client secret)."""
from __future__ import annotations

import base64
import hashlib
import secrets
import threading
import time
import urllib.parse

from .providers import OAUTH, provider

PENDING_TTL = 900


def pkce_pair() -> tuple[str, str]:
    verifier = base64.urlsafe_b64encode(secrets.token_bytes(48)).rstrip(b"=").decode()
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    return verifier, challenge


class OAuthFlows:
    def __init__(self):
        self._pending: dict[str, dict] = {}
        self._lock = threading.Lock()

    def start(self, provider_id: str, client_id: str, redirect_uri: str, client_secret: str = "",
              scope_key: str | None = None, payload: dict | None = None) -> dict:
        p = provider(provider_id)
        if not p.oauth:
            raise ValueError(f"{p.label} has no OAuth desktop flow; use the key form or a manual token")
        if not client_id:
            raise ValueError(f"paste your {OAUTH[p.oauth]['label']} OAuth client ID first. "
                             + OAUTH[p.oauth]["client_help"])
        o = OAUTH[p.oauth]
        verifier, challenge = pkce_pair()
        state = secrets.token_urlsafe(24)
        q = {"response_type": "code", "client_id": client_id, "redirect_uri": redirect_uri, "state": state,
             "code_challenge": challenge, "code_challenge_method": "S256", **o["extra"]}
        scope = o["scopes"].get(scope_key or provider_id) or o["scopes"].get(p.oauth, "")
        if scope:
            q["scope"] = scope
        with self._lock:
            now = time.time()
            self._pending = {k: v for k, v in self._pending.items() if now - v["t"] < PENDING_TTL}
            self._pending[state] = {"t": now, "provider": provider_id, "oauth": p.oauth, "client_id": client_id,
                                    "client_secret": client_secret, "verifier": verifier, "redirect_uri": redirect_uri,
                                    "payload": payload or {}, "status": "pending", "error": "", "result": None}
        return {"auth_url": o["auth_url"] + "?" + urllib.parse.urlencode(q), "state": state}

    def status(self, state: str) -> dict:
        with self._lock:
            st = self._pending.get(state)
        if not st:
            return {"status": "unknown"}
        return {"status": st["status"], "error": st["error"], "result": st["result"]}

    def take(self, state: str) -> dict | None:
        with self._lock:
            return self._pending.get(state)

    def finish(self, state: str, code: str, session) -> tuple[dict, dict]:
        """Exchange the code -> (pending-info, tokens{access_token, refresh_token, expires_at, ...})."""
        st = self.take(state)
        if not st:
            raise ValueError("unknown or expired OAuth state; start Connect again")
        o = OAUTH[st["oauth"]]
        data = {"grant_type": "authorization_code", "code": code, "redirect_uri": st["redirect_uri"],
                "client_id": st["client_id"], "code_verifier": st["verifier"]}
        if st["client_secret"]:
            data["client_secret"] = st["client_secret"]
        r = session.post(o["token_url"], data=data, timeout=30)
        if r.status_code != 200:
            raise RuntimeError(f"token exchange failed ({r.status_code}): {r.text[:300]}")
        tok = r.json()
        tok["expires_at"] = time.time() + float(tok.get("expires_in") or 3600) - 60
        tok["client_id"] = st["client_id"]
        if st["client_secret"]:
            tok["client_secret"] = st["client_secret"]
        return st, tok

    def mark(self, state: str, status: str, error: str = "", result=None) -> None:
        with self._lock:
            if state in self._pending:
                self._pending[state].update(status=status, error=error, result=result)


def refresh(oauth_kind: str, tok: dict, session) -> dict:
    if not tok.get("refresh_token"):
        raise RuntimeError("OAuth access expired and no refresh token was issued; Connect again")
    data = {"grant_type": "refresh_token", "refresh_token": tok["refresh_token"], "client_id": tok.get("client_id", "")}
    if tok.get("client_secret"):
        data["client_secret"] = tok["client_secret"]
    r = session.post(OAUTH[oauth_kind]["token_url"], data=data, timeout=30)
    if r.status_code != 200:
        raise RuntimeError(f"OAuth refresh failed ({r.status_code}): {r.text[:300]}")
    new = r.json()
    out = {**tok, **new}
    out["expires_at"] = time.time() + float(new.get("expires_in") or 3600) - 60
    return out
