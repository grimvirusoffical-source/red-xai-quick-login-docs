"""YouTube for "LumiAI Reviews": Google OAuth 2.0 desktop (installed-app) flow with a loopback redirect + PKCE,
refresh token persisted in the OS keychain (keyring), resumable uploads with full metadata, creator tags, Shorts,
and channel info (description/keywords with the business-inquiry email).

Setup (once, in GCP project lumi-ai-reviews-c046c0): see docs/YOUTUBE_SETUP.md. You paste the OAuth client JSON
(type "Desktop app") into LumiAI; client id+secret go to the keychain, never into JSON files.
"""
from __future__ import annotations

import base64
import hashlib
import http.server
import json
import os
import re
import secrets as _secrets
import socket
import threading
import time
import urllib.parse
from pathlib import Path

import requests

from ..cloudsync.secrets import SecretStore

AUTH_URL = "https://accounts.google.com/o/oauth2/v2/auth"
TOKEN_URL = "https://oauth2.googleapis.com/token"
API = "https://www.googleapis.com/youtube/v3"
UPLOAD = "https://www.googleapis.com/upload/youtube/v3/videos"
SCOPES = ["https://www.googleapis.com/auth/youtube.upload", "https://www.googleapis.com/auth/youtube",
          "https://www.googleapis.com/auth/youtube.force-ssl"]
PROMPT = "consent select_account"     # account chooser -> Google then shows the Brand Account / channel picker

ERRORS = {
    "access_denied": ("Google blocked the sign-in. While the LumiAI Reviews app is in Testing, the Google account you "
                      "picked must be on the OAuth consent screen's Test users list (Google Cloud > APIs & Services > "
                      "OAuth consent screen > Audience). For a Brand Account channel, add the Google account that "
                      "MANAGES the brand (e.g. your redxverify address), then press Connect again and pick the brand "
                      "channel in Google's chooser."),
    "insufficientPermissions": ("The token is missing YouTube permissions. Press Disconnect, then Connect again and "
                                "tick every YouTube checkbox on Google's consent screen."),
    "youtubeSignupRequired": ("That Google identity has no YouTube channel. Press Connect again and, in Google's "
                              "chooser, pick the BRAND channel (LumiAI Reviews) instead of your personal account."),
    "forbidden": ("YouTube refused: the selected identity is not an Owner/Manager of that channel. In YouTube Studio > "
                  "Settings > Permissions, make your redxverify account Owner or Manager of the brand channel."),
    "accessNotConfigured": "The YouTube Data API v3 isn't enabled in the Google Cloud project.",
    "quotaExceeded": "Daily YouTube API quota used up (uploads cost 1600 units). Try again after midnight PT.",
    "invalid_grant": "The sign-in expired or was revoked. Press Connect YouTube again.",
    "org_internal": "This OAuth app is Internal to a Workspace org; switch it to External in the consent screen.",
}


def explain(reason: str, raw: str = "") -> str:
    msg = ERRORS.get(reason)
    return f"{reason}: {msg}" if msg else (f"{reason}: {raw}".strip(": ") if raw else reason)


def google_reason(resp) -> tuple[str, str]:
    """(reason, message) from a Google API or OAuth error response."""
    try:
        d = resp.json()
    except Exception:
        return f"http{getattr(resp, 'status_code', '')}", (getattr(resp, "text", "") or "")[:200]
    e = d.get("error")
    if isinstance(e, str):                         # OAuth token endpoint
        return e, d.get("error_description", "")
    e = e or {}
    errs = e.get("errors") or [{}]
    return errs[0].get("reason") or e.get("status") or "error", e.get("message", "")


class YouTubeError(RuntimeError):
    def __init__(self, reason: str, raw: str = ""):
        self.reason = reason
        super().__init__(explain(reason, raw))
CONN = "youtube"
BUSINESS_EMAIL = "grimvirusoffical@gmail.com"
CHANNEL_NAME = "LumiAI Reviews"
GCP_PROJECT = "lumi-ai-reviews-c046c0"
CATEGORY_SCI_TECH = "28"

SOCIAL = {
    "x": "https://x.com/{}", "twitter": "https://x.com/{}", "instagram": "https://instagram.com/{}",
    "tiktok": "https://tiktok.com/@{}", "youtube": "https://youtube.com/@{}", "twitch": "https://twitch.tv/{}",
    "github": "https://github.com/{}", "threads": "https://threads.net/@{}", "bluesky": "https://bsky.app/profile/{}",
}


