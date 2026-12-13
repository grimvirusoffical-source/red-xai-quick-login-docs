"""LumiAudio dataset: decode any audio/video file -> mono 32 kHz (MusicGen's rate) -> auto-slice into 10-30 s
clips at quiet points -> analyse (BPM, key, loudness, brightness) -> optional CLAP zero-shot genre / instrument /
mood tags -> caption + JSON sidecar per clip. Pure numpy DSP so it works (and is tested) without librosa;
librosa is used for BPM when installed."""
from __future__ import annotations

import hashlib
import math
import re
import shutil
import subprocess
import wave as wavmod
from pathlib import Path

import numpy as np

SR = 32000
MIN_CLIP, MAX_CLIP = 10.0, 30.0
SILENCE_DB = -50.0
AUDIO_EXT = {".wav", ".mp3", ".flac", ".ogg", ".m4a", ".aac", ".opus", ".wma", ".aiff", ".aif"}
VIDEO_AUDIO_EXT = {".mp4", ".webm", ".mkv", ".mov", ".avi"}
NOTES = ["C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B"]
# Krumhansl-Kessler key profiles
MAJOR = np.array([6.35, 2.23, 3.48, 2.33, 4.38, 4.09, 2.52, 5.19, 2.39, 3.66, 2.29, 2.88])
MINOR = np.array([6.33, 2.68, 3.52, 5.38, 2.60, 3.53, 2.54, 4.75, 3.98, 2.69, 3.34, 3.17])

GENRES = ["hip hop", "trap", "drill", "phonk", "lo-fi hip hop", "boom bap", "r&b", "pop", "rock", "metal", "punk",
          "house", "techno", "trance", "drum and bass", "dubstep", "edm", "synthwave", "ambient", "cinematic orchestral",
          "classical", "jazz", "funk", "soul", "reggae", "afrobeats", "latin", "country", "folk", "blues", "video game chiptune"]
INSTRUMENTS = ["drums", "808 bass", "bass guitar", "synth bass", "electric guitar", "acoustic guitar", "piano",
               "synthesizer", "pads", "strings", "brass", "flute", "choir", "male vocals", "female vocals", "rap vocals",
               "hi-hats", "claps", "bells", "organ"]
MOODS = ["dark", "aggressive", "energetic", "happy", "sad", "chill", "epic", "dreamy", "romantic", "mysterious"]
SFX = ["explosion", "gunshot", "footsteps", "whoosh", "impact hit", "punch", "sword clash", "laser", "rain", "wind",
       "thunder", "fire", "water", "door", "glass breaking", "engine", "crowd", "ui click", "notification", "magic spell",
       "monster growl", "animal", "riser", "drum hit"]


# ------------------------------------------------------------------ IO
def ffmpeg_exe() -> str | None:
    try:
        import imageio_ffmpeg
        return imageio_ffmpeg.get_ffmpeg_exe()
    except Exception:
        return shutil.which("ffmpeg")


def decode_audio(path: Path, sr: int = SR) -> np.ndarray:
    """Any audio (or video's audio track) -> float32 mono at `sr`."""
    path = Path(path)
    exe = ffmpeg_exe()
    if exe:
        r = subprocess.run([exe, "-v", "error", "-nostdin", "-i", str(path), "-vn", "-ac", "1", "-ar", str(sr),
                            "-f", "f32le", "-"], capture_output=True)
        if r.returncode == 0:
            return np.frombuffer(r.stdout, dtype=np.float32).copy()
        err = r.stderr.decode("utf-8", "replace")[-400:]
        if path.suffix.lower() != ".wav":
            raise RuntimeError(f"could not decode {path.name}: {err}")
    try:
        import soundfile as sf
        y, file_sr = sf.read(str(path), dtype="float32", always_2d=True)
        return resample(y.mean(axis=1), file_sr, sr)
    except ImportError:
        pass
    with wavmod.open(str(path), "rb") as w:
        n, ch, width, file_sr = w.getnframes(), w.getnchannels(), w.getsampwidth(), w.getframerate()
        raw = w.readframes(n)
    dt = {1: np.uint8, 2: np.int16, 4: np.int32}[width]
    y = np.frombuffer(raw, dtype=dt).astype(np.float32)
    y = (y - 128) / 128 if width == 1 else y / float(np.iinfo(dt).max)
    return resample(y.reshape(-1, ch).mean(axis=1), file_sr, sr)


