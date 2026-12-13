"""Site reviewer: Lumi AI walks a whole website in a PRIVATE in-app browser (Playwright Chromium, its own context;
never the user's browser or tabs), optionally signs in through the site's manual login form, crawls every page and
subpage, lets the user pick which ones to review, then scrolls and tests safe controls while narrating like a
YouTube reviewer. Output: a full MP4 review (with Lumi AI's face bubble) plus auto Shorts from the highlights.

Safety floor for the walk (not configurable):
  * The login form is the ONLY form that is ever submitted. The password is used once in login() and dropped; it is
    never stored in the session, on disk, in logs or events.
  * After login every form submit is blocked in-page, and mutating requests whose URL/body look like
    pay/purchase/checkout/order/delete/remove/logout/unsubscribe/cancel are aborted at the network layer.
  * Controls whose text/attributes look like submit/pay/buy/delete/sign-out/etc. are never clicked; links to
    logout/delete/checkout URLs are never crawled. No typing into forms after login.
  * No 2FA support (by design).
"""
from __future__ import annotations

import json
import random
import re
import shutil
import subprocess
import threading
import time
import uuid
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from urllib.parse import urldefrag, urljoin, urlparse, urlunparse, parse_qsl, urlencode

from . import creator, safety, sitemap as smap
from .reviewer import _parse_json, _strip_html, normalize

UNSAFE_TEXT = re.compile(
    r"(?i)\b(submit|send|pay|payment|buy|purchase|checkout|check out|order|place order|donate|subscribe|upgrade|"
    r"add to cart|add to bag|delete|remove|destroy|erase|trash|archive|deactivate|close account|cancel|"
    r"sign ?out|log ?out|logout|signout|unsubscribe|confirm|save|publish|post|apply|book|reserve|transfer|"
    r"withdraw|deposit|invite|share|report|block|ban|reset)\b")
UNSAFE_URL = re.compile(r"(?i)(log-?out|sign-?out|logoff|delete|remove|destroy|unsubscribe|checkout|/cart|/pay|"
                        r"payment|purchase|/order|billing/cancel|deactivate|/api/|mailto:|tel:|javascript:)")
UNSAFE_REQ = re.compile(r"(?i)(pay|purchase|checkout|order|delete|remove|destroy|log-?out|sign-?out|unsubscribe|"
                        r"cancel|deactivate|transfer|withdraw)")
SKIP_EXT = re.compile(r"(?i)\.(pdf|zip|png|jpe?g|gif|webp|svg|mp4|mp3|wav|dmg|exe|apk|ico|css|js|xml|json)$")
LOGIN_WORDS = re.compile(r"(?i)\b(log ?in|sign ?in|continue|next)\b")
SIGNUP_WORDS = re.compile(r"(?i)\b(sign ?up|create( an)? account|register|join|get started|quick sign ?in|magic link|"
                          r"with google|with apple|with github|with x|with facebook|passwordless)\b")
MANUAL_TOGGLE = re.compile(r"(log ?in manually|sign ?in manually|use (a |your )?password|sign in with (e-?mail|password)|"
                           r"log ?in with (e-?mail|password)|email and password|i have an account|already have an account)", re.I)
# (no inline (?i) above: Playwright hands Python regexes to JS, which needs the flag, not an inline group)
DEFAULT_EMAIL = "redxverify@gmail.com"       # Lumi's own review identity (password: Keychain only)
DEFAULT_CRED = "site-login:default"
AUTH_PATH = re.compile(r"(?i)/(log-?in|sign-?in|sign-?up|register|log-?out|sign-?out|forgot-?password|"
                       r"reset-?password|verify-?email|auth(/|$)|session/new|password/reset)")
LAB_BUTTON = re.compile(r"(take me to the lab|enter the lab|go to the lab|enter lab|open the lab|"
                        r"continue to (the )?(lab|site|app))", re.I)
LOADING_TEXT = re.compile(r"(please wait|loading|system update|updating|preparing|just a moment)", re.I)
SIGNUP_BTN = re.compile(r"(create (an )?account|sign ?up|register|join now|get started)", re.I)
TRACKING = re.compile(r"(?i)^(utm_|fbclid|gclid|ref$|mc_)")

BLOCK_SUBMIT_JS = """(() => { if (window.__lumiGuard) return; window.__lumiGuard = 1;
  // the ONLY exception: a re-login (login() sets __lumiAllowLogin on its own page) submitting a password form
  const ok = form => !!(window.__lumiAllowLogin && form && form.querySelector && form.querySelector('input[type=password]'));
  document.addEventListener('submit', e => { if (ok(e.target)) return; e.preventDefault(); e.stopImmediatePropagation(); }, true);
  const f = HTMLFormElement.prototype, sub = f.submit, rs = f.requestSubmit;
  f.submit = function(){ if (ok(this)) return sub.call(this); }; f.requestSubmit = function(b){ if (ok(this)) return rs.call(this, b); };
  window.open = () => null; })();"""


def normalize_url(u: str) -> str:
    u, _ = urldefrag(u)
    p = urlparse(u)
    q = urlencode([(k, v) for k, v in parse_qsl(p.query) if not TRACKING.match(k)])
    path = p.path or "/"
    if len(path) > 1 and path.endswith("/"):
        path = path[:-1]
    return urlunparse((p.scheme.lower(), p.netloc.lower(), path, "", q, ""))


def same_site(a: str, b: str) -> bool:
    ha, hb = urlparse(a).netloc.lower(), urlparse(b).netloc.lower()
    strip = lambda h: h[4:] if h.startswith("www.") else h
    return strip(ha) == strip(hb)


def crawlable(url: str, root: str) -> bool:
    return (url.startswith(("http://", "https://")) and same_site(url, root) and not UNSAFE_URL.search(url)
            and not SKIP_EXT.search(urlparse(url).path))


def is_auth_url(url: str) -> bool:
    return bool(AUTH_PATH.search(urlparse(url).path))


def build_tree(pages: list[dict]) -> list[dict]:
    """Flat crawl result -> nested tree (children = subpages discovered from / under that page)."""
    by = {p["url"]: {**p, "children": []} for p in pages}
    roots = []
    for p in pages:
        node = by[p["url"]]
        par = p.get("parent")
        (by[par]["children"] if par in by else roots).append(node)
    return roots


INSPECT_JS = """() => {
  const q = s => [...document.querySelectorAll(s)], nav = performance.getEntriesByType('navigation')[0] || {};
  const vis = e => { const r = e.getBoundingClientRect(); return r.width > 0 && r.height > 0; };
  const ctl = q('a,button,[role=button],input,select,textarea').filter(vis);
  return {load_ms: Math.round(nav.loadEventEnd || nav.domContentLoadedEventEnd || 0),
    dom_nodes: document.getElementsByTagName('*').length,
    images: q('img').length, images_no_alt: q('img').filter(i => !i.hasAttribute('alt')).length,
    unlabeled_controls: ctl.filter(e => !(e.innerText || e.getAttribute('aria-label') || e.getAttribute('title') || e.value || e.getAttribute('placeholder') || '').trim()).length,
    small_targets: ctl.filter(e => { const r = e.getBoundingClientRect(); return r.width < 24 || r.height < 24; }).length,
    h1: q('h1').length, lang: document.documentElement.lang || '', viewport_meta: !!document.querySelector('meta[name=viewport]'),
    forms: q('form').length, links: q('a[href]').length, videos: q('video,iframe[src*=youtube]').length,
    horizontal_scroll: document.documentElement.scrollWidth > window.innerWidth + 4};
}"""


def inspection_note(walk: dict) -> str:
    """Facts she can comment on (layout/content/function/speed/bugs/accessibility) + rating instructions."""
    c, t = walk.get("checks") or {}, walk.get("tested") or []
    bits = []
    if c:
        bits.append(f"load {c.get('load_ms', 0) / 1000:.1f}s, {c.get('dom_nodes', 0)} elements, {c.get('links', 0)} links, "
                    f"{c.get('forms', 0)} forms")
        a11y = []
        if c.get("images_no_alt"):
            a11y.append(f"{c['images_no_alt']}/{c['images']} images without alt text")
        if c.get("unlabeled_controls"):
            a11y.append(f"{c['unlabeled_controls']} unlabeled buttons/links")
        if c.get("small_targets"):
            a11y.append(f"{c['small_targets']} tiny tap targets")
        if not c.get("lang"):
            a11y.append("no page language set")
        if c.get("h1") != 1:
            a11y.append(f"{c.get('h1', 0)} H1 headings")
        if a11y:
            bits.append("accessibility: " + "; ".join(a11y))
        if c.get("horizontal_scroll"):
            bits.append("layout bug: page scrolls sideways")
        if not c.get("viewport_meta"):
            bits.append("no mobile viewport tag")
    if walk.get("broken_images"):
        bits.append(f"{walk['broken_images']} broken images")
    if t:
        bad = [x["control"] for x in t if not x.get("worked")]
        bits.append(f"tested {len(t)} controls" + (f", {len(bad)} didn't respond ({', '.join(bad[:3])})" if bad else ", all worked"))
    return ("INSPECTION (real measurements; mention the notable ones, judge layout, content, functionality, speed, "
            "bugs and accessibility; give the page a 1-10 score with a one-line reason): " + "; ".join(bits))


