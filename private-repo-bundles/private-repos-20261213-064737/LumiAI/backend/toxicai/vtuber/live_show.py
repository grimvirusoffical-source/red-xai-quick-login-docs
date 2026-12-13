"""Lumi AI as a live host: sentence-by-sentence speech, human pacing, chat turns, intro/outro, callbacks.

The reviewer (site_review.py) drives the browser; this module decides WHAT she says and WHEN:
  * Narrator: splits every line into sentences and synthesizes them on a worker thread, so the first sentence plays
    while the next is still being synthesized (low latency). When she's live, waits are paced to her real audio so the
    video, the scroll position and her words stay in sync.
  * humanize(): last-line defence against robotic output ("Clicked X", "This page contains", "In conclusion", repeated
    openers, markdown/emoji/URLs) - rewrites or drops, never adds facts.
  * LiveShow: intro, page reactions, thinking-aloud fillers, chat breaks between pages (greets new chatters by name,
    answers questions, works chat into the review), audience asides when chat is empty, crawl commentary, outro.
All prompts ask for her persona (cute-but-disturbing gothic VTuber) and her current mood.
"""
from __future__ import annotations

import queue
import random
import re
import threading
import time
from concurrent.futures import Future
from urllib.parse import urlparse

from . import safety

SENT = re.compile(r"(?<=[.!?\u2026])[\"')\]]*\s+(?=[A-Z0-9\"'(\u2018\u201c*]|[a-z])")

ROBOTIC = [
    (re.compile(r"(?i)^\s*(i\s+)?clicked (on )?['\"\u2018\u201c]?([^'\"\u2019\u201d]{1,60})['\"\u2019\u201d]?[^.!?]*[.!?]?"),
     ["ooh, poking {0}... ", "okay what does {0} do. *click* ", "{0}? don't mind if I do. "]),
    (re.compile(r"(?i)^\s*(this|the) page (contains|features|has|includes|displays)\b"),
     ["so there's ", "okay so we've got ", "I'm seeing "]),
    (re.compile(r"(?i)^\s*in conclusion,?\s*"), ["so, real talk, ", "okay, bottom line: ", ""]),
    (re.compile(r"(?i)^\s*overall,?\s*"), ["honestly? ", "all in all... ", ""]),
    (re.compile(r"(?i)^\s*(next|moving on),?\s*(we have|is|to)?\s*"), ["okay and then ", "ooh, and ", "next up, "]),
    (re.compile(r"(?i)^\s*as an ai( language model)?,?\s*"), [""]),
    (re.compile(r"(?i)^\s*segment \d+[:.-]\s*"), [""]),
]
FILLER_OPEN = re.compile(r"(?i)^(okay so|okay|ok so|alright|so|um+|hmm+|oh|ooh|wait|well)[,.!\s\u2026-]+")
URLISH = re.compile(r"https?://\S+|www\.\S+")
EMOJI = re.compile("[\U0001F300-\U0001FAFF\u2600-\u27BF]")

THINKING = ["hmm... give me a second, I'm judging.", "okay, let me look at this properly.", "mm. thinking face.",
            "wait wait wait, let me read.", "hold on, I'm processing. beep boop. kidding. mostly.",
            "ooh. okay. let me take this in.", "hmmmm.", "one sec, my stitches are itching. okay."]
LOOKING = ["ooh, a {t} page. we're coming back to that.", "found {t}... noted. menacingly.",
           "there's a {t} page, cute.", "{t}? interesting. I'm writing that down in my little notebook.",
           "okay, {t}, I see you."]
QUIET = ["chat's quiet, so it's just you and me. hi. I can't see you, but I can feel you watching.",
         "if you're watching this later: hello from the past. I hope the site got better.",
         "nobody in chat yet, which means I can say whatever I want. perfect.",
         "talking to myself again. normal. totally normal."]


def split_sentences(text: str) -> list[str]:
    parts = [p.strip() for p in SENT.split(re.sub(r"\s+", " ", text or "").strip()) if p and p.strip()]
    out = []
    for p in parts:
        if out and (len(p) < 8 or len(out[-1]) < 10):
            out[-1] = f"{out[-1]} {p}"
        else:
            out.append(p)
    return out or ([text.strip()] if text and text.strip() else [])


