"""Free roam: Lumi browses the web on her own (Just Chatting or live) and reacts out loud.

Loop: pick a topic (chat suggestion she agrees to, her interests, or trending) -> SafeSearch (DuckDuckGo, kp=1
strict) -> open a result -> scroll/read -> react in character -> maybe follow one same-site link -> next.

Guardrails (all enforced in code, on top of the safety floor + filters.json):
- domains/URLs: adult, gore/shock, piracy/warez/torrents, malware/phishing/crack, gambling/betting, doxx/leak
  sites are blocked (pattern list below); http(s) only; no IP-address hosts.
- the browser context is read-only: no form submits, no non-GET requests, no downloads, no logins (auth pages
  are left immediately), no purchases/posting (site_review's guard + BLOCK_SUBMIT_JS).
- chat suggestions are moderated (floor + custom filter + URL blocklist) and she decides, in character.
- autonomous actions are a fixed menu: browse, react, switch mode (normal/evil), and prank calls ONLY to
  owner-approved allowlisted numbers (people who consented), never on the DNC list; any number from chat is
  queued for grim's approval and never dialed by her."""
from __future__ import annotations

import random
import re
import threading
import time
import urllib.parse

from . import safety

BLOCKED = re.compile(
    r"(?i)(porn|xxx|xvideos|xnxx|xhamster|onlyfans|fansly|chaturbate|stripchat|camsoda|hentai|rule34|e621|nsfw|"
    r"\bsex|escort|nude|redtube|youporn|brazzers|"
    r"gore|bestgore|liveleak|kaotic|crazyshit|theync|shock(site)?|"
    r"torrent|piratebay|thepiratebay|1337x|rarbg|yts\.|nyaa|fitgirl|warez|crack(ed)?s?\b|keygen|serial-?key|"
    r"putlocker|123movies|fmovies|soap2day|gomovies|solarmovie|"
    r"casino|bet365|betway|draftkings|fanduel|stake\.com|roobet|gambl|poker|slots?\b|sportsbook|"
    r"malware|phish|free-?robux|free-?vbucks|hack-?tool|exploit-db|"
    r"doxbin|dox|leaked?|pastebin\.com/raw|4chan|kiwifarms|8kun)")
SAFE_SEARCH = "https://duckduckgo.com/html/?q={q}&kp=1&kl=us-en"
INTERESTS = ["weird internet museums", "goth fashion", "spooky folklore", "indie horror games", "AI VTubers",
             "underground hip hop", "creepy cute art", "space photos", "retro web design", "cat facts",
             "haunted places", "synthwave", "useless websites", "browser games", "cryptids"]
ROAM_PROMPT = """You're free-roaming the internet live on stream. You're on: {title} ({url}).
What's on screen: {text}
React out loud in character in 1-3 short spoken sentences: an opinion, a joke, or a question to chat.
Don't read URLs. Don't describe anything sexual, gory or illegal; if the page is like that say "nope" and move on."""
DECIDE = ["ooh okay chat, fine, {t}. you win.", "{t}? ...yeah alright, I'm curious.", "chat wants {t}. I'm a pushover."]
REFUSE = ["{t}? nah, not feeling it.", "hard pass on {t}, I have standards. sometimes.",
          "chat, I love you, but no to {t}."]


def url_ok(url: str) -> bool:
    try:
        u = urllib.parse.urlparse(url)
    except Exception:
        return False
    if u.scheme not in ("http", "https") or not u.hostname:
        return False
    if re.fullmatch(r"[\d.]+|\[.*\]", u.hostname or ""):
        return False
    return not BLOCKED.search(url)


def suggestion_ok(text: str, custom: dict | None = None) -> bool:
    if not text or len(text) > 200:
        return False
    if not safety.check(text, custom)["ok"]:
        return False
    if BLOCKED.search(text):
        return False
    m = re.search(r"https?://\S+", text)
    return url_ok(m.group(0)) if m else True


