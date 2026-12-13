"""Just Chatting: a free live stream with no site review (Neuro-sama style).

grim talks to her (mic via local STT, or the app's text box) and she answers out loud with her LLM + voice, with
expressions. He can drive her private browser with plain commands ("go to <url>", "open <page>", "scroll down",
"go back", "refresh") and the page she's on is shown behind her (with the page bar). Twitch/YouTube chat is read,
moderated (GoLive.on_chat -> Moderator, per strictness) and answered, but grim's input always goes first: while
he's talking the chat picker is paused. When it's quiet for a while she does idle banter. The safety floor applies
to everything she says (brain.reply / Narrator.say) and to the browser (same request guard as reviews).
"""
from __future__ import annotations

import json
import random
import re
import threading
import time
from pathlib import Path
from urllib.parse import quote_plus, urljoin, urlparse

from . import safety

NAV = re.compile(r"^\s*(?:hey\s+lumi[,!]?\s*)?(?:please\s+)?(?P<verb>go to|goto|open|visit|navigate to|pull up|load|"
                 r"search(?: for)?|look up)\s+(?P<arg>.+?)\s*[.!?]*\s*$", re.I)
SCROLL = re.compile(r"\bscroll(?:\s+(?P<dir>up|down|to the top|to the bottom|top|bottom))?\b", re.I)
BACK = re.compile(r"^\s*(?:go\s+)?back\b|\bgo back\b|\bprevious page\b", re.I)
FWD = re.compile(r"\b(?:go\s+)?forward\b", re.I)
RELOAD = re.compile(r"\b(refresh|reload)\b", re.I)
URLISH = re.compile(r"^(https?://\S+|[\w-]+(\.[\w-]+)+(/\S*)?)$", re.I)

BANTER = """You're LIVE in a Just Chatting stream on your channel. Nobody has said anything for a bit.
You're currently looking at: {page}. Recent chat: {chat}.
Say ONE short, natural streamer aside (1-2 sentences): react to what's on screen, ask chat something, a creepy-cute
joke, or a thought. Never repeat these recent lines: {recent}. Just the spoken line, no quotes."""


def parse_command(text: str) -> dict | None:
    t = (text or "").strip()
    m = NAV.match(t)
    if m:
        verb, arg = m.group("verb").lower(), m.group("arg").strip().strip("\"'")
        arg = re.sub(r"^(the\s+)", "", arg, flags=re.I)
        if verb.startswith(("search", "look up")):
            return {"cmd": "search", "arg": arg}
        return {"cmd": "open", "arg": arg}
    if RELOAD.search(t) and len(t) < 40:
        return {"cmd": "reload"}
    if BACK.search(t) and len(t) < 40:
        return {"cmd": "back"}
    if FWD.search(t) and len(t) < 40 and "scroll" not in t.lower():
        return {"cmd": "forward"}
    m = SCROLL.search(t)
    if m and len(t) < 60:
        d = (m.group("dir") or "down").lower()
        return {"cmd": "scroll", "arg": "top" if "top" in d else "bottom" if "bottom" in d else d}
    return None


