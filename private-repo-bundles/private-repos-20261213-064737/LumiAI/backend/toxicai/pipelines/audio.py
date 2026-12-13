"""Audio generation for the Audio tab (LumiAudio).

Engines: MusicGen (small/medium/melody, optionally with a LumiAudio LoRA merged in) for music & beats, AudioLDM2 or
Stable Audio Open for sound effects. Controls: prompt, BPM, key, duration (windowed continuation past 30 s),
reference audio (melody/chroma conditioning on musicgen-melody, audio-prompt continuation on the others),
WAV/MP3 export and optional Demucs stems. Every output gets a JSON sidecar with the measured BPM/key."""
from __future__ import annotations

import time
from pathlib import Path

from ..metadata import write_sidecar
from .common import pick_seed, torch_dtype

MAX_SECONDS = 120.0
WINDOW = 30.0          # MusicGen context
OVERLAP = 10.0         # seconds of previous audio fed back as prompt when extending


def style_prompt(prompt: str, kind: str, bpm: float | None = None, key: str | None = None) -> str:
    parts = []
    if kind == "beat":
        parts.append("instrumental drum beat loop")
    parts.append(prompt.strip())
    low = prompt.lower()
    if bpm and "bpm" not in low:
        parts.append(f"{round(float(bpm))} bpm")
    if key and key.lower() not in low:
        parts.append(key)
    return ", ".join(p for p in parts if p)


class _Steps:
    """transformers streamer: MusicGen calls put() once per generated frame -> real progress."""

    def __init__(self, progress, offset: int, total: int):
        self.progress, self.offset, self.total, self.n = progress, offset, total, 0

    def put(self, value):
        self.n += 1
        self.progress(min(self.offset + self.n, self.total))

    def end(self):
        pass