def resample(y: np.ndarray, sr_in: int, sr_out: int) -> np.ndarray:
    if sr_in == sr_out or len(y) == 0:
        return y.astype(np.float32)
    try:
        import librosa
        return librosa.resample(y.astype(np.float32), orig_sr=sr_in, target_sr=sr_out)
    except ImportError:
        n = int(round(len(y) * sr_out / sr_in))
        return np.interp(np.linspace(0, len(y) - 1, n), np.arange(len(y)), y).astype(np.float32)


def write_wav(path: Path, y: np.ndarray, sr: int) -> Path:
    arr = np.asarray(y, dtype=np.float32)
    ch = 1 if arr.ndim == 1 else arr.shape[0]
    if arr.ndim == 2:
        arr = arr.T.reshape(-1)          # (channels, n) -> interleaved
    pcm = (np.clip(arr, -1, 1) * 32767.0).astype("<i2")
    Path(path).parent.mkdir(parents=True, exist_ok=True)
    with wavmod.open(str(path), "wb") as w:
        w.setnchannels(ch)
        w.setsampwidth(2)
        w.setframerate(int(sr))
        w.writeframes(pcm.tobytes())
    return Path(path)


def to_mp3(wav: Path, bitrate: str = "320k") -> Path:
    exe = ffmpeg_exe()
    if not exe:
        raise RuntimeError("MP3 export needs ffmpeg (installed with imageio-ffmpeg)")
    out = Path(wav).with_suffix(".mp3")
    r = subprocess.run([exe, "-v", "error", "-y", "-i", str(wav), "-codec:a", "libmp3lame", "-b:a", bitrate, str(out)],
                       capture_output=True)
    if r.returncode:
        raise RuntimeError("mp3 encode failed: " + r.stderr.decode("utf-8", "replace")[-300:])
    return out


# ------------------------------------------------------------------ slicing
def rms_db(y: np.ndarray) -> float:
    if len(y) == 0:
        return -120.0
    return float(20 * np.log10(np.sqrt(np.mean(np.square(y, dtype=np.float64))) + 1e-9))


def frame_rms(y: np.ndarray, sr: int, hop_s: float = 0.05) -> np.ndarray:
    hop = max(1, int(sr * hop_s))
    n = len(y) // hop
    if n == 0:
        return np.zeros(0)
    return np.sqrt(np.mean(np.square(y[: n * hop].reshape(n, hop)), axis=1) + 1e-12)


def trim_silence(y: np.ndarray, sr: int, thresh_db: float = SILENCE_DB) -> tuple[np.ndarray, float]:
    """Strip leading/trailing silence. Returns (trimmed, offset_seconds)."""
    hop = int(sr * 0.05)
    r = frame_rms(y, sr)
    loud = np.where(20 * np.log10(r + 1e-9) > thresh_db)[0]
    if len(loud) == 0:
        return y[:0], 0.0
    a, b = loud[0] * hop, min(len(y), (loud[-1] + 1) * hop)
    return y[a:b], a / sr


def plan_slices(total: float, min_len: float = MIN_CLIP, max_len: float = MAX_CLIP) -> list[tuple[float, float]]:
    """Equal-length segments, each within [min_len, max_len]. Shorter-than-min files stay whole (sound effects)."""
    if total <= 0:
        return []
    if total <= max_len:
        return [(0.0, total)]
    n = math.ceil(total / max_len)
    seg = total / n
    return [(round(i * seg, 4), round(seg, 4)) for i in range(n)]


