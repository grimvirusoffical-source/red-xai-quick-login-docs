"""Go-live mode: Lumi AI streams a review live to Twitch and/or YouTube Live.

* Video: a 30 fps compositor (Compositor) draws her private browser (CDP screencast frames pushed by the site
  reviewer, ~up to 30 fps) + her face bubble (expression stills, pulsing with her voice level) + live captions +
  a chat overlay, JPEG-encodes each frame and pipes it into ffmpeg (image2pipe on stdin). Frame count is locked to
  the wall clock (late frames are duplicated) so audio and video never drift.
* Audio: her narration and chat replies (each spoken sentence's WAV) mixed in real time into a 44.1 kHz PCM pipe
  (a second fd), silence in between -> AAC 160k. x264 veryfast, 2 s keyframes (-g 60), CBR-ish 3.5 Mbps, 720p30.
* YouTube Live: preflight (liveStreamingNotEnabled is reported plainly), liveStreams.insert -> liveBroadcasts.insert
  (enableAutoStart) -> bind (checked) -> ffmpeg -> poll liveStreams until streamStatus=active -> poll the broadcast
  until lifeCycleStatus=live (transition testing/ready->live ourselves if auto-start didn't fire) -> on stop,
  transition complete and confirm.
* Metadata: she writes the title, category/game, tags and description herself (chat model, JSON) with fallback.
* Chat: Twitch IRC (read) + Helix chat (send); YouTube liveChatMessages list/insert.
* Moderation: safety floor (slurs/hate, threats, doxxing/personal data, sexual, self-harm) is always a ban or long
  timeout; grim's custom filter + spam rules scale with strictness (off/low/medium/high). Every action is logged
  to live/moderation.jsonl. Bans/timeouts go through the platform APIs (Helix /moderation/bans, YouTube liveChatBans).
* Emergency stop kills ffmpeg, ends the YouTube broadcast and stops chat at once.
Everything network-facing is injectable so tests use fakes; nothing here goes live on its own.
"""
from __future__ import annotations

import io
import json
import os
import re
import shutil
import subprocess
import threading
import time
import wave
from collections import defaultdict, deque
from pathlib import Path

from . import safety

YT = "https://www.googleapis.com/youtube/v3"
HELIX = "https://api.twitch.tv/helix"
RATE = 44100
STRICT = ("off", "low", "medium", "high")


# ---------------------------------------------------------------- moderation
class Moderator:
    def __init__(self, custom: dict | None = None, strictness: str = "medium", rules: dict | None = None):
        if strictness not in STRICT:
            raise ValueError(f"strictness must be one of {STRICT}")
        self.custom, self.strictness, self.rules = custom, strictness, rules or {}
        self.recent: dict[str, deque] = defaultdict(lambda: deque(maxlen=6))
        self.strikes: dict[str, int] = defaultdict(int)

    def decide(self, user: str, text: str, now: float | None = None) -> dict:
        """-> {"action": none|delete|timeout|ban, "seconds": n, "reason": str}"""
        now = now or time.time()
        t = text or ""
        floor = safety.floor_violations(t)
        if floor:
            hard = {"hate", "threat", "minor_sexual", "doxxing_request", "illegal", "self_harm"}
            pii = {"phone", "email", "gov_id", "card", "street_address"}
            if set(floor) & hard:
                return {"action": "ban", "seconds": 0, "reason": "safety floor: " + ",".join(floor)}
            if set(floor) & pii:                                   # doxxing someone's personal info
                return {"action": "timeout", "seconds": 3600, "reason": "personal info: " + ",".join(floor)}
            return {"action": "timeout", "seconds": 600, "reason": "safety floor: " + ",".join(floor)}
        if self.strictness == "off":
            return {"action": "none", "seconds": 0, "reason": ""}
        custom = safety.custom_violations(t, self.custom)
        words = [c for c in custom if c.startswith("word:")]
        if words:
            self.strikes[user] += 1
            secs = int(self.rules.get("timeout_s") or {"low": 60, "medium": 300, "high": 1800}[self.strictness])
            if self.strikes[user] >= int(self.rules.get("ban_after") or {"low": 5, "medium": 3, "high": 2}[self.strictness]):
                return {"action": "ban", "seconds": 0, "reason": f"repeated blocked words ({', '.join(words)})"}
            return {"action": "timeout", "seconds": secs, "reason": f"blocked word ({', '.join(words)})"}
        spam = self._spam(user, t, now)
        if spam:
            secs = {"low": 30, "medium": 120, "high": 600}[self.strictness]
            return {"action": "timeout" if self.strictness != "low" else "delete", "seconds": secs, "reason": spam}
        if self.strictness == "high" and custom:
            return {"action": "delete", "seconds": 0, "reason": "off-limits topic: " + ",".join(custom)}
        return {"action": "none", "seconds": 0, "reason": ""}

    def _spam(self, user, t, now) -> str:
        r = self.recent[user]
        r.append((now, t.strip().lower()))
        same = sum(1 for _, x in r if x == t.strip().lower())
        burst = sum(1 for ts, _ in r if now - ts < 10)
        if same >= 3:
            return "spam: repeated message"
        if burst >= 6:
            return "spam: flooding"
        if len(re.findall(r"https?://|www\.", t)) >= 2 or re.search(r"(?i)\b(free (followers|viewers|robux)|buy followers)\b", t):
            return "spam: links/promo"
        letters = [c for c in t if c.isalpha()]
        if len(letters) > 25 and sum(c.isupper() for c in letters) / len(letters) > 0.85:
            return "spam: caps"
        if re.search(r"(.)\1{14,}", t):
            return "spam: character flood"
        return ""


OUTPUT_MODES = ("builtin", "obs", "vts")


# ---------------------------------------------------------------- audio pump
class AudioMixer:
    """Real-time 44.1k mono s16 stream: narration WAVs queued, silence otherwise. Tracks which line is playing
    (`current`) and the voice level (`level`, 0..1) so captions, expressions and the face pulse stay in sync."""

    def __init__(self):
        self.q: deque = deque()               # [bytes, meta]
        self.lock = threading.Lock()
        self.current: dict | None = None
        self.level = 0.0
        self.played = 0                        # bytes of speech played (tests / pacing)
        self.overlay = bytearray()             # live call audio (callee) mixed on top, real time, never queued

    def add_wav(self, path: Path, meta: dict | None = None):
        import numpy as np
        with wave.open(str(path), "rb") as w:
            sr, ch, n = w.getframerate(), w.getnchannels(), w.getnframes()
            a = np.frombuffer(w.readframes(n), dtype=np.int16).astype("float32")
        if ch > 1:
            a = a.reshape(-1, ch).mean(axis=1)
        if sr != RATE and len(a):
            idx = np.linspace(0, len(a) - 1, int(len(a) * RATE / sr))
            a = np.interp(idx, np.arange(len(a)), a)
        with self.lock:
            self.q.append([a.astype("int16").tobytes(), dict(meta or {})])

    def add_overlay(self, pcm: bytes, sr: int = 8000):
        """Mix raw s16 mono audio (e.g. the person on a phone call) on top of whatever plays; capped at 2 s."""
        import numpy as np
        a = np.frombuffer(pcm, dtype=np.int16).astype("float32")
        if sr != RATE and len(a):
            a = np.interp(np.linspace(0, len(a) - 1, int(len(a) * RATE / sr)), np.arange(len(a)), a)
        with self.lock:
            self.overlay += a.astype("int16").tobytes()
            if len(self.overlay) > 4 * RATE:
                del self.overlay[:len(self.overlay) - 4 * RATE]

    def pending_seconds(self) -> float:
        with self.lock:
            return sum(len(b) for b, _ in self.q) / (2 * RATE)

    def chunk(self, frames: int) -> bytes:
        need = frames * 2
        out = b""
        with self.lock:
            while self.q and len(out) < need:
                item = self.q[0]
                if item[1] is not None:              # a new line starts playing now
                    self.current, item[1] = {**item[1], "started": time.time()}, None
                b = item[0]
                take = b[:need - len(out)]
                out += take
                rest = b[len(take):]
                if rest:
                    item[0] = rest
                else:
                    self.q.popleft()
            if not self.q and len(out) < need and self.current and not self.current.get("ended"):
                self.current = {**self.current, "ended": time.time()}
        self.played += len(out)
        if out:
            import numpy as np
            a = np.frombuffer(out, dtype=np.int16).astype("float32")
            rms = float(np.sqrt((a * a).mean())) / 6000.0
            self.level = max(min(1.0, rms), self.level * 0.6)
        else:
            self.level *= 0.6
        out = out + b"\x00" * (need - len(out))
        if self.overlay:
            import numpy as np
            with self.lock:
                ov = bytes(self.overlay[:need])
                del self.overlay[:need]
            ov = ov + b"\x00" * (need - len(ov))
            mix = np.frombuffer(out, np.int16).astype("int32") + np.frombuffer(ov, np.int16).astype("int32")
            out = np.clip(mix, -32768, 32767).astype("int16").tobytes()
        return out


