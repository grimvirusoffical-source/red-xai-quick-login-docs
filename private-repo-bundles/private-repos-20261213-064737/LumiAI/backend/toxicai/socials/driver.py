"""Site drivers. A driver is the only code that touches a social site.

PlaywrightDriver opens every account in its own ``browser.new_context()``: a fresh, non-persistent, ephemeral
session that never shares cookies with grim's browsers or Lumi's own profiles, and is gone when Lumi quits. Logins
come from the Keychain each time. When a page asks for a phone number, a 2FA code or a captcha it can't pass, the
driver stops and returns ``needs_human`` so the app can ask grim. It never tries to defeat a captcha.

StubDriver records calls and never touches the network. Tests and the screenshot tool use it.
"""
from __future__ import annotations

import re
import threading
import time

from .sites import site

CAPTCHA = re.compile(r"(?i)captcha|arkose|funcaptcha|verify (you are|you're) (a )?human|not a robot|"
                     r"prove you(?:'| a)re human|security check|press and hold|solve (this|the) puzzle")
PHONE = re.compile(r"(?i)(add|enter|verify|confirm) (your )?(phone|mobile)( number)?|phone number|sms code|"
                   r"we (sent|texted) (a|you a) code")
TWO_FA = re.compile(r"(?i)two-factor|2fa|authenticat(ion|or) (app|code)|verification code|enter the code|"
                    r"login code|check your email")
RATE = re.compile(r"(?i)rate limit|too many (requests|attempts)|try again later|slow down|you('|’)re doing that too much")


class NeedsHuman(RuntimeError):
    def __init__(self, step: str, detail: str = ""):
        super().__init__(f"{step}: {detail}"[:300])
        self.step, self.detail = step, detail


class RateLimited(RuntimeError):
    pass


def challenge(text: str, url: str = "") -> str | None:
    """Which human-only step a page is showing, if any: captcha, phone or 2fa."""
    blob = f"{url}\n{text or ''}"[:20000]
    if CAPTCHA.search(blob):
        return "captcha"
    if PHONE.search(blob):
        return "phone"
    if TWO_FA.search(blob):
        return "2fa"
    return None


class StubDriver:
    """No network. Every call is recorded in ``calls``. ``script`` maps an action to a result or exception."""

    ephemeral = True

    def __init__(self, script: dict | None = None):
        self.calls: list[tuple] = []
        self.script = dict(script or {})

    def _do(self, action, platform, **kw):
        self.calls.append((action, platform, kw))
        r = self.script.get(action)
        if isinstance(r, BaseException):
            raise r
        if callable(r):
            return r(platform, **kw)
        return r if r is not None else {"ok": True, "detail": f"stub {action}"}

    def signup(self, platform, profile, creds):
        return self._do("signup", platform, handle=profile.get("handle"), has_password=bool(creds.get("password")))

    def login(self, platform, creds):
        return self._do("login", platform, has_password=bool(creds.get("password")))

    def set_ai_label(self, platform):
        return self._do("set_ai_label", platform)

    def browse(self, platform, url):
        return self._do("browse", platform, url=url)

    def follow(self, platform, target):
        return self._do("follow", platform, target=target)

    def like(self, platform, target):
        return self._do("like", platform, target=target)

    def post(self, platform, text, ai_label=True):
        return self._do("post", platform, text=text, ai_label=ai_label)

    def reply(self, platform, target, text, ai_label=True):
        return self._do("reply", platform, target=target, text=text, ai_label=ai_label)

    def dm(self, platform, target, text):
        return self._do("dm", platform, target=target, text=text)

    def go_live(self, platform):
        return self._do("go_live", platform)

    def close(self):
        self.calls.append(("close", "", {}))


USER_SEL = ("input[type=email]", "input[autocomplete=username]", "input[name=email]", "input[name=username]",
            "input[name=identifier]", "input[name=text]")
PASS_SEL = "input[type=password]"
SUBMIT = re.compile(r"(?i)^(next|continue|sign ?up|create account|register|log ?in|sign ?in)$")
POST_BTN = re.compile(r"(?i)^(post|tweet|publish|share|reply|send)$")


