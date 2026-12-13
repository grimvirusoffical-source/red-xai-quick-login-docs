"""Real-time, full-duplex prank calls over Twilio Media Streams (bidirectional websocket).

  TwiML <Connect><Stream url="wss://<public>/api/vtuber/calls/media/<cid>"><Parameter k=token/></Stream></Connect>
  Twilio -> us : 8 kHz mu-law frames of the CALLEE only (inbound track)
     - played live on the Mac speakers (ffmpeg -> AudioToolbox, if "Hear her locally" is on), in the app
       (SSE `call_audio`, WebAudio) and mixed into the stream when live (AudioMixer.add_overlay)
     - energy VAD + endpointing -> streaming STT (partials every ~1 s, final on end of utterance)
     - barge-in: callee talks over her for >240 ms -> Twilio `clear` (drops her queued audio) + cancel her reply
  us -> Twilio : her reply (LumiChat) sentence by sentence: TTS -> 8 kHz mu-law -> `media` + `mark`
Guardrails stay: fixed AI disclosure is the first thing she says; any stop request -> goodbye, hang up, do-not-call;
safety floor on every line; time/turn limits. Dialling rules (DNC, no emergency/short codes, caller ID = grim's
Twilio number) are enforced in Calls.start before a call exists at all.
"""
from __future__ import annotations

import base64
import json
import queue
import re
import tempfile
import threading
import time
import wave
from pathlib import Path

import numpy as np

from . import safety
from .calls import MAX_SECONDS, MAX_TURNS, STOP

RATE = 8000
FRAME = 160                      # 20 ms at 8 kHz


# ---------------------------------------------------------------- G.711 mu-law
def _dec_table():
    t = np.zeros(256, np.int16)
    for i in range(256):
        u = ~i & 0xFF
        e, m = (u >> 4) & 7, u & 0x0F
        s = (((m << 3) + 0x84) << e) - 0x84
        t[i] = -s if u & 0x80 else s
    return t


MU_DEC = _dec_table()


def ulaw_decode(b: bytes) -> np.ndarray:
    return MU_DEC[np.frombuffer(b, np.uint8)]


def ulaw_encode(pcm) -> bytes:
    x = np.asarray(pcm).astype(np.int32)
    sign = (x < 0).astype(np.int32)
    x = np.minimum(np.abs(x), 32635) + 0x84
    e = np.clip(np.floor(np.log2(x)).astype(np.int32) - 7, 0, 7)
    m = (x >> (e + 3)) & 0x0F
    return (~((sign << 7) | (e << 4) | m) & 0xFF).astype(np.uint8).tobytes()


def resample(a: np.ndarray, sr: int, to: int) -> np.ndarray:
    a = np.asarray(a, dtype=np.float32)
    if sr == to or not len(a):
        return a
    return np.interp(np.linspace(0, len(a) - 1, int(len(a) * to / sr)), np.arange(len(a)), a)


def rms(a) -> float:
    a = np.asarray(a, dtype=np.float32)
    return float(np.sqrt((a * a).mean())) if len(a) else 0.0


SENT = re.compile(r"(?<=[.!?])\s+")