def snap_boundaries(y: np.ndarray, sr: int, slices: list[tuple[float, float]], window: float = 1.5,
                    min_len: float = MIN_CLIP, max_len: float = MAX_CLIP) -> list[tuple[float, float]]:
    """Move each internal cut to the quietest 50 ms frame within +-window s, keeping every clip in [min,max]."""
    if len(slices) < 2:
        return slices
    hop_s = 0.05
    r = frame_rms(y, sr, hop_s)
    total = len(y) / sr
    cuts = [s for s, _ in slices[1:]]
    out_cuts, prev = [], 0.0
    for i, c in enumerate(cuts):
        nxt_limit = cuts[i + 1] if i + 1 < len(cuts) else total
        lo = max(c - window, prev + min_len)
        hi = min(c + window, prev + max_len, nxt_limit - 0.5)
        if hi <= lo:
            out_cuts.append(c)
            prev = c
            continue
        a, b = int(lo / hop_s), max(int(lo / hop_s) + 1, int(hi / hop_s))
        seg = r[a:b]
        best = (a + int(np.argmin(seg))) * hop_s if len(seg) else c
        # never leave a remainder shorter than min_len (unless whole file is short)
        if total - best < min_len and total >= min_len:
            best = c
        out_cuts.append(round(best, 4))
        prev = best
    bounds = [0.0] + out_cuts + [total]
    return [(bounds[i], round(bounds[i + 1] - bounds[i], 4)) for i in range(len(bounds) - 1)]


# ------------------------------------------------------------------ analysis
def _stft_mag(y: np.ndarray, n_fft: int = 2048, hop: int = 512) -> np.ndarray:
    if len(y) < n_fft:
        y = np.pad(y, (0, n_fft - len(y)))
    n = 1 + (len(y) - n_fft) // hop
    idx = np.arange(n_fft)[None, :] + hop * np.arange(n)[:, None]
    frames = y[idx] * np.hanning(n_fft)[None, :]
    return np.abs(np.fft.rfft(frames, axis=1))          # (frames, bins)


def onset_envelope(y: np.ndarray, sr: int, hop: int = 512) -> np.ndarray:
    mag = _stft_mag(y, 2048, hop)
    logm = np.log1p(100 * mag)
    flux = np.maximum(0, np.diff(logm, axis=0)).sum(axis=1)
    flux = flux - np.convolve(flux, np.ones(16) / 16, mode="same")   # remove slow trend
    return np.maximum(flux, 0)


def estimate_bpm(y: np.ndarray, sr: int, lo: float = 60, hi: float = 200) -> tuple[float | None, float]:
    """Autocorrelation of the onset envelope, weighted by a log-normal tempo prior around 120 BPM.
    Returns (bpm, confidence 0..1); bpm None when there is no clear pulse (pads, SFX)."""
    if len(y) < sr * 3:
        return None, 0.0
    hop = 512
    env = onset_envelope(y, sr, hop)
    if env.std() < 1e-6:
        return None, 0.0
    env = (env - env.mean()) / (env.std() + 1e-9)
    fps = sr / hop
    ac = np.correlate(env, env, mode="full")[len(env) - 1:]
    ac /= ac[0] + 1e-9
    lags = np.arange(int(fps * 60 / hi), int(fps * 60 / lo) + 1)
    lags = lags[lags < len(ac)]
    if len(lags) == 0:
        return None, 0.0
    bpms = 60 * fps / lags
    prior = np.exp(-0.5 * (np.log2(bpms / 120.0) / 1.0) ** 2)
    score = ac[lags] * prior
    i = int(np.argmax(score))
    # parabolic refinement on the raw autocorrelation
    lag = float(lags[i])
    if 0 < i < len(lags) - 1:
        a, b, c = ac[lags[i] - 1], ac[lags[i]], ac[lags[i] + 1]
        d = a - 2 * b + c
        if d != 0:
            lag += 0.5 * (a - c) / d
    conf = float(max(0.0, min(1.0, ac[lags[i]])))
    return (round(float(60 * fps / lag), 1), round(conf, 3)) if conf > 0.1 else (None, round(conf, 3))


def chroma(y: np.ndarray, sr: int) -> np.ndarray:
    mag = _stft_mag(y, 4096, 2048)
    freqs = np.fft.rfftfreq(4096, 1 / sr)
    ok = (freqs > 55) & (freqs < 4200)
    pc = (np.round(12 * np.log2(freqs[ok] / 440.0)) + 9) % 12          # A=9
    energy = (mag[:, ok] ** 2).sum(axis=0)
    out = np.zeros(12)
    np.add.at(out, pc.astype(int), energy)
    return out / (out.sum() + 1e-12)


def estimate_key(y: np.ndarray, sr: int) -> tuple[str | None, float]:
    c = chroma(y, sr)
    if c.max() <= 0 or c.std() < 1e-4:
        return None, 0.0
    best, best_r, second = None, -2.0, -2.0
    for tonic in range(12):
        for name, prof in (("major", MAJOR), ("minor", MINOR)):
            r = float(np.corrcoef(c, np.roll(prof, tonic))[0, 1])
            if r > best_r:
                best, best_r, second = f"{NOTES[tonic]} {name}", r, best_r
            elif r > second:
                second = r
    return best, round(best_r, 3)