def humanize(text: str, recent_openers: list[str] | None = None) -> str:
    t = re.sub(r"[*_#`>]+(?=\w)|(?<=\w)[*_#`]+", "", text or "")
    t = URLISH.sub("that link", t)
    t = EMOJI.sub("", t)
    for rx, subs in ROBOTIC:
        m = rx.match(t)
        if m:
            label = (m.groups()[-1] if m.groups() else "") or "that"
            rep = random.choice(subs)
            rep = rep.format(label.strip()) if "{0}" in rep else rep
            t = rep + t[m.end():].lstrip()
    t = re.sub(r"\s+", " ", t).strip()
    if recent_openers is not None:
        m = FILLER_OPEN.match(t)
        if m:
            op = m.group(1).lower()
            if op in recent_openers[-4:]:
                t = t[m.end():].lstrip()
                t = t[:1].upper() + t[1:] if t else t
            else:
                recent_openers.append(op)
    return t


class Narrator:
    """Speaks sentence by sentence. Live: async worker + audio-paced waits. Offline: inline (for the video render)."""

    def __init__(self, brain, golive=None, pump=None):
        self.brain, self.gl, self.pump = brain, golive, pump or (lambda ms: time.sleep(ms / 1000))
        self.q: queue.Queue = queue.Queue()
        self.events: list[dict] = []
        self._busy = 0
        self._lock = threading.Lock()
        self._t = None
        if self.live:
            from ..feature_guard import supervise
            self._t = supervise("narrator", self._worker)

    @property
    def live(self) -> bool:
        return bool(self.gl and self.gl.state.get("live"))

    def _worker(self):
        while True:
            item = self.q.get()
            if item is None:
                return
            text, expr, meta, fut = item
            try:
                ev = self.brain.speak(text, expr, meta=meta)
                self.events.append(ev)
                fut.set_result(ev)
            except Exception as e:
                fut.set_exception(e)
            finally:
                with self._lock:
                    self._busy -= 1

    def say(self, text: str, expression: str = "relaxed", intensity: float = 0.7, meta: dict | None = None,
            split: bool = True) -> list[Future]:
        filt = self.brain.config.get().get("filter")
        if safety.floor_violations(text) or safety.custom_violations(text, filt):
            text = self.brain._deflect()
        text = safety.redact(text)
        parts = split_sentences(text) if split else [text]
        futs = []
        for p in parts:
            f: Future = Future()
            ex = {"expression": expression if expression != "neutral" else "relaxed", "intensity": intensity}
            if self._t:
                with self._lock:
                    self._busy += 1
                self.q.put((p, ex, meta, f))
            else:
                try:
                    ev = self.brain.speak(p, ex, meta=meta)
                    self.events.append(ev)
                    f.set_result(ev)
                except Exception as e:
                    f.set_exception(e)
            futs.append(f)
        return futs

    def wait_started(self, fut: Future, max_s: float = 30):
        """Live: return once that sentence's audio actually starts playing (so scroll/clicks line up with words)."""
        if not self._t:
            return
        t0 = time.time()
        while time.time() - t0 < max_s and self.live:
            if fut.done():
                try:
                    eid = fut.result()["id"]
                except Exception:
                    return
                cur = self.gl.mixer.current or {}
                if cur.get("id") == eid or not fut.result().get("audio"):
                    return
            self.pump(80)

    def drain(self, tail: float = 0.0, max_s: float = 180):
        """Live: wait until every queued sentence is synthesized and played (minus `tail` seconds of overlap)."""
        if not self._t:
            return
        t0 = time.time()
        while time.time() - t0 < max_s and self.live:
            with self._lock:
                busy = self._busy
            if busy <= 0 and self.gl.mixer.pending_seconds() <= tail:
                break
            self.pump(80)

    def pause(self, s: float):
        if self._t:
            self.pump(int(s * 1000))

    def close(self):
        if self._t:
            self.q.put(None)


