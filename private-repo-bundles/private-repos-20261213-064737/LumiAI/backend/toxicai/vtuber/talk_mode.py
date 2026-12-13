"""Talk mode (collab): several people talk to Lumi over Discord/mic. She works out who is speaking.

Consent first: nobody is recognised unless they enrolled themselves (explicit consent flag + their own sample).
 - Voiceprints: speaker embeddings (resemblyzer if installed, else a numpy MFCC-statistics embedding), stored
   ENCRYPTED (Fernet; the key lives in the Keychain, never on disk in clear).
 - Diarization: audio is cut into ~1.5 s windows, each matched to enrolled prints (cosine); consecutive windows of
   the same speaker are merged. Unmatched speech stays "unknown" (no guessing, nothing stored about unknowns).
 - Optional webcam face recognition only if an embedding backend is installed AND that person consented to face.
 - Per-person memory (notes she keeps about each enrolled person) and a delete-me that wipes print + memory.
 - is_creator: the enrolled person flagged as the creator (used by creator control for voice commands)."""
from __future__ import annotations

import base64
import json
import os
import threading
import time
from pathlib import Path

import numpy as np

SR = 16000
WIN = 1.5
THRESH = 0.80          # cosine for a match (MFCC fallback); resemblyzer uses 0.75


# ---------------- embeddings ----------------
def _mel_fb(n_fft=512, n_mels=40, sr=SR):
    def hz2mel(h): return 2595 * np.log10(1 + h / 700)
    def mel2hz(m): return 700 * (10 ** (m / 2595) - 1)
    pts = mel2hz(np.linspace(hz2mel(60), hz2mel(sr / 2 - 200), n_mels + 2))
    bins = np.floor((n_fft + 1) * pts / sr).astype(int)
    fb = np.zeros((n_mels, n_fft // 2 + 1), np.float32)
    for i in range(1, n_mels + 1):
        a, b, c = bins[i - 1], bins[i], bins[i + 1]
        fb[i - 1, a:b] = (np.arange(a, b) - a) / max(1, b - a)
        fb[i - 1, b:c] = (c - np.arange(b, c)) / max(1, c - b)
    return fb


_FB = _mel_fb()


def mfcc_embed(audio: np.ndarray) -> np.ndarray:
    """Mean+std of 20 MFCCs over voiced frames, L2-normalised (cheap, dependency-free)."""
    a = np.asarray(audio, np.float32)
    if len(a) < 4000:
        raise ValueError("too little audio")
    a = np.append(a[0], a[1:] - 0.97 * a[:-1])
    n, hop = 512, 160
    frames = np.lib.stride_tricks.sliding_window_view(a, n)[::hop] * np.hamming(n)
    energy = (frames ** 2).mean(1)
    frames = frames[energy > max(1e-6, np.percentile(energy, 30))]
    if len(frames) < 10:
        raise ValueError("no clear speech")
    spec = np.abs(np.fft.rfft(frames, n)) ** 2
    mel = np.log(spec @ _FB.T + 1e-8)
    k = np.arange(40)
    dct = np.cos(np.pi / 40 * (k + 0.5)[None, :] * np.arange(20)[:, None])
    c = mel @ dct.T
    c = c - c.mean(0)  # CMN removes channel; keep std + deltas as voice texture
    d = np.diff(c, axis=0)
    v = np.concatenate([c.std(0), np.abs(d).mean(0), (mel.mean(0) - mel.mean())[:20]])
    return v / (np.linalg.norm(v) + 1e-9)


def embed(audio: np.ndarray) -> tuple[np.ndarray, str]:
    try:
        from resemblyzer import VoiceEncoder, preprocess_wav   # better, if installed
        enc = getattr(embed, "_enc", None) or VoiceEncoder()
        embed._enc = enc
        return enc.embed_utterance(preprocess_wav(audio, SR)), "resemblyzer"
    except ImportError:
        return mfcc_embed(audio), "mfcc"


def cos(a, b) -> float:
    return float(np.dot(a, b) / ((np.linalg.norm(a) * np.linalg.norm(b)) + 1e-9))


# ---------------- store ----------------
class TalkMode:
    def __init__(self, root: Path, secrets=None):
        self.root = Path(root) / "talk"
        self.root.mkdir(parents=True, exist_ok=True)
        self.secrets = secrets
        self._lock = threading.Lock()
        self.f = self.root / "people.enc"
        self.state = {"on": False}

    def _fernet(self):
        from cryptography.fernet import Fernet
        key = None
        if self.secrets is not None:
            key = self.secrets.get("talk_mode", "key")
            if not key:
                key = Fernet.generate_key().decode()
                self.secrets.set("talk_mode", "key", key)
        else:
            key = os.environ.get("LUMI_TALK_KEY") or Fernet.generate_key().decode()
            os.environ["LUMI_TALK_KEY"] = key
        return Fernet(key.encode())

    def _load(self) -> dict:
        if not self.f.exists():
            return {"people": {}}
        return json.loads(self._fernet().decrypt(self.f.read_bytes()))

    def _save(self, d: dict):
        tmp = self.f.with_suffix(".tmp")
        tmp.write_bytes(self._fernet().encrypt(json.dumps(d).encode()))
        tmp.replace(self.f)

    def people(self) -> list[dict]:
        with self._lock:
            return [{"name": n, "voice": bool(p.get("voice")), "face": bool(p.get("face")),
                     "is_creator": bool(p.get("is_creator")), "enrolled": p.get("t"), "notes": len(p.get("memory", []))}
                    for n, p in self._load()["people"].items()]

    def enroll(self, name: str, audio: np.ndarray, consent: bool, is_creator: bool = False) -> dict:
        """The person enrolls THEMSELVES with an explicit consent tick; 10-60 s of their own speech."""
        if not consent:
            raise ValueError("enrollment needs the person's explicit consent")
        name = " ".join(str(name).split())[:40]
        if not name or name.lower() == "unknown":
            raise ValueError("give a name")
        secs = len(audio) / SR
        if not (5 <= secs <= 120):
            raise ValueError("record 10-60 seconds of your own voice")
        v, kind = embed(audio)
        with self._lock:
            d = self._load()
            if is_creator:
                for p in d["people"].values():
                    p["is_creator"] = False
            p = d["people"].setdefault(name, {"memory": []})
            p.update({"voice": base64.b64encode(np.asarray(v, np.float32).tobytes()).decode(), "kind": kind,
                      "consent": {"voice": True, "t": time.time()}, "t": time.time(), "is_creator": bool(is_creator)})
            self._save(d)
        return {"name": name, "kind": kind, "seconds": round(secs, 1)}

    def delete_me(self, name: str) -> bool:
        with self._lock:
            d = self._load()
            gone = d["people"].pop(name, None) is not None
            self._save(d)
        return gone

    def remember(self, name: str, note: str):
        if not name or name == "unknown":
            return                                   # nothing is kept about unknown people
        with self._lock:
            d = self._load()
            p = d["people"].get(name)
            if p is not None:
                p.setdefault("memory", []).append({"t": time.time(), "note": str(note)[:300]})
                p["memory"] = p["memory"][-200:]
                self._save(d)

    def memory(self, name: str, n: int = 8) -> list[str]:
        p = self._load()["people"].get(name) or {}
        return [m["note"] for m in p.get("memory", [])[-n:]]

    # ---------------- recognition ----------------
    def identify(self, audio: np.ndarray) -> dict:
        try:
            v, kind = embed(audio)
        except ValueError:
            return {"name": "unknown", "score": 0.0, "is_creator": False}
        best, score, creator = "unknown", 0.0, False
        for n, p in self._load()["people"].items():
            if not p.get("voice") or p.get("kind") != kind:
                continue
            s = cos(v, np.frombuffer(base64.b64decode(p["voice"]), np.float32))
            if s > score:
                best, score, creator = n, s, bool(p.get("is_creator"))
        th = 0.75 if kind == "resemblyzer" else THRESH
        if score < th:
            return {"name": "unknown", "score": round(score, 3), "is_creator": False}
        return {"name": best, "score": round(score, 3), "is_creator": creator}

    def diarize(self, audio: np.ndarray) -> list[dict]:
        """[(start, end, name)] segments; windows that don't match anyone are 'unknown'."""
        out: list[dict] = []
        step = int(WIN * SR)
        for i in range(0, max(1, len(audio) - step // 2), step):
            seg = audio[i:i + step]
            if len(seg) < step // 2:
                break
            who = self.identify(seg)
            if out and out[-1]["name"] == who["name"]:
                out[-1]["end"] = round((i + len(seg)) / SR, 2)
            else:
                out.append({"start": round(i / SR, 2), "end": round((i + len(seg)) / SR, 2), **who})
        return out

    def face_available(self) -> bool:
        try:
            import face_recognition  # noqa: F401
            return True
        except ImportError:
            return False