from .hashtags import hashtag_line, youtube_tags  # noqa: E402


def creator_lines(creators: list[dict]) -> list[str]:
    """[{name, socials: {x: 'handle', website: 'https://..'}}] -> description credit lines."""
    out = []
    for c in creators or []:
        name = re.sub(r"[\r\n<>]", "", str(c.get("name", "")))[:80].strip()
        links = []
        for k, v in (c.get("socials") or {}).items():
            v = str(v).strip()
            if not v:
                continue
            if re.match(r"(?i)^https?://", v):
                links.append(v)
            elif k.lower() in SOCIAL:
                links.append(SOCIAL[k.lower()].format(v.lstrip("@")))
        if name or links:
            out.append(f"• {name}: " + " | ".join(links) if links else f"• {name}")
    return out


def build_metadata(session: dict, creators: list[dict] | None = None, short: bool = False,
                   privacy: str = "public") -> dict:
    ov = session.get("overall") or {}
    site = urllib.parse.urlparse(session.get("url", "")).netloc or "this site"
    title = (ov.get("title") or f"I reviewed {site} so you don't have to")
    if short:
        hook = (ov.get("highlights") or [title])[0]
        title = f"{hook} #Shorts"
    title = re.sub(r"[<>]", "", title)[:100]
    pages = [r for r in session.get("reviews", []) if not r.get("error")]
    chapters, t = [], 0
    for r in pages:
        chapters.append(f"{time.strftime('%M:%S', time.gmtime(t))} {r.get('title') or r['url']}"[:90])
        t += max(10, 8 * len(r.get("lines", [])))
    desc = [f"Lumi AI from {CHANNEL_NAME} walks through {site} page by page, tests what's clickable and gives an "
            f"honest verdict: {ov.get('score', '?')}/10.", "", ov.get("verdict", ""), ""]
    if ov.get("highlights"):
        desc += ["Highlights:"] + [f"- {h}" for h in ov["highlights"]] + [""]
    if chapters and not short and chapters[0].startswith("00:00"):
        desc += ["Chapters:"] + chapters + [""]
    cl = creator_lines(creators or [])
    if cl:
        desc += ["Made by / featured creators:"] + cl + [""]
    desc += [f"Reviewed site: {session.get('url', '')}", "",
             f"Business inquiries: {BUSINESS_EMAIL}", "",
             hashtag_line(session, "shorts" if short else "youtube", creators)]
    kept = youtube_tags(session, creators, ["LumiAI Reviews", "website review", "AI VTuber"])
    if short and "#shorts" not in title.lower():
        title = (title[:92] + " #Shorts")[:100]
    return {"snippet": {"title": title, "description": "\n".join(desc)[:4900], "tags": kept,
                        "categoryId": CATEGORY_SCI_TECH, "defaultLanguage": "en", "defaultAudioLanguage": "en"},
            "status": {"privacyStatus": privacy, "selfDeclaredMadeForKids": False, "embeddable": True,
                       "containsSyntheticMedia": True}}


def social_text(session: dict, platform: str, yt_url: str = "") -> str:
    """Caption for X / Threads / Instagram / TikTok / Twitch chat, in Lumi AI's voice."""
    ov = session.get("overall") or {}
    site = urllib.parse.urlparse(session.get("url", "")).netloc or "this site"
    hook = (ov.get("highlights") or [ov.get("title") or f"I reviewed {site}"])[0]
    tags = hashtag_line(session, platform) if platform != "twitch" else ""
    link = f" Full review: {yt_url}" if yt_url else ""
    txt = f"Lumi AI reviewed {site}: {ov.get('score', '?')}/10. {hook}{link} {tags}".strip()
    limit = {"x": 280, "threads": 500, "twitch": 480}.get(platform, 2200)
    return re.sub(r"\s+", " ", txt)[:limit]


CHANNEL_DESCRIPTION = (
    "LumiAI Reviews: Lumi AI, an AI VTuber, walks through websites, apps and products page by page and tells you "
    "what actually works. Full reviews plus Shorts of the best moments.\n\n"
    f"Business inquiries: {BUSINESS_EMAIL}")


