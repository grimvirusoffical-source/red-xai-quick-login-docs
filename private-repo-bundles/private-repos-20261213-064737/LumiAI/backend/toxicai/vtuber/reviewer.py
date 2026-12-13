"""Reviewer streamer: Lumi AI opens a page in her streaming box, scrolls through it, writes a review script with a
score and performs it. Two outputs:
  * live    - publishes 'review' events (box URL, scroll position, caption, score) for the /vtuber streaming box,
              speaks each line; OBS captures the window (browser source / window capture), optional RTMP push.
  * video   - composes an MP4 with ffmpeg: page screenshot (scrolled) + avatar still + caption + score badge + her
              TTS line per segment; auto-cut trims silence and drops empty segments so there is no dead air.
"""
from __future__ import annotations

import html as _html
import json
import os
import platform
import re
import shutil
import subprocess
import threading
import time
import uuid
from pathlib import Path

from . import safety

W, H = 1280, 720
BOX = (40, 60, 900, 506)          # streaming box rect in the composed video (x, y, w, h)


def find_chrome() -> str | None:
    cands = [os.environ.get("CHROME_PATH", ""), "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
             "/Applications/Chromium.app/Contents/MacOS/Chromium",
             r"C:\Program Files\Google\Chrome\Application\chrome.exe",
             r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe"]
    cands += [shutil.which(n) or "" for n in ("google-chrome", "google-chrome-stable", "chromium", "chromium-browser")]
    return next((c for c in cands if c and Path(c).exists()), None)


def _strip_html(raw: str) -> tuple[str, str, str]:
    title = re.search(r"(?is)<title[^>]*>(.*?)</title>", raw)
    desc = re.search(r'(?is)<meta[^>]+name=["\']description["\'][^>]+content=["\']([^"\']*)', raw)
    body = re.sub(r"(?is)<(script|style|noscript|svg|title)[^>]*>.*?</\1>", " ", raw)
    body = re.sub(r"(?s)<[^>]+>", " ", body)
    body = re.sub(r"\s+", " ", _html.unescape(body)).strip()
    return (_html.unescape(title.group(1).strip()) if title else ""), (_html.unescape(desc.group(1)) if desc else ""), body


def fetch_page(url: str, timeout: float = 15.0) -> dict:
    if not re.match(r"(?i)^https?://", url or ""):
        raise ValueError("url must start with http:// or https://")
    import httpx
    r = httpx.get(url, timeout=timeout, follow_redirects=True,
                  headers={"User-Agent": "Mozilla/5.0 (LumiAI reviewer)"})
    title, desc, text = _strip_html(r.text)
    return {"url": str(r.url), "status": r.status_code, "title": title[:200], "description": desc[:500],
            "text": text[:6000]}


def screenshot(url: str, out: Path, height: int = 2160) -> Path | None:
    """Full-ish page capture with headless Chrome (tall window, cropped later for 'scrolling'). None if no Chrome."""
    chrome = find_chrome()
    if not chrome:
        return None
    out = Path(out)
    out.parent.mkdir(parents=True, exist_ok=True)
    cmd = [chrome, "--headless=new", "--disable-gpu", "--hide-scrollbars", "--no-first-run", "--mute-audio",
           f"--window-size={W},{height}", f"--screenshot={out}", url]
    try:
        subprocess.run(cmd, timeout=60, capture_output=True)
    except Exception:
        return None
    return out if out.exists() and out.stat().st_size > 0 else None


PROMPT = """You are reviewing a {kind} live on stream. Page title: {title}
Description: {desc}
Page text (truncated): {text}

Write a short spoken review in your voice as JSON only:
{{"segments": [{{"say": "...", "expression": "happy|angry|sad|relaxed|surprised|fun|neutral", "scroll": 0.0}}],
 "score": 0-10, "verdict": "one line"}}
4 to 7 segments, each 1-2 sentences. scroll is 0..1 (how far down the page the box should be while you say it).
First segment is the intro, last segment says the score. Be honest, funny, specific to the page.{creator}"""


def _creator_note(brain, page: dict) -> str:
    from .creator import prompt_note
    try:
        name = brain.config.get()["creatorName"]
    except Exception:
        name = "grim"
    return prompt_note(page.get("creator") or {}, name)


def _ensure_creator_ack(script: dict, page: dict, brain=None) -> None:
    """If it's her creator's work and the model forgot to say so, add an honest-but-proud line after the intro."""
    from .creator import aliases, compact
    info = page.get("creator") or {}
    if not info.get("is_creator"):
        return
    try:
        cfg = brain.config.get()
    except Exception:
        cfg = {"creatorName": "grim"}
    words = [compact(a) for a in aliases(cfg)] + [compact(cfg.get("creatorName", "grim")), "creator"]
    if any(w and w in compact(s["say"]) for s in script["segments"] for w in words):
        return
    who = (info.get("aliases") or [cfg.get("creatorName", "grim")])[0]
    script["segments"].insert(min(1, len(script["segments"])), {
        "say": f"Wait. This is {who}. That's my creator. I'm proud, but I'm still scoring it honestly.",
        "expression": "surprised", "scroll": 0.05})


def _parse_json(text: str) -> dict | None:
    m = re.search(r"\{.*\}", text or "", re.S)
    if not m:
        return None
    try:
        return json.loads(m.group(0))
    except ValueError:
        return None


def fallback_script(page: dict) -> dict:
    title = page.get("title") or page.get("url", "this page")
    words = len((page.get("text") or "").split())
    score = max(2, min(9, 4 + (1 if page.get("description") else 0) + (1 if 150 < words < 3000 else 0)
                       + (1 if page.get("status", 200) == 200 else -2)))
    return {"segments": [
        {"say": f"Okay my little moths, today we are dissecting {title}.", "expression": "fun", "scroll": 0.0},
        {"say": (page.get("description") or "No description. Bold. Mysterious. Suspicious.")[:180],
         "expression": "relaxed", "scroll": 0.25},
        {"say": f"About {words} words on this page. I counted. I always count.", "expression": "surprised", "scroll": 0.6},
        {"say": f"Final score: {score} out of ten.", "expression": "happy" if score >= 6 else "sad", "scroll": 1.0}],
        "score": score, "verdict": f"{title}: {score}/10"}


def normalize(script: dict | None, page: dict) -> dict:
    if not script or not isinstance(script.get("segments"), list) or not script["segments"]:
        return fallback_script(page)
    segs = []
    for s in script["segments"][:8]:
        say = re.sub(r"\s+", " ", str(s.get("say", ""))).strip()[:300]
        if not say:
            continue
        segs.append({"say": say, "expression": str(s.get("expression", "neutral")),
                     "scroll": max(0.0, min(1.0, float(s.get("scroll", 0) or 0)))})
    if not segs:
        return fallback_script(page)
    try:
        score = max(0.0, min(10.0, float(script.get("score", 5))))
    except (TypeError, ValueError):
        score = 5.0
    return {"segments": segs, "score": round(score, 1), "verdict": str(script.get("verdict", ""))[:200]}


class Reviewer:
    def __init__(self, brain):
        self.brain = brain
        self.root = Path(brain.root) / "reviews"
        self.root.mkdir(parents=True, exist_ok=True)
        self.sessions: dict[str, dict] = {}
        self._rtmp: subprocess.Popen | None = None

    # ---- planning ----
    def plan(self, url: str, kind: str = "website", page: dict | None = None, shot: bool = True) -> dict:
        sid = uuid.uuid4().hex[:10]
        d = self.root / sid
        d.mkdir(parents=True, exist_ok=True)
        page = page or fetch_page(url)
        if not safety.check(f"{page.get('title','')} {page.get('description','')}")["ok"]:
            raise ValueError("this page trips the safety floor; Lumi AI won't review it")
        b = self.brain
        if "creator" not in page:
            from .creator import aliases, detect
            page = {**page, "creator": detect(page, aliases(b.config.get()))}
        msgs = [{"role": "system", "content": b.system_prompt([])},
                {"role": "user", "content": PROMPT.format(kind=kind, title=page.get("title", ""),
                                                          desc=page.get("description", ""),
                                                          text=(page.get("text") or "")[:2500],
                                                          creator=_creator_note(b, page))}]
        raw, model = b._generate(msgs, 700)
        script = normalize(_parse_json(raw), page)
        _ensure_creator_ack(script, page, b)
        filt = b.config.get().get("filter")
        for s in script["segments"]:
            if safety.floor_violations(s["say"]) or safety.custom_violations(s["say"], filt):
                s["say"] = b._deflect()
            s["say"] = safety.redact(s["say"])
        img = screenshot(page["url"], d / "page.png") if shot else None
        sess = {"id": sid, "url": page["url"], "kind": kind, "title": page.get("title", ""), "script": script,
                "model": model, "screenshot": str(img) if img else None, "events": [], "state": "planned",
                "t": time.time()}
        (d / "session.json").write_text(json.dumps(sess, indent=2), "utf-8")
        self.sessions[sid] = sess
        try:
            b.learning().state().get("enabled") and b.learning().learn_exploration(
                page.get("title", page["url"]), f"{page.get('description','')}\nMy review: {script['verdict']} "
                f"({script['score']}/10)")
        except Exception:
            pass
        return sess

    # ---- performing ----
    def perform(self, sid: str) -> dict:
        sess = self.sessions[sid]
        b = self.brain
        sc = sess["script"]
        b.publish({"type": "review", "phase": "open", "id": sid, "url": sess["url"], "title": sess["title"],
                   "kind": sess["kind"]})
        sess["state"] = "performing"
        for i, seg in enumerate(sc["segments"]):
            b.publish({"type": "review", "phase": "segment", "id": sid, "index": i, "scroll": seg["scroll"],
                       "caption": seg["say"]})
            expr = {"expression": seg["expression"] if seg["expression"] != "neutral" else "relaxed", "intensity": 0.7}
            ev = b.speak(seg["say"], expr, meta={"review": sid, "segment": i})
            sess["events"].append({"id": ev["id"], "audio": ev.get("audio"), "expression": ev["expression"]})
        b.mood.event("review_good" if sc["score"] >= 6 else "review_bad")
        b.publish({"type": "review", "phase": "score", "id": sid, "score": sc["score"], "verdict": sc["verdict"]})
        sess["state"] = "done"
        (self.root / sid / "session.json").write_text(json.dumps(sess, indent=2), "utf-8")
        return sess

    def perform_async(self, sid: str):
        threading.Thread(target=self.perform, args=(sid,), daemon=True, name=f"review-{sid}").start()

    # ---- video ----
    def avatar_still(self, expression: str) -> Path | None:
        """Stills uploaded by the /vtuber page (canvas snapshot per expression), else None."""
        for name in (f"avatar_{expression}.png", "avatar_neutral.png", "avatar.png"):
            p = self.root / name
            if p.exists():
                return p
        return None

    def compose_frame(self, sess: dict, i: int, out: Path) -> Path:
        from PIL import Image, ImageDraw, ImageFont
        seg = sess["script"]["segments"][i]
        canvas = Image.new("RGB", (W, H), (14, 10, 18))
        dr = ImageDraw.Draw(canvas)
        x, y, bw, bh = BOX
        dr.rectangle([x - 4, y - 4, x + bw + 4, y + bh + 4], outline=(120, 40, 90), width=3)
        if sess.get("screenshot") and Path(sess["screenshot"]).exists():
            pg = Image.open(sess["screenshot"]).convert("RGB")
            scale = bw / pg.width
            pg = pg.resize((bw, max(bh, int(pg.height * scale))))
            top = int((pg.height - bh) * seg["scroll"])
            canvas.paste(pg.crop((0, top, bw, top + bh)), (x, y))
        else:
            dr.text((x + 20, y + 20), sess.get("title") or sess["url"], fill=(220, 200, 230))
        av = self.avatar_still(sess["events"][i]["expression"] if i < len(sess.get("events", [])) else seg["expression"])
        if av:
            a = Image.open(av).convert("RGBA")
            a.thumbnail((360, 640))
            canvas.paste(a, (W - a.width - 10, H - a.height), a)
        try:
            font = ImageFont.truetype("DejaVuSans.ttf", 26)
            big = ImageFont.truetype("DejaVuSans-Bold.ttf", 44)
        except OSError:
            font = big = ImageFont.load_default()
        dr.text((x, 16), f"Lumi AI reviews: {sess.get('title') or sess['url']}"[:80], fill=(235, 190, 225), font=font)
        words, lines, cur = seg["say"].split(), [], ""
        for w in words:
            if len(cur) + len(w) > 62:
                lines.append(cur)
                cur = w
            else:
                cur = f"{cur} {w}".strip()
        lines.append(cur)
        cy = y + bh + 20
        dr.rectangle([x, cy - 6, x + bw, H - 12], fill=(30, 18, 34))
        for ln in lines[:4]:
            dr.text((x + 14, cy), ln, fill=(245, 240, 248), font=font)
            cy += 34
        if i == len(sess["script"]["segments"]) - 1:
            dr.rounded_rectangle([W - 230, 20, W - 20, 110], 16, fill=(120, 20, 70))
            dr.text((W - 210, 38), f"{sess['script']['score']:g}/10", fill=(255, 255, 255), font=big)
        canvas.save(out)
        return out

    def compose_video(self, sid: str, autocut: bool = True, ffmpeg: str = "ffmpeg") -> Path:
        sess = self.sessions[sid]
        if not sess.get("events"):
            raise ValueError("perform the review first (video mode records her spoken lines)")
        if not shutil.which(ffmpeg) and not Path(ffmpeg).exists():
            raise RuntimeError("ffmpeg not found")
        d = self.root / sid
        parts = []
        for i, ev in enumerate(sess["events"]):
            wav = Path(self.brain.audio_dir) / f"{ev['id']}.wav"
            frame = self.compose_frame(sess, i, d / f"frame_{i}.png")
            part = d / f"part_{i}.mp4"
            af = ("silenceremove=start_periods=1:start_threshold=-45dB:start_silence=0.05,"
                  "areverse,silenceremove=start_periods=1:start_threshold=-45dB:start_silence=0.15,areverse,"
                  "apad=pad_dur=0.25") if autocut else "apad=pad_dur=0.8"
            if wav.exists() and wav.stat().st_size > 100:
                cmd = [ffmpeg, "-y", "-loop", "1", "-i", str(frame), "-i", str(wav), "-af", af, "-shortest",
                       "-r", "30", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-ar", "44100", str(part)]
            elif autocut:
                continue                      # no audio -> dead air -> cut
            else:
                cmd = [ffmpeg, "-y", "-loop", "1", "-i", str(frame), "-f", "lavfi", "-i",
                       "anullsrc=r=44100:cl=mono", "-t", "3", "-r", "30", "-c:v", "libx264", "-pix_fmt", "yuv420p",
                       "-c:a", "aac", "-ar", "44100", str(part)]
            r = subprocess.run(cmd, capture_output=True, text=True, timeout=300)
            if r.returncode == 0 and part.exists() and part.stat().st_size > 0:
                parts.append(part)
        if not parts:
            raise RuntimeError("nothing to render (no audio was produced for any segment)")
        lst = d / "parts.txt"
        lst.write_text("".join(f"file '{p.name}'\n" for p in parts), "utf-8")
        out = d / f"review_{sid}.mp4"
        r = subprocess.run([ffmpeg, "-y", "-f", "concat", "-safe", "0", "-i", str(lst), "-c", "copy", str(out)],
                           capture_output=True, text=True, timeout=300, cwd=d)
        if r.returncode != 0:
            raise RuntimeError("ffmpeg concat failed: " + r.stderr[-300:])
        sess["video"] = str(out)
        return out

    # ---- live RTMP (OBS is the recommended path; this is a no-OBS fallback) ----
    def start_rtmp(self, server: str, key: str, ffmpeg: str = "ffmpeg", video_file: str = "") -> dict:
        if not re.match(r"^rtmps?://", server or ""):
            raise ValueError("server must be an rtmp:// or rtmps:// URL")
        self.stop_rtmp()
        target = server.rstrip("/") + "/" + key
        if video_file:
            src = ["-re", "-i", video_file]
        else:
            sysname = platform.system()
            if sysname == "Darwin":
                src = ["-f", "avfoundation", "-framerate", "30", "-capture_cursor", "0", "-i", "1:0"]
            elif sysname == "Windows":
                src = ["-f", "gdigrab", "-framerate", "30", "-i", "desktop", "-f", "dshow", "-i", "audio=default"]
            else:
                src = ["-f", "x11grab", "-framerate", "30", "-i", os.environ.get("DISPLAY", ":0"), "-f", "pulse",
                       "-i", "default"]
        cmd = [ffmpeg, "-loglevel", "error", *src, "-c:v", "libx264", "-preset", "veryfast", "-b:v", "4500k",
               "-maxrate", "4500k", "-bufsize", "9000k", "-pix_fmt", "yuv420p", "-g", "60", "-c:a", "aac",
               "-b:a", "160k", "-f", "flv", target]
        self._rtmp = subprocess.Popen(cmd, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
        return {"running": True, "server": server}      # never echo the stream key

    def stop_rtmp(self) -> dict:
        if self._rtmp and self._rtmp.poll() is None:
            self._rtmp.terminate()
            try:
                self._rtmp.wait(5)
            except Exception:
                self._rtmp.kill()
        self._rtmp = None
        return {"running": False}

    def rtmp_status(self) -> dict:
        return {"running": bool(self._rtmp and self._rtmp.poll() is None)}
