"""The VTuber brain: persona + memory -> LumiChat reply -> sentiment expression -> TTS + viseme timeline -> event bus."""
from __future__ import annotations

import json
import queue
import re
import threading
import time
import uuid
from pathlib import Path

from . import safety, sentiment, visemes
from .chat_ingest import ChatQueue, TwitchListener, YouTubeListener
from .config import TentariConfig
from .mood import Mood
from .persona import Memory, PersonaStore
from .stt import STT
from .tts import TTS


BRAINLESS = "Ugh, my brain isn't loaded"


class _Quiet:
    """Minimal progress object for ChatEngine.chat outside the job system."""
    def __call__(self, *a, **k): pass
    def stage(self, *a, **k): pass
    def log(self, *a, **k): pass
    def check(self): pass


def clean_for_speech(text: str) -> str:
    text = re.sub(r"https?://\S+", "", text or "")
    text = re.sub(r"[*_`#>\[\]]", "", text)
    text = re.sub(r"\s+", " ", text).strip()
    return text[:600]


class VTuberBrain:
    def __init__(self, ctx, llm=None, tts=None):
        self.ctx = ctx
        self.root = Path(ctx.paths.root) / "vtuber"
        self.audio_dir = Path(ctx.paths.outputs) / "vtuber"
        self.audio_dir.mkdir(parents=True, exist_ok=True)
        self.persona = PersonaStore(self.root)
        self.memory = Memory(self.root)
        self.tts = tts or TTS(ctx.paths.models)
        self.stt = STT(ctx.paths.models)
        self._llm = llm                       # injectable for tests: callable(messages, max_tokens) -> str
        self._subs: list[queue.Queue] = []
        self._lock = threading.Lock()
        self._speak_lock = threading.Lock()
        self.listeners = {}
        cfg = self.persona.get()["chat"]
        self.chat = ChatQueue(cfg["max_queue"], cfg["blocklist"])
        self._picker = None
        self.chat_paused = False            # the live show takes chat turns itself between pages
        self._stop = threading.Event()
        self.last_event: dict | None = None
        self.config = TentariConfig(self.root)
        self.mood = Mood(self.root)
        self._learning = None
        self._mode_file = self.root / "mode.json"
        try:
            self.mode = json.loads(self._mode_file.read_text("utf-8"))
        except Exception:
            self.mode = {}
        self.mode = {"evil": bool(self.mode.get("evil")), "cohost": bool(self.mode.get("cohost"))}

    # ---- modes / learning ----
    def set_mode(self, evil: bool | None = None, cohost: bool | None = None) -> dict:
        if evil is not None:
            if bool(evil) != self.mode.get("evil"):
                self._evil_look(bool(evil))
            self.mode["evil"] = bool(evil)
        if cohost is not None:
            self.mode["cohost"] = bool(cohost)
        self._mode_file.write_text(json.dumps(self.mode), "utf-8")
        self.publish({"type": "mode", **self.mode, "mood": self.mood.snapshot()})
        return dict(self.mode)

    def _evil_look(self, on: bool):
        """Evil mode can switch her to a chosen 'evil outfit' look (tentari.json evil.look + evil.auto_look) and
        restores the previous look when evil mode ends."""
        ev = self.config.get().get("evil") or {}
        if not (ev.get("auto_look") and ev.get("look")):
            return
        f = Path(self.root) / "reviews_settings.json"
        try:
            st = json.loads(f.read_text("utf-8"))
        except Exception:
            st = {}
        if on:
            self.mode["normal_look"] = st.get("look", "")
            st["look"] = ev["look"]
        elif self.mode.get("normal_look"):
            st["look"] = self.mode.pop("normal_look")
        else:
            return
        f.write_text(json.dumps(st, indent=2), "utf-8")
        self.publish({"type": "look", "look": st["look"], "framing": st.get("framing", "upper")})

    def alive(self):
        if getattr(self, "_alive", None) is None:
            from .aliveness import Alive
            self._alive = Alive(self.root)
        return self._alive

    def start_background(self):
        """Started once by the server: nightly training loop (independent of whether anything touched learning)."""
        if not getattr(self, "_bg_started", False):
            self._bg_started = True
            threading.Timer(30, self.learning).start()

    def learning(self):
        if self._learning is None:
            from .learning import LearningStore
            self._learning = LearningStore(self.root, lumi=getattr(self.ctx, "lumi", None), stt=self.stt)
            threading.Thread(target=self._nightly_loop, daemon=True, name="lumi-nightly").start()
            try:
                from ..lumi import runs as _runs
                _runs.GATE = self._train_gate
            except Exception:
                pass
        return self._learning

    def _train_gate(self):
        """Reason training must wait right now, or None. Live stream always wins; low free memory backs off."""
        gl = getattr(self, "_golive", None)
        if gl and gl.state.get("live"):
            return "Lumi is live - training resumes after the stream"
        try:
            import psutil
            vm = psutil.virtual_memory()
            if vm.available < 1.2 * 1024 ** 3 and psutil.swap_memory().percent > 85:
                return f"memory low ({vm.available / 1024 ** 3:.1f} GB free) - backing off so the app stays up"
        except Exception:
            pass
        return None

    def _nightly_loop(self):
        """Nightly QLoRA (clean + eval pipeline in Lumi's trainer); skipped while live or a job is running."""
        while True:
            time.sleep(600)
            try:
                gl = getattr(self, "_golive", None)
                from . import jobs as _jb
                busy = bool(gl and gl.state.get("live")) or any(j.get("status") == "running" for j in list(_jb.board().jobs.values()))
                r = self._learning.nightly_tick(busy=busy)
                if r is not None:
                    self.publish({"type": "learning", "nightly": r})
            except Exception:
                pass

    def reviewer(self):
        if getattr(self, "_reviewer", None) is None:
            from .reviewer import Reviewer
            self._reviewer = Reviewer(self)
        return self._reviewer

    def vts(self):
        if getattr(self, "_vts", None) is None:
            from .vts import VTSClient
            self._vts = VTSClient(self.root)
        return self._vts

    def is_creator(self, user: str, source: str = "") -> bool:
        c = self.config.get()
        return source == "cohost" or bool(user) and user.lower().lstrip("@") in {
            c.get("creatorUsername", "").lower(), c.get("creatorName", "").lower()}

    def system_prompt(self, memories: list[str]) -> str:
        c = self.config.get()
        evil = self.mode["evil"]
        blk = c["evil"] if evil else c
        p = self.persona.get()
        aliases = ", ".join(c.get("alias", []))
        parts = [self.config.fill(blk.get("persona", "")),
                 f"Speaking style: {blk.get('speakingStyle', '')}",
                 f"Your creator is {c['creatorName']} (username {c['creatorUsername']}); you know they built you."
                 + (f" People also call you {aliases}." if aliases else ""),
                 self._creator_aliases_line(c),
                 "Current mood: " + self.mood.snapshot()["hint"],
                 "Rules: " + " ".join(p["rules"]) + " Never use slurs, hate, threats, sexual content, or jokes about "
                 "protected traits; never share anyone's personal info." + (
                     " Roasts target choices, takes and setups only, never who someone is." if evil else "")]
        if self.mode["cohost"]:
            parts.append(f"You are co-hosting live with {c['creatorName']}: banter with them, keep it short, "
                         "let them talk.")
        if memories:
            parts.append("Things you remember:\n" + "\n".join(f"- {m}" for m in memories))
        return "\n\n".join(x for x in parts if x)

    @staticmethod
    def _creator_aliases_line(c: dict) -> str:
        from .creator import aliases as _al
        al = _al(c)
        if not al:
            return ""
        names = "; ".join(f"{k} ({v})" if v else k for k, v in al.items())
        return (f"{c['creatorName']} also goes by: {names}. Any spelling or spacing of these (e.g. 'Grim Virus', "
                "'grimvirus', 'Main Directory') means him. If a site, app, song or product is made by or credits "
                "any of these names, it's your creator's work and you know it; you still review it honestly.")

    def _deflect(self) -> str:
        return safety.SAFE_DEFLECT["evil" if self.mode["evil"] else "normal"]

    # ---- event bus (SSE) ----
    def subscribe(self) -> queue.Queue:
        q = queue.Queue(maxsize=50)
        with self._lock:
            self._subs.append(q)
        return q

    def unsubscribe(self, q):
        with self._lock:
            if q in self._subs:
                self._subs.remove(q)

    def publish(self, ev: dict):
        self.last_event = ev
        with self._lock:
            for q in list(self._subs):
                try:
                    q.put_nowait(ev)
                except queue.Full:
                    pass

    # ---- thinking ----
    def _generate(self, messages: list[dict], max_tokens: int) -> tuple[str, str]:
        if self._llm:
            return self._llm(messages, max_tokens), "test"
        try:
            adapter = self.config.get()["evil"].get("adapter") if self.mode["evil"] else self.config.get().get("adapter")
            r = self.ctx.chat_engine().chat(_Quiet(), messages, use_rag=False, max_tokens=max_tokens, persona=False,
                                            model_id=adapter or None)
            return r.get("text", "").strip(), r.get("model", "")
        except Exception as e:
            try:      # a trained LumiChat version that won't load must never leave her mute: fall back to the base
                from ..lumi import catalog as _cat
                base = next((o["id"] for o in _cat.options(self.ctx, self.ctx.lumi(), "chat")
                             if o.get("kind") == "base" and o.get("installed")), None)
                if base:
                    r = self.ctx.chat_engine().chat(_Quiet(), messages, use_rag=False, max_tokens=max_tokens,
                                                    persona=False, model_id=base)
                    return r.get("text", "").strip(), r.get("model", "") + " (fallback)"
            except Exception:
                pass
            return (BRAINLESS + ". Download a chat model in Settings and I'll actually have opinions. "
                    f"({str(e)[:80]})"), ""

    def reply(self, text: str, user: str = "", source: str = "local") -> dict:
        p = self.persona.get()
        filt = self.config.get().get("filter")
        creator = self.is_creator(user, source)
        if creator:
            self.mood.event("creator_spoke")
        if source not in ("system", "review"):
            self.mood.from_sentiment(sentiment.analyze(text))
        chk = safety.check(text, filt)
        if not chk["ok"]:
            return {"text": self._deflect(), "model": "", "memories": [], "blocked": chk}
        mems = self.memory.recall(text, k=5, user=user)
        lrn = self.learning()
        if lrn.state().get("enabled") or lrn.count():
            try:
                mems += [m["text"][:300] for m in lrn.recall(text, k=3)]
            except Exception:
                pass
        # never feed her own "brain isn't loaded" errors back in - a small model just parrots them
        recent = [m for m in self.memory.recent if BRAINLESS not in str(m.get("content", ""))]
        sysp = self.system_prompt(mems)
        try:
            from .knowledge import Knowledge
            kb = Knowledge(self.root).block(text)
            if kb:
                sysp += "\n\n" + kb
        except Exception:
            pass
        try:
            al = self.alive()
            if user and source not in ("system", "review", "local"):
                al.seen(user, source)
            ex = al.extras(self.config.get(), user, creator)
            if ex:
                sysp += "\n\n" + ex
        except Exception:
            al = None
        msgs = [{"role": "system", "content": sysp}] + recent
        who = f"{user} (your creator)" if creator and user else user
        msgs.append({"role": "user", "content": f"[{source}] {who}: {text}" if who else text})
        out, model = self._generate(msgs, int(p.get("max_tokens", 160)))
        if BRAINLESS in out:
            return {"text": out, "model": model, "memories": mems, "error": True}
        if al is not None and al.too_similar(out):           # no repetitive phrasing: one retry, nudged
            msgs[0]["content"] += "\nYour draft repeated yourself. Say it completely differently."
            out2, _m2 = self._generate(msgs, int(p.get("max_tokens", 160)))
            if out2 and BRAINLESS not in out2:
                out = out2
        if al is not None:
            al.said(out)
        out = clean_for_speech(out) or "..."
        if safety.floor_violations(out) or safety.custom_violations(out, filt):
            out = self._deflect()
        out = safety.redact(out)
        self.memory.observe(user, safety.redact(text), out)
        if lrn.state().get("enabled") and source not in ("system",):
            try:
                lrn.learn_chat(user, text, out)
            except Exception:
                pass
        return {"text": out, "model": model, "memories": mems}

    def speak(self, text: str, expression: dict | None = None, meta: dict | None = None) -> dict:
        """TTS + visemes + expression -> publish one 'say' event (serialized so lines never overlap)."""
        with self._speak_lock:
            expression = dict(expression or sentiment.analyze(text))
            snap = self.mood.snapshot()
            if self.mode["evil"]:
                allowed = self.config.get()["evil"].get("expressions") or ["angry"]
                if expression["expression"] not in allowed:
                    expression["expression"] = allowed[0]
            elif expression["expression"] == "neutral":
                expression["expression"] = snap["expression_bias"]
                expression["intensity"] = min(expression.get("intensity", 0.4), 0.45)
            ev = {"type": "say", "id": uuid.uuid4().hex[:12], "text": text, "expression": expression["expression"],
                  "intensity": expression["intensity"], "t": time.time(), "mood": snap["mood"],
                  "evil": self.mode["evil"], **(meta or {})}
            try:
                samples, sr = self.tts.synth(text, self.voice())
                (self.audio_dir / f"{ev['id']}.wav").write_bytes(visemes.write_wav(samples, sr))
                ev["audio"] = f"/api/vtuber/audio/{ev['id']}.wav"
                ev["visemes"] = visemes.timeline(samples, sr)
                self.last_say = {"until": time.time() + len(samples) / float(sr), "expression": ev["expression"]}
            except Exception as e:
                ev["audio"] = None
                ev["tts_error"] = str(e)[:300]
                ev["visemes"] = visemes.text_timeline(text)
            if ev.get("audio") and not ev.get("phone_call") and self.monitor_settings()["hear_locally"]:
                ev["monitor"] = True              # played on this computer's speakers; pages must not play it too
                self._monitor(self.audio_dir / f"{ev['id']}.wav")
            self.publish(ev)
            return ev

    # ---- local monitor: hear her on the Mac speakers (reviews, live, Just Chatting)
    def monitor_settings(self, patch: dict | None = None) -> dict:
        import json as _j
        f = Path(self.root) / "monitor.json"
        try:
            d = _j.loads(f.read_text())
        except (OSError, ValueError):
            d = {}
        d = {"hear_locally": bool(d.get("hear_locally", True))}
        if patch:
            d.update(patch)
            try:
                f.write_text(_j.dumps(d))
            except OSError:
                pass
        return d

    def _monitor(self, wav):
        """Queue a WAV for local playback (one at a time, in order). macOS: afplay; elsewhere: ffplay/aplay if present."""
        import queue as _q
        import shutil as _sh
        import subprocess as _sp
        if getattr(self, "_monq", None) is None:
            self._monq = _q.Queue()

            def run():
                while True:
                    w = self._monq.get()
                    player = _sh.which("afplay") or _sh.which("paplay") or _sh.which("aplay")
                    if not player:
                        continue
                    try:
                        mx = getattr(getattr(self, "_golive", None), "mixer", None)
                        if mx is not None and getattr(self._golive, "state", {}).get("live"):
                            t0 = time.time()      # live: start when the stream's mixer starts this line
                            while time.time() - t0 < 60 and not (mx.current and str(w).endswith(f"{mx.current.get('id')}.wav")):
                                time.sleep(0.03)
                        self.monitor_proc = _sp.Popen([player, str(w)], stdout=_sp.DEVNULL, stderr=_sp.DEVNULL)
                        self.monitor_proc.wait(timeout=180)
                        self.monitor_played = getattr(self, "monitor_played", 0) + 1
                    except Exception:
                        pass
            import threading as _t
            _t.Thread(target=run, name="lumi-monitor", daemon=True).start()
        self._monq.put(wav)

    def voice(self) -> dict:
        base = self.config.get()["evil"]["voice"] if self.mode["evil"] else self.persona.get()["voice"]
        v = self.mood.apply_voice(base)
        try:
            vid = self.voices().active_voice_id()
            if vid and not self.mode["evil"]:
                v = {**v, "xai_voice_id": vid}
        except Exception:
            pass
        return v

    # ---- LumiAI Reviews: site reviewer, YouTube, looks library, voices (lazy) ----
    def calls(self):
        if getattr(self, "_calls", None) is None:
            from .calls import Calls
            self._calls = Calls(self)
        return self._calls

    def just_chat(self):
        if getattr(self, "_jc", None) is None:
            from .just_chat import JustChatting
            self._jc = JustChatting(self)
            if self._jc.saved_state().get("running"):        # backend restarted mid-session: resume it
                import threading
                threading.Thread(target=self._jc.recover, name="justchat-resume", daemon=True).start()
        return self._jc

    def site_reviewer(self):
        if getattr(self, "_site", None) is None:
            from .site_review import SiteReviewer
            self._site = SiteReviewer(self)
        return self._site

    def youtube(self):
        if getattr(self, "_yt", None) is None:
            from .youtube import YouTube
            self._yt = YouTube(self.root)
        return self._yt

    def social(self):
        if getattr(self, "_social", None) is None:
            from .social import Social
            self._social = Social(self.root, public_url=self._public_url)
        return self._social

    def _public_url(self, path):
        """Temporary signed https link for Meta to fetch a video: upload to the connected GCS bucket."""
        from pathlib import Path as _P
        cm = self.ctx.cloud()
        conn = next((c for c in cm.list() if c["provider"] == "gcs"), None)
        if not conn:
            raise RuntimeError("connect your Google Cloud bucket in Data & Cloud first (Meta needs a public link)")
        g = cm.connector(conn["id"])
        key = f"reviews/social/{int(time.time())}_{_P(path).name}"
        g.put(key, _P(path))
        return g.signed_url(key, minutes=120)

    def golive(self):
        if getattr(self, "_golive", None) is None:
            from .golive import GoLive
            self._golive = GoLive(self, self.root)
        return self._golive

    def library(self):
        if getattr(self, "_lib", None) is None:
            from .library import Library
            self._lib = Library(self.root, Path(__file__).resolve().parent.parent / "web" / "vtuber" / "models")
            self._lib.load_jobs()
        return self._lib

    def voices(self):
        if getattr(self, "_voices", None) is None:
            from .voice import VoiceBank
            self._voices = VoiceBank(self.root)
        return self._voices

    def handle(self, text: str, user: str = "", source: str = "local") -> dict:
        r = self.reply(text, user, source)
        ev = self.speak(r["text"], meta={"in_reply_to": {"user": user, "text": text, "source": source},
                                         "model": r["model"]})
        return ev

    # ---- live chat ----
    def start_chat(self, platform: str, channel: str = "", video_id: str = "", api_key: str = "") -> dict:
        self.stop_chat(platform)
        on = lambda m: self.chat.push(m)  # noqa: E731
        if platform == "twitch":
            if not re.fullmatch(r"[A-Za-z0-9_]{3,25}", channel or ""):
                raise ValueError("twitch channel name required")
            lst = TwitchListener(channel, on)
        elif platform == "youtube":
            if not video_id or not api_key:
                raise ValueError("youtube needs video_id and a YouTube Data API key")
            lst = YouTubeListener(video_id, api_key, on)
        else:
            raise ValueError("platform must be twitch or youtube")
        self.listeners[platform] = lst.start()
        self._ensure_picker()
        return self.status()

    def stop_chat(self, platform: str = "") -> dict:
        for k in [platform] if platform else list(self.listeners):
            lst = self.listeners.pop(k, None)
            if lst:
                lst.stop()
        return self.status()

    def _ensure_picker(self):
        if self._picker and self._picker.is_alive():
            return

        def loop():
            self._last_spoke = time.time()
            while not self._stop.is_set():
                every = float(self.persona.get()["chat"].get("reply_every_s", 8.0))
                if self._stop.wait(every):
                    break
                if not self.listeners or self.chat_paused:
                    continue
                m = self.chat.pick()
                if not m and time.time() - getattr(self, "_last_spoke", time.time()) > 45:
                    self._last_spoke = time.time()          # quiet chat: say something on her own
                    try:
                        self.handle(self.alive().spontaneous_prompt(), "", "system")
                    except Exception:
                        pass
                    continue
                if m:
                    self._last_spoke = time.time()
                    try:
                        self.handle(m["text"], m.get("user", ""), m.get("platform", "chat"))
                    except Exception as e:
                        self.publish({"type": "error", "error": str(e)[:300]})
        from ..feature_guard import supervise
        self._picker = supervise("chat-picker", loop)          # auto-restarts if the loop ever crashes

    def status(self) -> dict:
        return {"listeners": {k: {"running": v.running, "error": v.error} for k, v in self.listeners.items()},
                "queued": len(self.chat.items), "tts": self.tts.engines(), "stt": STT.available(),
                "persona": self.persona.get()["name"], "mode": dict(self.mode), "mood": self.mood.snapshot(),
                "learning": self.learning().state()}
