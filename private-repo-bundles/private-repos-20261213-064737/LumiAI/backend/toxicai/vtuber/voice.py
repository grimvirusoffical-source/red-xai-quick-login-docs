"""Custom voice for Lumi AI: upload clear 30-120 s takes under a voice name (more takes later under the same name),
try to create an xAI custom voice from the best take, else keep the takes and accept a pasted 8-character xAI voice
id (console > Voices > Copy Voice ID). The active voice id is used by the 'xai' TTS engine."""
from __future__ import annotations

import json
import os
import re
import shutil
import subprocess
import time
import uuid
from pathlib import Path

import requests

from ..cloudsync.secrets import SecretStore

XAI = "https://api.x.ai/v1"
MIN_S, MAX_S = 30.0, 120.0
AUDIO_EXT = {".wav", ".mp3", ".m4a", ".ogg", ".flac", ".webm", ".aac"}


def _ffmpeg() -> str | None:
    ff = shutil.which("ffmpeg")
    if ff:
        return ff
    try:
        import imageio_ffmpeg
        return imageio_ffmpeg.get_ffmpeg_exe()
    except Exception:
        return None


def duration(path: Path) -> float:
    if path.suffix.lower() == ".wav":
        import wave
        try:
            with wave.open(str(path)) as w:
                return w.getnframes() / float(w.getframerate())
        except Exception:
            pass
    ff = _ffmpeg()
    if not ff:
        raise RuntimeError("ffmpeg needed to read this audio format")
    r = subprocess.run([ff, "-i", str(path)], capture_output=True, text=True)
    m = re.search(r"Duration: (\d+):(\d+):([\d.]+)", r.stderr)
    if not m:
        raise ValueError("couldn't read that audio file")
    return int(m.group(1)) * 3600 + int(m.group(2)) * 60 + float(m.group(3))


def xai_key(secrets: SecretStore) -> str | None:
    try:
        k = secrets.get("xai", "api_key")
    except Exception:
        k = None
    return k or os.environ.get("XAI_API_KEY")


class VoiceBank:
    def __init__(self, root: Path, secrets: SecretStore | None = None, http=None):
        self.root = Path(root) / "voices"
        self.root.mkdir(parents=True, exist_ok=True)
        self.secrets = secrets or SecretStore()
        self.http = http or requests
        self.state_file = self.root / "voices.json"

    def state(self) -> dict:
        try:
            return json.loads(self.state_file.read_text("utf-8"))
        except Exception:
            return {"voices": {}, "active": None}

    def _save(self, st: dict):
        self.state_file.write_text(json.dumps(st, indent=2), "utf-8")

    @staticmethod
    def _name(name: str) -> str:
        n = re.sub(r"[^\w\- ]", "", name or "").strip()[:40]
        if not n:
            raise ValueError("give the voice a name")
        return n

    def add_take(self, name: str, filename: str, data: bytes) -> dict:
        name = self._name(name)
        ext = Path(filename or "take.wav").suffix.lower()
        if ext not in AUDIO_EXT:
            raise ValueError("upload WAV, MP3, M4A, OGG, FLAC or WebM audio")
        d = self.root / re.sub(r"\s+", "_", name)
        d.mkdir(exist_ok=True)
        p = d / f"take_{uuid.uuid4().hex[:8]}{ext}"
        p.write_bytes(data)
        try:
            secs = duration(p)
        except Exception:
            p.unlink(missing_ok=True)
            raise
        if not (MIN_S <= secs <= MAX_S):
            p.unlink(missing_ok=True)
            raise ValueError(f"take is {secs:.0f}s; it needs to be 30-120 seconds of clear speech")
        st = self.state()
        v = st["voices"].setdefault(name, {"takes": [], "voice_id": None, "created": time.time()})
        v["takes"].append({"file": str(p), "seconds": round(secs, 1), "t": time.time()})
        result = {"name": name, "takes": len(v["takes"]), "seconds": round(secs, 1), "voice_id": v["voice_id"]}
        key = xai_key(self.secrets)
        if key and not v["voice_id"]:
            try:
                with open(p, "rb") as f:
                    r = self.http.post(f"{XAI}/custom-voices", headers={"Authorization": f"Bearer {key}"},
                                       files={"file": (p.name, f, "audio/wav" if ext == ".wav" else "audio/mpeg")},
                                       data={"name": name, "language": "en"}, timeout=180)
                if r.status_code < 300 and re.fullmatch(r"[a-z0-9]{8}", str(r.json().get("voice_id", ""))):
                    v["voice_id"] = r.json()["voice_id"]
                    result["voice_id"] = v["voice_id"]
                    result["trained"] = True
                else:
                    result["note"] = ("Take saved. Your xAI key can't create voices from the app (Enterprise only); "
                                      "create it in the xAI console and paste the 8-character voice id.")
            except Exception as e:
                result["note"] = f"Take saved; xAI voice creation failed ({str(e)[:80]}). Paste a voice id instead."
        elif not key:
            result["note"] = "Take saved. Add an xAI key to train automatically, or paste an 8-character voice id."
        if not st.get("active"):
            st["active"] = name
        self._save(st)
        return result

    def set_voice_id(self, name: str, voice_id: str) -> dict:
        name = self._name(name)
        voice_id = (voice_id or "").strip().lower()
        if not re.fullmatch(r"[a-z0-9]{8}", voice_id):
            raise ValueError("xAI voice ids are 8 lowercase letters/numbers")
        st = self.state()
        st["voices"].setdefault(name, {"takes": [], "created": time.time()})["voice_id"] = voice_id
        st["active"] = name
        self._save(st)
        return {"name": name, "voice_id": voice_id, "active": True}

    def activate(self, name: str | None) -> dict:
        st = self.state()
        if name and name not in st["voices"]:
            raise KeyError(name)
        st["active"] = name
        self._save(st)
        return st

    def active_voice_id(self) -> str | None:
        st = self.state()
        v = st["voices"].get(st.get("active") or "")
        return v and v.get("voice_id")


def xai_tts(text: str, voice_id: str, key: str, http=requests):
    """xAI TTS -> (float32 mono samples, sample rate). Decodes the returned audio with ffmpeg."""
    import numpy as np
    r = http.post(f"{XAI}/tts", headers={"Authorization": f"Bearer {key}", "Content-Type": "application/json"},
                  json={"text": text, "voice_id": voice_id, "language": "en"}, timeout=120)
    if r.status_code >= 300:
        raise RuntimeError(f"xAI TTS {r.status_code}")
    ff = _ffmpeg()
    if not ff:
        raise RuntimeError("ffmpeg needed to decode xAI audio")
    p = subprocess.run([ff, "-i", "pipe:0", "-f", "s16le", "-ac", "1", "-ar", "24000", "pipe:1"], input=r.content,
                       capture_output=True, timeout=120)
    if p.returncode != 0:
        raise RuntimeError("couldn't decode xAI audio")
    return np.frombuffer(p.stdout, dtype=np.int16).astype("float32") / 32768.0, 24000