class PlaywrightDriver:
    """Best-effort generic driver. One ephemeral context per (agent, site); never a persistent profile."""

    ephemeral = True

    def __init__(self, agent_id: str, headless: bool = False):
        self.agent_id, self.headless = agent_id, headless
        self._pw = self._browser = None
        self._ctx: dict[str, object] = {}
        self._lock = threading.Lock()

    def _context(self, platform):
        with self._lock:
            if self._browser is None:
                from playwright.sync_api import sync_playwright
                self._pw = sync_playwright().start()
                self._browser = self._pw.chromium.launch(headless=self.headless, args=["--disable-dev-shm-usage"])
            if platform not in self._ctx:
                # new_context() = incognito-like, in memory only. launch_persistent_context is never used here.
                self._ctx[platform] = self._browser.new_context(viewport={"width": 1280, "height": 860})
            return self._ctx[platform]

    def _page(self, platform):
        ctx = self._context(platform)
        return ctx.pages[0] if ctx.pages else ctx.new_page()

    def _check(self, page):
        text = ""
        try:
            text = page.inner_text("body", timeout=4000)
        except Exception:
            pass
        if RATE.search(text or ""):
            raise RateLimited("the site asked to slow down")
        step = challenge(text, page.url)
        if step:
            raise NeedsHuman(step, page.url)
        return text

    def _goto(self, platform, url):
        page = self._page(platform)
        resp = page.goto(url, wait_until="domcontentloaded", timeout=30000)
        if resp is not None and resp.status == 429:
            raise RateLimited("HTTP 429")
        time.sleep(1.0)
        return page

    def _fill_first(self, page, sels, value) -> bool:
        for s in sels:
            loc = page.locator(s + ":visible")
            if loc.count():
                loc.first.fill(value)
                return True
        return False

    def _click(self, page, pattern) -> bool:
        for role in ("button", "link"):
            loc = page.get_by_role(role, name=pattern)
            if loc.count():
                loc.first.click(timeout=8000)
                time.sleep(1.5)
                return True
        return False

    def signup(self, platform, profile, creds):
        page = self._goto(platform, site(platform)["signup"])
        self._check(page)
        self._fill_first(page, USER_SEL, creds["username"])
        self._fill_first(page, ("input[name=name]", "input[autocomplete=name]"), profile.get("display_name") or "")
        self._fill_first(page, ("input[name=handle]", "input[autocomplete=nickname]"), profile.get("handle") or "")
        pw = page.locator(PASS_SEL + ":visible")
        for i in range(min(pw.count(), 2)):
            pw.nth(i).fill(creds["password"])
        self._click(page, SUBMIT)
        self._check(page)
        return {"ok": True, "detail": page.url}

    def login(self, platform, creds):
        page = self._goto(platform, site(platform)["login"])
        self._check(page)
        self._fill_first(page, USER_SEL, creds["username"])
        self._click(page, SUBMIT)
        if page.locator(PASS_SEL + ":visible").count():
            page.locator(PASS_SEL + ":visible").first.fill(creds["password"])
            self._click(page, SUBMIT)
        self._check(page)
        return {"ok": True, "detail": page.url}

    def set_ai_label(self, platform):
        lab = site(platform).get("ai_label")
        if not lab or lab["scope"] != "account":
            return {"ok": True, "detail": "per-post label" if lab else "site has no AI label"}
        return {"ok": False, "needs_human": "settings", "detail": f"turn on '{lab['label']}' in {lab['where']}"}

    def browse(self, platform, url):
        page = self._goto(platform, url)
        return {"ok": True, "text": re.sub(r"\s+", " ", self._check(page))[:3000], "url": page.url}

    def follow(self, platform, target):
        page = self._goto(platform, target)
        self._check(page)
        return {"ok": self._click(page, re.compile(r"(?i)^(follow|subscribe|join)$"))}

    def like(self, platform, target):
        page = self._goto(platform, target)
        self._check(page)
        return {"ok": self._click(page, re.compile(r"(?i)^(like|upvote|favorite|heart)$"))}

    def _compose(self, page, text):
        box = page.locator("[contenteditable=true]:visible, textarea:visible")
        if not box.count():
            return False
        box.first.click()
        box.first.fill(text)
        return self._click(page, POST_BTN)

    def post(self, platform, text, ai_label=True):
        page = self._goto(platform, site(platform)["home"])
        self._check(page)
        return {"ok": self._compose(page, text)}

    def reply(self, platform, target, text, ai_label=True):
        page = self._goto(platform, target)
        self._check(page)
        return {"ok": self._compose(page, text)}

    def dm(self, platform, target, text):
        page = self._goto(platform, target)
        self._check(page)
        if not self._click(page, re.compile(r"(?i)^(message|send message|chat|dm)$")):
            return {"ok": False, "detail": "no message button on that profile"}
        return {"ok": self._compose(page, text)}

    def go_live(self, platform):
        # Going live is always finished by grim in the site's own studio / OBS.
        return {"ok": False, "needs_human": "live", "detail": "open the site's live studio"}

    def close(self):
        with self._lock:
            for c in self._ctx.values():
                try:
                    c.close()
                except Exception:
                    pass
            self._ctx.clear()
            if self._browser:
                try:
                    self._browser.close()
                    self._pw.stop()
                except Exception:
                    pass
            self._browser = self._pw = None