class YouTube:
    def __init__(self, root: Path, secrets: SecretStore | None = None, http=None):
        self.root = Path(root)
        self.secrets = secrets or SecretStore()
        self.http = http or requests
        self._pending: dict[str, dict] = {}
        self._server = None
        self.last_error: str | None = None

    def _log(self, msg: str):
        self.last_error = msg
        try:
            d = self.root / "logs"
            d.mkdir(parents=True, exist_ok=True)
            with open(d / "youtube.log", "a", encoding="utf-8") as f:
                f.write(time.strftime("%Y-%m-%d %H:%M:%S ") + msg + "\n")
        except OSError:
            pass

    # ---- client config ----
    def set_client(self, client_json: dict | str) -> dict:
        d = json.loads(client_json) if isinstance(client_json, str) else client_json
        inner = d.get("installed") or d.get("web") or d
        cid, sec = inner.get("client_id"), inner.get("client_secret")
        if not cid or not str(cid).endswith(".apps.googleusercontent.com"):
            raise ValueError("paste the OAuth client JSON (Desktop app) downloaded from Google Cloud")
        self.secrets.set(CONN, "client_id", cid)
        if sec:
            self.secrets.set(CONN, "client_secret", sec)
        return self.status()

    def _client(self) -> tuple[str, str | None]:
        cid = self.secrets.get(CONN, "client_id") or os.environ.get("LUMI_YT_CLIENT_ID")
        if not cid:
            raise RuntimeError("YouTube isn't set up: paste your OAuth client JSON first (docs/YOUTUBE_SETUP.md)")
        return cid, self.secrets.get(CONN, "client_secret") or os.environ.get("LUMI_YT_CLIENT_SECRET")

    def status(self) -> dict:
        try:
            has_client = bool(self.secrets.get(CONN, "client_id"))
            tok = self.secrets.get_json(CONN, "token")
        except Exception as e:
            return {"configured": False, "connected": False, "error": str(e)}
        return {"configured": has_client, "connected": bool(tok and tok.get("refresh_token")),
                "channel": (tok or {}).get("channel"), "channels": (tok or {}).get("channels", []),
                "scopes": (tok or {}).get("scope", "").split(), "project": GCP_PROJECT,
                "last_error": self.last_error}

    # ---- OAuth (loopback + PKCE) ----
    def begin(self, port: int = 0) -> dict:
        cid, _ = self._client()
        verifier = base64.urlsafe_b64encode(os.urandom(48)).rstrip(b"=").decode()
        challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
        state = _secrets.token_urlsafe(24)
        self._pending[state] = {"verifier": verifier, "t": time.time(), "done": False}
        srv = self._listen(port, state)
        redirect = f"http://127.0.0.1:{srv.server_address[1]}/oauth2callback"
        self._pending[state]["redirect"] = redirect
        q = {"client_id": cid, "redirect_uri": redirect, "response_type": "code", "scope": " ".join(SCOPES),
             "access_type": "offline", "prompt": PROMPT, "include_granted_scopes": "true", "state": state,
             "code_challenge": challenge, "code_challenge_method": "S256"}
        return {"auth_url": AUTH_URL + "?" + urllib.parse.urlencode(q), "redirect_uri": redirect, "state": state}

    def _listen(self, port: int, state: str = ""):
        yt = self

        class H(http.server.BaseHTTPRequestHandler):
            def log_message(self, *a):
                pass

            def do_GET(self):
                u = urllib.parse.urlparse(self.path)
                if u.path != "/oauth2callback":
                    self.send_response(404)
                    self.end_headers()
                    return
                q = dict(urllib.parse.parse_qsl(u.query))
                ok, msg = False, explain(q.get("error", "missing code"), q.get("error_description", ""))
                if q.get("code") and q.get("state") in yt._pending:
                    try:
                        yt.finish(q["state"], q["code"])
                        ok, msg = True, "YouTube connected to LumiAI Reviews. You can close this window."
                    except Exception as e:
                        msg = str(e)[:600]
                if not ok:
                    yt._log("connect failed: " + msg)
                    if q.get("state") in yt._pending:
                        yt._pending[q["state"]]["done"] = True
                body = (f"<html><body style='background:#0c0810;color:#eee;font-family:sans-serif;padding:40px'>"
                        f"<h2>{'✔' if ok else '✖'} {msg}</h2><script>setTimeout(()=>window.close(),1500)</script>"
                        f"</body></html>").encode()
                self.send_response(200)
                self.send_header("Content-Type", "text/html; charset=utf-8")
                self.end_headers()
                self.wfile.write(body)

        srv = http.server.HTTPServer(("127.0.0.1", port), H)     # one listener per sign-in attempt
        srv.timeout = 1

        def serve():
            end = time.time() + 600
            while time.time() < end and not (yt._pending.get(state) or {}).get("done"):
                srv.handle_request()
            srv.server_close()
        threading.Thread(target=serve, daemon=True, name="yt-oauth").start()
        return srv

    def finish(self, state: str, code: str) -> dict:
        p = self._pending.get(state)
        if not p:
            raise ValueError("unknown or expired sign-in (state mismatch)")
        cid, sec = self._client()
        data = {"code": code, "client_id": cid, "redirect_uri": p["redirect"], "grant_type": "authorization_code",
                "code_verifier": p["verifier"]}
        if sec:
            data["client_secret"] = sec
        r = self.http.post(TOKEN_URL, data=data, timeout=30)
        if r.status_code != 200:
            raise YouTubeError(*google_reason(r))
        tok = r.json()
        tok["expires_at"] = time.time() + int(tok.get("expires_in", 3600)) - 60
        p["done"] = True
        missing = [x for x in SCOPES if x not in (tok.get("scope") or " ".join(SCOPES)).split()]
        self._save(tok)
        if missing:
            raise YouTubeError("insufficientPermissions", "not granted: " + ", ".join(m.rsplit("/", 1)[-1] for m in missing))
        chans = self.channels()          # raises YouTubeError(youtubeSignupRequired) if this identity has none
        tok = self.secrets.get_json(CONN, "token")
        tok["channels"] = chans
        tok["channel"] = chans[0]
        self._save(tok)
        self.last_error = None
        self._log(f"connected to channel {chans[0].get('title')} ({chans[0].get('id')})")
        self.last_error = None
        return self.status()

    def channels(self) -> list[dict]:
        """Channels this token can act as. Google binds a token to ONE identity (personal or a Brand Account chosen
        in the consent picker), so this is normally a single channel; we also try managedByMe (content-owner
        accounts) and merge whatever comes back."""
        out = []
        r = self.http.get(f"{API}/channels", params={"part": "snippet", "mine": "true", "maxResults": 50},
                          headers=self._h(), timeout=30)
        if r.status_code >= 300:
            raise YouTubeError(*google_reason(r))
        for it in (r.json() or {}).get("items") or []:
            out.append({"id": it["id"], "title": it.get("snippet", {}).get("title"),
                        "thumb": ((it.get("snippet", {}).get("thumbnails") or {}).get("default") or {}).get("url")})
        try:
            r2 = self.http.get(f"{API}/channels", params={"part": "snippet", "managedByMe": "true", "maxResults": 50},
                               headers=self._h(), timeout=30)
            if r2.status_code < 300:
                for it in (r2.json() or {}).get("items") or []:
                    if all(c["id"] != it["id"] for c in out):
                        out.append({"id": it["id"], "title": it.get("snippet", {}).get("title")})
        except Exception:
            pass
        if not out:
            raise YouTubeError("youtubeSignupRequired")
        return out

    def select_channel(self, channel_id: str) -> dict:
        tok = self.secrets.get_json(CONN, "token") or {}
        pick = next((c for c in tok.get("channels", []) if c["id"] == channel_id), None)
        if not pick:
            raise ValueError("that channel isn't available to this sign-in; press Switch channel and pick it in "
                             "Google's chooser")
        tok["channel"] = pick
        self._save(tok)
        return self.status()

    def _save(self, tok: dict):
        old = self.secrets.get_json(CONN, "token") or {}
        if not tok.get("refresh_token") and old.get("refresh_token"):
            tok["refresh_token"] = old["refresh_token"]
        self.secrets.set_json(CONN, "token", tok)

    def disconnect(self) -> dict:
        tok = self.secrets.get_json(CONN, "token") or {}
        if tok.get("refresh_token"):
            try:
                self.http.post("https://oauth2.googleapis.com/revoke", data={"token": tok["refresh_token"]}, timeout=15)
            except Exception:
                pass
        self.secrets.delete(CONN, "token")
        return self.status()

    def access_token(self) -> str:
        tok = self.secrets.get_json(CONN, "token")
        if not tok or not tok.get("refresh_token"):
            raise RuntimeError("YouTube isn't connected - press Connect YouTube")
        if tok.get("access_token") and tok.get("expires_at", 0) > time.time():
            return tok["access_token"]
        cid, sec = self._client()
        data = {"client_id": cid, "refresh_token": tok["refresh_token"], "grant_type": "refresh_token"}
        if sec:
            data["client_secret"] = sec
        r = self.http.post(TOKEN_URL, data=data, timeout=30)
        if r.status_code != 200:
            raise YouTubeError(*google_reason(r))
        new = r.json()
        tok.update(access_token=new["access_token"], expires_at=time.time() + int(new.get("expires_in", 3600)) - 60)
        self._save(tok)
        return tok["access_token"]

    def _h(self, **extra):
        return {"Authorization": f"Bearer {self.access_token()}", **extra}

    # ---- channel ----
    def channel(self) -> dict:
        r = self.http.get(f"{API}/channels", params={"part": "snippet,brandingSettings", "mine": "true"},
                          headers=self._h(), timeout=30)
        if r.status_code >= 300:
            raise YouTubeError(*google_reason(r))
        items = (r.json() or {}).get("items") or []
        if not items:
            raise YouTubeError("youtubeSignupRequired")
        return items[0]

    def setup_channel(self) -> dict:
        """Fill channel info: description with the business email + keywords. (The channel NAME and the contact
        email field in YouTube Studio are not writable through the Data API - see docs/YOUTUBE_SETUP.md.)"""
        ch = self.channel()
        bs = ch.get("brandingSettings") or {}
        chan = dict(bs.get("channel") or {})
        chan.update(description=CHANNEL_DESCRIPTION, keywords='"LumiAI Reviews" "website review" "app review" '
                    '"product review" "AI VTuber" Lumi AI', defaultLanguage="en")
        body = {"id": ch["id"], "brandingSettings": {"channel": chan}}
        r = self.http.put(f"{API}/channels", params={"part": "brandingSettings"}, json=body,
                          headers=self._h(**{"Content-Type": "application/json"}), timeout=30)
        if r.status_code >= 300:
            raise RuntimeError(f"channel update failed ({r.status_code}): {r.text[:200]}")
        return {"ok": True, "channel": ch["id"], "description": CHANNEL_DESCRIPTION}

    # ---- upload ----
    def upload(self, path: str | Path, metadata: dict, thumbnail: str | Path | None = None,
               chunk: int = 8 * 1024 * 1024) -> dict:
        path = Path(path)
        size = path.stat().st_size
        r = self.http.post(UPLOAD, params={"uploadType": "resumable", "part": "snippet,status"}, json=metadata,
                           headers=self._h(**{"Content-Type": "application/json; charset=UTF-8",
                                              "X-Upload-Content-Type": "video/mp4",
                                              "X-Upload-Content-Length": str(size)}), timeout=60)
        if r.status_code != 200 or not r.headers.get("Location"):
            raise YouTubeError(*google_reason(r))
        loc, sent, res = r.headers["Location"], 0, None
        with open(path, "rb") as f:
            while sent < size:
                data = f.read(chunk)
                end = sent + len(data) - 1
                rr = self.http.put(loc, data=data, headers={"Authorization": f"Bearer {self.access_token()}",
                                                           "Content-Range": f"bytes {sent}-{end}/{size}"}, timeout=600)
                if rr.status_code in (200, 201):
                    res = rr.json()
                    break
                if rr.status_code != 308:
                    raise RuntimeError(f"upload failed ({rr.status_code}): {rr.text[:200]}")
                rng = rr.headers.get("Range")
                sent = int(rng.split("-")[1]) + 1 if rng else end + 1
                f.seek(sent)
        if not res:
            raise RuntimeError("upload finished without a video id")
        vid = res["id"]
        if thumbnail and Path(thumbnail).exists():
            try:
                self.http.post("https://www.googleapis.com/upload/youtube/v3/thumbnails/set", params={"videoId": vid},
                               data=Path(thumbnail).read_bytes(), headers=self._h(**{"Content-Type": "image/png"}),
                               timeout=60)
            except Exception:
                pass
        return {"id": vid, "url": f"https://youtu.be/{vid}", "title": metadata["snippet"]["title"]}
