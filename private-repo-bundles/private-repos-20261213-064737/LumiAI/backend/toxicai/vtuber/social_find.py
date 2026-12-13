"""'Find my socials': open each platform's OAuth sign-in in a private window of the default browser,
learn which account is signed in from the platform's own API after he approves, and ask "Is @x Lumi's account?
Connect / Skip" before anything is saved. Never touches browser cookies or password stores."""
from __future__ import annotations

import threading
import time

ORDER = ("twitch", "youtube", "x", "instagram", "threads", "tiktok", "kik")
WAIT_S = 240


class Finder:
    def __init__(self, social, youtube, browsers, wait_s: float = WAIT_S):
        self.soc, self.yt, self.br, self.wait_s = social, youtube, browsers, wait_s
        self.lock = threading.Lock()
        self.state = {"running": False, "progress": 0, "step": "", "items": {}, "browser": ""}
        self._skip = set()
        self._answer: dict[str, bool] = {}

    def status(self) -> dict:
        with self.lock:
            return {**self.state, "items": {k: dict(v) for k, v in self.state["items"].items()}}

    def _set(self, p, **kw):
        with self.lock:
            self.state["items"].setdefault(p, {}).update(kw)

    def start(self, platforms=None) -> dict:
        with self.lock:
            if self.state["running"]:
                return self.status()
            ps = [p for p in (platforms or ORDER) if p in ORDER]
            self.state = {"running": True, "progress": 0, "step": "Starting", "browser": self.br.current(),
                          "items": {p: {"state": "waiting", "name": self._name(p)} for p in ps}}
            self._skip, self._answer = set(), {}
        threading.Thread(target=self._run, args=(ps,), daemon=True, name="find-socials").start()
        return self.status()

    def skip(self, p: str) -> dict:
        self._skip.add(p)
        self._answer[p] = False
        return self.status()

    def answer(self, p: str, yes: bool) -> dict:
        self._answer[p] = bool(yes)
        return self.status()

    def _name(self, p):
        from .social import PLATFORMS
        return "YouTube" if p == "youtube" else PLATFORMS[p]["name"]

    # ---- one platform
    def _wait(self, p, pred):
        end = time.time() + self.wait_s
        while time.time() < end and p not in self._skip:
            r = pred()
            if r:
                return r
            time.sleep(0.5)
        return None

    def _ask(self, p, account: dict) -> bool:
        self._set(p, state="confirm", account=account)
        end = time.time() + 900
        while time.time() < end and p not in self._answer:
            time.sleep(0.3)
        return self._answer.get(p, False)

    def _one(self, p):
        from .social import PLATFORMS
        if p == "youtube":
            return self._youtube()
        spec = PLATFORMS[p]
        configured = False
        if spec.get("api") == "oauth":
            try:
                self.soc._client(p)
                configured = True
            except Exception:
                pass
        if not configured:
            self.br.open(spec["home"])
            why = ("Kik has no sign-in API, so Lumi can't tell which account is open" if p == "kik" else
                   "opened in a private window - add the developer app (Connections) so Lumi can identify the account")
            self._set(p, state="opened", msg=why)
            return
        self.soc.candidates.pop(p, None)
        a = self.soc.begin(p, confirm=True)
        self.br.open(a["auth_url"])
        self._set(p, state="signing_in", msg="Approve in the private window. Your other signed-in accounts stay unused.")
        c = self._wait(p, lambda: self.soc.candidates.get(p))
        if not c:
            self._set(p, state="skipped", msg="skipped" if p in self._skip else "timed out")
            return
        yes = self._ask(p, c["account"])
        r = self.soc.confirm_candidate(p, yes)
        self._set(p, state="connected" if r["saved"] else "skipped", account=c["account"])

    def _youtube(self):
        before = self.yt.status() or {}
        if before.get("connected"):
            st = before
            self.br.open("https://studio.youtube.com")
        else:
            st = None
        try:
            if st:
                raise StopIteration
            a = self.yt.begin()
        except StopIteration:
            a = None
        except Exception:
            self.br.open("https://studio.youtube.com")
            self._set("youtube", state="opened", msg="opened - add the Google OAuth client (Reviews) to identify it")
            return
        if a:
            self.br.open(a["auth_url"])
            self._set("youtube", state="signing_in", msg="Pick the channel in the private window")
            st = self._wait("youtube", lambda: (lambda s: s if s.get("connected") else None)(self.yt.status() or {}))
        if not st:
            self._set("youtube", state="skipped", msg="skipped" if "youtube" in self._skip else "timed out")
            return
        ch = st.get("channel")
        acct = {"name": (ch.get("title") if isinstance(ch, dict) else ch) or "this channel",
                "id": ch.get("id") if isinstance(ch, dict) else None}
        if self._ask("youtube", acct):
            self._set("youtube", state="connected", account=acct)
        else:
            self.yt.disconnect()                      # Google saves on callback; undo it if it's not Lumi's
            self._set("youtube", state="skipped", account=acct)

    def _run(self, ps):
        try:
            for i, p in enumerate(ps):
                with self.lock:
                    self.state.update(step=f"{self._name(p)} ({i + 1}/{len(ps)})", progress=int(100 * i / len(ps)))
                try:
                    self._one(p)
                except Exception as e:
                    self._set(p, state="error", msg=str(e)[:200])
        finally:
            with self.lock:
                self.state.update(running=False, progress=100, step="Done")