class AudioGenerator:
    def __init__(self, ctx):
        self.ctx = ctx
        self._music = None
        self._music_key = None
        self._sfx = None
        self._sfx_key = None

    # ---------------------------------------------------------------- loading
    def _load_music(self, spec: dict):
        key = (spec["path"], spec.get("adapter"))
        if self._music is not None and self._music_key == key:
            return self._music
        self._music = None
        import torch
        from transformers import AutoProcessor
        hw = self.ctx.hw
        if spec.get("melody"):
            from transformers import MusicgenMelodyForConditionalGeneration as M
        else:
            from transformers import MusicgenForConditionalGeneration as M
        model = M.from_pretrained(spec["path"], dtype=torch.float32)
        if spec.get("adapter"):
            from ..lumi.train_audio import apply_lumiaudio_adapter
            apply_lumiaudio_adapter(model, Path(spec["adapter"]))
        if hw.device == "cuda":
            model = model.to("cuda", dtype=torch_dtype(hw))
        elif hw.device == "mps":
            model = model.to("mps")  # fp32 on MPS: MusicGen fp16 is unstable on Metal
        processor = AutoProcessor.from_pretrained(spec["path"])
        self._music, self._music_key = (processor, model.eval()), key
        return self._music

    def _load_sfx(self, spec: dict):
        if self._sfx is not None and self._sfx_key == spec["path"]:
            return self._sfx
        self._sfx = None
        hw = self.ctx.hw
        if spec["engine"] == "stable-audio-open":
            from diffusers import StableAudioPipeline as P
        else:
            from diffusers import AudioLDM2Pipeline as P
        pipe = P.from_pretrained(spec["path"], torch_dtype=torch_dtype(hw))
        if hw.device == "cuda":
            if hw.vram_gb and hw.vram_gb < 10 and hasattr(pipe, "enable_model_cpu_offload"):
                pipe.enable_model_cpu_offload()
            else:
                pipe = pipe.to("cuda")
        elif hw.device == "mps":
            pipe = pipe.to("mps")
        self._sfx, self._sfx_key = pipe, spec["path"]
        return pipe

    # ---------------------------------------------------------------- generate
    def generate(self, progress, prompt: str, kind: str = "music", duration: float = 8.0, seed: int | None = None,
                 guidance: float | None = None, spec: dict | None = None, bpm: float | None = None,
                 key: str | None = None, reference: Path | None = None, stems: bool = False,
                 formats: tuple = ("wav",), bpm_lock: bool = False) -> dict:
        import numpy as np
        import torch

        from ..lumi.audio_data import analyze, decode_audio, to_mp3, write_wav

        kind = kind if kind in ("music", "beat", "sfx") else "music"
        if spec is None:
            from ..lumi import catalog
            spec = catalog.resolve(self.ctx, self.ctx.lumi(), "sfx" if kind == "sfx" else "music")
        duration = max(1.0, min(float(duration or 8), MAX_SECONDS))
        seed = pick_seed(seed)
        torch.manual_seed(seed)
        out_dir = self.ctx.paths.outputs / time.strftime("%Y-%m-%d")
        out_dir.mkdir(parents=True, exist_ok=True)
        text = style_prompt(prompt, kind, bpm, key)
        t0 = time.time()
        progress.stage(f"loading {spec['label']}")
        ref_info = None
        if spec.get("engine", "musicgen") == "musicgen":
            processor, model = self._load_music(spec)
            sr = model.config.audio_encoder.sampling_rate
            fps = model.config.audio_encoder.frame_rate
            dev = next(model.parameters()).device
            ref = decode_audio(Path(reference), sr) if reference else None
            total_frames = int(duration * fps)
            progress.stage(f"generating {kind} with {spec['label']}", total_frames)
            pieces, made = [], 0
            prompt_audio = None
            if ref is not None and not spec.get("melody"):
                prompt_audio = ref[-int(OVERLAP * sr):]          # continue from the reference
                ref_info = "audio-prompt continuation"
            while made < total_frames:
                first = made == 0
                new = min(total_frames - made, int((WINDOW - (OVERLAP if prompt_audio is not None else 0)) * fps))
                kw = {"text": [text], "padding": True, "return_tensors": "pt"}
                if spec.get("melody") and ref is not None:
                    kw.update(audio=[ref[: int(WINDOW * sr)]], sampling_rate=sr)
                    ref_info = "melody (chroma) conditioning"
                elif prompt_audio is not None:
                    kw.update(audio=[prompt_audio], sampling_rate=sr)
                inputs = processor(**kw)
                inputs = {k: (v.to(dev) if hasattr(v, "to") else v) for k, v in inputs.items()}
                if "input_values" in inputs and model.dtype != torch.float32:
                    inputs["input_values"] = inputs["input_values"].to(model.dtype)
                if "input_features" in inputs and model.dtype != torch.float32:
                    inputs["input_features"] = inputs["input_features"].to(model.dtype)
                with torch.no_grad():
                    audio = model.generate(**inputs, do_sample=True, guidance_scale=guidance or 3.0,
                                           max_new_tokens=new, streamer=_Steps(progress, made, total_frames))
                wave = audio[0, 0].float().cpu().numpy()
                if prompt_audio is not None and "input_values" in inputs:
                    wave = wave[len(prompt_audio):]              # output repeats the prompt audio first
                pieces.append(wave if first or not pieces else wave)
                made += new
                prompt_audio = np.concatenate(pieces)[-int(OVERLAP * sr):]
            wave = np.concatenate(pieces)[: int(duration * sr)]
        else:
            pipe = self._load_sfx(spec)
            steps = 100 if spec["engine"] == "stable-audio-open" else 50
            progress.stage(f"generating sound effect with {spec['label']}", steps)
            g = torch.Generator(device="cuda" if self.ctx.hw.device == "cuda" else "cpu").manual_seed(seed)

            def cb(step, *_a, **_k):
                progress(min(step + 1, steps))

            if spec["engine"] == "stable-audio-open":
                out = pipe(text, negative_prompt="low quality", num_inference_steps=steps,
                           audio_end_in_s=min(duration, 47.0), generator=g, callback=cb, callback_steps=1)
                a = out.audios[0].float().cpu().numpy()          # (channels, n)
                sr = pipe.vae.sampling_rate
                wave = a.mean(axis=0)
            else:
                out = pipe(text, num_inference_steps=steps, audio_length_in_s=duration, generator=g,
                           guidance_scale=guidance or 3.5, callback=cb, callback_steps=1)
                wave, sr = out.audios[0], 16000
        wave = np.asarray(wave, dtype=np.float32)
        peak = float(np.abs(wave).max()) if len(wave) else 0.0
        if peak > 0.99:
            wave = wave / peak * 0.98
        feats = analyze(wave, sr) if len(wave) > sr else {}
        if bpm_lock and bpm and feats.get("bpm") and kind != "sfx":
            wave, feats = _bpm_lock(wave, sr, float(bpm), feats, progress)
        stamp = time.strftime("%H%M%S")
        name = f"lumiaudio_{kind}_{stamp}_{seed}"
        path = write_wav(out_dir / f"{name}.wav", wave, sr)
        outputs = [str(path)]
        meta = dict(prompt=prompt, full_prompt=text, seed=seed, model=spec.get("version") or spec.get("repo"),
                    model_id=spec["id"], license=spec.get("license"), non_commercial=spec.get("non_commercial"),
                    kind=kind, duration=round(len(wave) / sr, 2), sample_rate=sr, requested_bpm=bpm, requested_key=key,
                    measured_bpm=feats.get("bpm"), measured_key=feats.get("key"), reference=Path(reference).name
                    if reference else None, reference_mode=ref_info, device=self.ctx.hw.device,
                    gpu=self.ctx.hw.gpu_name, seconds=round(time.time() - t0, 2), compute="local")
        write_sidecar(path, "audio", **meta)
        if "mp3" in formats:
            mp3 = to_mp3(path)
            write_sidecar(mp3, "audio", **meta, format="mp3")
            outputs.append(str(mp3))
        if stems:
            try:
                for sp in separate_stems(path, out_dir / f"{name}_stems", progress):
                    write_sidecar(sp, "audio_stem", stem=sp.stem, parent=path.name, **meta)
                    outputs.append(str(sp))
                    if "mp3" in formats:
                        outputs.append(str(to_mp3(sp)))
            except Exception as e:
                progress.log(f"stems skipped: {e}")
                meta["stems_error"] = str(e)[:300]
        self.ctx.db.add_output(str(path), "audio", prompt, meta)
        return {"outputs": outputs, "seed": seed, "kind": kind, "measured_bpm": feats.get("bpm"),
                "measured_key": feats.get("key")}