def analyze(y: np.ndarray, sr: int) -> dict:
    dur = len(y) / sr
    bpm, bpm_conf = None, 0.0
    try:
        import librosa
        if dur >= 3:
            t, _ = librosa.beat.beat_track(y=y.astype(np.float32), sr=sr)
            t = float(np.atleast_1d(t)[0])
            if t > 0:
                bpm, bpm_conf = round(t, 1), 0.5
    except Exception:
        pass
    if bpm is None:
        bpm, bpm_conf = estimate_bpm(y, sr)
    key, key_conf = estimate_key(y, sr) if dur >= 2 else (None, 0.0)
    mag = _stft_mag(y[: sr * 30], 2048, 1024)
    freqs = np.fft.rfftfreq(2048, 1 / sr)
    centroid = float((mag * freqs).sum() / (mag.sum() + 1e-9))
    env = onset_envelope(y[: sr * 30], sr)
    onset_rate = float((env > env.mean() + 2 * env.std()).sum() / max(dur, 1e-3)) if len(env) else 0.0
    return {"duration": round(dur, 3), "bpm": bpm, "bpm_confidence": bpm_conf, "key": key,
            "key_confidence": key_conf, "rms_db": round(rms_db(y), 1), "centroid_hz": round(centroid, 1),
            "onset_rate": round(onset_rate, 2)}


def feature_tags(f: dict, kind: str) -> list[str]:
    tags = []
    if kind == "music" and f.get("bpm"):
        b = f["bpm"]
        tags.append("slow tempo" if b < 90 else "mid-tempo" if b < 120 else "upbeat" if b < 140 else "fast tempo")
        tags.append(f"{round(b)} bpm")
    if kind == "music" and f.get("key") and f.get("key_confidence", 0) > 0.5:
        tags.append(f["key"])
    c = f.get("centroid_hz") or 0
    tags.append("bright" if c > 3000 else "dark warm" if c < 1200 else "balanced")
    if f.get("onset_rate", 0) > 3:
        tags.append("percussive")
    return tags


def caption_for(tags_model: list[str], feats: list[str], hint: str = "", kind: str = "music") -> str:
    words = [t for t in tags_model if t] + feats
    hint = re.sub(r"[_\-]+", " ", hint or "").strip()
    hint = re.sub(r"\s+", " ", re.sub(r"\.(wav|mp3|flac|ogg|m4a|mp4)$", "", hint, flags=re.I))[:120]
    if hint and not re.fullmatch(r"[0-9a-f ]{16,}", hint.lower()):
        words.append(hint)
    if kind == "sfx" and "sound effect" not in words:
        words.insert(0, "sound effect")
    return ", ".join(dict.fromkeys(words))


# ------------------------------------------------------------------ CLAP tagger (optional, real model)
class ClapTagger:
    """Zero-shot tags with LAION CLAP (laion/clap-htsat-unfused). Also used for the CLAP score metric."""
    SR = 48000

    def __init__(self, model_dir: Path, device: str = "cpu"):
        import torch
        from transformers import ClapModel, ClapProcessor
        self.torch = torch
        self.proc = ClapProcessor.from_pretrained(str(model_dir))
        self.model = ClapModel.from_pretrained(str(model_dir)).to(device).eval()
        self.device = device
        self._text_cache: dict[str, np.ndarray] = {}

    def text_embed(self, texts: list[str]) -> np.ndarray:
        miss = [t for t in texts if t not in self._text_cache]
        if miss:
            with self.torch.no_grad():
                inp = self.proc(text=miss, return_tensors="pt", padding=True).to(self.device)
                e = self.model.get_text_features(**inp)
                e = self.torch.nn.functional.normalize(e, dim=-1).cpu().numpy()
            self._text_cache.update(zip(miss, e))
        return np.stack([self._text_cache[t] for t in texts])

    def audio_embed(self, y: np.ndarray, sr: int) -> np.ndarray:
        y48 = resample(y[: sr * 10], sr, self.SR)
        with self.torch.no_grad():
            inp = self.proc(audios=[y48], sampling_rate=self.SR, return_tensors="pt").to(self.device)
            e = self.model.get_audio_features(**inp)
            return self.torch.nn.functional.normalize(e, dim=-1).cpu().numpy()[0]

    def score(self, y: np.ndarray, sr: int, text: str) -> float:
        """CLAP score = 100 * cosine(audio, text)."""
        return round(100.0 * float(self.audio_embed(y, sr) @ self.text_embed([text])[0]), 2)

    def tag(self, y: np.ndarray, sr: int, kind: str) -> list[str]:
        a = self.audio_embed(y, sr)

        def top(labels, k, prefix=""):
            t = self.text_embed([f"{prefix}{l}" for l in labels])
            logits = 100 * t @ a
            p = np.exp(logits - logits.max())
            p /= p.sum()
            order = np.argsort(-p)[:k]
            return [labels[i] for i in order if p[i] > 1.5 / len(labels)]

        if kind == "sfx":
            return top(SFX, 2, "the sound of ")
        return top(GENRES, 2, "a ") [:2] + top(INSTRUMENTS, 3, "music with ") + top(MOODS, 1, "") [:1]


