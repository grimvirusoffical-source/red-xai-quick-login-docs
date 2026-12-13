"""Shared helpers for diffusers pipelines (device/dtype, offload, LoRA, prompt building)."""
from __future__ import annotations

import random
from pathlib import Path

from ..hardware import PROFILE_DEFAULTS, HardwareInfo
from ..models import is_downloaded, local_dir

QUALITY_TAGS = "masterpiece, best quality, very aesthetic, absurdres"


def torch_dtype(hw: HardwareInfo):
    import torch
    return torch.float16 if hw.dtype == "float16" else torch.float32


def require_model(models_root: Path, repo: str, what: str) -> Path:
    from ..models import ensure_model
    if not ensure_model(models_root, repo):
        raise RuntimeError(f"{what} model '{repo}' is not downloaded yet. Open Settings -> Models and click Download.")
    return local_dir(models_root, repo)


def offload_mode(hw: HardwareInfo) -> str:
    """model | sequential | none. LUMIAI_OFFLOAD env overrides the VRAM profile (troubleshooting)."""
    import os
    env = os.environ.get("LUMIAI_OFFLOAD", "").strip().lower()
    return env if env in ("model", "sequential", "none") else PROFILE_DEFAULTS[hw.profile]["offload"]


def place(pipe, hw: HardwareInfo):
    offload = offload_mode(hw)
    if hw.device == "cuda":
        if offload == "model":
            pipe.enable_model_cpu_offload()
        elif offload == "sequential":
            pipe.enable_sequential_cpu_offload()
        else:
            pipe.to("cuda")
    elif hw.device == "mps":
        pipe.to("mps")
    else:
        pipe.to("cpu")
    if hasattr(pipe, "vae") and hasattr(pipe.vae, "enable_tiling"):
        pipe.vae.enable_tiling()
        if hasattr(pipe.vae, "enable_slicing"):
            pipe.vae.enable_slicing()
    return pipe


def resolve_lora(loras_dir: Path, active: str) -> Path | None:
    if active == "none":
        return None
    if active:
        p = Path(loras_dir) / active
        return p if p.exists() else None
    cands = sorted(Path(loras_dir).glob("*.safetensors"), key=lambda p: p.stat().st_mtime, reverse=True)
    return cands[0] if cands else None


def apply_lora(pipe, lora: Path | None, scale: float, state: dict) -> str | None:
    """Load/swap the LoRA only when it changed. state is the generator's cache dict."""
    want = str(lora) if lora else None
    if state.get("lora") != want:
        if state.get("lora"):
            pipe.unload_lora_weights()
        if lora:
            pipe.load_lora_weights(str(lora.parent), weight_name=lora.name, adapter_name="toxic")
        state["lora"] = want
    if lora:
        pipe.set_adapters(["toxic"], adapter_weights=[scale])
    return lora.name if lora else None


def build_prompt(user_prompt: str, ref_tags: list[str], quality: bool = True) -> str:
    parts = [user_prompt.strip()] if user_prompt.strip() else []
    have = {t.strip().lower() for t in user_prompt.split(",")}
    extra = [t for t in ref_tags if t.lower() not in have]
    if extra:
        parts.append(", ".join(extra))
    if quality:
        have |= {t.lower() for t in extra}
        q = [t for t in QUALITY_TAGS.split(", ") if t not in have]
        if q:
            parts.append(", ".join(q))
    return ", ".join(parts)


def pick_seed(seed: int | None) -> int:
    return seed if seed is not None and seed >= 0 else random.randint(0, 2**31 - 1)


def sample_evenly(items: list, k: int) -> list:
    if len(items) <= k:
        return list(items)
    return [items[round(i * (len(items) - 1) / (k - 1))] for i in range(k)]


def sketch_to_control(img, width: int, height: int):
    """Drawing -> white lines on black, the format scribble/lineart ControlNets are trained on."""
    import numpy as np
    from PIL import Image, ImageOps

    g = ImageOps.autocontrast(img.convert("L"))
    arr = np.asarray(g, dtype=np.uint8)
    if arr.mean() > 127:          # dark lines on white paper -> invert
        arr = 255 - arr
    arr = np.where(arr > 60, 255, 0).astype(np.uint8)
    out = Image.fromarray(arr).convert("RGB")
    return ImageOps.pad(out, (width, height), color=(0, 0, 0))