def _bpm_lock(wave, sr, target, feats, progress):
    """Time-stretch to the requested BPM when the model landed within +-12 % (needs librosa)."""
    measured = feats["bpm"]
    ratio = target / measured
    for r in (ratio, ratio * 2, ratio / 2):          # octave errors
        if 0.88 <= r <= 1.12:
            try:
                import librosa
                wave = librosa.effects.time_stretch(wave, rate=r)
                from ..lumi.audio_data import analyze
                feats = analyze(wave, sr)
                progress.log(f"BPM lock: stretched x{r:.3f} -> {feats.get('bpm')} bpm")
            except ImportError:
                progress.log("BPM lock needs librosa")
            break
    else:
        progress.log(f"BPM lock skipped: generated {measured} bpm is too far from {target}")
    return wave, feats


def separate_stems(wav: Path, out_dir: Path, progress=None) -> list[Path]:
    """Demucs htdemucs -> drums / bass / vocals / other WAVs. Model weights download on first use (~80 MB)."""
    try:
        import torch
        from demucs.apply import apply_model
        from demucs.pretrained import get_model
    except ImportError:
        raise RuntimeError("stems need the 'demucs' package: Models tab -> Install audio extras")
    from ..lumi.audio_data import decode_audio, write_wav
    if progress:
        progress.stage("separating stems (Demucs)")
    model = get_model("htdemucs")
    model.eval()
    sr = model.samplerate
    y = decode_audio(wav, sr)
    x = torch.from_numpy(y)[None].repeat(2, 1)[None]          # (1, 2, n) stereo
    ref = x.mean(1)
    x = (x - ref.mean()) / (ref.std() + 1e-8)
    from ..hardware import torch_device
    dev = torch_device()
    with torch.no_grad():
        out = apply_model(model, x, device=dev, split=True, overlap=0.25, progress=False)[0]
    out = out * (ref.std() + 1e-8) + ref.mean()
    out_dir.mkdir(parents=True, exist_ok=True)
    paths = []
    for i, name in enumerate(model.sources):
        paths.append(write_wav(out_dir / f"{name}.wav", out[i].cpu().numpy(), sr))
    return paths
