"""Connections hub: Twitch, X, Instagram, Threads, TikTok, Kik (+ YouTube lives in youtube.py).

Two ways to connect each platform:
  * API (official OAuth 2.0 / Graph APIs). Client id/secret and tokens live in the OS keychain (keyring) under
    "social.<platform>", never in JSON. Loopback redirect http://127.0.0.1:17863/callback (register it in each
    developer app); Meta (Instagram/Threads) needs an https redirect, so for those you can also paste a long-lived
    token generated in the Meta dashboard. See docs/SOCIAL_SETUP.md.
  * Manual login: the platform's real login page opens in a visible window of LumiAI's private browser with its own
    persistent profile per platform (cookies encrypted by Chromium with the OS keychain). You type your password
    there yourself; LumiAI never sees or stores it. The session is used for things with no API (Kik, posting
    fallbacks), always under the same guard as the site reviewer: no purchases, no deletes, no logouts.
"""
from __future__ import annotations

import base64
import json
import hashlib
import http.server
import os
import secrets as _secrets
import threading
import time
import urllib.parse
from pathlib import Path

import requests

from ..cloudsync.secrets import SecretStore

REDIRECT_PORT = 17863
REDIRECT = f"http://127.0.0.1:{REDIRECT_PORT}/callback"
REDIRECT_LOCALHOST = f"http://localhost:{REDIRECT_PORT}/callback"  # Twitch rejects 127.0.0.1


def redirect_for(p: str) -> str:
    return PLATFORMS.get(p, {}).get("redirect", REDIRECT)

PLATFORMS: dict[str, dict] = {
    "youtube": {"name": "YouTube", "api": "youtube", "login": "https://accounts.google.com/ServiceLogin?service=youtube"
                "&continue=https://studio.youtube.com", "home": "https://studio.youtube.com", "cookie": "SAPISID",
                "compose": "https://studio.youtube.com"},
    "twitch": {"name": "Twitch", "api": "oauth", "pkce": False, "redirect": REDIRECT_LOCALHOST,
               "auth": "https://id.twitch.tv/oauth2/authorize", "token": "https://id.twitch.tv/oauth2/token",
               "scopes": ["user:read:email", "chat:read", "chat:edit", "user:read:chat", "user:write:chat",
                          "channel:manage:broadcast", "channel:read:stream_key", "clips:edit",
                          "moderator:manage:banned_users", "moderator:manage:chat_messages"],
               "login": "https://www.twitch.tv/login", "home": "https://dashboard.twitch.tv", "cookie": "auth-token",
               "features": ["chat read", "chat send", "stream title/category", "clips", "RTMP stream key"],
               "compose": "https://dashboard.twitch.tv"},
    "x": {"name": "X / Twitter", "api": "oauth", "pkce": True,
          "auth": "https://x.com/i/oauth2/authorize", "token": "https://api.x.com/2/oauth2/token", "basic": True,
          "scopes": ["tweet.read", "tweet.write", "users.read", "media.write", "offline.access"],
          "login": "https://x.com/i/flow/login", "home": "https://x.com/home", "cookie": "auth_token",
          "features": ["post text + video (Shorts)", "posting fallback via signed-in browser"],
          "compose": "https://x.com/intent/post?text={text}"},
    "instagram": {"name": "Instagram", "api": "oauth", "pkce": False, "paste_token": True,
                  "auth": "https://www.instagram.com/oauth/authorize",
                  "token": "https://api.instagram.com/oauth/access_token",
                  "scopes": ["instagram_business_basic", "instagram_business_content_publish",
                             "instagram_business_manage_comments"],
                  "login": "https://www.instagram.com/accounts/login/", "home": "https://www.instagram.com/",
                  "cookie": "sessionid", "features": ["post Reels (needs a public video URL)", "read comments"],
                  "compose": "https://www.instagram.com/"},
    "threads": {"name": "Threads", "api": "oauth", "pkce": False, "paste_token": True,
                "auth": "https://threads.net/oauth/authorize", "token": "https://graph.threads.net/oauth/access_token",
                "scopes": ["threads_basic", "threads_content_publish", "threads_read_replies"],
                "login": "https://www.threads.net/login", "home": "https://www.threads.net/", "cookie": "sessionid",
                "features": ["post text / video (video needs a public URL)", "read replies"],
                "compose": "https://www.threads.net/intent/post?text={text}"},
    "tiktok": {"name": "TikTok", "api": "oauth", "pkce": True, "client_key": True,
               "auth": "https://www.tiktok.com/v2/auth/authorize/", "token": "https://open.tiktokapis.com/v2/oauth/token/",
               "scopes": ["user.info.basic", "video.upload", "video.publish"], "scope_sep": ",",
               "login": "https://www.tiktok.com/login", "home": "https://www.tiktok.com/", "cookie": "sessionid",
               "features": ["post video (private-only until TikTok audits the app)", "upload to inbox as draft"],
               "compose": "https://www.tiktok.com/tiktokstudio/upload"},
    "kik": {"name": "Kik", "api": None, "login": "https://www.kik.com/", "home": "https://www.kik.com/",
            "cookie": None, "features": ["browser session only (Kik has no public API or web chat)"],
            "compose": "https://www.kik.com/"},
}