class JustChatting:
    IDLE_S = 40

    def __init__(self, brain):
        self.brain = brain
        self.sid = None
        self.running = False
        self.live = False
        self.transcript: list[dict] = []
        self._stop = threading.Event()
        self._idle = None
        self._last = time.time()
        self._lock = threading.Lock()
        self._starting = threading.Event()
        self._started = threading.Event()
        self.error = ""

    # ---- helpers
    @property
    def sr(self):
        return self.brain.site_reviewer()

    @property
    def gl(self):
        return getattr(self.brain, "_golive", None)

    def _log(self, who: str, text: str, **kw):
        row = {"t": time.time(), "who": who, "text": safety.redact(text)[:500], **kw}
        self.transcript.append(row)
        self.transcript = self.transcript[-400:]
        try:
            d = Path(self.brain.root) / "just_chatting"
            d.mkdir(parents=True, exist_ok=True)
            with open(d / "transcript.jsonl", "a", encoding="utf-8") as f:
                f.write(json.dumps(row) + "\n")
        except OSError:
            pass
        try:
            self.brain.publish({"type": "justchat", **row})
        except Exception:
            pass
        return row

    def status(self) -> dict:
        cur = (self.sr.sessions.get(self.sid) or {}).get("current_page") if self.sid else None
        return {"running": self.running, "starting": self._starting.is_set(),
                "resumable": bool(not self.running and self.saved_state().get("running")), "live": bool(self.gl and self.gl.state.get("live")), "page": cur,
                "error": self.error, "transcript": self.transcript[-60:], "idle_s": self.IDLE_S}

    # ---- lifecycle
    # ---- persisted state: one source of truth that survives a backend restart
    @property
    def _state_file(self) -> Path:
        return Path(self.brain.root) / "just_chatting" / "state.json"

    def _save_state(self, on: bool, url: str = "", live: bool = False):
        try:
            self._state_file.parent.mkdir(parents=True, exist_ok=True)
            if on:
                self._state_file.write_text(json.dumps({"running": True, "url": url, "live": live, "t": time.time()}))
            else:
                self._state_file.unlink(missing_ok=True)
        except OSError:
            pass

    def saved_state(self) -> dict:
        try:
            return json.loads(self._state_file.read_text())
        except (OSError, ValueError):
            return {}

    def recover(self) -> bool:
        """After a backend restart: if a session was running, bring it back (reusing the stream if it's still up)."""
        st = self.saved_state()
        if self.running or not st.get("running"):
            return False
        try:
            # never (re)start a public stream on our own: resume chatting, and only reuse a stream that's still up
            self.start(live=False, start_url=st.get("url") or "", greet=False)
            return True
        except Exception as e:
            self.error = f"couldn't resume after restart: {str(e)[:160]}"
            return False

    def ensure(self):
        """say/mic: never 'press Start' while the UI or the stream says we're on - resume or start instead."""
        if self.running:
            return
        if self._starting.is_set():
            self._started.wait(90)
            if self.running:
                return
        if self.recover():
            return
        if self.gl and self.gl.state.get("live"):
            self.start(live=True, greet=False)
            return
        raise RuntimeError("Just Chatting isn't running - press Start first")

    def start(self, live: bool = True, platforms: list[str] | None = None, start_url: str = "", greet: bool = True) -> dict:
        if self.running:
            return self.status()
        if self._starting.is_set():
            self._started.wait(90)
            return self.status()
        self._starting.set(); self._started.clear()
        try:
            return self._start(live, platforms, start_url, greet)
        finally:
            self._starting.clear(); self._started.set()

    def _start(self, live, platforms, start_url, greet) -> dict:
        self.error = ""
        url = self._resolve(start_url) if start_url else "https://duckduckgo.com"
        st = self.sr.run(self.sr.start, url)
        self.sid = st["id"]
        s = self.sr.sessions[self.sid]
        s["just_chatting"] = True
        if live:
            gl = self.brain.golive()
            if not gl.state.get("live"):
                try:
                    gl.start("Just Chatting", platforms)
                except Exception as e:
                    self.error = f"couldn't go live: {str(e)[:200]}"
        self.live = bool(self.gl and self.gl.state.get("live"))
        self.sr.run(self._open_first, url)
        self.running = True
        self._stop.clear()
        self._last = time.time()
        from ..feature_guard import supervise
        self._idle = supervise("justchat-idle", self._idle_loop)
        if self.gl and self.gl.state.get("live"):
            try:
                self.brain._ensure_picker()     # chat replies (moderation happens in GoLive.on_chat first)
            except Exception:
                pass
        self._save_state(True, start_url, bool(self.gl and self.gl.state.get("live")))
        if greet:
            self._say_line("okay, we're just chatting today. no review, no agenda... just me, you, and whatever "
                           "chaos happens. hi!", "happy")
        return self.status()

    def stop(self, end_stream: bool = True) -> dict:
        if not self.running:
            return self.status()
        self._save_state(False)
        self._say_line("okay, that's it for today. thanks for hanging out with me... bye bye.", "relaxed")
        self.running = False
        self._stop.set()
        if end_stream and self.gl and self.gl.state.get("live"):
            try:
                self.gl.stop()
            except Exception as e:
                self.error = str(e)[:200]
        if self.sid:
            def close():
                try:
                    p = getattr(self.sr, "_tabs", {}).pop(self.sid, None)
                    p and p.close()
                    c = self.sr._ctx.pop(self.sid, None)
                    c and c.close()
                except Exception:
                    pass
            try:
                self.sr.run(close)
            except Exception:
                pass
        self.brain.chat_paused = False
        return self.status()

    # ---- browser (always on SiteReviewer's single Playwright thread)
    def _page(self):
        return self.sr._tab(self.sid)

    def _open_first(self, url: str):
        ctx = self.sr._ctx[self.sid]
        self.sr._guard(ctx)
        page = self._page()
        self.sr._cast(self.sid, page)
        self._goto(page, url)

    def _goto(self, page, url: str):
        page.goto(url, wait_until="domcontentloaded", timeout=30000)
        self.sr._settle(page, 6000)
        self._maybe_login(page, url)
        self.sr._set_page(self.sid, page)
        self.sr._live(self.sid, page)
        gl = self.gl
        if gl and not getattr(page, "_lumi_cast", False):    # not screencasting: push a still
            try:
                gl.push_browser_frame(page.screenshot(type="jpeg", quality=75))
            except Exception:
                pass

    def _maybe_login(self, page, url: str):
        """Landed on a sign-in wall? Use the saved login for that site (or her default identity) once per site."""
        try:
            if page.locator("input[type=password]:visible").count() == 0:
                return
        except Exception:
            return
        host = self.sr.site_key(page.url)
        tried = self.__dict__.setdefault("_tried", set())
        if host in tried:
            return
        tried.add(host)
        cred = self.sr.best_login(page.url)
        if not cred:
            return
        s = self.sr.sessions[self.sid]
        s["url"] = f"{urlparse(page.url).scheme}://{urlparse(page.url).netloc}"
        self._log("system", f"sign-in wall on {host} - logging in with the saved login")
        try:
            self.sr.login(self.sid, cred[0], cred[1])
            self._log("system", f"logged in on {host}")
            page.goto(url, wait_until="domcontentloaded", timeout=30000)
            self.sr._settle(page, 6000)
        except Exception as e:
            self._log("system", f"login on {host} failed: {str(e)[:120]}")
        finally:
            cred = None

    def _resolve(self, arg: str) -> str:
        a = arg.strip()
        if re.match(r"(?i)^https?://", a):
            return a
        if URLISH.match(a):
            return "https://" + a
        cur = (self.sr.sessions.get(self.sid) or {}).get("current_page") if self.sid else None
        if cur and cur.get("url") and re.fullmatch(r"[\w\- /]+", a) and " " not in a.strip("/ ") \
                and not a.lower().endswith(("site", "website")):
            return urljoin(cur["url"], "/" + a.strip("/ ").lower().replace(" ", "-"))
        return "https://duckduckgo.com/?q=" + quote_plus(a)

    def _do(self, c: dict) -> str:
        page = self._page()
        if c["cmd"] in ("open", "search"):
            url = self._resolve(c["arg"]) if c["cmd"] == "open" else "https://duckduckgo.com/?q=" + quote_plus(c["arg"])
            from .site_review import UNSAFE_URL
            if UNSAFE_URL.search(url) or not safety.check(url)["ok"]:
                return "blocked"
            if c["cmd"] == "open" and self.sid:
                # "open about" on the current site: try a matching link on the page first
                if not URLISH.match(c["arg"]) and not c["arg"].startswith("http"):
                    loc = page.get_by_role("link", name=re.compile(re.escape(c["arg"]), re.I))
                    try:
                        if loc.count():
                            href = loc.first.get_attribute("href")
                            if href and not UNSAFE_URL.search(href):
                                url = urljoin(page.url, href)
                    except Exception:
                        pass
            self._goto(page, url)
        elif c["cmd"] == "back":
            page.go_back(timeout=15000)
            self.sr._settle(page, 4000)
        elif c["cmd"] == "forward":
            page.go_forward(timeout=15000)
            self.sr._settle(page, 4000)
        elif c["cmd"] == "reload":
            page.reload(timeout=20000)
            self.sr._settle(page, 4000)
        elif c["cmd"] == "scroll":
            js = {"top": "window.scrollTo({top:0,behavior:'smooth'})",
                  "bottom": "window.scrollTo({top:document.body.scrollHeight,behavior:'smooth'})",
                  "up": "window.scrollBy({top:-600,behavior:'smooth'})"}.get(c.get("arg"),
                                                                            "window.scrollBy({top:600,behavior:'smooth'})")
            page.evaluate(js)
            page.wait_for_timeout(700)
        self.sr._set_page(self.sid, page)
        self.sr._live(self.sid, page)
        if self.gl and not getattr(page, "_lumi_cast", False):
            try:
                self.gl.push_browser_frame(page.screenshot(type="jpeg", quality=75))
            except Exception:
                pass
        return "ok"

    def _page_text(self) -> tuple[str, str]:
        def grab():
            p = self._page()
            from .reviewer import _strip_html
            title, desc, text = _strip_html(p.content())
            return f"{title} ({urlparse(p.url).netloc}{urlparse(p.url).path})", (desc + " " + text)[:1200]
        try:
            return self.sr.run(grab)
        except Exception:
            return "nothing", ""

    # ---- talking
    def _say_line(self, text: str, expression: str = "relaxed"):
        filt = self.brain.config.get().get("filter")
        if safety.floor_violations(text) or safety.custom_violations(text, filt):
            text = self.brain._deflect()
        text = safety.redact(text)
        try:
            ev = self.brain.speak(text, {"expression": expression, "intensity": 0.75}, meta={"just_chatting": True})
        except Exception as e:
            ev = {"text": text, "error": str(e)[:120]}
        self._log("lumi", text, expression=expression)
        self._last = time.time()
        return ev

    def say(self, text: str, source: str = "text") -> dict:
        """grim speaks/types to her. Commands drive the browser; everything gets a spoken reply. Chat waits."""
        text = (text or "").strip()[:1000]
        if not text:
            return {"ok": False}
        self.ensure()
        b = self.brain
        user = b.config.get().get("creatorUsername") or "grim"
        self._log(user, text, source=source)
        self._last = time.time()
        prev = b.chat_paused
        b.chat_paused = True                      # grim first: the chat picker waits
        try:
            # "make an agent that..." / list / stop — same intents as Lumi Private
            try:
                from ..agents.manager import get_manager
                from ..agents import intents as _ai
                handled = _ai.handle_text(get_manager(b.ctx), text)
            except Exception:
                handled = None
            if handled and handled.get("handled"):
                ev = b.speak(handled["reply"], meta={"just_chatting": True, "agent": True})
                self._log("lumi", handled["reply"], expression=(ev or {}).get("expression", ""))
                try:
                    if b.learning().state().get("enabled"):
                        b.learning().learn_session("chat", user, text, handled["reply"], kind="chat")
                except Exception:
                    pass
                return {"ok": True, "command": None, "reply": handled["reply"], "event": ev,
                        "status": self.status(), "agent": handled.get("agent")}
            with self._lock:
                c = parse_command(text)
                note = ""
                if c:
                    try:
                        res = self.sr.run(self._do, c)
                    except Exception as e:
                        res = f"failed: {str(e)[:80]}"
                    title, gist = self._page_text()
                    self._log("system", f"{c['cmd']} {c.get('arg', '')} -> {res}; now on {title}")
                    note = (f"(You just did what he asked: {c['cmd']} {c.get('arg', '')}. Result: {res}. You're now "
                            f"looking at {title}. What's on screen: {gist[:700]}) React out loud to it briefly.")
                    if res == "blocked":
                        note = "(That page is blocked by your safety rules. Tell him you won't open it, playfully.)"
                prompt = f"{note}\n{text}" if note else text
                r = b.reply(prompt, user, "cohost")
                ev = b.speak(r["text"], meta={"in_reply_to": {"user": user, "text": text, "source": "cohost"},
                                              "model": r.get("model", ""), "just_chatting": True})
                self._log("lumi", r["text"], expression=(ev or {}).get("expression", ""))
                self._last = time.time()
                return {"ok": True, "command": c, "reply": r["text"], "event": ev, "status": self.status()}
        finally:
            b.chat_paused = prev

    def _idle_loop(self):
        while not self._stop.wait(3):
            if time.time() - self._last < self.IDLE_S or self._lock.locked():
                continue
            if getattr(self.brain.chat, "items", None):     # chat waiting: the picker answers it
                self._last = time.time()
                continue
            try:
                title, _ = self._page_text()
                recent = [r["text"] for r in self.transcript if r["who"] == "lumi"][-4:]
                chat = "; ".join(f"{r['who']}: {r['text'][:80]}" for r in self.transcript[-6:]
                                 if r["who"] not in ("lumi", "system")) or "quiet"
                raw, _ = self.brain._generate([{"role": "system", "content": self.brain.system_prompt([])},
                                               {"role": "user", "content": BANTER.format(
                                                   page=title, chat=chat, recent=" | ".join(recent) or "none")}], 120)
                line = re.sub(r"\s+", " ", (raw or "").strip().strip('"'))[:300]
                if not line or line in recent:
                    line = random.choice(["chat's so quiet I can hear my own fans spinning.",
                                          "okay, somebody give me a site to go look at. I'm bored.",
                                          "if nobody talks in the next minute I'm rearranging my bedroom on stream."])
                with self._lock:
                    self._say_line(line, random.choice(["fun", "relaxed", "happy"]))
            except Exception as e:
                self.error = str(e)[:200]
                self._last = time.time()
