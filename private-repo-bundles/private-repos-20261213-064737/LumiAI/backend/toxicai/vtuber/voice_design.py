"""Original Lumi voices designed from Kokoro's built-in base speakers (style-vector mixing + pitch/speed/prosody).
No real voice actor recordings or anime audio are used: only Kokoro's bundled stock speakers.

  soft pole  = shy, gentle young girl  (breathy, higher, slightly slower, soft attack)
  cold pole  = regal ice-queen         (low, even, slow, clipped, authoritative)
blend(t): t=0 fully soft, t=1 fully cold. Presets: Lumi t=0.3 (soft-dominant), Evil Lumi t=0.75 (cold-dominant)."""
from __future__ import annotations

import json
import time
from pathlib import Path

SOFT = {"mix": {"af_nicole": 0.45, "af_sky": 0.35, "af_heart": 0.20}, "pitch": 2.0, "speed": 0.96}
COLD = {"mix": {"bf_emma": 0.45, "af_kore": 0.30, "bf_isabella": 0.25}, "pitch": -2.5, "speed": 0.88}
# Evil Lumi has her own two poles: raspy cocky "wrestler swagger" <-> quiet cold deadpan "swordswoman".
SWAGGER = {"mix": {"af_bella": 0.40, "af_nova": 0.30, "am_fenrir": 0.15, "af_jessica": 0.15}, "pitch": -1.0, "speed": 1.04}
DEADPAN = {"mix": {"af_kore": 0.40, "bf_alice": 0.35, "af_river": 0.25}, "pitch": -3.0, "speed": 0.86}
PRESETS = {"Lumi": 0.3, "Evil Lumi": 0.5}
SAMPLES = {
    "Lumi": ["Um... hi, everyone. I'm really glad you came tonight.",
             "This page is actually kind of pretty. I like the colors, a lot.",
             "Oh! You remembered me? That's... that's really sweet of you."],
    "Evil Lumi": ["Oh, you thought you could beat me? Cute. Sit down, chat.",
                  "This website? A frozen wasteland of bad decisions. Eight out of ten, for courage.",
                  "...Your toaster kingdom has already fallen. I didn't even draw my blade."],
}


def blend(t: float) -> dict:
    """Voice config (as used by tts.TTS.synth) for blend t in [0,1]."""
    t = max(0.0, min(1.0, float(t)))
    mix: dict[str, float] = {}
    for pole, w in ((SOFT, 1 - t), (COLD, t)):
        for n, v in pole["mix"].items():
            mix[n] = mix.get(n, 0.0) + v * w
    spec = "+".join(f"{n}:{w:.3f}" for n, w in sorted(mix.items(), key=lambda kv: -kv[1]) if w > 0.005)
    lerp = lambda k: round(SOFT[k] * (1 - t) + COLD[k] * t, 3)
    return {"engine": "kokoro", "kokoro_voice": spec, "pitch": lerp("pitch"), "speed": lerp("speed"),
            "design": {"blend": round(t, 3), "soft": SOFT, "cold": COLD}}


def evil_blend(t: float) -> dict:
    """Evil Lumi: t=0 cocky raspy swagger, t=1 quiet cold deadpan."""
    t = max(0.0, min(1.0, float(t)))
    mix: dict[str, float] = {}
    for pole, w in ((SWAGGER, 1 - t), (DEADPAN, t)):
        for n, v in pole["mix"].items():
            mix[n] = mix.get(n, 0.0) + v * w
    spec = "+".join(f"{n}:{w:.3f}" for n, w in sorted(mix.items(), key=lambda kv: -kv[1]) if w > 0.005)
    lerp = lambda k: round(SWAGGER[k] * (1 - t) + DEADPAN[k] * t, 3)
    return {"engine": "kokoro", "kokoro_voice": spec, "pitch": lerp("pitch"), "speed": lerp("speed"),
            "design": {"blend": round(t, 3), "swagger": SWAGGER, "deadpan": DEADPAN}}


def preset(name: str, t: float | None = None) -> dict:
    t = PRESETS[name] if t is None else t
    v = evil_blend(t) if name == "Evil Lumi" else blend(t)
    v["name"] = name
    return v


def save_library(voices_root: Path, lumi_t: float | None = None, evil_t: float | None = None) -> dict:
    """Write both designed presets into voices/voices.json under 'designed' (the take-based voices are untouched)."""
    voices_root = Path(voices_root)
    voices_root.mkdir(parents=True, exist_ok=True)
    f = voices_root / "voices.json"
    try:
        st = json.loads(f.read_text("utf-8"))
    except Exception:
        st = {"voices": {}, "active": None}
    st["designed"] = {"Lumi": preset("Lumi", lumi_t), "Evil Lumi": preset("Evil Lumi", evil_t), "t": time.time()}
    f.write_text(json.dumps(st, indent=2), "utf-8")
    return st["designed"]


def apply_to_config(cfg: dict, designed: dict) -> dict:
    """Lumi preset -> main persona voice, Evil Lumi preset -> evil.voice (keeps unrelated keys)."""
    for path, name in ((("voice",), "Lumi"), (("evil", "voice"), "Evil Lumi")):
        tgt = cfg
        for k in path[:-1]:
            tgt = tgt.setdefault(k, {})
        v = dict(tgt.get(path[-1]) or {})
        v.update({k: designed[name][k] for k in ("kokoro_voice", "pitch", "speed")})
        v["engine"] = "kokoro"
        tgt[path[-1]] = v
    return cfg