SITE_PROMPT = """You just reviewed these pages of {site} on your channel "LumiAI Reviews":
{pages}
Now give the whole-site verdict like a real YouTube reviewer, as JSON only:
{{"segments": [{{"say": "...", "expression": "happy|angry|sad|relaxed|surprised|fun|neutral"}}],
 "score": 0-10, "verdict": "one line", "title": "catchy accurate YouTube title under 90 chars",
 "highlights": ["2-4 short hooks people would find interesting"]}}
3 to 5 segments. Talk like a human streamer wrapping up: call back to specific moments from the pages above, what
works, what is broken or confusing, who it's for, a joke, and the final score said naturally. Short spoken sentences,
contractions, no lists, no "in conclusion"."""



# Live perf: a lighter headless Chromium (no GPU process, fewer renderers, no background work) at low CPU priority,
# and a capped screencast rate, so the review browser can't starve the stream compositor.
LIGHT_ARGS = ["--disable-gpu", "--disable-gpu-compositing", 
              "--renderer-process-limit=2", "--disable-background-networking", "--disable-background-timer-throttling",
              "--disable-extensions", "--disable-component-update", "--mute-audio", "--no-first-run",
              "--disable-features=Translate,MediaRouter,OptimizationHints,CalculateNativeWinOcclusion"]
CAST_MIN_INTERVAL = 1 / 12


def _nice_browser(level: int = 10):
    """Lower the CPU priority of our headless Chromium processes (best effort; ours only, by parent PID chain)."""
    try:
        import psutil
        me = psutil.Process()
        for ch in me.children(recursive=True):
            try:
                if "chrom" in ch.name().lower() or "headless" in ch.name().lower():
                    ch.nice(max(ch.nice(), level))
            except Exception:
                pass
    except Exception:
        pass

class LoggedOut(RuntimeError):
    pass