INTRO_PROMPT = """You're LIVE on your channel "LumiAI Reviews" and about to review {site} {who}.
Open the stream like a real streamer: greet chat (or whoever is watching), say who you are in your own words,
tease what we're reviewing, and one creepy-cute joke. {chat}
Speak naturally: short sentences, a little filler (um, okay so), maybe a dramatic pause with "...".
JSON only: {{"lines": [{{"say": "...", "expression": "happy|fun|surprised|relaxed|sad|angry"}}]}} with 3-4 lines."""

PAGE_PROMPT = """You're LIVE reviewing {site}, page {n} of {total}: "{title}" ({path}).
Description: {desc}
What's on it (truncated): {text}
What you tried with your cursor: {tried}
Broken images: {broken}. Page height: about {screens} screens.
Earlier pages you already reviewed (call back to them when it fits, e.g. "unlike the pricing page..."): {earlier}
Chat right now: {chat}
Your mood: {mood}

Talk through this page like a human streamer reacting in real time while you scroll: first impression, think out
loud, notice specific things, react to what you clicked (describe what happened, never say "Clicked X"), a joke or
a cute-but-unsettling aside, mention chat by name if someone said something relevant, then a score.
Vary how you start sentences. Use contractions, small fillers (um, hmm, okay so, wait), trailing "..." for pauses.
No lists, no markdown, no emoji, never read URLs, no "this page contains", no "in conclusion".
JSON only:
{{"segments": [{{"say": "1-3 short spoken sentences", "expression": "happy|angry|sad|relaxed|surprised|fun|neutral", "scroll": 0.0}}],
 "score": 0-10, "verdict": "one honest line", "memorable": "the one thing you'd call back to later"}}
5 to 8 segments, scroll 0..1 = how far down the page you are while saying it (go top to bottom).{creator}"""

CHAT_PROMPT = """You're LIVE reviewing {site} (currently on: {page}). Chat messages since your last look:
{msgs}
New people (greet them by name, warmly or creepily-sweetly): {new}
Respond like a streamer taking a quick chat break: greet new people, answer questions (honestly; if it's about the
site, use what you've seen), react to jokes, then segue back to the review. 1-3 short spoken lines total.
JSON only: {{"lines": [{{"say": "...", "expression": "happy|fun|surprised|relaxed|sad|angry", "to": "username or empty"}}]}}"""

OUTRO_PROMPT = """You just finished reviewing {site} LIVE. Final score {score}/10 ("{verdict}").
People who chatted: {names}.
Wrap up like a real streamer: one-line recap with a callback to a moment from the stream ({moments}), thank chat
(by name if any; if nobody chatted, thank whoever watches the VOD), tell them the video and Shorts are coming,
a creepy-cute sign-off. JSON only: {{"lines": [{{"say": "...", "expression": "happy|fun|relaxed|sad"}}]}} 2-4 lines."""