# ---------------------------------------------------------------- where the callee's audio goes
class CalleeAudio:
    """Mac speakers (persistent ffmpeg -> AudioToolbox), the app (SSE call_audio), the stream mixer when live."""

    def __init__(self, brain, cid: str, player=None):
        self.brain, self.cid = brain, cid
        self.buf = bytearray()
        self.local = False
        self.proc = None
        try:
            self.local = bool(brain.monitor_settings()["hear_locally"])
        except Exception:
            pass
        if self.local:
            self.proc = player() if player else self._player()
            self.local = self.proc is not None

    @staticmethod
    def _player():
        import platform
        import subprocess
        if platform.system() != "Darwin":
            return None
        try:
            from .golive import find_ffmpeg
            return subprocess.Popen([find_ffmpeg(), "-loglevel", "quiet", "-f", "s16le", "-ar", str(RATE), "-ac", "1",
                                     "-i", "pipe:0", "-f", "audiotoolbox", "-"], stdin=subprocess.PIPE,
                                    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        except Exception:
            return None

    def feed(self, pcm: np.ndarray, level: float):
        b = pcm.astype(np.int16).tobytes()
        if self.proc is not None:
            try:
                self.proc.stdin.write(b)
                self.proc.stdin.flush()
            except Exception:
                self.proc = None
        gl = getattr(self.brain, "_golive", None)
        if gl is not None and getattr(gl, "state", {}).get("live"):
            try:
                gl.mixer.add_overlay(b, RATE)
            except Exception:
                pass
        self.buf += b
        if len(self.buf) >= 2 * RATE // 10:                    # ~100 ms per app event
            self.brain.publish({"type": "call_audio", "call": self.cid, "rate": RATE, "level": round(level, 3),
                                "pcm": base64.b64encode(bytes(self.buf)).decode(), "monitor": self.local})
            self.buf.clear()

    def close(self):
        if self.proc is not None:
            try:
                self.proc.stdin.close()
                self.proc.terminate()
            except Exception:
                pass
            self.proc = None


# ---------------------------------------------------------------- one live call
class MediaCall:
    VOICE_ON = 3          # voiced frames (60 ms) to start an utterance
    END_SIL = 35          # silent frames (700 ms) to end it
    BARGE = 12            # voiced frames (240 ms) over her voice = barge-in
    PARTIAL_EVERY = 1.0   # s between streaming partial transcripts

    def __init__(self, calls, c: dict, send, stt=None, speak=None, audio=None, hangup=None, clock=time.monotonic):
        self.calls, self.c, self._send = calls, c, send
        self.brain = calls.brain
        self.stt = stt or self._stt
        self.speak_fn = speak or self._tts
        self.audio = audio
        self.hangup_fn = hangup or (lambda reason: calls.hangup(c["id"], reason))
        self.clock = clock
        self.sid = ""
        self.ok = False
        self.floor = 300.0
        self.voiced = self.sil = 0
        self.utt: list[np.ndarray] = []
        self.in_utt = False
        self.last_partial = 0.0
        self.speaking_until = 0.0
        self.gen = 0                       # bumps on barge-in: cancels her current reply
        self.marks: set[str] = set()
        self.closed = False
        self.ended = threading.Event()
        self.metrics = {"barge_ins": 0, "latency_ms": [], "partials": 0}
        self.q: queue.Queue = queue.Queue()
        self._partial_busy = False
        self.lock = threading.Lock()
        self.worker = threading.Thread(target=self._work, daemon=True, name=f"call-{c['id']}")
        self.worker.start()

    # ---- io
    def send(self, m: dict):
        if not self.closed:
            try:
                self._send(m)
            except Exception:
                self.closed = True

    def publish(self, ev: dict):
        try:
            self.brain.publish({"call": self.c["id"], **ev})
        except Exception:
            pass

    def speaking(self) -> bool:
        return self.clock() < self.speaking_until

    # ---- Twilio messages
    def on_message(self, m: dict):
        ev = m.get("event")
        if ev == "start":
            st = m.get("start") or {}
            k = (st.get("customParameters") or {}).get("k", "")
            import hmac
            if not hmac.compare_digest(str(self.c.get("token", "")), str(k)):
                self.closed = True
                raise PermissionError("bad stream token")
            self.sid = m.get("streamSid") or st.get("streamSid", "")
            self.ok = True
            self.c["status"] = "in-progress"
            self.c["answered"] = time.time()
            self.publish({"type": "call_state", "state": "answered"})
            self.q.put(("open", None))
        elif ev == "media" and self.ok:
            md = m.get("media") or {}
            if md.get("track", "inbound") != "inbound":
                return
            pcm = ulaw_decode(base64.b64decode(md.get("payload", "")))
            for i in range(0, len(pcm), FRAME):                 # VAD works on 20 ms frames whatever the chunking
                self._audio(pcm[i:i + FRAME])
        elif ev == "mark":
            self.marks.add((m.get("mark") or {}).get("name", ""))
        elif ev == "stop":
            self.close("callee hung up")

    def _audio(self, pcm: np.ndarray):
        lv = rms(pcm)
        level = min(1.0, lv / 4000.0)
        if self.audio:
            self.audio.feed(pcm, level)
        thr = max(500.0, self.floor * 3.0)
        voiced = lv > thr
        if not voiced and not self.in_utt:
            self.floor = 0.95 * self.floor + 0.05 * lv
        if voiced:
            self.voiced += 1
            self.sil = 0
        else:
            self.sil += 1
            if not self.in_utt:
                self.voiced = 0
        if self.speaking() and self.voiced >= self.BARGE:
            self.barge_in()
        if not self.in_utt and self.voiced >= self.VOICE_ON:
            self.in_utt = True
            self.last_partial = self.clock()
        if self.in_utt:
            self.utt.append(pcm)
            if self.clock() - self.last_partial >= self.PARTIAL_EVERY and not self._partial_busy:
                self.last_partial = self.clock()
                self._partial(np.concatenate(self.utt))
            if self.sil >= self.END_SIL:
                a = np.concatenate(self.utt)
                self.utt, self.in_utt, self.voiced = [], False, 0
                self.q.put(("said", (a, self.clock())))

    def barge_in(self):
        with self.lock:
            if not self.speaking():
                return
            self.gen += 1
            self.speaking_until = 0.0
        self.send({"event": "clear", "streamSid": self.sid})
        self.metrics["barge_ins"] += 1
        self.c["transcript"].append({"t": time.time(), "who": "system", "text": "(they cut in - she stopped talking)"})
        self.publish({"type": "call_state", "state": "barge_in"})

    def _partial(self, a: np.ndarray):
        self._partial_busy = True

        def run():
            try:
                t = self.stt(a)
                if t:
                    self.metrics["partials"] += 1
                    self.publish({"type": "call_partial", "text": safety.redact(t)[:300]})
            except Exception:
                pass
            finally:
                self._partial_busy = False
        threading.Thread(target=run, daemon=True).start()

    # ---- her side
    def say(self, text: str, gen: int | None = None) -> bool:
        """TTS sentence by sentence -> Twilio. Returns False if a barge-in cancelled it."""
        gen = self.gen if gen is None else gen
        filt = None
        try:
            filt = self.brain.config.get().get("filter")
        except Exception:
            pass
        if safety.floor_violations(text) or safety.custom_violations(text, filt):
            text = "Sorry, let's keep this friendly."
        text = safety.redact(text)
        self.c["transcript"].append({"t": time.time(), "who": "lumi", "text": text})
        for i, sent in enumerate(s for s in SENT.split(text) if s.strip()):
            if gen != self.gen or self.closed:
                return False
            pcm = self.speak_fn(sent)
            if gen != self.gen or self.closed:
                return False
            mu = ulaw_encode(np.clip(pcm, -32768, 32767))
            for j in range(0, len(mu), 800):                    # 100 ms per message
                self.send({"event": "media", "streamSid": self.sid,
                           "media": {"payload": base64.b64encode(mu[j:j + 800]).decode()}})
            name = f"{gen}-{i}-{len(self.c['transcript'])}"
            self.send({"event": "mark", "streamSid": self.sid, "mark": {"name": name}})
            with self.lock:
                self.speaking_until = max(self.clock(), self.speaking_until) + len(mu) / RATE
        return gen == self.gen

    def _tts(self, text: str) -> np.ndarray:
        try:
            local = bool(self.brain.monitor_settings()["hear_locally"])
        except Exception:
            local = False
        # app avatar lip-syncs this line; monitor=True tells pages not to play it (the Mac speakers already do)
        ev = self.brain.speak(text, meta={"phone_call": self.c["id"], "monitor": local})
        wav = Path(self.brain.audio_dir) / f"{ev['id']}.wav"
        if local:
            self.brain._monitor(wav)
        with wave.open(str(wav), "rb") as w:
            sr, ch = w.getframerate(), w.getnchannels()
            a = np.frombuffer(w.readframes(w.getnframes()), np.int16).astype(np.float32)
        if ch > 1:
            a = a.reshape(-1, ch).mean(axis=1)
        return resample(a, sr, RATE)

    def _stt(self, a: np.ndarray) -> str:
        with tempfile.NamedTemporaryFile(suffix=".wav", delete=False) as f:
            p = Path(f.name)
        try:
            with wave.open(str(p), "wb") as w:
                w.setnchannels(1)
                w.setsampwidth(2)
                w.setframerate(RATE)
                w.writeframes(np.asarray(a).astype(np.int16).tobytes())
            return self.brain.stt.transcribe(p) or ""
        finally:
            p.unlink(missing_ok=True)

    def wait_played(self, limit: float = 15.0):
        t0 = self.clock()
        while self.speaking() and self.clock() - t0 < limit and not self.closed:
            time.sleep(0.05)

    def _work(self):
        while not self.ended.is_set():
            try:
                kind, data = self.q.get(timeout=0.5)
            except queue.Empty:
                if self.ok and time.time() - self.c["started"] > MAX_SECONDS:
                    self._bye("Okay, I've got to run. Thanks for chatting, bye!", "time limit")
                continue
            try:
                if kind == "open":
                    creator = self.brain.config.get().get("creatorName") or "grim"
                    # fixed disclosure goes out first (no LLM wait), the hook is generated meanwhile
                    hook = {}
                    th = threading.Thread(target=lambda: hook.setdefault("t", self.calls._reply(
                        self.c, "(The call just connected. After your disclosure, open with one short friendly, funny "
                                "line" + (f" about: {self.c['goal']}" if self.c.get("goal") else "") + ".)")), daemon=True)
                    th.start()
                    self.say(f"Hi! Heads up, I'm Lumi, an AI assistant calling on behalf of {creator}. "
                             "If you'd rather not chat, just say stop and I'll hang up.")
                    th.join(20)
                    if hook.get("t"):
                        self.say(hook["t"])
                elif kind == "said":
                    self._turn(*data)
            except Exception as e:
                self.c["error"] = str(e)[:200]

    def _turn(self, a: np.ndarray, t_end: float):
        said = (self.stt(a) or "").strip()
        if not said:
            return
        self.c["turns"] = self.c.get("turns", 0) + 1
        self.c["transcript"].append({"t": time.time(), "who": "them", "text": safety.redact(said)[:500]})
        self.publish({"type": "call_heard", "text": safety.redact(said)[:300]})
        if STOP.search(said):
            self.calls.dnc_add(self.c["to"], "asked to stop during a call")
            self._bye("Of course, sorry to bother you. I won't call again. Bye!",
                      "callee asked to stop - added to do-not-call")
            return
        if self.c["turns"] > MAX_TURNS:
            self._bye("Okay, I've got to run. Thanks for chatting, bye!", "time limit")
            return
        gen = self.gen
        reply = self.calls._reply(self.c, said)
        if gen != self.gen:
            return                                    # they kept talking: answer the newer thing instead
        self.metrics["latency_ms"].append(int((self.clock() - t_end) * 1000))
        self.say(reply, gen)
        self.calls._persist(self.c)

    def _bye(self, text: str, reason: str):
        self.gen += 1
        self.say(text)
        self.wait_played()
        self.hangup_fn(reason)
        self.close(reason)

    def close(self, reason: str = "ended"):
        if self.ended.is_set():
            return
        self.ended.set()
        self.closed = True
        if self.audio:
            self.audio.close()
        if self.c.get("status") != "ended":
            self.calls._end(self.c, reason)
        self.publish({"type": "call_state", "state": "ended", "reason": reason})


# ---------------------------------------------------------------- minimal websocket server side (stdlib)
import hashlib as _hl  # noqa: E402
import struct as _st  # noqa: E402

WS_GUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"


def ws_accept_key(key: str) -> str:
    return base64.b64encode(_hl.sha1((key + WS_GUID).encode()).digest()).decode()


def ws_send(sock, text: str, lock=None, opcode=1):
    data = text.encode() if isinstance(text, str) else text
    n = len(data)
    hdr = bytes([0x80 | opcode]) + (bytes([n]) if n < 126 else bytes([126]) + _st.pack(">H", n) if n < 65536
                                     else bytes([127]) + _st.pack(">Q", n))
    if lock:
        with lock:
            sock.sendall(hdr + data)
    else:
        sock.sendall(hdr + data)


def _recvn(f, n):
    b = f.read(n)
    if len(b) < n:
        raise ConnectionError("closed")
    return b


def ws_recv(f):
    """-> (opcode, payload). Handles masking and continuation frames."""
    out, op0 = b"", None
    while True:
        b0, b1 = _recvn(f, 2)
        op, fin = b0 & 0x0F, b0 & 0x80
        n = b1 & 0x7F
        if n == 126:
            n = _st.unpack(">H", _recvn(f, 2))[0]
        elif n == 127:
            n = _st.unpack(">Q", _recvn(f, 8))[0]
        mask = _recvn(f, 4) if b1 & 0x80 else None
        p = _recvn(f, n)
        if mask:
            p = bytes(c ^ mask[i % 4] for i, c in enumerate(p)) if n < 64 else \
                (np.frombuffer(p, np.uint8) ^ np.resize(np.frombuffer(mask, np.uint8), n)).tobytes()
        if op >= 8:
            return op, p
        op0 = op0 if op0 is not None else op
        out += p
        if fin:
            return op0, out


MEDIA_PATH = re.compile(r"^/api/vtuber/calls/media/([a-f0-9]{12})/?$")


def serve_media_ws(handler, calls, make_session=None):
    """Called by the tunnel gate for a websocket upgrade on /api/vtuber/calls/media/<cid>. Twilio-signed."""
    m = MEDIA_PATH.match(handler.path.split("?")[0])
    c = m and calls.calls.get(m.group(1))
    key = handler.headers.get("Sec-WebSocket-Key", "")
    if not c or not key or c.get("status") == "ended":
        handler.send_response(404); handler.send_header("Content-Length", "0"); handler.end_headers()
        return
    tok = calls._get("auth_token")
    sig = handler.headers.get("X-Twilio-Signature", "")
    pub = calls._get("public_url")
    if tok:
        import hmac
        from .calls import twilio_signature
        host = pub.split("://", 1)[-1]
        ok = any(hmac.compare_digest(twilio_signature(f"{s}://{host}{handler.path}", {}, tok), sig)
                 for s in ("wss", "https"))
        if not ok:
            handler.send_response(403); handler.send_header("Content-Length", "0"); handler.end_headers()
            return
    handler.wfile.write(("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
                         f"Sec-WebSocket-Accept: {ws_accept_key(key)}\r\n\r\n").encode())
    handler.wfile.flush()
    sock, lock = handler.connection, threading.Lock()
    sess = (make_session or (lambda send: MediaCall(calls, c, send, audio=CalleeAudio(calls.brain, c["id"]))))(
        lambda msg: ws_send(sock, json.dumps(msg), lock))
    calls.media[c["id"]] = sess
    try:
        while not sess.ended.is_set():
            op, p = ws_recv(handler.rfile)
            if op == 8:
                break
            if op == 9:
                ws_send(sock, p, lock, opcode=10)
                continue
            if op == 1:
                try:
                    sess.on_message(json.loads(p))
                except PermissionError:
                    break
    except (ConnectionError, OSError):
        pass
    finally:
        sess.close("stream closed")
        try:
            ws_send(sock, b"", lock, opcode=8)
        except Exception:
            pass
        handler.close_connection = True