# ---------------------------------------------------------------- video compositor
def draw_page_bar(d, title: str, path: str, x: int, y: int, max_w: int, bold, small, h: int = 34):
    """Browser-style address bar: lock dot + page title + URL path. Shared by the live frame and the video."""
    tl = (lambda t, f: d.textlength(t, font=f)) if hasattr(d, "textlength") else (lambda t, f: 10 * len(t))
    title = (title or "").strip() or "(untitled)"
    path = path or "/"
    while title and tl(title, bold) > max_w * 0.55:
        title = title[:-2]
    room = max_w - 40 - tl(title, bold) - 24
    while path and tl(path, small) > room:
        path = path[:-2]
    d.rounded_rectangle([x, y, x + max_w, y + h], 9, fill=(10, 4, 14, 215), outline=(190, 60, 220, 255), width=2)
    d.ellipse([x + 12, y + h // 2 - 6, x + 24, y + h // 2 + 6], fill=(120, 220, 140))
    d.text((x + 34, y + (h - 22) // 2), title, fill="white", font=bold)
    d.text((x + 34 + tl(title, bold) + 18, y + (h - 20) // 2 + 1), path, fill=(220, 180, 240), font=small)


class Compositor:
    """30 fps frames: her browser + face bubble + caption + chat overlay -> JPEG bytes."""

    def __init__(self, brain, size=(1280, 720), fps: int = 30):
        self.brain, (self.W, self.H), self.fps = brain, size, fps
        self.lock = threading.Lock()
        self._browser = None                   # latest decoded browser frame (PIL RGB, W x H)
        self._browser_raw = None
        self.expression = "relaxed"
        self.caption = ""
        self.site = ""
        self.status = ""
        self.page_title, self.page_path = "", ""
        self.chat: deque = deque(maxlen=5)
        self._avatar_raw = None                # latest 3D stage frame (WebP/PNG with alpha) from stage.html
        self._avatar = None                    # decoded + scaled RGBA
        self.avatar_t = 0.0                    # when the last stage frame arrived
        self.avatar_frames = 0
        self._base = None                      # cached frame without the bubble
        self._faces: dict[str, object] = {}
        self.frames = 0
        try:
            from PIL import ImageFont
            self.font = ImageFont.truetype("DejaVuSans.ttf", 24)
            self.small = ImageFont.truetype("DejaVuSans.ttf", 19)
            self.bold = ImageFont.truetype("DejaVuSans-Bold.ttf", 20)
        except Exception:
            try:
                from PIL import ImageFont
                for f in ("/System/Library/Fonts/Supplemental/Arial.ttf", "/Library/Fonts/Arial.ttf"):
                    if Path(f).exists():
                        self.font, self.small = ImageFont.truetype(f, 24), ImageFont.truetype(f, 19)
                        self.bold = ImageFont.truetype(f.replace("Arial.ttf", "Arial Bold.ttf"), 20) \
                            if Path(f.replace("Arial.ttf", "Arial Bold.ttf")).exists() else self.small
                        break
                else:
                    raise OSError
            except Exception:
                from PIL import ImageFont
                self.font = self.small = self.bold = ImageFont.load_default()

    # inputs -----------------------------------------------------------
    def set_browser(self, jpeg: bytes):
        with self.lock:
            self._browser_raw, self._base = jpeg, None

    def set_browser_file(self, path: Path):
        try:
            self.set_browser(Path(path).read_bytes())
        except OSError:
            pass

    def set_avatar(self, data: bytes):
        """Her real 3D viewport (transparent) - replaces the 2D face bubble while frames keep coming."""
        with self.lock:
            self._avatar_raw = data
            self.avatar_t = time.time()
            self.avatar_frames += 1

    def avatar_live(self) -> bool:
        return time.time() - self.avatar_t < 5.0

    def set_line(self, text: str, expression: str):
        with self.lock:
            if text != self.caption or expression != self.expression:
                self.caption, self.expression, self._base = text, expression or "relaxed", None

    def add_chat(self, user: str, text: str, platform: str = ""):
        with self.lock:
            self.chat.append((user[:24], safety.redact(text)[:90], platform))
            self._base = None

    def set_status(self, text: str):
        with self.lock:
            if text != self.status:
                self.status, self._base = text[:80], None

    def set_page(self, title: str, url: str):
        """Current page bar (always on screen while she's on a site)."""
        from urllib.parse import urlparse
        p = urlparse(url or "")
        path = (p.path or "/") + (f"?{p.query}" if p.query else "")
        with self.lock:
            if (title, path) != (self.page_title, self.page_path):
                self.page_title, self.page_path, self._base = (title or "")[:80], path[:120], None

    # drawing ----------------------------------------------------------
    def _face(self, expr: str, size: int):
        key = f"{expr}:{size}"
        if key in self._faces:
            return self._faces[key]
        from PIL import Image, ImageDraw
        im = None
        try:
            av = self.brain.reviewer().avatar_still(expr)
            if av:
                a = Image.open(av).convert("RGBA")
                side = min(a.width, a.height)
                a = a.crop(((a.width - side) // 2, 0, (a.width + side) // 2, side)).resize((size, size))
                im = Image.new("RGBA", (size, size), (24, 12, 30, 255))
                im.alpha_composite(a)
        except Exception:
            im = None
        if im is None:                          # no stills uploaded yet: a simple drawn face
            im = Image.new("RGBA", (size, size), (34, 16, 44, 255))
            d = ImageDraw.Draw(im)
            d.ellipse([size * .2, size * .15, size * .8, size * .85], fill=(242, 222, 236))
            for x in (.37, .63):
                d.ellipse([size * (x - .06), size * .4, size * (x + .06), size * .52], fill=(120, 30, 120))
            d.line([size * .4, size * .66, size * .6, size * .66], fill=(90, 20, 60), width=4)
            for i in range(5):
                xx = size * (.42 + i * .04)
                d.line([xx, size * .63, xx, size * .69], fill=(90, 20, 60), width=2)
        m = Image.new("L", (size, size), 0)
        ImageDraw.Draw(m).ellipse([0, 0, size - 1, size - 1], fill=255)
        im.putalpha(m)
        self._faces[key] = im
        return im

    def _wrap(self, text: str, width: int) -> list[str]:
        words, lines, cur = text.split(), [], ""
        for w in words:
            if len(cur) + len(w) + 1 > width:
                lines.append(cur)
                cur = w
            else:
                cur = f"{cur} {w}".strip()
        if cur:
            lines.append(cur)
        return lines[-2:]

    def _build_base(self):
        from PIL import Image, ImageDraw
        W, H = self.W, self.H
        if self._browser is None or self._browser_raw is not None:
            if self._browser_raw is not None:
                try:
                    im = Image.open(io.BytesIO(self._browser_raw)).convert("RGB")
                    if im.size != (W, H):
                        im.thumbnail((W, H))
                        bg = Image.new("RGB", (W, H), (14, 8, 20))
                        bg.paste(im, ((W - im.width) // 2, (H - im.height) // 2))
                        im = bg
                    self._browser = im
                except Exception:
                    pass
                self._browser_raw = None
        bgimg = self._browser.copy() if self._browser is not None else Image.new("RGB", (W, H), (20, 10, 28))
        self._bg = bgimg
        c = Image.new("RGBA", (W, H), (0, 0, 0, 0))            # UI overlay (badge, page bar, chat, caption)
        d = ImageDraw.Draw(c, "RGBA")
        tl = lambda t, f: d.textlength(t, font=f) if hasattr(d, "textlength") else 10 * len(t)  # noqa: E731
        head = ("LIVE · LumiAI Reviews" + (f" · {self.site}" if self.site else ""))[:48]
        d.rounded_rectangle([14, 12, 62 + tl(head, self.bold), 46], 10, fill=(10, 4, 14, 200))
        d.ellipse([26, 22, 40, 36], fill=(220, 20, 60))
        d.text((48, 18), head, fill="white", font=self.bold)
        if self.status:
            d.rounded_rectangle([14, 52, 34 + tl(self.status, self.small), 80], 8, fill=(10, 4, 14, 170))
            d.text((24, 56), self.status, fill=(230, 200, 240), font=self.small)
        if self.page_title or self.page_path:
            draw_page_bar(d, self.page_title, self.page_path, 14, 88, W - 450, self.bold, self.small)
        if self.chat:
            y = 12
            x0 = W - 420
            d.rounded_rectangle([x0, y, W - 14, y + 16 + 26 * len(self.chat)], 10, fill=(10, 4, 14, 170))
            for u, t, _p in self.chat:
                d.text((x0 + 12, y + 8), u + ":", fill=(255, 150, 220), font=self.bold)
                tx = x0 + 20 + tl(u + ":", self.bold)
                while t and tx + tl(t, self.small) > W - 24:
                    t = t[:-2]
                d.text((tx, y + 8), t, fill="white", font=self.small)
                y += 26
        if self.caption:
            lines = self._wrap(self.caption, 62)
            top = H - 24 - 34 * len(lines)
            d.rounded_rectangle([20, top - 12, W - 270, H - 14], 14, fill=(18, 6, 26, 215))
            for i, ln in enumerate(lines):
                d.text((38, top + i * 34), ln, fill=(250, 244, 252), font=self.font)
        self._ui = c
        self._base = Image.alpha_composite(bgimg.convert("RGBA"), c).convert("RGB")

    brb = ""                                       # non-empty -> "be right back" card instead of the stage

    def render(self, level: float = 0.0) -> bytes:
        if self.brb:
            return self._brb_jpeg(self.brb)
        return self._render(level)

    def _brb_jpeg(self, text: str) -> bytes:
        if getattr(self, "_brb_cache", (None,))[0] != text:
            from PIL import Image, ImageDraw
            im = Image.new("RGB", (self.W, self.H), (18, 8, 26))
            d = ImageDraw.Draw(im)
            try:
                from PIL import ImageFont
                font = ImageFont.load_default(size=72)
            except Exception:
                font = None
            d.text((self.W // 2, self.H // 2), text, fill=(240, 200, 255), anchor="mm", font=font)
            out = io.BytesIO()
            im.save(out, "JPEG", quality=80)
            self._brb_cache = (text, out.getvalue())
        return self._brb_cache[1]

    def _render(self, level: float = 0.0) -> bytes:
        from PIL import ImageDraw
        with self.lock:
            if self._base is None:
                self._build_base()
            base, expr = self._base, self.expression
        f = base.copy()
        if self.avatar_live():
            from PIL import Image
            raw, self._avatar_raw = self._avatar_raw, None
            if raw:
                try:
                    im = Image.open(io.BytesIO(raw)).convert("RGBA")
                    if abs(im.width / im.height - self.W / self.H) < 0.02:
                        self._avatar = im if im.size == (self.W, self.H) else im.resize((self.W, self.H))
                    else:
                        h = int(self.H * 0.86)
                        self._avatar = im.resize((int(im.width * h / im.height), h))
                except Exception:
                    pass
            if self._avatar is not None:
                a = self._avatar
                if a.size == (self.W, self.H):
                    from PIL import Image as _I
                    with self.lock:
                        bg, ui = self._bg, self._ui
                    # nothing changed since the last frame -> reuse it (the encoder duplicates to hold 30 fps CFR);
                    # recompositing 1280x720 RGBA + JPEG twice per frame starved the GIL during reviews (~3-5 fps)
                    sig = (id(a), id(bg), id(ui))
                    if sig == getattr(self, "_last_sig", None) and getattr(self, "_last_jpeg", None):
                        self.reused = getattr(self, "reused", 0) + 1
                        return self._last_jpeg
                    if getattr(self, "_bg_rgba_src", None) is not bg:
                        self._bg_rgba_src, self._bg_rgba = bg, bg.convert("RGBA")
                    f = _I.alpha_composite(_I.alpha_composite(self._bg_rgba, a), ui).convert("RGB")
                    out = io.BytesIO()
                    f.save(out, "JPEG", quality=82)
                    self.frames += 1
                    self._last_sig, self._last_jpeg = sig, out.getvalue()
                    return self._last_jpeg
                else:
                    f.paste(a, (self.W - a.width - 6, self.H - a.height), a)
                out = io.BytesIO()
                f.save(out, "JPEG", quality=82)
                self.frames += 1
                return out.getvalue()
        size = 230
        pulse = int(6 + 16 * min(1.0, level))
        bob = int(4 * min(1.0, level) * (1 if (self.frames // 3) % 2 else -1))
        x, y = self.W - size - 22, self.H - size - 22 + bob
        d = ImageDraw.Draw(f, "RGBA")
        d.ellipse([x - pulse, y - pulse, x + size + pulse, y + size + pulse], fill=(190, 60, 220, 90))
        face = self._face(expr, size)
        f.paste(face, (x, y), face)
        out = io.BytesIO()
        f.save(out, "JPEG", quality=82)
        self.frames += 1
        return out.getvalue()


def ffmpeg_cmd(ff: str, targets: list[str], audio_fd: int | str = 0, fps: int = 30, size=(1280, 720),
               vbit: str = "3500k") -> list[str]:
    """Video: JPEG frames on stdin (image2pipe); audio: s16le mono 44.1k on fd `audio_fd`.
    YouTube/Twitch want H.264 + AAC, 2 s keyframes, constant frame rate."""
    out = targets[0] if len(targets) == 1 else "|".join(f"[f=flv:onfail=ignore]{t}" for t in targets)
    w, h = size
    return [ff, "-hide_banner", "-loglevel", "error", "-nostats",
            "-thread_queue_size", "512", "-f", "image2pipe", "-c:v", "mjpeg", "-framerate", str(fps), "-i", "pipe:0",
            "-thread_queue_size", "512", "-f", "s16le", "-ar", str(RATE), "-ac", "1", "-i", f"pipe:{audio_fd}",
            "-vf", f"scale={w}:{h}:force_original_aspect_ratio=decrease:in_range=full:out_range=tv,pad={w}:{h}:(ow-iw)/2:(oh-ih)/2,format=yuv420p",
            "-r", str(fps), "-c:v", "libx264", "-preset", "veryfast", "-tune", "zerolatency", "-profile:v", "high",
            "-g", str(fps * 2), "-keyint_min", str(fps * 2), "-sc_threshold", "0", "-b:v", vbit, "-maxrate", vbit,
            "-bufsize", str(int(vbit[:-1]) * 2) + "k", "-pix_fmt", "yuv420p", "-color_range", "tv",
            "-c:a", "aac", "-b:a", "160k", "-ar", str(RATE), "-ac", "2",
            "-map", "0:v", "-map", "1:a", "-flvflags", "no_duration_filesize"] + \
        (["-f", "flv", out] if len(targets) == 1 else ["-f", "tee", out])


def encoder_cmd(ff: str, audio_fd: int | str = 0, fps: int = 30, size=(1280, 720), vbit: str = "3500k") -> list[str]:
    """Encode ONCE to MPEG-TS on stdout. Each platform gets its own copy-relay (relay_cmd) fed from that stream,
    so a platform can be added or dropped mid-stream and one dead RTMP connection can't stall the others."""
    cmd = ffmpeg_cmd(ff, ["pipe:1"], audio_fd, fps, size, vbit)
    return cmd[:-3] + ["-f", "mpegts", "-mpegts_flags", "+resend_headers", "pipe:1"]


def relay_cmd(ff: str, target: str) -> list[str]:
    return [ff, "-hide_banner", "-loglevel", "error", "-nostats", "-f", "mpegts", "-i", "pipe:0",
            "-c", "copy", "-bsf:a", "aac_adtstoasc", "-flvflags", "no_duration_filesize", "-f", "flv", target]


class Relay:
    """One platform's output: a bounded queue + writer thread so a slow/dead platform drops packets instead of
    blocking the encoder (and every other platform)."""

    def __init__(self, platform: str, target: str, popen, ff: str):
        import queue
        self.platform, self.target = platform, target
        self.q: "queue.Queue[bytes | None]" = queue.Queue(maxsize=600)
        self.proc = popen(relay_cmd(ff, target), stdin=subprocess.PIPE, stdout=subprocess.DEVNULL,
                          stderr=subprocess.PIPE)
        self.dropped = 0
        self.error = ""
        self.t = threading.Thread(target=self._run, daemon=True, name=f"relay-{platform}")
        self.t.start()

    def feed(self, data: bytes):
        try:
            self.q.put_nowait(data)
        except Exception:
            self.dropped += 1

    def _run(self):
        while True:
            d = self.q.get()
            if d is None:
                break
            try:
                self.proc.stdin.write(d)
            except Exception as e:
                self.error = f"{self.platform} output stopped: {str(e)[:120]}"
                break

    def alive(self) -> bool:
        p = self.proc
        return bool(p and (p.poll() is None if hasattr(p, "poll") else not getattr(p, "dead", False)))

    def close(self, kill: bool = False):
        self.q.put(None)
        p = self.proc
        try:
            p.stdin and p.stdin.close()
        except Exception:
            pass
        try:
            if kill:
                p.kill()
            p.wait(timeout=6)
        except Exception:
            pass
        try:
            if p.poll() is None:
                p.terminate()
        except Exception:
            pass


class _QueueReader:
    """File-like read() over a queue of byte chunks (None = EOF), for PyAV's input."""

    def __init__(self, q):
        self.q, self.buf, self.eof = q, b"", False

    def read(self, n: int = -1) -> bytes:
        while not self.eof and (n < 0 or len(self.buf) < n):
            d = self.q.get()
            if d is None:
                self.eof = True
                break
            self.buf += d
            if n > 0 and len(self.buf) >= n:
                break
        if n < 0:
            n = len(self.buf)
        out, self.buf = self.buf[:n], self.buf[n:]
        return out


class AVRelay:
    """In-process relay (PyAV/libavformat): MPEG-TS from the encoder -> FLV over RTMP, stream copy.
    The RTMP URL (with the stream key) lives only in this process's memory - never in any process's argv,
    so `ps` can't show it."""

    def __init__(self, platform: str, target: str):
        import queue
        self.platform, self._target = platform, target
        self.q: "queue.Queue[bytes | None]" = queue.Queue(maxsize=600)
        self.dropped = 0
        self.error = ""
        self._done = threading.Event()
        self._out = None
        self.t = threading.Thread(target=self._run, daemon=True, name=f"avrelay-{platform}")
        self.t.start()

    def feed(self, data: bytes):
        try:
            self.q.put_nowait(data)
        except Exception:
            self.dropped += 1

    def _run(self):
        import av
        inp = out = None
        try:
            inp = av.open(_QueueReader(self.q), format="mpegts", mode="r")
            out = self._out = av.open(self._target, mode="w", format="flv", options={"flvflags": "no_duration_filesize"})
            smap = {}
            for st in inp.streams:
                if st.type in ("video", "audio"):
                    smap[st.index] = out.add_stream_from_template(st)
            for pkt in inp.demux(*[st for st in inp.streams if st.index in smap]):
                if pkt.dts is None:
                    continue
                pkt.stream = smap[pkt.stream.index]
                out.mux(pkt)
        except Exception as e:
            if not self._done.is_set():
                self.error = f"{self.platform} output stopped: {str(e)[:120]}"
        finally:
            for c in (out, inp):
                try:
                    c and c.close()
                except Exception:
                    pass
            self._done.set()

    def alive(self) -> bool:
        return not self._done.is_set()

    def close(self, kill: bool = False):
        try:
            self.q.put_nowait(None)
        except Exception:
            pass
        self.t.join(timeout=0.5 if kill else 2.5)
        self._done.set()


def make_relay(platform: str, target: str, popen, ff: str):
    """Real runs: in-process PyAV relay (key never in argv). Tests inject a fake popen -> subprocess Relay."""
    if popen is subprocess.Popen:
        try:
            import av  # noqa: F401
            return AVRelay(platform, target)
        except ImportError:
            pass
    return Relay(platform, target, popen, ff)


def find_ffmpeg() -> str:
    ff = shutil.which("ffmpeg")
    if ff:
        return ff
    for c in ("/opt/homebrew/bin/ffmpeg", "/usr/local/bin/ffmpeg"):
        if Path(c).exists():
            return c
    try:
        import imageio_ffmpeg                                 # bundled in her runtime (macOS arm64 build has x264+aac)
        return imageio_ffmpeg.get_ffmpeg_exe()
    except Exception as e:
        raise RuntimeError("ffmpeg not found (her runtime's imageio-ffmpeg is missing)") from e


META_PROMPT = """You're about to go LIVE reviewing {site} on stream. Write the stream listing as JSON only:
{{"title": "under 100 chars, catchy, honest", "category": "Twitch category name (e.g. Software and Game Development, Just Chatting, Science & Technology)",
 "tags": ["up to 8 short tags, no spaces"], "description": "2-4 sentences"}}"""

LIVE_ERRORS = {
    "liveStreamingNotEnabled": ("YouTube says this channel isn't enabled for live streaming yet. Open "
                                "youtube.com/verify on the LumiAI channel (redxverify account), verify with a phone "
                                "number, then turn on Live in YouTube Studio > Create > Go live. YouTube takes up to "
                                "24 hours to activate it the first time."),
    "insufficientLivePermissions": "This sign-in can't create live streams on the channel; make the account Owner/"
                                   "Manager of the brand channel and reconnect YouTube.",
    "liveStreamingNotAllowed": "YouTube has blocked live streaming on this channel (a strike or restriction). "
                               "Check YouTube Studio > Settings > Channel > Feature eligibility.",
    "insufficientPermissions": "The YouTube token is missing the youtube.force-ssl scope: Disconnect and Connect "
                               "YouTube again, ticking every box.",
    "errorStreamInactive": "YouTube never received the video (stream inactive). Check the network/firewall for RTMP "
                           "port 1935.",
    "invalidTransition": "YouTube refused the state change (the stream may not be active yet).",
}


class LiveError(RuntimeError):
    pass


def _yt_fail(step: str, r) -> LiveError:
    try:
        from .youtube import google_reason
        reason, msg = google_reason(r)
    except Exception:
        reason, msg = "error", getattr(r, "text", "")[:200]
    return LiveError(f"YouTube {step} failed - {reason}: {LIVE_ERRORS.get(reason, msg)}")


# ---------------------------------------------------------------- controller
class GoLive:
    def __init__(self, brain, root: Path, http=None, popen=None, ffmpeg=None, fps: int = 30, poll_s: float = 2.0):
        import requests
        self.brain, self.http = brain, http or requests
        self.dir = Path(root) / "live"
        self.dir.mkdir(parents=True, exist_ok=True)
        self.popen = popen or subprocess.Popen
        self._ff = ffmpeg
        self.fps, self.poll_s = fps, poll_s
        self.proc = None
        self._afd = None
        self.relays: dict[str, Relay] = {}
        self._starting = False
        self._plock = threading.Lock()
        self.state = {"live": False, "platforms": [], "started": None, "meta": None, "error": "",
                      "youtube": None, "twitch": None, "moderation": 0, "frames": 0}
        self.mixer = AudioMixer()
        self.comp = Compositor(brain, fps=fps)
        self._stop = threading.Event()
        self._threads: list[threading.Thread] = []
        self.mod: Moderator | None = None
        self.sent: list[dict] = []
        self.viewers: dict[str, dict] = {}     # chatters seen this stream: name -> {platform, first, count}
        self.history: list[dict] = []          # archive of every lifecycle step (for reports)

    # ---- settings
    def settings(self) -> dict:
        f = self.dir / "settings.json"
        d = json.loads(f.read_text("utf-8")) if f.exists() else {}
        return {"enabled": bool(d.get("enabled", False)), "twitch": bool(d.get("twitch", True)),
                "youtube": bool(d.get("youtube", False)), "strictness": d.get("strictness", "medium"),
                "reply_chat": bool(d.get("reply_chat", True)), "privacy": d.get("privacy", "public"),
                "record_local": bool(d.get("record_local", True)),
                "stage_background": str(d.get("stage_background") or "emo_bedroom"),
                "output_mode": d.get("output_mode", "builtin") if d.get("output_mode") in OUTPUT_MODES else "builtin"}

    def save_settings(self, patch: dict) -> dict:
        cur = self.settings()
        if "strictness" in patch and patch["strictness"] not in STRICT:
            raise ValueError(f"strictness must be one of {STRICT}")
        if "privacy" in patch and patch["privacy"] not in ("public", "unlisted", "private"):
            raise ValueError("privacy must be public, unlisted or private")
        if "output_mode" in patch and patch["output_mode"] not in OUTPUT_MODES:
            raise ValueError(f"output_mode must be one of {OUTPUT_MODES}")
        cur.update({k: patch[k] for k in cur if k in patch})
        (self.dir / "settings.json").write_text(json.dumps(cur, indent=2), "utf-8")
        return cur

    # ---- metadata
    def metadata(self, site: str) -> dict:
        b = self.brain
        try:
            raw, _ = b._generate([{"role": "system", "content": b.system_prompt([])},
                                  {"role": "user", "content": META_PROMPT.format(site=site)}], 400)
            from .reviewer import _parse_json
            js = _parse_json(raw) or {}
        except Exception:
            js = {}
        title = re.sub(r"\s+", " ", str(js.get("title") or f"LIVE: Lumi AI reviews {site}")).strip()[:100]
        tags = [re.sub(r"[^A-Za-z0-9]", "", str(t))[:25] for t in (js.get("tags") or [])]
        tags = [t for t in tags if t][:8] or ["LumiAI", "VTuber", "Review", "WebsiteReview", "AI"]
        desc = str(js.get("description") or f"Lumi AI walks {site} live, page by page, and gives an honest score. "
                                                 "Business inquiries: grimvirusoffical@gmail.com")[:4500]
        cat = str(js.get("category") or "Software and Game Development")[:60]
        for t in (title, desc):
            if not safety.check(t, b.config.get().get("filter"))["ok"]:
                title, desc = f"LIVE: Lumi AI reviews {site}", "Lumi AI reviews a site live."
        return {"title": safety.redact(title), "category": cat, "tags": tags, "description": safety.redact(desc)}

    # ---- platform setup
    def _twitch_setup(self, soc, meta) -> str:
        game_id = ""
        try:
            r = self.http.get(f"{HELIX}/games", params={"name": meta["category"]}, headers=soc._twh(), timeout=20)
            game_id = ((r.json().get("data") or [{}])[0]).get("id", "")
        except Exception:
            pass
        me = soc._acct("twitch").get("id")
        body = {"title": meta["title"][:140], "tags": meta["tags"][:10]}
        if game_id:
            body["game_id"] = game_id
        self.http.patch(f"{HELIX}/channels", params={"broadcaster_id": me}, json=body, headers=soc._twh(), timeout=20)
        return soc.rtmp_target()

    def _step(self, what: str, **kw):
        self.history.append({"t": time.time(), "step": what, **kw})
        try:
            from . import jobs as _jb
            _jb.step(what + (f" ({kw['error'][:120]})" if kw.get("error") else ""))
        except Exception:
            pass
        yt = self.state.get("youtube")
        if isinstance(yt, dict):
            yt["last_step"] = what

    def yt_preflight(self, yt) -> None:
        """Cheap read that fails with liveStreamingNotEnabled when the channel can't go live."""
        r = self.http.get(f"{YT}/liveBroadcasts", headers=yt._h(), timeout=30,
                          params={"part": "id", "mine": "true", "maxResults": 1})
        if getattr(r, "status_code", 200) >= 300:
            raise _yt_fail("live check", r)

    def _yt_setup(self, yt, meta, privacy) -> tuple[str, dict]:
        self.yt_preflight(yt)
        h = yt._h(**{"Content-Type": "application/json"})
        st = self.http.post(f"{YT}/liveStreams", params={"part": "snippet,cdn,contentDetails,status"}, headers=h,
                            timeout=30, json={"snippet": {"title": "Lumi AI stream box"},
                                              "cdn": {"frameRate": "30fps", "ingestionType": "rtmp",
                                                      "resolution": "720p"},
                                              "contentDetails": {"isReusable": False}})
        if st.status_code >= 300:
            raise _yt_fail("liveStreams.insert", st)
        st = st.json()
        now = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        bc = self.http.post(f"{YT}/liveBroadcasts", params={"part": "snippet,status,contentDetails"}, headers=h,
                            timeout=30, json={"snippet": {"title": meta["title"], "description": meta["description"],
                                                          "scheduledStartTime": now},
                                              "status": {"privacyStatus": privacy, "selfDeclaredMadeForKids": False},
                                              "contentDetails": {"enableAutoStart": True, "enableAutoStop": False,
                                                                 "enableDvr": True, "recordFromStart": True,
                                                                 "latencyPreference": "low",
                                                                 "monitorStream": {"enableMonitorStream": False}}})
        if bc.status_code >= 300:
            raise _yt_fail("liveBroadcasts.insert", bc)
        bc = bc.json()
        bd = self.http.post(f"{YT}/liveBroadcasts/bind", params={"id": bc["id"], "part": "id,contentDetails",
                                                                 "streamId": st["id"]}, headers=h, timeout=30)
        if getattr(bd, "status_code", 200) >= 300:
            raise _yt_fail("liveBroadcasts.bind", bd)
        try:
            bound = ((bd.json() or {}).get("contentDetails") or {}).get("boundStreamId")
        except Exception:
            bound = None
        if bound and bound != st["id"]:
            raise LiveError(f"YouTube bound the broadcast to a different stream ({bound})")
        ing = st["cdn"]["ingestionInfo"]
        info = {"broadcast_id": bc["id"], "stream_id": st["id"], "privacy": privacy,
                "chat_id": (bc.get("snippet") or {}).get("liveChatId", ""), "lifecycle": "created",
                "stream_status": "", "url": f"https://youtu.be/{bc['id']}",
                "ingest": ing.get("ingestionAddress", "")}
        self._step("youtube created", broadcast=bc["id"], stream=st["id"])
        return f"{ing['ingestionAddress'].rstrip('/')}/{ing['streamName']}", info

    def _yt_get(self, kind: str, id_: str, part: str = "status") -> dict:
        r = self.http.get(f"{YT}/{kind}", headers=self.brain.youtube()._h(), timeout=20,
                          params={"part": part, "id": id_})
        if getattr(r, "status_code", 200) >= 300:
            raise _yt_fail(f"{kind}.list", r)
        items = (r.json() or {}).get("items") or []
        return items[0] if items else {}

    def _yt_transition(self, status: str) -> bool:
        info = self.state.get("youtube") or {}
        r = self.http.post(f"{YT}/liveBroadcasts/transition", headers=self.brain.youtube()._h(), timeout=20,
                           params={"broadcastStatus": status, "id": info.get("broadcast_id"), "part": "status"})
        ok = getattr(r, "status_code", 200) < 300
        self._step(f"transition {status}", ok=ok, detail="" if ok else getattr(r, "text", "")[:200])
        return ok

    def _yt_watch(self, timeout_active: float = 120, timeout_live: float = 90):
        """Wait for YouTube to see our ingest (streamStatus=active), then make sure the broadcast is 'live'."""
        info = self.state["youtube"]
        t0 = time.time()
        try:
            while not self._stop.is_set():
                s = (self._yt_get("liveStreams", info["stream_id"], "status").get("status") or {})
                info["stream_status"] = s.get("streamStatus", "")
                info["health"] = (s.get("healthStatus") or {}).get("status", "")
                if info["stream_status"] == "active":
                    break
                if time.time() - t0 > timeout_active:
                    raise LiveError("YouTube never saw the stream go active - " + LIVE_ERRORS["errorStreamInactive"])
                self._stop.wait(self.poll_s)
            self._step("stream active", health=info.get("health"))
            t1, tried = time.time(), False
            while not self._stop.is_set():
                lc = (self._yt_get("liveBroadcasts", info["broadcast_id"], "status").get("status") or {})
                info["lifecycle"] = lc.get("lifeCycleStatus", "")
                if info["lifecycle"] == "live":
                    info["went_live_at"] = time.time()
                    self._step("broadcast live")
                    self.brain.publish({"type": "live", "live": True, "youtube": "live", "url": info["url"]})
                    break
                if not tried and time.time() - t1 > 8 and info["lifecycle"] in ("ready", "testing"):
                    tried = True                          # auto-start didn't fire: do it ourselves
                    if info["lifecycle"] == "ready" and not self._yt_transition("live"):
                        self._yt_transition("testing")
                        self._stop.wait(5)
                        self._yt_transition("live")
                    elif info["lifecycle"] == "testing":
                        self._yt_transition("live")
                if time.time() - t1 > timeout_live:
                    raise LiveError(f"YouTube broadcast stuck in '{info['lifecycle']}'")
                self._stop.wait(self.poll_s)
            # keep an eye on health while live
            while not self._stop.is_set():
                self._stop.wait(15)
                try:
                    s = (self._yt_get("liveStreams", info["stream_id"], "status").get("status") or {})
                    info["stream_status"] = s.get("streamStatus", "")
                    info["health"] = (s.get("healthStatus") or {}).get("status", "")
                except Exception:
                    pass
        except Exception as e:
            self.state["error"] = str(e)[:400]
            self._step("youtube error", error=str(e)[:300])

    # ---- start / stop
    def start(self, site: str, platforms: list[str] | None = None) -> dict:
        mode = self.settings()["output_mode"]
        if mode != "builtin" and platforms != ["local"]:
            raise RuntimeError(f"Output is set to {'Streamlabs/OBS' if mode == 'obs' else 'VTube Studio'} - start the "
                               "stream from that app (or switch Output back to Built-in)")
        with self._plock:
            if self.state["live"] or self._starting:
                raise RuntimeError("already live (or starting) - end the stream first")
            self._starting = True
        try:
            return self._start(site, platforms)
        finally:
            self._starting = False

    def _start(self, site: str, platforms: list[str] | None = None) -> dict:
        st = self.settings()
        platforms = platforms or [p for p in ("twitch", "youtube") if st[p]]
        local_test = platforms == ["local"]          # dry run: full encoder + 3D stage + audio, recorded locally only
        if local_test:
            platforms = []
        if not platforms and not local_test:
            raise ValueError("pick Twitch and/or YouTube")
        b = self.brain
        self.history = []
        self._step("Writing the stream title and description")
        meta = self.metadata(site) if not local_test else {"title": "local test", "description": "", "tags": []}
        targets: dict[str, str] = {}
        self.state.update(error="", meta=meta, platforms=platforms, youtube=None, twitch=None, frames=0,
                          emergency=False)
        try:
            if "youtube" in platforms:
                self._step("Setting up YouTube Live")
                try:
                    url, info = self._yt_setup(b.youtube(), meta, st["privacy"])
                    targets["youtube"] = url
                    self.state["youtube"] = info
                except Exception as e:
                    if "twitch" not in platforms:
                        raise
                    # one platform down shouldn't kill the stream: go on with Twitch, show the YouTube error
                    platforms = [p for p in platforms if p != "youtube"]
                    self.state["platforms"] = platforms
                    self.state["error"] = f"YouTube skipped: {str(e)[:300]}"
                    self._step("YouTube skipped", error=str(e)[:300])
            if "twitch" in platforms:
                self._step("Setting up Twitch")
                targets["twitch"] = self._twitch_setup(b.social(), meta)
                self.state["twitch"] = {"channel": b.social()._acct("twitch").get("name", "")}
            self._step("Starting the video encoder")
        except Exception as e:
            self.state["error"] = str(e)[:400]
            self._step("setup failed", error=str(e)[:300])
            raise
        r, w = os.pipe()
        try:
            os.set_blocking(w, False)
        except Exception:
            pass
        ff = self._ff or find_ffmpeg()
        cmd = encoder_cmd(ff, audio_fd=r, fps=self.fps)
        try:
            self.proc = self.popen(cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                   pass_fds=(r,))
        finally:
            os.close(r)
        self.relays = {}
        for pf, url in targets.items():
            self.relays[pf] = make_relay(pf, url, self.popen, ff)
        # "connecting" until the platform itself confirms it's receiving us (Twitch: Helix GET /streams)
        self.state["outputs"] = {pf: {"status": "connecting" if pf == "twitch" else "live"} for pf in targets}
        self.state["on_air"] = False
        self._afd = w
        self._stop.clear()
        self.mixer = AudioMixer()
        self.comp.site, self.comp.caption = site, ""
        self.viewers = {}
        _c = b.config.get()
        self.mod = Moderator(_c.get("filter"), st["strictness"], _c.get("chat_rules"))
        self.state.update(live=True, started=time.time())
        self._spawn(self._pump)
        self._spawn(self._video)
        self._spawn(self._narration)
        self._spawn(self._stderr)
        self._open_recording()
        self._spawn(self._fanout)
        self._start_stage()
        if "youtube" in platforms:
            self._spawn(self._yt_watch)
        if "twitch" in platforms:
            self._spawn(self._tw_verify)
        if "twitch" in platforms and self.state["twitch"].get("channel"):
            self._start_twitch_chat(self.state["twitch"]["channel"])
        if "youtube" in platforms and self.state["youtube"].get("chat_id"):
            self._spawn(self._yt_chat_loop)
        try:
            b.mood.event("stream_start")
        except Exception:
            pass
        try:
            from ..agents.manager import get_manager
            get_manager(b.ctx).on_trigger("stream_start")
        except Exception:
            pass
        b.publish({"type": "live", "live": True, "platforms": platforms, "title": meta["title"]})
        return self.status()

    def _tw_verify(self, timeout: float = 120):
        """On air only when Twitch reports the channel live AND our encoder is producing output."""
        t0 = time.time()
        sent0 = self.comp.frames
        while not self._stop.is_set() and time.time() - t0 < timeout:
            time.sleep(5)
            try:
                soc = self.brain.social()
                name = soc._acct("twitch").get("name", "")
                r = self.http.get(f"{HELIX}/streams", params={"user_login": name}, headers=soc._twh(), timeout=15)
                live = bool((r.json().get("data") or []))
            except Exception as e:
                self.state["outputs"].setdefault("twitch", {})["note"] = f"couldn't ask Twitch: {str(e)[:80]}"
                continue
            flowing = self.comp.frames > sent0 and bool(self.proc and self.proc.poll() is None)
            if live and flowing:
                self.state["outputs"]["twitch"] = {"status": "live", "confirmed": time.time()}
                self.state["on_air"] = True
                self._step("Twitch confirms you're on air")
                return
        if not self._stop.is_set():
            self.state["outputs"]["twitch"] = {"status": "failed", "error": "Twitch never reported the stream live "
                                               "(check the stream key / ingest)"}
            self._step("Twitch didn't confirm the stream", error="not live on Helix after 2 min")

    # ---- local tee recording (what viewers get, byte for byte) + the 3D stage renderer
    _rec = None
    _stage = None

    def _open_recording(self):
        self._rec = None
        if not self.settings().get("record_local", True):
            return
        try:
            d = self.dir / "recordings"
            d.mkdir(parents=True, exist_ok=True)
            olds = sorted(d.glob("*.ts"))
            for o in olds[:-3]:                       # keep the last few
                o.unlink(missing_ok=True)
            self.state["recording"] = str(d / time.strftime("live_%Y%m%d_%H%M%S.ts"))
            self._rec = open(self.state["recording"], "wb")
        except OSError:
            self._rec = None

    def _close_recording(self):
        r, self._rec = self._rec, None
        try:
            r and r.close()
        except Exception:
            pass

    def _start_stage(self):
        if self.popen is not subprocess.Popen:      # tests inject a fake popen: no browser
            return
        try:
            from .stage import StageRenderer
            self._stage = StageRenderer(self.comp)
            self._stage.start()
        except Exception as e:
            self.state["stage_error"] = str(e)[:200]

    def _stop_stage(self):
        st, self._stage = self._stage, None
        if st:
            try:
                st.stop()
            except Exception:
                pass

    def level(self) -> dict:
        m = self.mixer
        cur = (m.current or {}) if m else {}
        try:
            look = json.loads((Path(self.brain.root) / "reviews_settings.json").read_text("utf-8")).get("look", "")
        except Exception:
            look = ""
        lvl = round(float(m.level), 3) if (m and self.state.get("live")) else 0.0
        if not self.state.get("live"):                # OBS/VTS mode: no mixer - talking while her last line plays
            ls = getattr(self.brain, "last_say", None) or {}
            if time.time() < ls.get("until", 0):
                lvl = 0.5
                cur = {"expression": ls.get("expression", "")}
        return {"live": bool(self.state.get("live")), "level": lvl, "page": self.comp._browser is not None or self.comp._browser_raw is not None,
                "expression": cur.get("expression", "") if cur and not cur.get("ended") else "", "look": look,
                "mood": self._mood(), "evil": bool(getattr(self.brain, "mode", {}).get("evil"))}

    def _mood(self) -> str:
        try:
            return self.brain.mood.snapshot()["mood"]
        except Exception:
            return ""

    def frame_path(self) -> Path:
        f = self.dir / "frame.jpg"
        if not f.exists():
            from PIL import Image
            Image.new("RGB", (1280, 720), (20, 10, 28)).save(f, "JPEG")
        return f

    def update_frame(self, src: Path):
        """Fallback when no screencast frames arrive: the stream box's latest live.jpg."""
        self.comp.set_browser_file(src)

    def set_page(self, title: str, url: str):
        self.comp.set_page(title, url)

    def push_browser_frame(self, jpeg: bytes):
        self.comp.set_browser(jpeg)

    def wait_audio(self, pump=None, max_s: float = 120) -> None:
        """Block until everything queued has been played (pump(ms) keeps the browser thread dispatching)."""
        t0 = time.time()
        while self.state["live"] and self.mixer.pending_seconds() > 0.05 and time.time() - t0 < max_s:
            pump(100) if pump else time.sleep(0.1)

    def _stop_tail(self):
        try:
            self.brain.stop_chat("twitch")
        except Exception:
            pass
        yt = self.state.get("youtube") or {}
        if yt.get("broadcast_id"):
            try:
                if self._yt_transition("complete"):
                    for _ in range(8):
                        lc = (self._yt_get("liveBroadcasts", yt["broadcast_id"], "status").get("status") or {})
                        yt["lifecycle"] = lc.get("lifeCycleStatus", yt.get("lifecycle"))
                        if not yt["lifecycle"] or yt["lifecycle"] == "complete":
                            break
                        time.sleep(1.5)
                else:
                    self.state["error"] = self.state.get("error") or (
                        "couldn't end the YouTube broadcast (it may never have gone live)")
            except Exception as e:
                self.state["error"] = f"couldn't end the YouTube broadcast: {str(e)[:120]}"

    def stop(self, emergency: bool = False) -> dict:
        """Always returns within ~5 s: bounded wait for her last words, then ffmpeg + relays are closed with hard
        kill fallbacks. Slow platform calls (YouTube end, chat) run in the background."""
        t0 = time.monotonic()
        if not emergency and self.state["live"]:
            self.wait_audio(max_s=2.0)                     # let her finish the word she's on, not a whole speech
        self._stop.set()
        p, self.proc = self.proc, None
        w, self._afd = self._afd, None
        if w is not None:
            try:
                os.close(w)
            except Exception:
                pass

        def _close_stdin():
            try:
                p.stdin and p.stdin.close()
            except Exception:
                pass
        if p:
            threading.Thread(target=_close_stdin, daemon=True).start()   # may block if the pipe is full
            try:
                if emergency:
                    p.kill()
                p.wait(timeout=max(0.2, 1.5 - (time.monotonic() - t0) if not emergency else 0.2))
            except Exception:
                try:
                    p.kill()
                    p.wait(timeout=1.0)
                except Exception:
                    pass
        rls = list(self.relays.values())
        ts = [threading.Thread(target=rl.close, kwargs={"kill": True}, daemon=True) for rl in rls]
        for t in ts:
            t.start()
        for t in ts:
            t.join(timeout=max(0.1, 4.0 - (time.monotonic() - t0)))
        for rl in rls:                                    # anything still alive: kill the process outright
            pr = getattr(rl, "proc", None)
            try:
                if pr is not None and pr.poll() is None:
                    pr.kill()
            except Exception:
                pass
        self.relays = {}
        self._close_recording()
        self._stop_stage()
        self.state["outputs"] = {}
        self.state["on_air"] = False
        threading.Thread(target=self._stop_tail, daemon=True, name="golive-stop-tail").start()
        try:
            self.brain.mood.event("stream_end")
        except Exception:
            pass
        try:
            from ..agents.manager import get_manager
            get_manager(self.brain.ctx).on_trigger("stream_end")
        except Exception:
            pass
        self.state.update(live=False, emergency=emergency, stopped=time.time())
        self.brain.publish({"type": "live", "live": False, "emergency": emergency})
        return self.status()

    def status(self) -> dict:
        alive = bool(self.proc and self.proc.poll() is None)
        if self.state["live"] and self.proc is not None and not alive:
            err = getattr(self, "_errtail", b"") or b""
            self.state.update(live=False, error="stream stopped: " + err.decode("utf-8", "replace")[-300:])
        self.state["frames"] = self.comp.frames
        outs = self.state.setdefault("outputs", {})
        for pf, rl in list(self.relays.items()):
            if not rl.alive() or rl.error:
                outs[pf] = {"status": "failed", "error": rl.error or "output process exited"}
        stg = self._stage
        now, prev = time.time(), getattr(self, "_fps_prev", None)
        cur = (now, self.comp.avatar_frames, self.comp.frames)
        fps = {}
        if prev and now - prev[0] > 0.5:
            fps = {"stage_fps": round((cur[1] - prev[1]) / (now - prev[0]), 1),
                   "unique_fps": round((cur[2] - prev[2]) / (now - prev[0]), 1), "output_fps": self.fps if alive else 0}
        if not prev or now - prev[0] > 0.5:
            self._fps_prev, self._fps_last = cur, fps or getattr(self, "_fps_last", {})
        return {**self.state, "fps": getattr(self, "_fps_last", {}), "stage": {"frames": self.comp.avatar_frames, "showing_3d": self.comp.avatar_live(),
                                        "error": (stg.error if stg else "") or self.state.get("stage_error", ""),
                                        "restarts": stg.restarts if stg else 0},
                "starting": self._starting, "ffmpeg_running": alive, "settings": self.settings(),
                "viewers": len(self.viewers),
                "uptime": round(time.time() - self.state["started"]) if self.state["live"] else 0}

    # ---- add / drop a platform while live
    def add_platform(self, pf: str) -> dict:
        if pf not in ("twitch", "youtube"):
            raise ValueError("unknown platform")
        if not self.state["live"]:
            raise RuntimeError("not live")
        if pf in self.relays and self.relays[pf].alive():
            return self.status()
        b, meta, st = self.brain, self.state["meta"], self.settings()
        outs = self.state.setdefault("outputs", {})
        outs[pf] = {"status": "starting"}
        try:
            if pf == "youtube":
                self._step("Adding YouTube to the stream")
                url, info = self._yt_setup(b.youtube(), meta, st["privacy"])
                self.state["youtube"] = info
            else:
                self._step("Adding Twitch to the stream")
                url = self._twitch_setup(b.social(), meta)
                self.state["twitch"] = {"channel": b.social()._acct("twitch").get("name", "")}
            self.relays[pf] = make_relay(pf, url, self.popen, self._ff or find_ffmpeg())
        except Exception as e:
            outs[pf] = {"status": "failed", "error": str(e)[:300]}
            raise
        if pf not in self.state["platforms"]:
            self.state["platforms"] = self.state["platforms"] + [pf]
        outs[pf] = {"status": "live"}
        if pf == "youtube":
            self._spawn(self._yt_watch)
            if (self.state["youtube"] or {}).get("chat_id"):
                self._spawn(self._yt_chat_loop)
        elif self.state["twitch"].get("channel"):
            self._start_twitch_chat(self.state["twitch"]["channel"])
        self.brain.publish({"type": "live", "live": True, "platforms": self.state["platforms"]})
        return self.status()

    def remove_platform(self, pf: str) -> dict:
        if not self.state["live"]:
            raise RuntimeError("not live")
        rl = self.relays.pop(pf, None)
        if rl is None:
            raise ValueError(f"{pf} isn't part of this stream")
        if not self.relays:
            self.relays[pf] = rl
            raise ValueError("that's the last platform - use End stream instead")
        self._step(f"Removing {pf} from the stream")
        rl.close()
        self.state["platforms"] = [p for p in self.state["platforms"] if p != pf]
        self.state.setdefault("outputs", {})[pf] = {"status": "removed"}
        if pf == "twitch":
            try:
                self.brain.stop_chat("twitch")
            except Exception:
                pass
        elif (self.state.get("youtube") or {}).get("broadcast_id"):
            try:
                self._yt_transition("complete")
            except Exception:
                pass
        self.brain.publish({"type": "live", "live": True, "platforms": self.state["platforms"]})
        return self.status()

    def _fanout(self):
        p = self.proc
        out = getattr(p, "stdout", None)
        if out is None:
            return
        try:
            while not self._stop.is_set():
                chunk = out.read1(65536) if hasattr(out, "read1") else out.read(65536)
                if not chunk:
                    break
                for rl in list(self.relays.values()):
                    rl.feed(chunk)
                rec = self._rec
                if rec is not None:
                    try:
                        rec.write(chunk)
                    except Exception:
                        self._rec = None
        except Exception:
            pass

    # ---- workers
    def _spawn(self, fn):
        t = threading.Thread(target=fn, daemon=True, name=f"golive-{fn.__name__}")
        t.start()
        self._threads.append(t)

    def _stderr(self):
        p = self.proc
        self._errtail = b""
        try:
            for line in iter(p.stderr.readline, b""):
                self._errtail = (self._errtail + line)[-2000:]
        except Exception:
            pass

    def _pump(self):
        frames = RATE // 50                        # 20 ms
        nxt = time.monotonic()
        while not self._stop.is_set() and self._afd is not None:
            data = memoryview(self.mixer.chunk(frames))
            if self.comp.brb:                       # BRB: stream stays up, audio muted
                data = memoryview(bytes(len(data)))
            while data and not self._stop.is_set():
                try:
                    n = os.write(self._afd, data)
                    data = data[n:]
                except BlockingIOError:
                    time.sleep(0.005)
                except Exception:
                    return
            nxt += 0.02
            time.sleep(max(0.0, nxt - time.monotonic()))

    def _video(self):
        period = 1.0 / self.fps
        t0 = time.monotonic()
        n = 0
        last = None
        while not self._stop.is_set() and self.proc:
            cur = self.mixer.current
            if cur and not cur.get("ended"):
                self.comp.set_line(cur.get("text", ""), cur.get("expression", "relaxed"))
            elif cur and time.time() - cur.get("ended", 0) > 1.2:
                self.comp.set_line("", cur.get("expression", "relaxed"))
            try:
                last = self.comp.render(self.mixer.level)
            except Exception:
                if last is None:
                    time.sleep(period)
                    continue
            due = int((time.monotonic() - t0) / period) + 1   # frames that should exist by now
            k = max(1, due - n)                                # behind: duplicate to hold 30 fps CFR
            try:
                for _ in range(min(k, self.fps)):
                    self.proc.stdin.write(last)
                self.proc.stdin.flush()
            except Exception:
                break
            n += k
            time.sleep(max(0.0, t0 + n * period - time.monotonic()))

    def _narration(self):
        q = self.brain.subscribe()
        try:
            while not self._stop.is_set():
                try:
                    ev = q.get(timeout=0.5)
                except Exception:
                    continue
                src = (ev.get("in_reply_to") or {}).get("source")
                if ev.get("type") == "say" and src in self.state["platforms"] and ev.get("text"):
                    try:
                        self.reply(src, ev["text"])          # her spoken chat reply also goes into chat
                    except Exception:
                        pass
                if ev.get("phone_call"):
                    continue                                 # phone-call lines never go to the stream
                if ev.get("type") == "say" and ev.get("audio"):
                    wav = Path(self.brain.audio_dir) / f"{ev['id']}.wav"
                    if wav.exists():
                        try:
                            self.mixer.add_wav(wav, {"id": ev["id"], "text": ev.get("text", ""),
                                                     "expression": ev.get("expression", "relaxed")})
                        except Exception:
                            pass
                elif ev.get("type") == "say" and ev.get("text"):
                    self.comp.set_line(ev["text"], ev.get("expression", "relaxed"))
                if ev.get("type") == "site":
                    if ev.get("text"):
                        self.comp.set_status(str(ev["text"]))
                    if not ev.get("cast"):
                        live = Path(self.brain.root) / "site_reviews" / str(ev.get("id", "")) / "live.jpg"
                        if live.exists() and self.comp._browser is None:
                            self.update_frame(live)
        finally:
            try:
                self.brain.unsubscribe(q)
            except Exception:
                pass

    # ---- chat + moderation
    def _start_twitch_chat(self, channel: str):
        from .chat_ingest import TwitchListener
        lst = TwitchListener(channel, lambda m: self.on_chat("twitch", m))
        self.brain.listeners["twitch"] = lst.start()

    def _yt_chat_loop(self):
        yt, info, page = self.brain.youtube(), self.state["youtube"], None
        while not self._stop.is_set():
            try:
                r = self.http.get(f"{YT}/liveChat/messages", headers=yt._h(), timeout=20,
                                  params={"liveChatId": info["chat_id"], "part": "snippet,authorDetails",
                                          **({"pageToken": page} if page else {})})
                d = r.json()
                page = d.get("nextPageToken")
                for it in d.get("items", []):
                    a = it.get("authorDetails") or {}
                    self.on_chat("youtube", {"user": a.get("displayName", ""), "user_id": a.get("channelId", ""),
                                             "text": (it.get("snippet") or {}).get("displayMessage", ""),
                                             "msg_id": it.get("id", "")})
                wait = max(2.0, d.get("pollingIntervalMillis", 5000) / 1000)
            except Exception:
                wait = 10
            self._stop.wait(wait)

    def on_chat(self, platform: str, m: dict) -> dict:
        user, text = m.get("user", ""), m.get("text", "")
        d = (self.mod or Moderator()).decide(user, text)
        if d["action"] != "none":
            res = self.enforce(platform, m, d)
            self._log({"t": time.time(), "platform": platform, "user": user, "text": safety.redact(text)[:300],
                       **d, "result": res})
            return d
        v = self.viewers.setdefault(user, {"platform": platform, "first": time.time(), "count": 0, "greeted": False})
        v["count"] += 1
        self.comp.add_chat(user, text, platform)
        fac = getattr(getattr(self.brain, "ctx", None), "_creator_factory", None)
        if fac is not None and (text or "").lstrip()[:1] in ("!", "l", "L"):
            try:
                cr = fac().on_chat(platform, m)
            except Exception:
                cr = None
            if cr is not None and not cr.get("ignored"):
                return d
        roam = getattr(self.brain, "_roam", None)
        mm = re.match(r"(?i)^\s*!(?:roam|go|visit|browse)\s+(.{2,200})$", text or "")
        if roam is not None and roam.state.get("running") and mm:
            roam.suggest(user, mm.group(1))
            return d
        if self.settings()["reply_chat"]:
            self.brain.chat.push({**m, "platform": platform})
            self.brain._ensure_picker()
        return d

    def enforce(self, platform: str, m: dict, d: dict) -> str:
        try:
            if platform == "twitch":
                soc = self.brain.social()
                me = soc._acct("twitch").get("id")
                uid = m.get("user_id")
                if not uid:
                    r = self.http.get(f"{HELIX}/users", params={"login": m.get("user", "")}, headers=soc._twh(),
                                      timeout=20)
                    uid = ((r.json().get("data") or [{}])[0]).get("id")
                if d["action"] == "delete" and m.get("msg_id"):
                    r = self.http.delete(f"{HELIX}/moderation/chat", headers=soc._twh(), timeout=20,
                                         params={"broadcaster_id": me, "moderator_id": me, "message_id": m["msg_id"]})
                else:
                    data = {"user_id": uid, "reason": d["reason"][:500]}
                    if d["action"] in ("timeout", "delete"):
                        data["duration"] = max(1, d["seconds"] or 30)
                    r = self.http.post(f"{HELIX}/moderation/bans", headers=soc._twh(), timeout=20,
                                       params={"broadcaster_id": me, "moderator_id": me}, json={"data": data})
                return f"twitch {r.status_code}"
            if platform == "youtube":
                yt, info = self.brain.youtube(), self.state.get("youtube") or {}
                if d["action"] == "delete" and m.get("msg_id"):
                    r = self.http.delete(f"{YT}/liveChat/messages", params={"id": m["msg_id"]}, headers=yt._h(),
                                         timeout=20)
                else:
                    body = {"snippet": {"liveChatId": info.get("chat_id"),
                                        "type": "permanent" if d["action"] == "ban" else "temporary",
                                        "bannedUserDetails": {"channelId": m.get("user_id")}}}
                    if d["action"] != "ban":
                        body["snippet"]["banDurationSeconds"] = max(10, d["seconds"] or 60)
                    r = self.http.post(f"{YT}/liveChat/bans", params={"part": "snippet"}, json=body,
                                       headers=yt._h(**{"Content-Type": "application/json"}), timeout=20)
                return f"youtube {r.status_code}"
        except Exception as e:
            return f"error: {str(e)[:160]}"
        return "unsupported"

    def reply(self, platform: str, text: str) -> None:
        if platform == "twitch":
            self.brain.social().twitch_chat_send(text)
        elif platform == "youtube":
            info = self.state.get("youtube") or {}
            self.http.post(f"{YT}/liveChat/messages", params={"part": "snippet"}, timeout=20,
                           headers=self.brain.youtube()._h(**{"Content-Type": "application/json"}),
                           json={"snippet": {"liveChatId": info.get("chat_id"), "type": "textMessageEvent",
                                             "textMessageDetails": {"messageText": text[:200]}}})
        self.sent.append({"platform": platform, "text": text})

    def _log(self, row: dict):
        with open(self.dir / "moderation.jsonl", "a", encoding="utf-8") as f:
            f.write(json.dumps(row) + "\n")
        self.state["moderation"] += 1

    def moderation_log(self, n: int = 100) -> list[dict]:
        f = self.dir / "moderation.jsonl"
        if not f.exists():
            return []
        return [json.loads(x) for x in f.read_text("utf-8").splitlines()[-n:] if x.strip()]
