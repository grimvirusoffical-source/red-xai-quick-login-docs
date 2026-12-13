"""Audio -> VRM viseme timeline (aa, ih, ou, ee, oh) for lip sync.

Openness: short-time RMS with a noise gate and attack/release smoothing. Shape: per-window spectrum, energy in an
F1 band vs an F2 band plus spectral centroid (rounded ou/oh, spread ee/ih, open aa). numpy only."""
from __future__ import annotations

import io
import wave

import numpy as np

VISEMES = ("aa", "ih", "ou", "ee", "oh")


def read_wav(data: bytes) -> tuple[np.ndarray, int]:
    with wave.open(io.BytesIO(data)) as w:
        sr, n, ch, sw = w.getframerate(), w.getnframes(), w.getnchannels(), w.getsampwidth()
        raw = w.readframes(n)
    x = np.frombuffer(raw, dtype={1: np.uint8, 2: np.int16, 4: np.int32}[sw]).astype(np.float32)
    x = (x - 128.0) / 128.0 if sw == 1 else x / float(2 ** (8 * sw - 1))
    if ch > 1:
        x = x.reshape(-1, ch).mean(axis=1)
    return x, sr


def write_wav(samples, sr: int) -> bytes:
    x = np.clip(np.asarray(samples, dtype=np.float32).reshape(-1), -1, 1)
    buf = io.BytesIO()
    with wave.open(buf, "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(int(sr))
        w.writeframes((x * 32767).astype(np.int16).tobytes())
    return buf.getvalue()


def timeline(samples, sr: int, fps: int = 60) -> dict:
    """-> {"fps", "duration", "frames": [[aa, ih, ou, ee, oh], ...]} weights 0..1."""
    x = np.asarray(samples, dtype=np.float32).reshape(-1)
    hop = max(1, int(sr / fps))
    win = max(hop, int(sr * 0.02))
    n = int(np.ceil(len(x) / hop)) if len(x) else 0
    if n == 0:
        return {"fps": fps, "duration": 0.0, "frames": []}
    pad = np.concatenate([x, np.zeros(win, dtype=np.float32)])
    rms = np.empty(n, dtype=np.float32)
    shape = np.zeros((n, 5), dtype=np.float32)
    window = np.hanning(win).astype(np.float32)
    freqs = np.fft.rfftfreq(win, 1.0 / sr)
    lo_b = (freqs >= 250) & (freqs < 900)
    hi_b = (freqs >= 1700) & (freqs < 3200)
    sp_b = (freqs >= 80) & (freqs < 5000)
    for i in range(n):
        seg = pad[i * hop: i * hop + win]
        rms[i] = float(np.sqrt(np.mean(seg * seg) + 1e-12))
        mag = np.abs(np.fft.rfft(seg * window))
        tot = mag[sp_b].sum() + 1e-9
        lo, hi = mag[lo_b].sum() / tot, mag[hi_b].sum() / tot
        cen = float((mag[sp_b] * freqs[sp_b]).sum() / tot)
        if hi > 0.3 or cen > 2200:
            w = {"ee": 0.7, "ih": 0.3} if hi > 0.4 else {"ih": 0.6, "ee": 0.2, "aa": 0.2}
        elif cen < 700 and lo > 0.5:
            w = {"ou": 0.7, "oh": 0.3}
        elif cen < 1100:
            w = {"oh": 0.6, "aa": 0.3, "ou": 0.1}
        else:
            w = {"aa": 0.8, "oh": 0.2}
        for k, v in w.items():
            shape[i, VISEMES.index(k)] = v
    peak = float(np.percentile(rms, 95))
    gate = max(peak * 0.12, 0.004)
    open_ = np.clip((rms - gate) / max(peak - gate, 1e-6), 0, 1)
    sm = np.zeros(n, dtype=np.float32)
    for i in range(n):
        prev = sm[i - 1] if i else 0.0
        sm[i] = prev + (0.6 if open_[i] > prev else 0.25) * (open_[i] - prev)
    return {"fps": fps, "duration": round(len(x) / sr, 3), "frames": np.round(shape * sm[:, None], 3).tolist()}


LETTER_VISEME = {"a": "aa", "i": "ih", "y": "ih", "u": "ou", "w": "ou", "e": "ee", "o": "oh"}


def text_timeline(text: str, fps: int = 60, cps: float = 14.0) -> dict:
    """Fallback without TTS audio: vowel letters -> visemes at ~cps chars/sec."""
    per = max(1, int(fps / cps))
    frames = []
    for ch in (text or "").lower():
        f = [0.0] * 5
        v = LETTER_VISEME.get(ch)
        if v:
            f[VISEMES.index(v)] = 0.8
        elif ch.isalpha():
            f[0] = 0.25
        frames.extend([f] * per)
    return {"fps": fps, "duration": round(len(frames) / fps, 3), "frames": frames}