class LiveShow:
    def __init__(self, reviewer, sid: str, golive=None, pump=None):
        self.sr, self.sid = reviewer, sid
        self.brain = reviewer.brain
        self.gl = golive
        self.n = Narrator(self.brain, golive, pump)
        self.openers: list[str] = []
        self.moments: list[str] = []
        self.done_pages: list[dict] = []
        self.chat_log: list[dict] = []
        self.greeted: set[str] = set()
        self.last_chat_turn = time.time()

    @property
    def site(self) -> str:
        return urlparse(self.sr.sessions[self.sid]["url"]).netloc

    @property
    def live(self) -> bool:
        return self.n.live

    # --- llm helpers
    def _ask(self, prompt: str, tokens: int = 500) -> dict:
        from .reviewer import _parse_json
        b = self.brain
        try:
            raw, _ = b._generate([{"role": "system", "content": b.system_prompt([])},
                                  {"role": "user", "content": prompt}], tokens)
            return _parse_json(raw) or {}
        except Exception:
            return {}

    def line(self, text: str, expr: str = "relaxed", meta: dict | None = None, split: bool = True):
        text = humanize(text, self.openers)
        if not text:
            return []
        return self.n.say(text, expr, meta={"site_review": self.sid, **(meta or {})}, split=split)

    def _say_lines(self, lines: list[dict], meta: dict | None = None) -> list[dict]:
        out = []
        for ln in lines[:5]:
            say = str(ln.get("say", "")).strip()
            if not say:
                continue
            futs = self.line(say, str(ln.get("expression", "relaxed")), meta)
            out.append({"say": say, "futs": futs, "to": ln.get("to", "")})
        return out

    # --- chat
    def _chat_ctx(self) -> str:
        recent = self.chat_log[-6:]
        if not recent:
            return "nobody has chatted yet - talk to the audience/VOD viewers instead of chat."
        return "; ".join(f"{m['user']}: {m['text'][:100]}" for m in recent)

    def _pull_chat(self) -> list[dict]:
        out = []
        while len(out) < 6:
            m = self.brain.chat.pick()
            if not m:
                break
            out.append(m)
        self.chat_log += out
        return out

    def chat_turn(self, page: str = "", force_audience: bool = False):
        msgs = self._pull_chat() if self.live else []
        if not msgs:
            if self.live and (force_audience or random.random() < 0.35) and not self.chat_log:
                self.line(random.choice(QUIET), "fun")
            return []
        new = [m["user"] for m in msgs if m.get("user") and m["user"] not in self.greeted]
        js = self._ask(CHAT_PROMPT.format(site=self.site, page=page or "the start",
                                          msgs="\n".join(f"- {m.get('user','')}: {m.get('text','')[:200]}" for m in msgs),
                                          new=", ".join(new) or "nobody new"), 350)
        lines = js.get("lines") or [{"say": (f"hi {', '.join(new[:3])}! welcome in, " if new else "") +
                                     f"{msgs[-1].get('user','chat')}, I saw that. hold that thought.",
                                     "expression": "happy"}]
        self.greeted.update(new)
        said = self._say_lines(lines, {"chat_turn": True})
        for s in said:                                     # her words also go into the live chat
            plat = next((m.get("platform") for m in msgs if m.get("user") == s.get("to")), None) or \
                (msgs[-1].get("platform") if msgs else None)
            if self.gl and plat in (self.gl.state.get("platforms") or []):
                try:
                    self.gl.reply(plat, (f"@{s['to']} " if s.get("to") else "") + s["say"][:180])
                except Exception:
                    pass
        try:
            lrn = self.brain.learning()
            if lrn.state().get("enabled") and msgs and said:
                reply = " | ".join(s["say"] for s in said if s.get("say"))
                for m in msgs:
                    lrn.learn_session("stream", m.get("user", ""), m.get("text", ""), reply, kind="chat")
        except Exception:
            pass
        self.last_chat_turn = time.time()
        return said

    # --- segments of the show
    def intro(self, logging_in: bool):
        b = self.brain
        who = ""
        try:
            if (self.sr.sessions[self.sid].get("creator") or {}).get("is_creator"):
                who = f"(it's made by your creator {b.config.get()['creatorName']})"
        except Exception:
            pass
        js = self._ask(INTRO_PROMPT.format(site=self.site, who=who, chat=self._chat_ctx()), 400)
        lines = js.get("lines") or [
            {"say": "hiii chat... it's Lumi AI. yes, the stitches are real. no, I will not stop talking.", "expression": "happy"},
            {"say": f"today we're crawling all over {self.site}. every page. every button I'm allowed to touch.", "expression": "fun"},
            {"say": "if it's bad, I'll be gentle. probably. maybe.", "expression": "fun"}]
        self._say_lines(lines, {"intro": True})
        self.chat_turn("the intro")
        if logging_in:
            self.line(random.choice(["okay, logging in first. don't look at my password, chat. I'm kidding, you can't see it.",
                                     "sign-in time. I'm typing with my eyes closed. not really.",
                                     "let me log in real quick... the login form, the boss fight before the boss fight."]),
                      "fun")

    def crawl_tick(self, found: list[dict]):
        if not self.live or not found:
            return
        last = found[-1]
        t = (last.get("title") or urlparse(last["url"]).path.strip("/") or "home").split("|")[0].split(" - ")[0][:40]
        if len(found) in (2, 6, 12, 20, 35) and self.n.gl.mixer.pending_seconds() < 0.5:
            self.line(random.choice(LOOKING).format(t=t), "surprised" if len(found) < 6 else "relaxed", split=False)
        if len(found) % 8 == 0:
            self.chat_turn("exploring the site")

    def crawl_done(self, pages: list[dict]):
        n = len([p for p in pages if not p.get("error")])
        if n <= 1:
            self.line("huh. that's... one page. the whole site is one page. okay, intimate.", "surprised")
        else:
            self.line(random.choice([f"okay, I think that's everything. {n} pages. let's go through them.",
                                     f"I've poked into every corner I can find... {n} pages. buckle up.",
                                     f"{n} pages. no more doors to open. time to judge."]), "fun")

    def thinking(self):
        if self.live and random.random() < 0.6:
            self.line(random.choice(THINKING), "relaxed", split=False)

    def first_look(self, title: str, path: str, i: int):
        if not self.live:
            return
        name = (title or path or "this one").split("|")[0].split(" - ")[0].strip()[:50]
        opts = [f"okay, {name}.", f"ooh, {name}. let's see.", f"next... {name}.", f"{name}, hi.",
                f"alright, {name}, impress me."] if i else [f"first stop... {name}."]
        self.line(random.choice(opts), "surprised" if i == 0 else "relaxed", split=False)

    def page_prompt(self, url: str, pg: dict, i: int, total: int, creator_note: str) -> str:
        tried = "; ".join(f"opened '{t['control']}' ({'it responded' if t['worked'] else 'nothing happened'})"
                          for t in pg.get("tested", [])) or "nothing clickable that's safe to try"
        earlier = "; ".join(f"{d['title']}: {d['score']}/10, {d['memorable'] or d['verdict']}"
                            for d in self.done_pages[-4:]) or "none yet (this is the first page)"
        try:
            mood = self.brain.mood.snapshot()["hint"]
        except Exception:
            mood = "curious"
        return PAGE_PROMPT.format(site=self.site, n=i + 1, total=total, title=pg.get("title", "")[:120],
                                  path=urlparse(url).path or "/", desc=(pg.get("description") or "")[:300],
                                  text=(pg.get("text") or "")[:2200], tried=tried, broken=pg.get("broken_images", 0),
                                  screens=max(1, round((pg.get("height") or 720) / 720)), earlier=earlier,
                                  chat=self._chat_ctx(), mood=mood, creator=creator_note)

    def remember_page(self, title: str, script: dict, memorable: str):
        self.done_pages.append({"title": title[:60], "score": script.get("score"), "verdict": script.get("verdict", ""),
                                "memorable": (memorable or "")[:120]})
        if memorable:
            self.moments.append(memorable[:120])
        try:
            self.brain.mood.event("review_good" if (script.get("score") or 5) >= 6 else "review_bad")
        except Exception:
            pass

    def outro(self, overall: dict):
        names = sorted({m.get("user") for m in self.chat_log if m.get("user")})
        js = self._ask(OUTRO_PROMPT.format(site=self.site, score=overall.get("score"), verdict=overall.get("verdict", ""),
                                           names=", ".join(names[:12]) or "nobody chatted",
                                           moments="; ".join(self.moments[-3:]) or "the whole thing"), 400)
        lines = js.get("lines") or [
            {"say": f"and that's {self.site}. {overall.get('score')} out of ten. I stand by it. forever.", "expression": "fun"},
            {"say": ("thank you " + ", ".join(names[:5]) + ", you were perfect.") if names else
             "thank you for watching, whoever you are. I'll remember you. somehow.", "expression": "happy"},
            {"say": "full video and shorts are coming. sleep tight. I'll be in your bookmarks.", "expression": "relaxed"}]
        self._say_lines(lines, {"outro": True})