# ------------------------------------------------------------------ ingest
def ingest_audio(store, src: Path, clips_root: Path, *, source: str = "user", source_url: str = "", hint: str = "",
                 tagger=None, use_for_training: bool = True, write_sidecar=None) -> dict:
    """Slice + caption one file into the LumiAudio dataset. Returns {clips, skipped, kind}."""
    src = Path(src)
    data = src.read_bytes()
    parent = hashlib.sha256(data).hexdigest()
    if store.has_audio_source(parent):
        return {"clips": 0, "skipped": "duplicate", "sha256": parent}
    y = decode_audio(src, SR)
    y, offset = trim_silence(y, SR)
    total = len(y) / SR
    if total < 0.3:
        store.add_audio_source(parent, str(src), 0)
        return {"clips": 0, "skipped": "silent/too short", "sha256": parent}
    kind = "sfx" if total < MIN_CLIP else "music"
    slices = snap_boundaries(y, SR, plan_slices(total))
    added, rejected = [], []
    from .quality import audio_quality
    for i, (start, dur) in enumerate(slices):
        seg = y[int(start * SR): int((start + dur) * SR)]
        q = audio_quality(seg, SR, max_silence=0.5 if kind == "music" else 0.9)
        if not q["ok"]:
            rejected.append(q["reasons"])
            if hasattr(store, "add_reject"):
                store.add_reject("audio", source_url or src.name, "; ".join(q["reasons"]))
            continue
        peak = float(np.abs(seg).max()) or 1.0
        seg = seg / peak * 0.98 if peak > 0.98 else seg
        feats = analyze(seg, SR)
        model_tags = []
        if tagger is not None:
            try:
                model_tags = tagger.tag(seg, SR, kind)
            except Exception:
                model_tags = []
        ftags = feature_tags(feats, kind)
        caption = caption_for(model_tags, ftags, hint or src.stem, kind)
        dest = Path(clips_root) / parent[:2] / f"{parent[:16]}_{i:03d}.wav"
        write_wav(dest, seg, SR)
        sha = hashlib.sha256(dest.read_bytes()).hexdigest()
        tags = model_tags + ftags
        if write_sidecar:
            write_sidecar(dest, "dataset_audio", source=source, source_url=source_url, parent_file=src.name,
                          parent_sha256=parent, start=round(offset + start, 3), duration=round(dur, 3),
                          sample_rate=SR, clip_kind=kind, bpm=feats["bpm"], key=feats["key"], tags=tags, caption=caption,
                          features=feats, tagger="clap+dsp" if model_tags else "dsp")
        store.add_clip(sha256=sha, path=str(dest), parent_sha256=parent, source=source, source_url=source_url, kind=kind,
                       start=round(offset + start, 3), duration=round(dur, 3), sample_rate=SR, bpm=feats["bpm"],
                       musical_key=feats["key"], tags=tags, caption=caption, use_for_training=use_for_training)
        added.append(str(dest))
    store.add_audio_source(parent, str(src), len(added))
    return {"clips": len(added), "kind": kind, "sha256": parent, "paths": added, "rejected": len(rejected)}