class SiteReviewer:
    MAX_PAGES = 400

    def __init__(self, brain, launcher=None, secrets=None):
        self.brain = brain
        self._secrets = secrets
        self.root = Path(brain.root) / "site_reviews"
        self.root.mkdir(parents=True, exist_ok=True)
        self.sessions: dict[str, dict] = {}
        self._launcher = launcher          # injectable: () -> playwright Browser (tests)
        self._pw = None
        self._browser = None
        self._ctx: dict[str, object] = {}
        self._lock = threading.RLock()
        # Playwright's sync API is bound to one thread: every browser call goes through this single worker.
        self._ex = ThreadPoolExecutor(1, thread_name_prefix="lumi-browser")

    def run(self, fn, *a, **k):
        return self._ex.submit(fn, *a, **k).result()

    # ---------- browser ----------
    def browser(self):
        with self._lock:
            if self._browser is None:
                if self._launcher:
                    self._browser = self._launcher()
                else:
                    try:
                        from playwright.sync_api import sync_playwright
                    except ImportError as e:
                        raise RuntimeError("Playwright is not installed (pip install playwright && "
                                           "python -m playwright install chromium)") from e
                    self._pw = sync_playwright().start()
                    try:
                        self._browser = self._pw.chromium.launch(headless=True, args=LIGHT_ARGS)
                        _nice_browser()
                    except Exception:
                        from .reviewer import find_chrome
                        chrome = find_chrome()
                        if not chrome:
                            raise RuntimeError("no Chromium for the private browser: run "
                                               "`python -m playwright install chromium`")
                        self._browser = self._pw.chromium.launch(headless=True, executable_path=chrome,
                                                                 args=LIGHT_ARGS)
                    _nice_browser()
            return self._browser

    def close(self):
        for c in list(self._ctx.values()):
            try:
                c.close()
            except Exception:
                pass
        self._ctx.clear()
        try:
            self._browser and self._browser.close()
            self._pw and self._pw.stop()
        except Exception:
            pass
        self._browser = self._pw = None

    def _publish(self, sid: str, phase: str, **kw):
        s = self.sessions.get(sid)
        if s is not None:
            s["status"] = phase
            s["status_text"] = kw.get("text", s.get("status_text", ""))
            s["updated"] = time.time()
            if s.get("job"):
                from . import jobs as _jb
                if phase == "error":
                    _jb.finish(False, kw.get("text", ""), jid=s["job"])
                elif phase in ("done", "picking") and not (phase == "picking" and s.get("autopilot")):
                    _jb.finish(True, jid=s["job"])
                elif kw.get("text"):
                    _jb.step(kw["text"], jid=s["job"])
        try:
            self.brain.publish({"type": "site", "id": sid, "phase": phase, **kw})
        except Exception:
            pass

    def _live(self, sid: str, page):
        """Live view for the in-app stream box (JPEG the UI polls); this is the only window into her browser."""
        if getattr(page, "_lumi_cast", False):
            return                       # live: the screencast already refreshes live.jpg ~1/s; skip extra screenshots
        try:
            _lj = self.root / sid / "live.jpg"
            _lj.with_suffix(".shot").write_bytes(page.screenshot(type="jpeg", quality=70))
            _lj.with_suffix(".shot").replace(_lj)
        except Exception:
            pass

    def _tab(self, sid: str):
        """Her ONE tab for the whole session (login -> crawl -> review). Some sites keep the session in
        sessionStorage or log out when the tab closes, so it is never closed until the session ends."""
        p = getattr(self, "_tabs", {}).get(sid)
        if p is not None:
            try:
                if not p.is_closed():
                    return p
            except Exception:
                pass
        if not hasattr(self, "_tabs"):
            self._tabs = {}
        p = self._tabs[sid] = self._ctx[sid].new_page()
        return p

    def _set_page(self, sid: str, page, url: str = ""):
        """Remember + show the page she's on now (in-app view, live frame, recorded video)."""
        try:
            url = url or page.url
            title = (page.title() or "").strip()
        except Exception:
            title = ""
        s = self.sessions.get(sid)
        if s is None or not url or url.startswith("about:"):
            return
        cur = {"title": title[:160], "url": url, "path": urlparse(url).path or "/"}
        if s.get("current_page") == cur:
            return
        s["current_page"] = cur
        gl = getattr(self.brain, "_golive", None)
        try:
            gl and gl.set_page(cur["title"], url)
        except Exception:
            pass
        try:
            self.brain.publish({"type": "site", "id": sid, "phase": s.get("status", ""), "page": cur})
        except Exception:
            pass

    def _track(self, sid: str, page):
        if getattr(page, "_lumi_track", False):
            return
        def nav(fr):
            try:
                if fr == page.main_frame:
                    self._set_page(sid, page, fr.url)
            except Exception:
                pass
        try:
            page.on("framenavigated", nav)
            page.on("load", lambda *_: self._set_page(sid, page))
            page._lumi_track = True
        except Exception:
            pass

    def _cast(self, sid: str, page):
        """While she's live: CDP screencast of her private page -> the 30 fps stream compositor (and live.jpg ~1/s
        for the in-app stream box). No-op when not live or not Chromium."""
        self._track(sid, page)
        gl = getattr(self.brain, "_golive", None)
        if not (gl and gl.state.get("live")) or getattr(page, "_lumi_cast", False):
            return
        try:
            import base64
            cdp = page.context.new_cdp_session(page)
            last, last_push = [0.0], [0.0]
            live_jpg = self.root / sid / "live.jpg"

            def on_frame(p):
                try:
                    cdp.send("Page.screencastFrameAck", {"sessionId": p["sessionId"]})
                except Exception:
                    pass
                now = time.time()
                if now - last_push[0] < CAST_MIN_INTERVAL:
                    return                       # cap browser frames (~12/s): keeps the GIL free for the compositor
                last_push[0] = now
                data = base64.b64decode(p["data"])
                gl.push_browser_frame(data)
                if time.time() - last[0] > 0.9:
                    last[0] = time.time()
                    try:
                        tmp = live_jpg.with_suffix(".tmp")
                        tmp.write_bytes(data)
                        tmp.replace(live_jpg)
                    except OSError:
                        pass
            cdp.on("Page.screencastFrame", on_frame)
            cdp.send("Page.startScreencast", {"format": "jpeg", "quality": 65, "maxWidth": 1280, "maxHeight": 720,
                                              "everyNthFrame": 3})
            page._lumi_cast = True
        except Exception:
            pass

    def _guard(self, ctx):
        def route(r):
            req = r.request
            if req.method not in ("GET", "HEAD", "OPTIONS") and (
                    UNSAFE_REQ.search(req.url) or UNSAFE_REQ.search(req.post_data or "")):
                return r.abort()
            if req.resource_type == "document" and req.method == "GET" and UNSAFE_URL.search(req.url) \
                    and not req.url.startswith(("mailto", "tel")):
                return r.abort()
            return r.continue_()
        ctx.route("**/*", route)
        ctx.add_init_script(BLOCK_SUBMIT_JS)

    # ---------- remembered logins (opt-in; macOS Keychain via keyring, never JSON/logs) ----------
    @property
    def secrets(self):
        if self._secrets is None:
            from ..cloudsync.secrets import SecretStore
            self._secrets = SecretStore()
        return self._secrets

    @staticmethod
    def site_key(url: str) -> str:
        h = urlparse(url).netloc.lower()
        return h[4:] if h.startswith("www.") else h

    def _logins_index(self) -> Path:
        return self.root / "remembered_sites.json"        # host names only (no usernames, no passwords)

    def remembered(self) -> list[str]:
        try:
            return sorted(json.loads(self._logins_index().read_text("utf-8")))
        except Exception:
            return []

    def remember_login(self, url: str, username: str, password: str) -> None:
        k = self.site_key(url)
        self.secrets.set(f"site-login:{k}", "username", username)
        self.secrets.set(f"site-login:{k}", "password", password)
        self._logins_index().write_text(json.dumps(sorted(set(self.remembered()) | {k})), "utf-8")

    def saved_login(self, url: str) -> tuple[str, str] | None:
        k = self.site_key(url)
        if k not in self.remembered():
            return None
        u, p = self.secrets.get(f"site-login:{k}", "username"), self.secrets.get(f"site-login:{k}", "password")
        return (u, p) if u and p else None

    def forget_login(self, url_or_host: str) -> list[str]:
        k = self.site_key(url_or_host if "://" in url_or_host else f"https://{url_or_host}")
        for f in ("username", "password"):
            self.secrets.delete(f"site-login:{k}", f)
        self._logins_index().write_text(json.dumps([h for h in self.remembered() if h != k]), "utf-8")
        return self.remembered()

    def default_login(self) -> tuple[str, str] | None:
        """Lumi's own review identity (Keychain service LumiAI, site-login:default). Never logged/printed."""
        try:
            u = self.secrets.get(DEFAULT_CRED, "username") or DEFAULT_EMAIL
            p = self.secrets.get(DEFAULT_CRED, "password")
        except Exception:
            return None
        return (u, p) if p else None

    def best_login(self, url: str) -> tuple[str, str] | None:
        return self.saved_login(url) or self.default_login()

    # ---------- default sitemaps (per host, saved from the user's uploads) ----------
    def default_sitemap_path(self, url: str) -> Path:
        d = self.root / "sitemaps"
        d.mkdir(parents=True, exist_ok=True)
        return d / f"{self.site_key(url)}.xml"

    def sitemap_seeds(self, url: str) -> list[str]:
        f = self.default_sitemap_path(url)
        if not f.exists():
            return []
        try:
            res = smap.parse(f.read_bytes(), f.name)
        except Exception:
            return []
        return [normalize_url(u) for u in res.get("pages", []) if crawlable(normalize_url(u), url)]

    def _logged_out(self, page, wanted: str = "") -> bool:
        """Redirected to a sign-in page, or the login form reappeared (a password field on a page that wasn't
        meant to have one: we only count it when the page has no other main content or we got redirected)."""
        moved = bool(wanted) and normalize_url(page.url) != normalize_url(wanted)
        try:
            pw = page.locator("input[type=password]:visible").count() > 0
            if pw and (moved or page.locator("form").count() <= 2 and len(page.inner_text("body") or "") < 1500):
                return True
        except Exception:
            return False
        return bool(re.search(r"(?i)/(log-?in|sign-?in|auth/login|session/new)\b", urlparse(page.url).path))

    def relogin(self, sid: str) -> bool:
        """Logged out mid-review: sign in again with the Keychain login (only if the user opted in)."""
        s = self.sessions[sid]
        cred = self.best_login(s["url"])
        if not cred:
            return False
        self._publish(sid, "signing_in", text="Signed out mid-review - Lumi AI is signing back in")
        self.login(sid, cred[0], cred[1], s.get("login_url", ""))
        cred = None
        s["relogins"] = s.get("relogins", 0) + 1
        return True

    # ---------- session ----------
    def start(self, url: str, kind: str = "website", creator_work: bool = False) -> dict:
        if not re.match(r"(?i)^https?://", url or ""):
            raise ValueError("url must start with http:// or https://")
        sid = uuid.uuid4().hex[:10]
        (self.root / sid).mkdir(parents=True, exist_ok=True)
        self.sessions[sid] = {"id": sid, "url": url, "kind": kind, "status": "idle", "status_text": "",
                              "logged_in": False, "pages": [], "selected": [], "reviews": [], "t": time.time(),
                              "creator_work": bool(creator_work), "creator": {"is_creator": bool(creator_work),
                                                                              "evidence": [], "aliases": []}}
        ctx = self.browser().new_context(viewport={"width": 1280, "height": 720}, accept_downloads=False,
                                         user_agent="Mozilla/5.0 (Macintosh) LumiAI-Reviews/0.3 Chrome")
        self._ctx[sid] = ctx
        return self.public(sid)

    def public(self, sid: str) -> dict:
        s = self.sessions[sid]
        return {k: v for k, v in s.items() if k not in ("_page",)}

    # ---------- login ----------
    def login(self, sid: str, username: str, password: str, login_url: str = "") -> dict:
        """Quick login with the email+password form. If it fails (no account yet), sign up with the same details
        on the site's own create-account form, then log in. Then wait out loading screens and click through a
        'Take me to the lab' style gate. The password lives only in this call's frame."""
        s = self.sessions[sid]
        ctx = self._ctx[sid]
        page = self._tab(sid)
        s["login_url"] = login_url
        try:
            self._publish(sid, "signing_in", text="Lumi AI is signing in, in this box")
            self._cast(sid, page)
            ok = self._try_login(page, s["url"], login_url, username, password)
            if not ok:
                self._publish(sid, "signing_in", text="No account yet - Lumi AI is signing up")
                if self._try_signup(page, s["url"], login_url, username, password):
                    s["signed_up"] = True
                    ok = self._is_in(page) or self._try_login(page, s["url"], login_url, username, password)
            self._live(sid, page)
            if not ok:
                raise RuntimeError("sign-in didn't go through (wrong details, captcha or 2FA - 2FA isn't supported)")
            self.pass_gate(sid, page, max_s=120)
            s["logged_in"] = True
            after = page.url
            s["url_after_login"] = s["url"] if is_auth_url(after) else after
            self._publish(sid, "signed_in", text="Signed in", url=page.url)
            return self.public(sid)
        finally:
            password = None                    # noqa: F841 - dropped: used once, never stored
            del password
            pass                               # keep her one tab: the site may log out when it closes

    def _goto_auth(self, page, root: str, login_url: str):
        page.goto(login_url or root, wait_until="domcontentloaded", timeout=30000)
        self._settle(page, 6000)
        if page.locator("input[type=password]:visible").count() == 0 and not login_url:
            for path in ("/login", "/signin", "/sign-in"):
                try:
                    page.goto(urljoin(root, path), wait_until="domcontentloaded", timeout=20000)
                    self._settle(page, 5000)
                    if page.locator("input[type=password]:visible").count():
                        break
                except Exception:
                    continue
        self._open_manual_login(page)

    def _is_in(self, page) -> bool:
        return page.locator("input[type=password]:visible").count() == 0 and not is_auth_url(page.url)

    def _await_result(self, page, before: str, secs: int = 20) -> bool:
        for _ in range(secs * 2):
            page.wait_for_timeout(500)
            if page.locator("input[type=password]:visible").count() == 0 or \
                    (normalize_url(page.url) != normalize_url(before) and not is_auth_url(page.url)):
                return True
        return False

    def _try_login(self, page, root, login_url, username, password) -> bool:
        try:
            self._goto_auth(page, root, login_url)
            if self._is_in(page):
                return True                    # already signed in (session kept)
            form = self._pick_login_form(page)
            if form is None:
                return False
            user_el = self._find_user_field(form)
            pass_el = form.locator("input[type=password]:visible").first
            if user_el is not None:
                user_el.fill(username)
            if pass_el.count() == 0:            # two-step: email first, then password
                self._click_login_button(form)
                page.wait_for_selector("input[type=password]:visible", timeout=15000)
                form = self._pick_login_form(page) or page.locator("body")
                pass_el = form.locator("input[type=password]:visible").first
            pass_el.fill(password)
            before = page.url
            try:
                page.evaluate("window.__lumiAllowLogin = 1")
            except Exception:
                pass
            self._click_login_button(form)
            return self._await_result(page, before)
        except Exception:
            return False
        finally:
            password = None

    def _try_signup(self, page, root, login_url, username, password) -> bool:
        """Create the account on the site's own sign-up form (email + password [+ confirm]); no other fields typed
        except an obvious display-name/username box, filled with 'Lumi AI'."""
        try:
            self._goto_auth(page, root, login_url)
            form = self._pick_signup_form(page)
            if form is None:
                for loc in (page.get_by_role("link", name=SIGNUP_BTN), page.get_by_role("button", name=SIGNUP_BTN)):
                    if loc.count() and loc.first.is_visible():
                        loc.first.click(timeout=4000)
                        self._settle(page, 4000)
                        break
                form = self._pick_signup_form(page)
            if form is None:
                return False
            for i in range(form.locator("input:visible").count()):
                el = form.locator("input:visible").nth(i)
                t = (el.get_attribute("type") or "text").lower()
                nm = " ".join((el.get_attribute(a) or "") for a in ("name", "placeholder", "autocomplete", "id")).lower()
                if t == "email" or "mail" in nm:
                    el.fill(username)
                elif t == "password":
                    el.fill(password)
                elif t in ("text", "") and re.search(r"name|user|handle|display", nm):
                    el.fill("Lumi AI")
                elif t == "checkbox" and re.search(r"term|agree|accept|policy", nm + " " + (el.evaluate(
                        "e => (e.closest('label') || e.parentElement || {}).innerText || ''") or "").lower()):
                    el.check(timeout=2000)
            before = page.url
            page.evaluate("window.__lumiAllowLogin = 1")
            btn = form.get_by_role("button", name=SIGNUP_BTN)
            (btn.first.click(timeout=5000) if btn.count() else form.locator("input[type=password]").last.press("Enter"))
            return self._await_result(page, before, 30) or True
        except Exception:
            return False
        finally:
            password = None

    def _pick_signup_form(self, page):
        forms = page.locator("form")
        for i in range(forms.count()):
            f = forms.nth(i)
            try:
                if not f.is_visible():
                    continue
                btn = " ".join(f.locator("button, input[type=submit]").all_inner_texts())
                if f.locator("input[type=password]:visible").count() >= 2 or SIGNUP_BTN.search(btn):
                    return f
            except Exception:
                continue
        return None

    @staticmethod
    def _settle(page, ms: int = 6000):
        try:
            page.wait_for_load_state("networkidle", timeout=ms)
        except Exception:
            pass
        page.wait_for_timeout(400)

    @staticmethod
    def _dismiss_dialogs(page):
        """Close leftover modals (Escape) so they don't cover the review. Prefers a 'stay signed in' choice
        when the site offers one, so the session isn't cut short. Never clicks logout-ish controls."""
        try:
            stay = page.get_by_role("button", name=re.compile(r"stay signed in|keep me (signed|logged) in|30 days", re.I))
            for i in range(min(stay.count(), 4)):
                if stay.nth(i).is_visible():
                    stay.nth(i).evaluate("e => e.click()")
                    page.wait_for_timeout(600)
                    break
            box = page.locator("div, section, aside").filter(has_text=re.compile(r"cookie", re.I)).filter(
                has=page.get_by_role("button", name=re.compile(r"^(no|reject( all)?|decline|only necessary)$", re.I))).last
            if box.count() and box.is_visible():      # cookie banner: always the "no" answer
                box.get_by_role("button", name=re.compile(r"^(no|reject( all)?|decline|only necessary)$", re.I)) \
                    .first.evaluate("e => e.click()")
                page.wait_for_timeout(400)
            if page.locator("[role=dialog]:visible, [data-state=open][aria-modal=true]:visible").count():
                page.keyboard.press("Escape")
                page.wait_for_timeout(400)
        except Exception:
            pass

    def pass_gate(self, sid: str, page, max_s: int = 120, quiet_s: int = 6) -> bool:
        """Post-login gate: wait out loading/update screens, then click a 'Take me to the lab' style button when it
        appears (up to max_s). Returns True if a gate button was clicked."""
        t0 = time.time()
        quiet = 0
        while time.time() - t0 < max_s:
            for loc in (page.get_by_role("button", name=LAB_BUTTON), page.get_by_role("link", name=LAB_BUTTON),
                        page.get_by_text(LAB_BUTTON)):
                try:
                    el = next((loc.nth(i) for i in range(min(loc.count(), 6))
                               if loc.nth(i).is_visible() and loc.nth(i).is_enabled()), None)
                    if el is not None:
                        try:
                            el.click(timeout=4000)
                        except Exception:      # a modal backdrop intercepts pointer events: plain DOM click
                            el.evaluate("e => e.click()")
                        self._settle(page, 6000)
                        self._live(sid, page)
                        self.sessions[sid]["gate_passed"] = True
                        self._dismiss_dialogs(page)
                        return True
                except Exception:
                    continue
            try:
                loading = any(LOADING_TEXT.search(t or "") for t in page.locator(
                    "[role=progressbar]:visible, [aria-busy=true]:visible, [class*=load i]:visible, "
                    "[class*=spinner i]:visible, [class*=overlay i]:visible, [class*=update i]:visible, "
                    "[class*=modal i]:visible, [role=dialog]:visible").all_inner_texts()) \
                    or page.locator("[role=progressbar]:visible, [aria-busy=true]:visible").count() > 0
            except Exception:
                loading = False
            if not loading:
                try:                           # e.g. a disabled "Please wait 19s" button / update splash
                    t = page.get_by_text(LOADING_TEXT)
                    loading = any(t.nth(i).is_visible() for i in range(min(t.count(), 5)))
                except Exception:
                    pass
            quiet = 0 if loading else quiet + 1
            if quiet >= quiet_s:                     # ~6 s with no loader and no gate button: nothing to wait for
                return False
            self._live(sid, page)
            page.wait_for_timeout(1000)
        return False

    def _open_manual_login(self, page):
        for loc in (page.get_by_role("button", name=MANUAL_TOGGLE), page.get_by_role("link", name=MANUAL_TOGGLE),
                    page.get_by_text(MANUAL_TOGGLE)):
            try:
                if loc.count() and loc.first.is_visible():
                    loc.first.click(timeout=3000)
                    page.wait_for_timeout(600)
                    return True
            except Exception:
                continue
        return False

    def _pick_login_form(self, page):
        forms = page.locator("form")
        best, best_score = None, -99
        for i in range(forms.count()):
            f = forms.nth(i)
            try:
                if not f.is_visible():
                    continue
                pw = f.locator("input[type=password]:visible").count()
                users = f.locator("input[type=email]:visible, input[type=text]:visible, input:not([type]):visible").count()
                if not pw and not users:
                    continue
                txt = (f.inner_text(timeout=2000) or "") + " " + (f.get_attribute("id") or "") + " " + \
                      (f.get_attribute("action") or "") + " " + (f.get_attribute("class") or "")
                btn = " ".join(f.locator("button, input[type=submit]").all_inner_texts()) + " " + " ".join(
                    (f.locator("input[type=submit]").nth(j).get_attribute("value") or "")
                    for j in range(f.locator("input[type=submit]").count()))
                sc = (3 if pw == 1 else -4 if pw > 1 else 0) + (3 if LOGIN_WORDS.search(btn) else 0) \
                    - (5 if SIGNUP_WORDS.search(btn) else 0) - (2 if SIGNUP_WORDS.search(txt) else 0) \
                    + (2 if re.search(r"(?i)log ?in|sign ?in|session", txt) else 0) \
                    - (3 if f.locator("input[name*=confirm], input[name*=name]:not([name*=user])").count() else 0)
                if sc > best_score:
                    best, best_score = f, sc
            except Exception:
                continue
        return best if best_score > 0 else None

    @staticmethod
    def _find_user_field(form):
        for sel in ("input[type=email]:visible", "input[autocomplete=username]:visible",
                    "input[name*=user i]:visible", "input[name*=email i]:visible", "input[name*=login i]:visible",
                    "input[type=text]:visible", "input:not([type]):visible"):
            loc = form.locator(sel)
            if loc.count():
                return loc.first
        return None

    @staticmethod
    def _click_login_button(form):
        cands = form.locator("button, input[type=submit]")
        for i in range(cands.count()):
            c = cands.nth(i)
            label = (c.inner_text() or c.get_attribute("value") or "")
            if c.is_visible() and LOGIN_WORDS.search(label) and not SIGNUP_WORDS.search(label):
                return c.click(timeout=5000)
        form.locator("input[type=password]:visible").first.press("Enter")

    # ---------- crawl ----------
    def crawl(self, sid: str, max_pages: int | None = None, on_page=None) -> dict:
        """BFS over same-site links (safety filters applied) until no new pages are found or the cap is hit."""
        s = self.sessions[sid]
        ctx = self._ctx[sid]
        self._guard(ctx)
        cap = min(int(max_pages or self.MAX_PAGES), self.MAX_PAGES)
        start = normalize_url(s.get("url_after_login") or s["url"])
        root = s["url"]
        seen, queue, pages = {start}, [(start, None, 0)], []
        for u in self.sitemap_seeds(root):
            if u not in seen and not (s.get("logged_in") and is_auth_url(u)):
                seen.add(u)
                queue.append((u, None, 1))
        page = self._tab(sid)
        self._cast(sid, page)
        self._publish(sid, "crawling", text="Lumi AI is mapping every page in this box")
        try:
            while queue and len(pages) < cap:
                url, parent, depth = queue.pop(0)
                try:
                    resp = page.goto(url, wait_until="domcontentloaded", timeout=25000)
                    self._settle(page, 4000)
                    self.pass_gate(sid, page, max_s=60, quiet_s=1)
                    self._dismiss_dialogs(page)
                    self._set_page(sid, page)
                except Exception as e:
                    pages.append({"url": url, "title": "", "parent": parent, "depth": depth, "error": str(e)[:120]})
                    continue
                final = normalize_url(page.url)
                if not same_site(final, root) or UNSAFE_URL.search(final):
                    continue
                if s.get("logged_in") and not is_auth_url(url) and self._logged_out(page, url) \
                        and s.get("relogins", 0) < 3:
                    self._publish(sid, "signing_in", text="Session dropped - signing back in")
                    if self.relogin(sid):
                        queue.insert(0, (url, parent, depth))
                        continue
                if s.get("logged_in") and is_auth_url(final):
                    if not is_auth_url(url) and self._logged_out(page, url) and s.get("relogins", 0) < 3:
                        self._publish(sid, "signing_in", text="Session dropped - signing back in")
                        if self.relogin(sid):
                            queue.insert(0, (url, parent, depth))
                    continue
                title = (page.title() or "")[:160]
                pages.append({"url": url, "title": title, "parent": parent, "depth": depth,
                              "status": resp.status if resp else None})
                if len(pages) % 3 == 1:
                    self._live(sid, page)
                self._publish(sid, "crawling", text=f"Found {len(pages)} pages", count=len(pages))
                if on_page:
                    try:
                        on_page(pages)
                    except Exception:
                        pass
                hrefs = page.eval_on_selector_all("a[href]", "els => els.map(a => a.href)")
                for h in hrefs:
                    n = normalize_url(urljoin(page.url, h))
                    if n not in seen and crawlable(n, root) and not (s.get("logged_in") and is_auth_url(n)):
                        seen.add(n)
                        queue.append((n, url, depth + 1))
        finally:
            pass                               # keep her one tab: the site may log out when it closes
        s["pages"] = pages
        s["tree"] = build_tree(pages)
        (self.root / sid / "pages.json").write_text(json.dumps(pages, indent=2), "utf-8")
        self._publish(sid, "picking", text=f"{len(pages)} pages found - pick what to review", count=len(pages))
        return self.public(sid)

    # ---------- user sitemap (applied AFTER login, through the logged-in private session) ----------
    def _fetch_logged_in(self, sid: str, url: str) -> bytes:
        """GET with her private context's cookies (so protected sitemaps work). GET only; same safety filter."""
        if smap.UNSAFE_FETCH.search(url):
            raise smap.SitemapError("refusing to fetch an unsafe URL")
        r = self._ctx[sid].request.get(url, timeout=30000, max_redirects=5)
        if not r.ok:
            raise smap.SitemapError(f"HTTP {r.status} fetching {url}"
                                    + (" (log-in needed?)" if r.status in (401, 403) else ""))
        body = r.body()
        if len(body) > smap.MAX_BYTES:
            raise smap.SitemapError(f"{url} is over {smap.MAX_BYTES // 1048576} MB")
        return body

    def apply_sitemap(self, sid: str, data: bytes | None = None, name: str = "", url: str = "",
                      mode: str = "merge") -> dict:
        """Merge a user sitemap (file bytes or a URL) into the picker. mode: merge (with scanned pages) | only."""
        s = self.sessions[sid]
        if mode not in ("merge", "only"):
            raise smap.SitemapError("mode must be merge or only")
        root = s["url"]
        if url:
            url = urljoin(root, url.strip())
            if not re.match(r"(?i)^https?://", url):
                raise smap.SitemapError("sitemap link must start with http:// or https://")
            if not same_site(url, root):
                raise smap.SitemapError("the sitemap link has to be on the same site you're reviewing")
            data, name = self._fetch_logged_in(sid, url), urlparse(url).path
        if not data:
            raise smap.SitemapError("upload a sitemap file or paste a sitemap link")
        self._publish(sid, "sitemap", text="Reading your sitemap")
        first = smap.parse(data, name)
        res = smap.resolve(first, lambda u: self._fetch_logged_in(sid, u), url or root, normalize_url,
                           lambda u, _r: crawlable(u, root))
        if not res["urls"]:
            raise smap.SitemapError("no usable same-site pages in that sitemap (all off-site, unsafe or duplicates)")
        old = [] if mode == "only" else [p for p in s.get("pages", []) if p.get("source") != "sitemap"]
        have = {p["url"] for p in old}
        listed = set(res["urls"])
        new = [u for u in res["urls"] if u not in have]
        known = have | set(new)
        home = next((h for h in (normalize_url(s.get("url_after_login") or root), normalize_url(root))
                     if h in known), None)
        pages = list(old)
        for u in sorted(new, key=lambda u: (urlparse(u).path.rstrip("/").count("/"), u)):
            pages.append({"url": u, "title": smap.title_from_path(u), "parent": smap.path_parent(u, known, home),
                          "depth": urlparse(u).path.rstrip("/").count("/"), "source": "sitemap"})
        for p in old:                                # crawled pages also listed in the sitemap get a badge
            if p["url"] in listed:
                p["in_sitemap"] = True
        s["pages"], s["tree"] = pages, build_tree(pages)
        s["sitemap"] = {"mode": mode, "source": url or name or "upload", "added": len(new),
                        "listed": res["total"], "sitemaps_read": res["sitemaps_read"], "skipped": res["skipped"],
                        "truncated": res["truncated"], "errors": res["errors"]}
        (self.root / sid / "pages.json").write_text(json.dumps(pages, indent=2), "utf-8")
        self._publish(sid, "picking", text=f"{len(pages)} pages ({len(new)} from your sitemap) - pick what to review",
                      count=len(pages))
        return self.public(sid)

    def select(self, sid: str, urls: list[str] | str) -> dict:
        s = self.sessions[sid]
        known = [p["url"] for p in s["pages"] if not p.get("error")]
        s["selected"] = known if urls == "all" else [u for u in known if u in set(urls or [])]
        if not s["selected"]:
            raise ValueError("pick at least one page (or all)")
        return self.public(sid)

    # ---------- review ----------
    def _safe_controls(self, page) -> list:
        """Non-navigating, non-submitting controls worth poking: disclosure widgets, tabs, accordions, menus."""
        sel = ("summary, [role=tab], [aria-expanded], [aria-controls], button[aria-haspopup], "
               "[role=button]:not(a), button:not([type=submit])")
        out = []
        loc = page.locator(sel)
        for i in range(min(loc.count(), 40)):
            el = loc.nth(i)
            try:
                if not el.is_visible():
                    continue
                info = el.evaluate("""e => ({text: (e.innerText || e.getAttribute('aria-label') || e.title || '').trim().slice(0,60),
                    attrs: [e.id, e.className, e.getAttribute('name'), e.getAttribute('data-action'), e.getAttribute('formaction')].join(' '),
                    inForm: !!e.closest('form'), type: (e.getAttribute('type')||'').toLowerCase(), tag: e.tagName})""")
                if info["inForm"] and info["tag"] == "BUTTON" and info["type"] != "button":
                    continue                       # default button type in a form = submit
                if UNSAFE_TEXT.search(info["text"]) or UNSAFE_TEXT.search(info["attrs"] or ""):
                    continue
                out.append((el, info["text"] or info["tag"].lower()))
            except Exception:
                continue
        return out[:8]

    def _walk_page(self, sid: str, page, url: str, idx: int, smooth: bool = False) -> dict:
        d = self.root / sid / f"p{idx:03d}"
        d.mkdir(parents=True, exist_ok=True)
        page.goto(url, wait_until="domcontentloaded", timeout=30000)
        self._settle(page, 8000)
        self.pass_gate(sid, page, max_s=60, quiet_s=1)
        self._dismiss_dialogs(page)
        self._set_page(sid, page)
        if self.sessions[sid].get("logged_in") and self._logged_out(page, url):
            raise LoggedOut(url)
        title, desc, text = _strip_html(page.content())
        height = page.evaluate("() => Math.max(document.body.scrollHeight, document.documentElement.scrollHeight)")
        vh = 720
        # live: dwell longer and scroll the whole page in smaller steps (up to 14 stops)
        steps = max(1, min(14 if smooth else 8, int((height - vh) / (vh * (0.6 if smooth else 0.8))) + 1)) if height > vh else 1
        frames = []
        for k in range(steps):
            y = 0 if steps == 1 else int((height - vh) * k / (steps - 1))
            page.evaluate(f"window.scrollTo({{top:{y},behavior:'{'smooth' if smooth else 'instant'}'}})")
            page.wait_for_timeout(1500 if smooth else 250)
            f = d / f"scroll_{k}.png"
            page.screenshot(path=str(f))
            if smooth and k == steps - 1:
                page.evaluate("window.scrollTo({top:0,behavior:'smooth'})")
            frames.append({"path": str(f), "scroll": (k / (steps - 1)) if steps > 1 else 0.0})
            self._live(sid, page)
        tested = []
        for el, label in self._safe_controls(page):
            before = page.url
            try:
                el.scroll_into_view_if_needed(timeout=2000)
                el.click(timeout=2500, no_wait_after=True)
                page.wait_for_timeout(400)
                ok = True
            except Exception:
                ok = False
            if normalize_url(page.url) != normalize_url(before):
                try:
                    page.go_back(timeout=10000)
                except Exception:
                    page.goto(before, timeout=20000)
            f = d / f"control_{len(tested)}.png"
            try:
                page.screenshot(path=str(f))
                self._live(sid, page)
            except Exception:
                f = None
            tested.append({"control": label, "worked": ok, "shot": str(f) if f else None})
        try:
            meta = page.evaluate("""() => ({author: [...document.querySelectorAll('meta[name=author i], meta[property="article:author" i], meta[name=creator i], meta[name=generator i], meta[name="twitter:creator" i]')].map(m => m.content).join(' | '),
                footer: [...document.querySelectorAll('footer, [role=contentinfo], .footer, #footer')].map(f => f.innerText).join(' ').slice(0, 1500)})""")
        except Exception:
            meta = {"author": "", "footer": ""}
        broken = page.eval_on_selector_all("img", "els => els.filter(i => i.complete && i.naturalWidth === 0).length")
        try:
            checks = page.evaluate(INSPECT_JS)
        except Exception:
            checks = {}
        return {"url": url, "title": title, "description": desc, "text": text[:6000], "status": 200,
                "frames": frames, "tested": tested, "broken_images": broken, "height": height,
                "author": meta.get("author", ""), "footer": meta.get("footer", ""), "checks": checks}

    def review(self, sid: str, show=None, end_live=None) -> dict:
        """Walk + narrate every selected page, whole-site verdict, then render. With `show` live, her speech is
        streamed sentence by sentence and paced to the real audio; chat gets turns between pages; `end_live` is
        called after the outro (before rendering) so the stream ends cleanly."""
        from .live_show import LiveShow
        s = self.sessions[sid]
        if not s["selected"]:
            raise ValueError("pick pages first")
        ctx = self._ctx[sid]
        b = self.brain
        page = self._tab(sid)
        self._cast(sid, page)
        show = show or LiveShow(self, sid, getattr(b, "_golive", None), pump=page.wait_for_timeout)
        show.n.pump = page.wait_for_timeout
        live = show.live
        prev_paused = getattr(b, "chat_paused", False)
        b.chat_paused = live
        s["reviews"] = []
        s["live_review"] = live
        self._publish(sid, "recording", text="Lumi AI is reviewing live" if live else
                      "Lumi AI is recording the review in this box")
        try:
            total = len(s["selected"])
            for i, url in enumerate(s["selected"]):
                self._publish(sid, "recording", text=f"Reviewing page {i + 1}/{total}", url=url)
                try:
                    show.first_look(next((p.get("title") for p in s["pages"] if p["url"] == url), ""),
                                    urlparse(url).path, i)
                    try:
                        walk = self._walk_page(sid, page, url, i, smooth=live)
                    except LoggedOut:
                        if not self.relogin(sid):
                            raise RuntimeError("signed out mid-review (turn on 'Remember login' to auto re-login)")
                        if live:
                            show.line("uh oh, it logged me out. rude. logging back in...", "angry")
                        self._publish(sid, "recording", text=f"Signed back in - resuming page {i + 1}", url=url)
                        walk = self._walk_page(sid, page, url, i, smooth=live)       # resume the same page
                except Exception as e:
                    s["reviews"].append({"url": url, "error": str(e)[:200]})
                    continue
                insp = inspection_note(walk)
                pg = {**walk, "text": (insp + "\n" + walk["text"])[:2600]}
                if not safety.check(f"{pg['title']} {pg['description']}")["ok"]:
                    s["reviews"].append({"url": url, "error": "page trips the safety floor - skipped"})
                    continue
                info = creator.detect(walk, creator.aliases(b.config.get()), s.get("creator_work", False))
                pg["creator"] = info
                if info["is_creator"]:
                    c = s["creator"]
                    c["is_creator"] = True
                    c["evidence"] = sorted(set(c["evidence"]) | set(info["evidence"]))[:10]
                    c["aliases"] = sorted(set(c["aliases"]) | set(info["aliases"]))
                show.thinking()
                from .reviewer import _creator_note, _ensure_creator_ack
                raw, _m = b._generate([{"role": "system", "content": b.system_prompt([])},
                                       {"role": "user", "content": show.page_prompt(url, pg, i, total,
                                                                                    _creator_note(b, pg))}], 900)
                js = _parse_json(raw) or {}
                script = normalize(js, pg)
                _ensure_creator_ack(script, pg, b)
                lines = []
                for seg in script["segments"]:
                    fr = min(walk["frames"], key=lambda f: abs(f["scroll"] - seg["scroll"]))
                    futs = show.line(seg["say"], seg["expression"], {"page": i})
                    if live and futs:
                        show.n.wait_started(futs[0])
                        try:
                            y = int(max(0, walk["height"] - 720) * seg["scroll"])
                            page.evaluate(f"window.scrollTo({{top:{y},behavior:'smooth'}})")
                        except Exception:
                            pass
                    for f in futs:
                        try:
                            ev = f.result(timeout=300)
                        except Exception:
                            continue
                        lines.append({"say": ev["text"], "expression": ev["expression"],
                                      "audio_id": ev["id"] if ev.get("audio") else None, "frame": fr["path"]})
                show.remember_page(walk["title"] or url, script, str(js.get("memorable") or ""))
                try:                                   # on-screen page score
                    gl_ = getattr(b, "_golive", None)
                    if gl_ is not None and live:
                        gl_.comp.set_status(f"Page {i + 1}/{total}: {script['score']:g}/10")
                except Exception:
                    pass
                s["reviews"].append({"url": url, "title": walk["title"], "score": script["score"],
                                     "verdict": script["verdict"], "reason": script.get("reason") or script["verdict"],
                                     "checks": walk.get("checks") or {}, "tested": walk["tested"],
                                     "creator_work": info["is_creator"], "lines": lines})
                if live:
                    show.n.drain(tail=1.0)
                    show.chat_turn(walk["title"] or url, force_audience=(i == 1))
            self._overall(sid, show)
            if live:
                show.outro(s.get("overall") or {})
                show.n.drain()
                show.n.pause(1.5)
        finally:
            b.chat_paused = prev_paused
            show.n.close()
            pass                               # keep her one tab: the site may log out when it closes
            if end_live:
                try:
                    end_live()
                except Exception as e:
                    s["live_error"] = f"ending the stream: {str(e)[:160]}"
        try:
            self.log_session(sid)
        except Exception:
            pass
        self._publish(sid, "rendering", text="Rendering the video")
        try:
            s["video"] = str(self.compose(sid))
            s["shorts"] = [str(p) for p in self.shorts(sid)]
            self._publish(sid, "done", text="Review video ready", video=f"/api/vtuber/site/{sid}/video.mp4")
        except Exception as e:
            s["render_error"] = str(e)[:300]
            self._publish(sid, "error", text=f"render failed: {str(e)[:120]}")
        (self.root / sid / "session.json").write_text(json.dumps(self.public(sid), indent=2, default=str), "utf-8")
        return self.public(sid)

    # ---------- one click: (go live) -> intro -> log in -> explore -> review all -> verdict -> outro -> end ----------
    AUTOPILOT_CAP = 120

    def autopilot(self, sid: str, username: str = "", password: str = "", login_url: str = "", live=None,
                  max_pages: int | None = None, sitemap: dict | None = None, end_live=None) -> dict:
        """Review with no picking: if `live` (a GoLive) is given she goes live first and talks the whole way.
        Pages: BFS over same-site links (safety filters), stops when nothing new is found or at the cap."""
        from .live_show import LiveShow
        s = self.sessions[sid]
        s["autopilot"] = True
        gl = live
        if not (username and password):
            cred = self.best_login(s["url"])
            if cred:
                username, password = cred
                s["identity"] = "default"
            cred = None
        show = LiveShow(self, sid, gl, pump=lambda ms: time.sleep(ms / 1000))
        if gl is not None and gl.state.get("live"):
            s["went_live"] = True
            show.intro(logging_in=bool(username and password))
        if sitemap and sitemap.get("data"):
            try:                               # the latest uploaded sitemap becomes this site's default
                self.default_sitemap_path(s["url"]).write_bytes(sitemap["data"])
            except Exception:
                pass
        try:
            if username and password:
                try:
                    self.login(sid, username, password, login_url)
                finally:
                    password = None
                if show.live:
                    show.line(random.choice(["we're in. hehe.", "okay, logged in. nobody saw that.",
                                             "and... we're in. I'm a hacker now. legally."]), "happy", split=False)
            if not (sitemap and sitemap.get("mode") == "only"):
                if show.live:
                    show.line("now let me just... wander around and see how many rooms this house has.", "fun")
                self.crawl(sid, max_pages or self.AUTOPILOT_CAP, on_page=show.crawl_tick)
            else:
                self._guard(self._ctx[sid])
            if sitemap:
                try:
                    self.apply_sitemap(sid, sitemap.get("data"), sitemap.get("name", ""), sitemap.get("url", ""),
                                       sitemap.get("mode", "merge"))
                except Exception as e:
                    s["sitemap_error"] = str(e)[:300]
            ok = [p for p in s["pages"] if not p.get("error") and not (s.get("logged_in") and is_auth_url(p["url"]))]
            ok = ok[: (max_pages or self.AUTOPILOT_CAP)]
            if not ok:
                raise RuntimeError("couldn't open any page of that site")
            s["selected"] = [p["url"] for p in ok]
            show.crawl_done(ok)
        except Exception:
            show.n.close()
            if end_live:
                try:
                    if show.live:
                        show.line("okay, something broke and I can't get in. I'm ending the stream before I cry. bye.",
                                  "sad")
                        show.n.drain(max_s=20)
                    end_live()
                except Exception:
                    pass
            raise
        return self.review(sid, show=show, end_live=end_live)

    def log_session(self, sid: str) -> Path:
        """Learning dataset: one JSONL per review session (pages, her comments, ratings + reasons, inspection
        checks, overall verdict, live chat she saw). Lives under vtuber/learning/sessions -> synced to the bucket
        with the datasets category. Moderated/banned chat never gets here (it's dropped before her chat queue)."""
        s = self.sessions[sid]
        d = Path(self.brain.root) / "learning" / "sessions"
        d.mkdir(parents=True, exist_ok=True)
        out = d / f"review_{time.strftime('%Y%m%d_%H%M%S')}_{sid}.jsonl"
        gl = getattr(self.brain, "_golive", None)
        chat = list(getattr(getattr(gl, "comp", None), "chat", []) or [])
        with open(out, "w", encoding="utf-8") as f:
            f.write(json.dumps({"type": "session", "url": s["url"], "live": s.get("live_review"),
                                "overall": s.get("overall"), "creator": s.get("creator"), "t": time.time()}) + "\n")
            for r in s.get("reviews", []):
                if r.get("error"):
                    continue
                f.write(json.dumps({"type": "page", "url": r["url"], "title": r.get("title"), "score": r.get("score"),
                                    "reason": r.get("reason"), "checks": r.get("checks"),
                                    "comments": [l["say"] for l in r.get("lines", [])]}, ensure_ascii=False) + "\n")
            for u, t, pf in chat:
                if safety.check(t)["ok"]:
                    f.write(json.dumps({"type": "chat", "user": u, "text": t, "platform": pf}, ensure_ascii=False) + "\n")
        try:
            lrn = self.brain.learning()
            ov = s.get("overall") or {}
            lrn.add_text(f"Past review of {s['url']}: {ov.get('score')}/10. {ov.get('verdict', '')} "
                         + " ".join(f"{r.get('title')}: {r.get('score')}/10 ({r.get('reason', '')})"
                                    for r in s.get("reviews", []) if not r.get("error"))[:3000],
                         source=f"review:{sid}", kind="text")
        except Exception:
            pass
        return out

    def review_async(self, sid: str):
        def job():
            try:
                self.review(sid)
            except Exception as e:
                self._publish(sid, "error", text=str(e)[:200])
        return self._ex.submit(job)

    def _overall(self, sid: str, show=None):
        s = self.sessions[sid]
        b = self.brain
        done = [r for r in s["reviews"] if not r.get("error")]
        site = urlparse(s["url"]).netloc
        listing = "\n".join(f"- {r['title'] or r['url']}: {r['score']}/10 - {r['verdict']}" for r in done)[:3000]
        raw, _ = b._generate([{"role": "system", "content": b.system_prompt([])},
                              {"role": "user", "content": SITE_PROMPT.format(site=site, pages=listing or "(none)")
                               + creator.prompt_note(s.get("creator") or {}, b.config.get()["creatorName"])}], 700)
        js = _parse_json(raw) or {}
        avg = round(sum(r["score"] for r in done) / len(done), 1) if done else 0.0
        script = normalize(js, {"title": site, "url": s["url"], "description": "", "text": listing})
        if done:                               # the whole-site score IS the page ratings (model can't override)
            script["score"] = avg
            script["page_scores"] = {"average": avg, "best": max(r["score"] for r in done),
                                     "worst": min(r["score"] for r in done), "pages": len(done)}
        if not js.get("segments"):
            script["score"] = avg
            script["segments"][-1]["say"] = f"Whole site, final answer: {avg:g} out of ten."
        from .reviewer import _ensure_creator_ack
        _ensure_creator_ack(script, {"creator": s.get("creator") or {}}, b)
        filt = b.config.get().get("filter")
        lines = []
        last_frame = next((r["lines"][-1]["frame"] for r in reversed(done) if r.get("lines")), None)
        for seg in script["segments"]:
            say = seg["say"]
            if safety.floor_violations(say) or safety.custom_violations(say, filt):
                say = b._deflect()
            say = safety.redact(say)
            if show is not None:
                for f in show.line(say, seg["expression"], {"verdict": True}):
                    try:
                        ev = f.result(timeout=300)
                    except Exception:
                        continue
                    lines.append({"say": ev["text"], "expression": ev["expression"],
                                  "audio_id": ev["id"] if ev.get("audio") else None, "frame": last_frame})
                continue
            ev = b.speak(say, {"expression": seg["expression"], "intensity": 0.8}, meta={"site_review": sid})
            lines.append({"say": say, "expression": ev["expression"], "audio_id": ev["id"] if ev.get("audio") else None,
                          "frame": last_frame})
        s["overall"] = {"score": script["score"], "verdict": script["verdict"] or f"{site}: {script['score']:g}/10",
                        "title": str(js.get("title") or f"I reviewed {site} so you don't have to")[:95],
                        "highlights": [str(h)[:120] for h in (js.get("highlights") or [])][:4], "lines": lines}
        self._publish(sid, "verdict", score=script["score"], verdict=s["overall"]["verdict"])

    # ---------- render ----------
    def _all_lines(self, sid: str) -> list[dict]:
        s = self.sessions[sid]
        out = []
        for r in s["reviews"]:
            for ln in r.get("lines", []):
                out.append({**ln, "page": r.get("title") or r["url"], "url": r["url"], "score": None})
        for ln in s.get("overall", {}).get("lines", []):
            out.append({**ln, "page": "Whole-site verdict", "url": s["url"], "score": s["overall"]["score"]})
        return out

    def _bubble(self, expression: str, size: int):
        from PIL import Image, ImageDraw
        av = self.brain.reviewer().avatar_still(expression)
        if not av:
            return None
        a = Image.open(av).convert("RGBA")
        side = min(a.width, a.height)
        a = a.crop(((a.width - side) // 2, 0, (a.width + side) // 2, side)).resize((size, size))
        bg = Image.new("RGBA", (size, size), (24, 12, 30, 255))
        bg.alpha_composite(a)
        m = Image.new("L", (size, size), 0)
        ImageDraw.Draw(m).ellipse([0, 0, size - 1, size - 1], fill=255)
        bg.putalpha(m)
        return bg

    def _frame(self, ln: dict, out: Path, vertical: bool = False) -> Path:
        from PIL import Image, ImageDraw, ImageFont
        Wd, Ht = (1080, 1920) if vertical else (1280, 720)
        c = Image.new("RGB", (Wd, Ht), (12, 8, 16))
        dr = ImageDraw.Draw(c)
        try:
            font = ImageFont.truetype("DejaVuSans.ttf", 40 if vertical else 26)
            big = ImageFont.truetype("DejaVuSans-Bold.ttf", 64 if vertical else 40)
        except OSError:
            font = big = ImageFont.load_default()
        if ln.get("frame") and Path(ln["frame"]).exists():
            pg = Image.open(ln["frame"]).convert("RGB")
            if vertical:
                pg.thumbnail((Wd - 60, 1100))
                c.paste(pg, ((Wd - pg.width) // 2, 260))
            else:
                pg = pg.resize((960, 540))
                c.paste(pg, (30, 60))
        from .golive import draw_page_bar
        try:
            bb = ImageFont.truetype("DejaVuSans-Bold.ttf", 30 if vertical else 18)
            sm = ImageFont.truetype("DejaVuSans.ttf", 28 if vertical else 17)
        except OSError:
            bb = sm = font
        u = urlparse(ln.get("url") or "")
        draw_page_bar(ImageDraw.Draw(c, "RGBA"), ln.get("page") or "", (u.path or "/") if u.netloc else "",
                      30, 14 if not vertical else 150, (960 if not vertical else Wd - 60), bb, sm,
                      h=38 if not vertical else 56)
        if vertical:
            dr.text((30, 80), "LumiAI Reviews", fill=(236, 190, 230), font=font)
        size = 300 if vertical else 240
        bub = self._bubble(ln.get("expression", "neutral"), size)
        pos = ((Wd - size) // 2, 1400) if vertical else (Wd - size - 20, 60)
        dr.ellipse([pos[0] - 6, pos[1] - 6, pos[0] + size + 6, pos[1] + size + 6], outline=(170, 60, 200), width=5)
        if bub:
            c.paste(bub, pos, bub)
        else:
            dr.text((pos[0] + size // 3, pos[1] + size // 2 - 20), "Lumi AI", fill=(220, 180, 240), font=font)
        words, lines, cur = ln["say"].split(), [], ""
        lim = 40 if vertical else 60
        for w in words:
            if len(cur) + len(w) > lim:
                lines.append(cur)
                cur = w
            else:
                cur = f"{cur} {w}".strip()
        lines.append(cur)
        cy = 1740 - 46 * min(len(lines), 4) if vertical else 612
        dr.rectangle([20, cy - 8, Wd - 20, Ht - 10], fill=(32, 16, 38))
        for t in lines[:4]:
            dr.text((36, cy), t, fill=(248, 242, 250), font=font)
            cy += 46 if vertical else 32
        if ln.get("score") is not None:
            dr.rounded_rectangle([Wd - 260, Ht - 420 if not vertical else 140, Wd - 30, (Ht - 330) if not vertical else 240],
                                 18, fill=(130, 20, 80))
            dr.text((Wd - 240, (Ht - 410) if not vertical else 152), f"{ln['score']:g}/10", fill="white", font=big)
        c.save(out)
        return out

    def _render(self, lines: list[dict], out: Path, vertical: bool = False, max_seconds: float | None = None) -> Path:
        ff = shutil.which("ffmpeg")
        if not ff:
            try:
                import imageio_ffmpeg
                ff = imageio_ffmpeg.get_ffmpeg_exe()
            except Exception:
                raise RuntimeError("ffmpeg not found")
        work = out.parent / (out.stem + "_parts")
        work.mkdir(exist_ok=True)
        parts = []
        for i, ln in enumerate(lines):
            fr = self._frame(ln, work / f"f{i}.png", vertical)
            wav = Path(self.brain.audio_dir) / f"{ln['audio_id']}.wav" if ln.get("audio_id") else None
            part = work / f"p{i}.mp4"
            if wav and wav.exists() and wav.stat().st_size > 100:
                cmd = [ff, "-y", "-loop", "1", "-i", str(fr), "-i", str(wav), "-af", "apad=pad_dur=0.35", "-shortest",
                       "-r", "30", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-ar", "44100", str(part)]
            else:
                dur = max(2.0, len(ln["say"].split()) / 2.6)
                cmd = [ff, "-y", "-loop", "1", "-i", str(fr), "-f", "lavfi", "-i", "anullsrc=r=44100:cl=mono",
                       "-t", f"{dur:.2f}", "-r", "30", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac",
                       "-ar", "44100", str(part)]
            r = subprocess.run(cmd, capture_output=True, text=True, timeout=300)
            if r.returncode == 0 and part.exists():
                parts.append(part)
        if not parts:
            raise RuntimeError("nothing to render")
        (work / "list.txt").write_text("".join(f"file '{p.name}'\n" for p in parts), "utf-8")
        cmd = [ff, "-y", "-f", "concat", "-safe", "0", "-i", "list.txt"]
        cmd += (["-t", str(max_seconds)] if max_seconds else []) + ["-c:v", "libx264", "-pix_fmt", "yuv420p",
                                                                    "-c:a", "aac", str(out.resolve())]
        r = subprocess.run(cmd, capture_output=True, text=True, timeout=600, cwd=work)
        if r.returncode != 0:
            raise RuntimeError("ffmpeg concat failed: " + r.stderr[-300:])
        return out

    def compose(self, sid: str) -> Path:
        return self._render(self._all_lines(sid), self.root / sid / f"LumiAI_review_{sid}.mp4")

    @staticmethod
    def pick_highlights(lines: list[dict], n: int = 3) -> list[list[dict]]:
        """Shorts: the moments people react to - strong expressions, low/high scores, the final verdict."""
        weight = {"surprised": 3, "angry": 3, "fun": 2, "happy": 2, "sad": 2}
        scored = sorted(range(len(lines)), key=lambda i: (-(weight.get(lines[i]["expression"], 0)
                                                            + (4 if lines[i].get("score") is not None else 0)), i))
        clips, used = [], set()
        for i in scored:
            if len(clips) >= n or i in used:
                continue
            grp = [j for j in (i, i + 1) if j < len(lines) and j not in used and
                   lines[j]["page"] == lines[i]["page"]]
            used.update(grp)
            clips.append([lines[j] for j in grp])
        return clips

    def shorts(self, sid: str, n: int = 3) -> list[Path]:
        out = []
        for k, clip in enumerate(self.pick_highlights(self._all_lines(sid), n)):
            out.append(self._render(clip, self.root / sid / f"LumiAI_short_{sid}_{k + 1}.mp4", vertical=True,
                                    max_seconds=58))
        return out
