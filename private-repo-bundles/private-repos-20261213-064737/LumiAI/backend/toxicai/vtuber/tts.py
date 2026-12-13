"""Local TTS for the VTuber: Piper (fast, small) or Kokoro-82M (onnx, nicer). Voices download on first use into
<home>/models/tts. Returns (float32 samples, sample_rate). Engine "auto" tries Kokoro then Piper."""
from __future__ import annotations

import threading
from pathlib import Path

import requests

PIPER_HF = "https://huggingface.co/rhasspy/piper-voices/resolve/main"
KOKORO_REL = "https://github.com/thewh1teagle/kokoro-onnx/releases/download/model-files-v1.0"
KOKORO_FILES = ("kokoro-v1.0.onnx", "voices-v1.0.bin")


class TTSUnavailable(RuntimeError):
    pass


def _download(url: str, dest: Path) -> Path:
    if dest.exists() and dest.stat().st_size > 0:
        return dest
    dest.parent.mkdir(parents=True, exist_ok=True)
    tmp = dest.with_suffix(dest.suffix + ".part")
    with requests.get(url, stream=True, timeout=60) as r:
        r.raise_for_status()
        with open(tmp, "wb") as f:
            for chunk in r.iter_content(1 << 20):
                f.write(chunk)
    tmp.replace(dest)
    return dest


def piper_voice_url(voice: str) -> str:
    """en_US-amy-medium -> .../en/en_US/amy/medium/en_US-amy-medium.onnx"""
    lang_region, name, quality = voice.split("-", 2)
    return f"{PIPER_HF}/{lang_region.split('_')[0]}/{lang_region}/{name}/{quality}/{voice}.onnx"


class TTS:
    def __init__(self, models_root: Path):
        self.root = Path(models_root) / "tts"
        self._piper = {}
        self._kokoro = None
        self._lock = threading.Lock()

    def engines(self) -> dict:
        out = {}
        for mod, key in (("piper", "piper"), ("kokoro_onnx", "kokoro")):
            try:
                __import__(mod)
                out[key] = True
            except Exception:
                out[key] = False
        return out

    def synth(self, text: str, voice_cfg: dict):
        eng = (voice_cfg or {}).get("engine", "auto")
        order = ["kokoro", "piper"] if eng == "auto" else [eng]
        errors = []
        vid = (voice_cfg or {}).get("xai_voice_id")
        if vid and eng in ("auto", "xai"):
            try:
                from .voice import xai_key, xai_tts
                from ..cloudsync.secrets import SecretStore
                key = xai_key(SecretStore())
                if key:
                    return xai_tts(text, vid, key)
                errors.append("xai: no xAI API key")
            except Exception as ex:
                errors.append(f"xai: {ex}")
            order = [e for e in order if e != "xai"] or ["kokoro", "piper"]
        cfg = dict(voice_cfg or {})
        # pitch (semitones): synthesize slower by the pitch ratio, then declare a higher sample rate. That raises the
        # pitch while the net speaking speed stays at cfg["speed"]. No extra DSP dependency needed.
        ratio = 2.0 ** (float(cfg.get("pitch", 0.0)) / 12.0)
        cfg["speed"] = float(cfg.get("speed", 1.0)) / ratio
        for e in order:
            try:
                audio, sr = (self._kokoro_synth if e == "kokoro" else self._piper_synth)(text, cfg)
                return audio, int(round(sr * ratio))
            except Exception as ex:  # try the next engine
                errors.append(f"{e}: {ex}")
        raise TTSUnavailable("; ".join(errors) or "no TTS engine")

    def _piper_synth(self, text, cfg):
        import numpy as np
        from piper import PiperVoice
        voice = cfg.get("piper_voice", "en_US-amy-medium")
        with self._lock:
            if voice not in self._piper:
                url = piper_voice_url(voice)
                m = _download(url, self.root / "piper" / f"{voice}.onnx")
                _download(url + ".json", self.root / "piper" / f"{voice}.onnx.json")
                self._piper[voice] = PiperVoice.load(str(m))
            pv = self._piper[voice]
        if hasattr(pv, "synthesize") and not hasattr(pv, "synthesize_stream_raw"):   # piper-tts >= 1.3
            chunks = list(pv.synthesize(text))
            if not chunks:
                return np.zeros(1, np.float32), 22050
            audio = np.concatenate([c.audio_float_array for c in chunks]).astype(np.float32)
            return _retime(audio, float(cfg.get("speed", 1.0))), chunks[0].sample_rate
        raw = b"".join(pv.synthesize_stream_raw(text, length_scale=1.0 / float(cfg.get("speed", 1.0))))
        return np.frombuffer(raw, dtype=np.int16).astype(np.float32) / 32768.0, pv.config.sample_rate

    def _kokoro_synth(self, text, cfg):
        import numpy as np
        from kokoro_onnx import Kokoro
        with self._lock:
            if self._kokoro is None:
                paths = [_download(f"{KOKORO_REL}/{f}", self.root / "kokoro" / f) for f in KOKORO_FILES]
                self._kokoro = Kokoro(str(paths[0]), str(paths[1]))
        samples, sr = self._kokoro.create(text, voice=kokoro_voice(self._kokoro, cfg.get("kokoro_voice", "af_sky")),
                                          speed=float(cfg.get("speed", 1.0)), lang="en-us")
        return np.asarray(samples, dtype=np.float32), int(sr)


def kokoro_voice(kokoro, spec: str):
    """'af_sky' or a blend like 'af_sky:0.6+af_nicole:0.4' (weighted average of the style vectors)."""
    if "+" not in spec and ":" not in spec:
        return spec
    parts = [(p.split(":")[0], float(p.split(":")[1]) if ":" in p else 1.0) for p in spec.split("+")]
    tot = sum(w for _, w in parts) or 1.0
    return sum(kokoro.get_voice_style(n) * (w / tot) for n, w in parts)


def _retime(audio, speed: float):
    """Change speaking rate without changing pitch (overlap-add, 40 ms Hann frames); used where the engine has no
    speed knob."""
    import numpy as np
    if abs(speed - 1.0) < 1e-3 or len(audio) < 4096:
        return audio
    n, hop_out = 1024, 256
    hop_in = hop_out * speed
    win = np.hanning(n).astype(np.float32)
    frames = int((len(audio) - n) / hop_in)
    out = np.zeros(frames * hop_out + n, np.float32)
    norm = np.zeros_like(out)
    for i in range(frames):
        a = int(i * hop_in)
        out[i * hop_out:i * hop_out + n] += audio[a:a + n] * win
        norm[i * hop_out:i * hop_out + n] += win
    return out / np.maximum(norm, 1e-3)