class FreeRoam:
    def __init__(self, brain, sr, calls=None, rng=None):
        self.brain, self.sr, self.calls = brain, sr, calls
        self.rng = rng or random.Random()
        self.state = {"running": False, "topic": "", "url": "", "visited": 0, "log": [], "pending_calls": [],
                      "suggestions": [], "error": ""}
        self._stop = threading.Event()
        self.sid = None

    # ---- chat input ----
    def suggest(self, user: str, text: str) -> dict:
        ok = suggestion_ok(text, self.brain.config.get().get("filter"))
        num = re.search(r"\+?\d[\d\s().-]{8,}\d", text or "")
        if num and re.search(r"(?i)\bcall\b", text or ""):      # chat-supplied numbers are NEVER dialed by her
            self.state["pending_calls"].append({"user": user, "number_last4": re.sub(r"\D", "", num.group(0))[-4:],
                                                "t": time.time(), "status": "needs grim's approval in the app"})
            return {"accepted": False, "reason": "phone numbers from chat need grim's approval"}
        if not ok:
            return {"accepted": False, "reason": "blocked by filters"}
        self.state["suggestions"] = (self.state["suggestions"] + [{"user": user, "text": text[:200]}])[-20:]
        return {"accepted": True}

    def _decide(self, sug: dict) -> bool:
        """She decides, with personality: more agreeable when happy/excited, contrarian when bored/evil."""
        mood = (self.brain.mood.snapshot() or {}).get("mood", "neutral") if hasattr(self.brain, "mood") else "neutral"
        p = {"happy": 0.8, "excited": 0.85, "playful": 0.75, "bored": 0.5, "angry": 0.4}.get(mood, 0.65)
        if self.brain.mode.get("evil"):
            p -= 0.2
        return self.rng.random() < p

    # ---- calls (allowlist only) ----
    def prank_call(self, number: str, goal: str = "") -> dict:
        if not self.calls:
            raise RuntimeError("calls aren't set up")
        n = self.calls.norm(number)
        if n not in self.calls.allowlist():
            raise PermissionError("not on the owner-approved call list (people who consented)")
        return self.calls.start(n, goal)                       # DNC/emergency/disclosure enforced in Calls.start

    # ---- browsing ----
    def _say(self, text: str, expr: str = "fun"):
        text = safety.redact(text)
        if safety.floor_violations(text):
            return
        self.state["log"] = (self.state["log"] + [{"t": time.time(), "say": text}])[-50:]
        try:
            self.brain.speak(text, {"expression": expr})
        except Exception:
            pass

    def next_topic(self) -> tuple[str, str]:
        while self.state["suggestions"]:
            sug = self.state["suggestions"].pop(0)
            t = sug["text"]
            if self._decide(sug):
                self._say(self.rng.choice(DECIDE).format(t=t), "happy")
                return t, sug["user"]
            self._say(self.rng.choice(REFUSE).format(t=t), "bored")
        return self.rng.choice(INTERESTS), ""

    def _guard_ctx(self, ctx):
        def route(r):
            req = r.request
            if req.method not in ("GET", "HEAD", "OPTIONS"):
                return r.abort()
            if req.resource_type == "document" and not url_ok(req.url):
                return r.abort()
            return r.continue_()
        ctx.route("**/*", route)
        from .site_review import BLOCK_SUBMIT_JS
        ctx.add_init_script(BLOCK_SUBMIT_JS)

    def _visit(self, page, url: str):
        from .site_review import is_auth_url, _strip_html
        if not url_ok(url):
            return None
        page.goto(url, wait_until="domcontentloaded", timeout=25000)
        page.wait_for_timeout(1500)
        if is_auth_url(page.url) or page.locator("input[type=password]:visible").count():
            self._say("ew, a login wall. not logging in on random sites. next.", "bored")
            return None
        self.sr._set_page(self.sid, page)
        title, desc, text = _strip_html(page.content())
        if not safety.check(f"{title} {desc} {text[:1500]}")["ok"] or BLOCKED.search(title or ""):
            self._say("nope. we're not looking at that. moving on.", "angry")
            return None
        h = page.evaluate("() => document.body.scrollHeight")
        for k in range(1, 4):
            if self._stop.is_set():
                break
            page.evaluate(f"window.scrollTo({{top:{int(h * k / 5)},behavior:'smooth'}})")
            page.wait_for_timeout(1800)
            self.sr._live(self.sid, page)
        return {"url": page.url, "title": title, "text": (desc + " " + text)[:1500]}

    def _react(self, info: dict):
        b = self.brain
        raw, _ = b._generate([{"role": "system", "content": b.system_prompt([])},
                              {"role": "user", "content": ROAM_PROMPT.format(**info)}], 140)
        said = re.sub(r"\s+", " ", raw or "").strip()[:400] or "huh."
        self._say(said, "fun")
        try:
            lrn = b.learning()
            if lrn.state().get("enabled"):
                title = info.get("title") or info.get("url") or "page"
                lrn.learn_session("free_roam", "roam", f"{title}: {(info.get('text') or '')[:400]}",
                                  said, kind="exploration")
        except Exception:
            pass

    def _search(self, page, topic: str) -> list[str]:
        page.goto(SAFE_SEARCH.format(q=urllib.parse.quote(topic)), wait_until="domcontentloaded", timeout=25000)
        hrefs = page.eval_on_selector_all("a.result__a", "els => els.map(e => e.href)")
        out = []
        for h in hrefs:
            q = urllib.parse.parse_qs(urllib.parse.urlparse(h).query)
            u = (q.get("uddg") or [h])[0]
            if url_ok(u) and "duckduckgo.com" not in u:
                out.append(u)
        return out[:8]

    def _loop(self, rounds: int | None):
        sr = self.sr
        s = sr.start("https://duckduckgo.com/", "website")
        self.sid = s["id"]
        self._guard_ctx(sr._ctx[self.sid])
        page = sr._tab(self.sid)
        sr._cast(self.sid, page)
        self._say(self.rng.choice(["okay, free roam. I'm driving. nobody touch anything.",
                                   "internet time. let's see what's out there.",
                                   "I'm gonna browse. if I find something cursed, that's on you, chat."]), "happy")
        n = 0
        while not self._stop.is_set() and (rounds is None or n < rounds):
            n += 1
            topic, who = self.next_topic()
            self.state["topic"] = topic
            m = re.search(r"https?://\S+", topic)
            try:
                urls = [m.group(0)] if m else self._search(page, topic)
                if not urls:
                    self._say(f"the internet has nothing on {topic}. impressive.", "bored")
                    continue
                info = self._visit(page, self.rng.choice(urls[:4]))
                if info:
                    self.state.update(url=info["url"], visited=self.state["visited"] + 1)
                    self._react(info)
            except Exception as e:
                self.state["error"] = str(e)[:200]
            self._stop.wait(4)

    def start(self, rounds: int | None = None) -> dict:
        if self.state["running"]:
            return self.status()
        self._stop.clear()
        self.state.update(running=True, error="")

        def job():
            try:
                self._loop(rounds)
            except Exception as e:
                self.state["error"] = str(e)[:200]
            finally:
                self.state["running"] = False
        self.sr._ex.submit(job)
        return self.status()

    def stop(self) -> dict:
        self._stop.set()
        return self.status()

    def status(self) -> dict:
        return {k: v for k, v in self.state.items()}