def pkce_pair() -> tuple[str, str]:
    v = base64.urlsafe_b64encode(os.urandom(48)).rstrip(b"=").decode()
    return v, base64.urlsafe_b64encode(hashlib.sha256(v.encode()).digest()).rstrip(b"=").decode()


class SocialError(RuntimeError):
    pass


def _err(r) -> str:
    try:
        d = r.json()
    except Exception:
        return f"HTTP {r.status_code}: {r.text[:200]}"
    e = d.get("error")
    if isinstance(e, dict):
        return f"{e.get('code') or e.get('type') or r.status_code}: {e.get('message') or e}"
    return f"{e or r.status_code}: {d.get('error_description') or d.get('message') or d.get('detail') or d}"[:300]


class Social:
    def __init__(self, root: Path, secrets: SecretStore | None = None, http=None, browser_factory=None,
                 public_url=None):
        self.root = Path(root)
        self.secrets = secrets or SecretStore()
        self.http = http or requests
        self._pending: dict[str, dict] = {}
        self._server = None
        self._browser_factory = browser_factory     # tests: (platform, profile_dir, headless) -> context
        self._sessions: dict[str, object] = {}
        self.public_url = public_url                 # Path -> public https URL (Meta needs one); e.g. signed GCS URL
        self.last_error: dict[str, str] = {}
        self.candidates: dict[str, dict] = {}        # Find my socials: signed-in accounts awaiting "is this Lumi?"
        from concurrent.futures import ThreadPoolExecutor
        self._ex = ThreadPoolExecutor(1, thread_name_prefix="lumi-social-browser")   # Playwright sync = 1 thread

    def in_browser_thread(self, fn, *a, **k):
        return self._ex.submit(fn, *a, **k)

    @staticmethod
    def conn(p: str) -> str:
        return f"social.{p}"

    def _p(self, p: str) -> dict:
        if p not in PLATFORMS:
            raise ValueError(f"unknown platform {p!r}")
        return PLATFORMS[p]

    # ---------- status ----------
    def status(self) -> dict:
        out = {}
        for p, spec in PLATFORMS.items():
            if p == "youtube":
                continue
            c = self.conn(p)
            try:
                tok = self.secrets.get_json(c, "token") or {}
                cid = self.secrets.get(c, "client_id")
                key = bool(self.secrets.get(c, "stream_key")) if p == "twitch" else None
            except Exception as e:
                tok, cid, key = {}, None, None
                self.last_error[p] = str(e)
            out[p] = {"name": spec["name"], "api": spec.get("api"), "configured": bool(cid),
                      "connected": bool(tok.get("access_token")), "account": tok.get("account"),
                      "paste_token": bool(spec.get("paste_token")), "features": spec.get("features", []),
                      "manual_session": self.session_info(p), "login_saved": self.has_login(p), "redirect_uri": redirect_for(p) if spec.get("api") else None,
                      "stream_key_saved": key, "last_error": self.last_error.get(p),
                      "accounts": self.accounts(p) if p in self.MULTI else None}
        return {"platforms": out, "redirect_uri": REDIRECT}

    # ---------- developer app ----------
    def set_client(self, p: str, client_id: str, client_secret: str = "") -> dict:
        spec = self._p(p)
        if spec.get("api") != "oauth":
            raise ValueError(f"{spec['name']} has no public OAuth API; use Manual login")
        if not (client_id or "").strip():
            raise ValueError("client id required")
        self.secrets.set(self.conn(p), "client_id", client_id.strip())
        if client_secret:
            self.secrets.set(self.conn(p), "client_secret", client_secret.strip())
        return self.status()["platforms"][p]

    def set_token(self, p: str, access_token: str, account: str = "") -> dict:
        """Meta: paste a long-lived token from the app dashboard (Instagram/Threads API > Generate token)."""
        if not self._p(p).get("paste_token"):
            raise ValueError("token paste is only for Instagram and Threads")
        if len((access_token or "").strip()) < 20:
            raise ValueError("that doesn't look like an access token")
        tok = {"access_token": access_token.strip(), "expires_at": time.time() + 59 * 86400, "pasted": True}
        self.secrets.set_json(self.conn(p), "token", tok)
        try:
            tok["account"] = self.whoami(p)
        except Exception as e:
            tok["account"] = account or None
            self.last_error[p] = f"token saved, but the profile lookup failed: {e}"
        self.secrets.set_json(self.conn(p), "token", tok)
        return self.status()["platforms"][p]

    def set_stream_key(self, key: str) -> dict:
        if not (key or "").strip().startswith("live_"):
            raise ValueError("a Twitch stream key starts with live_ (Creator Dashboard > Settings > Stream)")
        self.secrets.set(self.conn("twitch"), "stream_key", key.strip())
        return {"ok": True, "rtmp": "rtmp://live.twitch.tv/app/"}

    def rtmp_target(self) -> str:
        key = self.secrets.get(self.conn("twitch"), "stream_key")
        if not key:
            raise SocialError("save your Twitch stream key first")
        return "rtmp://live.twitch.tv/app/" + key

    def _client(self, p):
        cid = self.secrets.get(self.conn(p), "client_id")
        if not cid:
            raise SocialError(f"{PLATFORMS[p]['name']}: add your developer app's client id first "
                              "(docs/SOCIAL_SETUP.md)")
        return cid, self.secrets.get(self.conn(p), "client_secret")

    # ---------- OAuth ----------
    # ---------- multi-account ("Stream as"): the active account lives in social.<p>; each saved account has a
    # copy in social.<p>@<name> (token + Twitch stream key, all in the Keychain). Switching swaps them.
    MULTI = ("twitch", "x")

    def _acc_file(self) -> Path:
        return self.root / "social_accounts.json"

    def _accs(self) -> dict:
        try:
            return json.loads(self._acc_file().read_text("utf-8"))
        except (OSError, ValueError):
            return {}

    def _acc_save(self, d: dict):
        self._acc_file().write_text(json.dumps(d, indent=2), "utf-8")

    @staticmethod
    def _acc_name(tok: dict) -> str:
        a = tok.get("account") or {}
        return str(a.get("name") or a.get("username") or a.get("login") or a.get("id") or "").lower()

    def stash_active(self, p: str) -> str | None:
        """Save the active account's token (+ stream key) into its own slot so it survives switching."""
        c = self.conn(p)
        tok = self.secrets.get_json(c, "token") or {}
        name = self._acc_name(tok)
        if not tok.get("access_token") or not name:
            return None
        slot = f"{c}@{name}"
        self.secrets.set_json(slot, "token", tok)
        if p == "twitch":
            k = self.secrets.get(c, "stream_key")
            if k:
                self.secrets.set(slot, "stream_key", k)
        d = self._accs()
        e = d.setdefault(p, {"default": name, "accounts": []})
        if not any(x["name"] == name for x in e["accounts"]):
            e["accounts"].append({"name": name, "id": (tok.get("account") or {}).get("id")})
        self._acc_save(d)
        return name

    def accounts(self, p: str) -> dict:
        self._p(p)
        cur = self._acc_name(self.secrets.get_json(self.conn(p), "token") or {})
        e = self._accs().get(p, {"default": cur or None, "accounts": []})
        return {"active": cur or None, "default": e.get("default"), "accounts": e.get("accounts", [])}

    def use_account(self, p: str, name: str) -> dict:
        """Make a saved account the active/default one ("Stream as")."""
        name = (name or "").lower().lstrip("@")
        slot = f"{self.conn(p)}@{name}"
        tok = self.secrets.get_json(slot, "token")
        if not tok:
            raise SocialError(f"no saved {PLATFORMS[p]['name']} account @{name}")
        self.stash_active(p)
        self.secrets.set_json(self.conn(p), "token", tok)
        if p == "twitch":
            k = self.secrets.get(slot, "stream_key")
            if k:
                self.secrets.set(self.conn(p), "stream_key", k)
            else:
                self.secrets.delete(self.conn(p), "stream_key")
        d = self._accs()
        d.setdefault(p, {"accounts": []})["default"] = name
        self._acc_save(d)
        return self.accounts(p)

    def fetch_stream_key(self) -> dict:
        """Twitch: read the active account's stream key via Helix (channel:read:stream_key); stored, never returned."""
        tok = self.secrets.get_json(self.conn("twitch"), "token") or {}
        bid = (tok.get("account") or {}).get("id")
        if not bid:
            raise SocialError("Twitch isn't connected")
        r = self.http.get("https://api.twitch.tv/helix/streams/key", params={"broadcaster_id": bid},
                          headers=self._twh(), timeout=20)
        if r.status_code != 200:
            raise SocialError(f"Twitch stream key lookup failed: {_err(r)}")
        key = ((r.json().get("data") or [{}])[0]).get("stream_key", "")
        if not key.startswith("live_"):
            raise SocialError("Twitch returned no stream key")
        self.secrets.set(self.conn("twitch"), "stream_key", key)
        self.stash_active("twitch")
        return {"ok": True, "account": self._acc_name(tok), "stream_key_saved": True}

    def begin(self, p: str, confirm: bool = False, add: bool = False) -> dict:
        spec = self._p(p)
        if spec.get("api") != "oauth":
            raise ValueError(f"{spec['name']} connects with Manual login")
        cid, _ = self._client(p)
        state = _secrets.token_urlsafe(24)
        q = {"response_type": "code", "redirect_uri": redirect_for(p), "state": state,
             "scope": spec.get("scope_sep", " ").join(spec["scopes"])}
        q["client_key" if spec.get("client_key") else "client_id"] = cid
        pend = {"p": p, "t": time.time(), "done": False, "confirm": confirm, "add": bool(add and p in self.MULTI)}
        if spec.get("pkce"):
            v, ch = pkce_pair()
            pend["verifier"] = v
            q.update(code_challenge=ch, code_challenge_method="S256")
        if p == "twitch":
            q["force_verify"] = "true"
        self._pending[state] = pend
        self._listen()
        return {"auth_url": spec["auth"] + "?" + urllib.parse.urlencode(q), "redirect_uri": redirect_for(p), "state": state}

    def _listen(self):
        if self._server:
            return
        soc = self

        class H(http.server.BaseHTTPRequestHandler):
            def log_message(self, *a):
                pass

            def do_GET(self):
                u = urllib.parse.urlparse(self.path)
                q = dict(urllib.parse.parse_qsl(u.query))
                if u.path != "/callback":
                    self.send_response(404)
                    self.end_headers()
                    return
                ok, msg = False, q.get("error_description") or q.get("error") or "missing code"
                if q.get("code") and q.get("state") in soc._pending:
                    try:
                        st = soc.finish(q["state"], q["code"])
                        if "candidate" in st:
                            who = (st["candidate"] or {}).get("name") or "this account"
                            ok, msg = True, (f"{st['name']}: signed in as @{who}. Go back to Lumi AI to confirm "
                                             "whether it's Lumi's account. You can close this tab.")
                        else:
                            ok, msg = True, f"{st['name']} connected to Lumi AI. You can close this window."
                    except Exception as e:
                        msg = str(e)[:400]
                p = (soc._pending.get(q.get("state")) or {}).get("p")
                if not ok and p:
                    soc.last_error[p] = msg
                    soc._pending[q["state"]]["done"] = True
                body = (f"<html><body style='background:#0c0810;color:#eee;font-family:sans-serif;padding:40px'>"
                        f"<h2>{'✔' if ok else '✖'} {msg}</h2></body></html>").encode()
                self.send_response(200)
                self.send_header("Content-Type", "text/html; charset=utf-8")
                self.end_headers()
                self.wfile.write(body)

        class ReuseServer(http.server.HTTPServer):
            allow_reuse_address = True

        srv = None
        bind_error = None
        for _ in range(40):
            try:
                srv = ReuseServer(("127.0.0.1", REDIRECT_PORT), H)
                break
            except OSError as exc:
                bind_error = exc
                time.sleep(0.05)
        if srv is None:
            raise bind_error
        srv.timeout = 1
        self._server = srv
        try:  # "localhost" may resolve to ::1 on macOS; listen there too
            import socket

            class H6(ReuseServer):
                address_family = socket.AF_INET6
            srv6 = H6(("::1", REDIRECT_PORT), H)
            srv6.timeout = 0.05
        except Exception:
            srv6 = None

        def serve():
            end = time.time() + 600
            while time.time() < end and not all(x["done"] for x in self._pending.values()):
                srv.handle_request()
                if srv6 is not None and not all(x["done"] for x in self._pending.values()):
                    srv6.handle_request()
            self._server = None
            srv.server_close()
            if srv6 is not None:
                srv6.server_close()
        threading.Thread(target=serve, daemon=True, name="social-oauth").start()

    def finish(self, state: str, code: str) -> dict:
        pend = self._pending.get(state)
        if not pend:
            raise SocialError("unknown or expired sign-in (state mismatch)")
        p = pend["p"]
        spec = PLATFORMS[p]
        cid, sec = self._client(p)
        data = {"grant_type": "authorization_code", "code": code, "redirect_uri": redirect_for(p)}
        data["client_key" if spec.get("client_key") else "client_id"] = cid
        if pend.get("verifier"):
            data["code_verifier"] = pend["verifier"]
        auth = None
        if spec.get("basic") and sec:
            auth = (cid, sec)               # X confidential clients use HTTP Basic
        elif sec:
            data["client_secret"] = sec
        r = self.http.post(spec["token"], data=data, auth=auth, timeout=30)
        if r.status_code != 200:
            raise SocialError(f"{spec['name']} token exchange failed: {_err(r)}")
        tok = r.json()
        tok = tok.get("data", tok) if p == "tiktok" and "data" in tok and "access_token" in tok["data"] else tok
        tok["expires_at"] = time.time() + int(tok.get("expires_in") or 3600) - 60
        if p == "instagram":
            tok = self._meta_long_lived(p, tok, sec)
        pend["done"] = True
        if pend.get("confirm"):
            # "Find my socials": don't save yet - grim confirms "Is @x Lumi's account?" in the app first
            acct = {}
            try:
                acct = self.whoami(p, tok["access_token"])
            except Exception as e:
                self.last_error[p] = f"signed in, but the profile lookup failed: {e}"
            self.candidates[p] = {"tok": tok, "account": acct, "t": time.time()}
            return {"name": spec["name"], "candidate": acct}
        if pend.get("add"):
            self.stash_active(p)          # keep the current account (e.g. grim's) saved as a secondary
            if p == "twitch":
                self.secrets.delete(self.conn(p), "stream_key")     # the old key belongs to the old account
        self.secrets.set_json(self.conn(p), "token", tok)
        try:
            tok["account"] = self.whoami(p)
            self.secrets.set_json(self.conn(p), "token", tok)
        except Exception as e:
            self.last_error[p] = f"connected, but the profile lookup failed: {e}"
        self.last_error.pop(p, None) if tok.get("account") else None
        if pend.get("add") and tok.get("account"):
            name = self.stash_active(p)
            d = self._accs()
            d.setdefault(p, {"accounts": []})["default"] = name
            self._acc_save(d)
            if p == "twitch":
                try:
                    self.fetch_stream_key()
                except Exception as e:
                    self.last_error[p] = f"connected, but the stream key lookup failed: {e}"
        return self.status()["platforms"][p]

    def _meta_long_lived(self, p, tok, sec):
        if not sec:
            return tok
        try:
            r = self.http.get("https://graph.instagram.com/access_token", params={
                "grant_type": "ig_exchange_token", "client_secret": sec, "access_token": tok["access_token"]},
                timeout=30)
            if r.status_code == 200:
                d = r.json()
                tok.update(access_token=d["access_token"],
                           expires_at=time.time() + int(d.get("expires_in", 5184000)) - 3600)
        except Exception:
            pass
        return tok

    def token(self, p: str) -> str:
        c = self.conn(p)
        tok = self.secrets.get_json(c, "token") or {}
        if not tok.get("access_token"):
            raise SocialError(f"{PLATFORMS[p]['name']} isn't connected")
        if tok.get("expires_at", 0) > time.time() or not tok.get("refresh_token"):
            return tok["access_token"]
        spec = PLATFORMS[p]
        cid, sec = self._client(p)
        data = {"grant_type": "refresh_token", "refresh_token": tok["refresh_token"]}
        data["client_key" if spec.get("client_key") else "client_id"] = cid
        auth = (cid, sec) if spec.get("basic") and sec else None
        if sec and not auth:
            data["client_secret"] = sec
        r = self.http.post(spec["token"], data=data, auth=auth, timeout=30)
        if r.status_code != 200:
            raise SocialError(f"{spec['name']} refresh failed, reconnect: {_err(r)}")
        new = r.json()
        tok.update(access_token=new["access_token"], refresh_token=new.get("refresh_token", tok["refresh_token"]),
                   expires_at=time.time() + int(new.get("expires_in") or 3600) - 60)
        self.secrets.set_json(c, "token", tok)
        return tok["access_token"]

    def disconnect(self, p: str) -> dict:
        self._p(p)
        self.secrets.delete(self.conn(p), "token")
        self.last_error.pop(p, None)
        return self.status()["platforms"][p]

    # ---------- API calls ----------
    def _twh(self):
        cid, _ = self._client("twitch")
        return {"Authorization": f"Bearer {self.token('twitch')}", "Client-Id": cid}

    def confirm_candidate(self, p: str, yes: bool) -> dict:
        c = self.candidates.pop(p, None)
        if not c:
            raise SocialError("nothing to confirm for " + PLATFORMS.get(p, {}).get("name", p))
        if yes:
            self.secrets.set_json(self.conn(p), "token", {**c["tok"], "account": c["account"]})
            self.last_error.pop(p, None)
        return {"platform": p, "saved": bool(yes), "account": c["account"]}

    def whoami(self, p: str, access: str | None = None) -> dict:
        access = access or self.token(p)
        h = {"Authorization": f"Bearer {access}"}
        if p == "twitch":
            r = self.http.get("https://api.twitch.tv/helix/users", timeout=20,
                              headers={"Authorization": f"Bearer {access}", "Client-Id": self._client("twitch")[0]})
            d = (r.json().get("data") or [{}])[0]
            return {"id": d.get("id"), "name": d.get("login")}
        if p == "x":
            r = self.http.get("https://api.x.com/2/users/me", headers=h, timeout=20)
            d = r.json().get("data") or {}
            return {"id": d.get("id"), "name": d.get("username")}
        if p == "instagram":
            r = self.http.get("https://graph.instagram.com/v21.0/me", params={
                "fields": "user_id,username", "access_token": access}, timeout=20)
            d = r.json()
            return {"id": d.get("user_id") or d.get("id"), "name": d.get("username")}
        if p == "threads":
            r = self.http.get("https://graph.threads.net/v1.0/me", params={
                "fields": "id,username", "access_token": access}, timeout=20)
            d = r.json()
            return {"id": d.get("id"), "name": d.get("username")}
        if p == "tiktok":
            r = self.http.get("https://open.tiktokapis.com/v2/user/info/", params={"fields": "open_id,display_name"},
                              headers=h, timeout=20)
            d = (r.json().get("data") or {}).get("user") or {}
            return {"id": d.get("open_id"), "name": d.get("display_name")}
        raise ValueError(p)

    def _acct(self, p):
        return (self.secrets.get_json(self.conn(p), "token") or {}).get("account") or {}

    # Twitch
    def twitch_chat_send(self, message: str) -> dict:
        me = self._acct("twitch")
        r = self.http.post("https://api.twitch.tv/helix/chat/messages", headers=self._twh(), timeout=20,
                           json={"broadcaster_id": me.get("id"), "sender_id": me.get("id"), "message": message[:500]})
        if r.status_code >= 300:
            raise SocialError(_err(r))
        return r.json()

    def twitch_stream_info(self, title: str = "", game_id: str = "") -> dict:
        body = {k: v for k, v in {"title": title[:140], "game_id": game_id}.items() if v}
        r = self.http.patch("https://api.twitch.tv/helix/channels", headers=self._twh(), json=body, timeout=20,
                            params={"broadcaster_id": self._acct("twitch").get("id")})
        if r.status_code >= 300:
            raise SocialError(_err(r))
        return {"ok": True}

    def twitch_clip(self) -> dict:
        r = self.http.post("https://api.twitch.tv/helix/clips", headers=self._twh(), timeout=20,
                           params={"broadcaster_id": self._acct("twitch").get("id")})
        if r.status_code >= 300:
            raise SocialError(_err(r))
        return (r.json().get("data") or [{}])[0]

    # X
    def x_post(self, text: str, video: Path | None = None) -> dict:
        h = {"Authorization": f"Bearer {self.token('x')}"}
        body: dict = {"text": text[:280]}
        if video:
            body["media"] = {"media_ids": [self._x_upload(Path(video), h)]}
        r = self.http.post("https://api.x.com/2/tweets", json=body, headers=h, timeout=30)
        if r.status_code >= 300:
            raise SocialError(_err(r))
        tid = r.json()["data"]["id"]
        return {"id": tid, "url": f"https://x.com/i/web/status/{tid}"}

    def _x_upload(self, path: Path, h) -> str:
        size = path.stat().st_size
        base = "https://api.x.com/2/media/upload"
        r = self.http.post(f"{base}/initialize", headers=h, timeout=30, json={
            "media_type": "video/mp4", "total_bytes": size, "media_category": "tweet_video"})
        if r.status_code >= 300:
            raise SocialError(f"X media init: {_err(r)}")
        mid = r.json()["data"]["id"]
        with open(path, "rb") as f:
            i = 0
            while chunk := f.read(4 * 1024 * 1024):
                rr = self.http.post(f"{base}/{mid}/append", headers=h, timeout=300, data={"segment_index": i},
                                    files={"media": ("chunk", chunk, "application/octet-stream")})
                if rr.status_code >= 300:
                    raise SocialError(f"X media append: {_err(rr)}")
                i += 1
        r = self.http.post(f"{base}/{mid}/finalize", headers=h, timeout=60)
        info = (r.json().get("data") or {}).get("processing_info")
        end = time.time() + 600
        while info and info.get("state") in ("pending", "in_progress") and time.time() < end:
            time.sleep(min(int(info.get("check_after_secs", 3)), 15))
            r = self.http.get(base, params={"command": "STATUS", "media_id": mid}, headers=h, timeout=30)
            info = (r.json().get("data") or {}).get("processing_info")
        if info and info.get("state") == "failed":
            raise SocialError(f"X couldn't process the video: {info.get('error')}")
        return mid

    # Meta (needs a public https URL for video)
    def _public(self, video: Path) -> str:
        if not self.public_url:
            raise SocialError("Instagram/Threads fetch the video from a public URL: connect your Google Cloud "
                              "bucket in Data & Cloud so Lumi AI can hand them a temporary signed link")
        return self.public_url(Path(video))

    def instagram_reel(self, caption: str, video: Path) -> dict:
        tok, uid = self.token("instagram"), self._acct("instagram").get("id") or "me"
        g = "https://graph.instagram.com/v21.0"
        r = self.http.post(f"{g}/{uid}/media", data={"media_type": "REELS", "video_url": self._public(video),
                                                     "caption": caption[:2200], "access_token": tok}, timeout=60)
        if r.status_code >= 300:
            raise SocialError(_err(r))
        cid = r.json()["id"]
        self._meta_wait(f"{g}/{cid}", tok, "status_code", "FINISHED", "ERROR")
        r = self.http.post(f"{g}/{uid}/media_publish", data={"creation_id": cid, "access_token": tok}, timeout=60)
        if r.status_code >= 300:
            raise SocialError(_err(r))
        return {"id": r.json().get("id")}

    def threads_post(self, text: str, video: Path | None = None) -> dict:
        tok, uid = self.token("threads"), self._acct("threads").get("id") or "me"
        g = "https://graph.threads.net/v1.0"
        d = {"text": text[:500], "access_token": tok, "media_type": "TEXT"}
        if video:
            d.update(media_type="VIDEO", video_url=self._public(video))
        r = self.http.post(f"{g}/{uid}/threads", data=d, timeout=60)
        if r.status_code >= 300:
            raise SocialError(_err(r))
        cid = r.json()["id"]
        if video:
            self._meta_wait(f"{g}/{cid}", tok, "status", "FINISHED", "ERROR")
        r = self.http.post(f"{g}/{uid}/threads_publish", data={"creation_id": cid, "access_token": tok}, timeout=60)
        if r.status_code >= 300:
            raise SocialError(_err(r))
        return {"id": r.json().get("id")}

    def _meta_wait(self, url, tok, field, ok, bad, limit=600):
        end = time.time() + limit
        while time.time() < end:
            st = self.http.get(url, params={"fields": field, "access_token": tok}, timeout=30).json().get(field)
            if st == ok:
                return
            if st == bad:
                raise SocialError("Meta rejected the video (check format: MP4 H.264, 9:16 for Reels)")
            time.sleep(5)
        raise SocialError("Meta is still processing the video; try publishing again later")

    def comments(self, p: str, media_id: str) -> list[dict]:
        if p == "instagram":
            r = self.http.get(f"https://graph.instagram.com/v21.0/{media_id}/comments", params={
                "fields": "id,text,username,timestamp", "access_token": self.token(p)}, timeout=30)
        elif p == "threads":
            r = self.http.get(f"https://graph.threads.net/v1.0/{media_id}/replies", params={
                "fields": "id,text,username,timestamp", "access_token": self.token(p)}, timeout=30)
        else:
            raise ValueError("comments: instagram or threads")
        if r.status_code >= 300:
            raise SocialError(_err(r))
        return r.json().get("data", [])

    # TikTok Content Posting API (direct post, file upload)
    def tiktok_post(self, caption: str, video: Path, privacy: str = "SELF_ONLY") -> dict:
        h = {"Authorization": f"Bearer {self.token('tiktok')}", "Content-Type": "application/json; charset=UTF-8"}
        size = Path(video).stat().st_size
        chunk = size if size <= 64 * 1024 * 1024 else 10 * 1024 * 1024
        n = max(1, size // chunk)
        r = self.http.post("https://open.tiktokapis.com/v2/post/publish/video/init/", headers=h, timeout=30, json={
            "post_info": {"title": caption[:2200], "privacy_level": privacy, "disable_comment": False,
                          "is_aigc": True},
            "source_info": {"source": "FILE_UPLOAD", "video_size": size, "chunk_size": chunk,
                            "total_chunk_count": n}})
        d = r.json()
        if r.status_code >= 300 or (d.get("error") or {}).get("code", "ok") != "ok":
            raise SocialError(f"TikTok: {_err(r)}")
        url, pid = d["data"]["upload_url"], d["data"]["publish_id"]
        with open(video, "rb") as f:
            for i in range(n):
                start = i * chunk
                data = f.read(chunk if i < n - 1 else size - start)
                rr = self.http.put(url, data=data, timeout=600, headers={
                    "Content-Type": "video/mp4", "Content-Range": f"bytes {start}-{start + len(data) - 1}/{size}"})
                if rr.status_code >= 300:
                    raise SocialError(f"TikTok upload: HTTP {rr.status_code}")
        return {"publish_id": pid, "privacy": privacy}

    def post(self, p: str, text: str, video: Path | None = None) -> dict:
        """One entry point for 'Lumi AI posts her review / Short'. Falls back to the signed-in browser composer."""
        st = self.status()["platforms"].get(p) or {}
        try:
            if st.get("connected"):
                if p == "x":
                    return self.x_post(text, video)
                if p == "instagram":
                    if not video:
                        raise SocialError("Instagram posts need a video")
                    return self.instagram_reel(text, video)
                if p == "threads":
                    return self.threads_post(text, video)
                if p == "tiktok":
                    if not video:
                        raise SocialError("TikTok posts need a video")
                    return self.tiktok_post(text, video)
                if p == "twitch":
                    return self.twitch_chat_send(text)
        except SocialError as e:
            self.last_error[p] = str(e)
            if not self.session_info(p)["exists"]:
                raise
        if self.session_info(p)["exists"]:
            return self.compose_in_session(p, text)
        raise SocialError(f"{PLATFORMS[p]['name']} isn't connected: connect the API or use Manual login")

    # ---------- manual login (private in-app browser, persistent per-platform profile) ----------
    def profile_dir(self, p: str) -> Path:
        d = self.root / "browser_profiles" / p
        d.mkdir(parents=True, exist_ok=True)
        try:
            os.chmod(d, 0o700)
            os.chmod(d.parent, 0o700)
        except OSError:
            pass
        return d

    def session_info(self, p: str) -> dict:
        d = self.root / "browser_profiles" / p
        meta = d / "lumi_session.txt"
        return {"exists": meta.exists(), "since": meta.read_text().strip() if meta.exists() else None}

    def _context(self, p: str, headless: bool):
        if self._browser_factory:
            return self._browser_factory(p, self.profile_dir(p), headless)
        from playwright.sync_api import sync_playwright
        pw = sync_playwright().start()
        kw = dict(user_data_dir=str(self.profile_dir(p)), headless=headless, viewport=None,
                  # let Chromium encrypt cookies with the real OS keychain instead of Playwright's mock keychain
                  ignore_default_args=["--use-mock-keychain", "--password-store=basic", "--enable-automation"],
                  args=["--disable-features=PasswordManagerOnboarding", "--disable-save-password-bubble"])
        try:
            ctx = pw.chromium.launch_persistent_context(**kw)
        except Exception:
            from .reviewer import find_chrome
            ctx = pw.chromium.launch_persistent_context(executable_path=find_chrome(), **kw)
        ctx._lumi_pw = pw
        return ctx

    def _guard(self, ctx, allow_login: bool):
        from .site_review import UNSAFE_REQ, UNSAFE_URL

        def route(r):
            req = r.request
            body = req.post_data or ""
            if allow_login and req.method == "POST" and len(body) < 20000 and \
                    any(k in req.url.lower() for k in ("login", "signin", "session", "auth", "oauth", "challenge")):
                return r.continue_()
            if req.method not in ("GET", "HEAD", "OPTIONS") and (UNSAFE_REQ.search(req.url) or UNSAFE_REQ.search(body)):
                return r.abort()
            if req.resource_type == "document" and UNSAFE_URL.search(req.url) and "login" not in req.url.lower():
                return r.abort()
            return r.continue_()
        ctx.route("**/*", route)

    # ---------- saved username/password (Keychain only; never logged or returned) ----------
    def save_login(self, p: str, username: str, password: str) -> dict:
        self._p(p)
        if not (username or "").strip() or not password:
            raise ValueError("username and password required")
        self.secrets.set(f"login.{p}", "username", username.strip())
        self.secrets.set(f"login.{p}", "password", password)
        return {"platform": p, "saved": True}

    def forget_login(self, p: str) -> dict:
        for f in ("username", "password"):
            self.secrets.delete(f"login.{p}", f)
        return {"platform": p, "saved": False}

    def has_login(self, p: str) -> bool:
        try:
            return bool(self.secrets.get(f"login.{p}", "username"))
        except Exception:
            return False

    USER_SEL = ("input[type=email]", "input[autocomplete=username]", "input[name=username]", "input[name=login]",
                "input[name=email]", "input[name=identifier]", "input[name=text]", "input[name=session_key]")

    def _autofill(self, page, p: str):
        """Type saved credentials into the real login form. grim still presses Sign in himself (and does any
        2FA/captcha); multi-step forms (Google, X) get the username, then the password once its field appears."""
        user = self.secrets.get(f"login.{p}", "username")
        if not user:
            return False
        pw = self.secrets.get(f"login.{p}", "password") or ""
        try:
            for sel in self.USER_SEL:
                el = page.query_selector(sel)
                if el and el.is_visible():
                    el.fill(user)
                    break
            end = time.time() + 120
            while time.time() < end:
                el = page.query_selector("input[type=password]")
                if el and el.is_visible():
                    el.fill(pw)
                    return True
                time.sleep(1)
        except Exception:
            pass
        finally:
            pw = None
        return False

    def manual_login(self, p: str, wait_s: int = 600) -> dict:
        """Open the real login page in a visible private-browser window. grim types the password himself; we only
        watch for the platform's session cookie, then close. The password never touches LumiAI."""
        spec = self._p(p)
        ctx = self._context(p, headless=False)
        self._guard(ctx, allow_login=True)
        page = ctx.pages[0] if ctx.pages else ctx.new_page()
        page.goto(spec["login"])
        if self.has_login(p):
            self._autofill(page, p)          # same (Playwright) thread; returns once the password is typed
        ok, end = False, time.time() + wait_s
        while time.time() < end:
            try:
                names = {c["name"] for c in ctx.cookies()}
            except Exception:
                break                                            # window closed by the user
            if spec.get("cookie") and spec["cookie"] in names:
                ok = True
                break
            if not spec.get("cookie") and not ctx.pages:
                ok = True
                break
            time.sleep(1.5)
        if not spec.get("cookie"):
            ok = True                   # Kik: no web login to verify; we keep whatever the profile holds
        if ok:
            (self.profile_dir(p) / "lumi_session.txt").write_text(time.strftime("%Y-%m-%d %H:%M"))
        self._close(ctx)
        return {"platform": p, "signed_in": ok, **self.session_info(p)}

    def compose_in_session(self, p: str, text: str) -> dict:
        """Posting fallback without an API: open the platform's composer in the signed-in profile with the text
        prefilled where the platform supports it. grim presses Post himself (Lumi AI never clicks publish/buy/delete)."""
        spec = self._p(p)
        ctx = self._context(p, headless=False)
        self._guard(ctx, allow_login=False)
        page = ctx.pages[0] if ctx.pages else ctx.new_page()
        page.goto(spec["compose"].replace("{text}", urllib.parse.quote(text[:280])))
        self._sessions[p] = ctx
        return {"platform": p, "opened": True, "note": "composer opened in Lumi AI's private browser; review and press "
                "Post yourself"}

    def forget_session(self, p: str) -> dict:
        import shutil
        self._close(self._sessions.pop(p, None))
        self._p(p)
        shutil.rmtree(self.root / "browser_profiles" / p, ignore_errors=True)
        return self.session_info(p)

    @staticmethod
    def _close(ctx):
        if not ctx:
            return
        try:
            ctx.close()
            getattr(ctx, "_lumi_pw", None) and ctx._lumi_pw.stop()
        except Exception:
            pass
