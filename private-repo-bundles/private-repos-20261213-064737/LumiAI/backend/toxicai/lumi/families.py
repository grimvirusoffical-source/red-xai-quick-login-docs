"""Family + base-model catalogue and the VRAM-aware local-vs-cloud planner.

Sizing data point (real run on grim's l2pc, RTX 4050 Laptop 6 GB, 'low' tier): SDXL 832x1216, 28 steps,
model CPU offload = 54.7 s/image (~1.95 s per UNet step at ~1 MP). Training estimates below are derived from
that and are shown as estimates only; the live ETA always comes from measured step time.
"""
from __future__ import annotations

from dataclasses import asdict, dataclass, field


@dataclass(frozen=True)
class Base:
    key: str
    repo: str                      # HF repo used for training / diffusers / transformers
    label: str
    license: str
    non_commercial: bool = False
    params_b: float = 0.0          # billions of parameters (planner input)
    kind: str = ""                 # music | sfx | anime | general | chat
    trainable: bool = True
    gguf_repo: str = ""            # LumiChat: quantized repo for inference of the untouched base
    gated: bool = False            # needs HF login + licence acceptance
    melody: bool = False           # accepts melody (chroma) conditioning

    def to_dict(self) -> dict:
        return asdict(self)


@dataclass(frozen=True)
class Family:
    name: str
    media: str                     # audio | image | text
    summary: str
    bases: dict = field(default_factory=dict)
    default_base: str = ""
    methods: tuple = ()

    def base(self, key: str | None) -> Base:
        key = key or self.default_base
        if key not in self.bases:
            raise ValueError(f"{self.name}: unknown base '{key}' (choose {', '.join(self.bases)})")
        return self.bases[key]

    def to_dict(self) -> dict:
        return {"name": self.name, "media": self.media, "summary": self.summary, "default_base": self.default_base,
                "methods": list(self.methods), "bases": {k: b.to_dict() for k, b in self.bases.items()}}


MUSICGEN_LIC = "CC-BY-NC-4.0 (Meta MusicGen weights) - NON-COMMERCIAL use only"

FAMILIES: dict[str, Family] = {
    "LumiAudio": Family(
        "LumiAudio", "audio", "Music, beats and sound effects. MusicGen LoRA trained on your songs/sounds.",
        bases={
            "musicgen-small": Base("musicgen-small", "facebook/musicgen-small", "MusicGen small (300M)", MUSICGEN_LIC,
                                   True, 0.3, "music"),
            "musicgen-medium": Base("musicgen-medium", "facebook/musicgen-medium", "MusicGen medium (1.5B)",
                                    MUSICGEN_LIC, True, 1.5, "music"),
            "musicgen-melody": Base("musicgen-melody", "facebook/musicgen-melody", "MusicGen melody (1.5B, hum/melody "
                                    "conditioning)", MUSICGEN_LIC, True, 1.5, "music", trainable=False, melody=True),
            "audioldm2": Base("audioldm2", "cvssp/audioldm2", "AudioLDM2 (sound effects)",
                              "CC-BY-NC-SA-4.0 - NON-COMMERCIAL", True, 1.1, "sfx", trainable=False),
            "stable-audio-open": Base("stable-audio-open", "stabilityai/stable-audio-open-1.0",
                                      "Stable Audio Open 1.0 (sound effects, 44.1 kHz stereo)",
                                      "Stability AI Community License (free < $1M revenue; gated: accept on HF + token)",
                                      False, 1.2, "sfx", trainable=False, gated=True),
        },
        default_base="musicgen-small", methods=("lora",)),
    "LumiImageGen": Family(
        "LumiImageGen", "image", "Images + anime. SDXL / Animagine with LoRA or full UNet fine-tunes on your images.",
        bases={
            "animagine-xl-3.1": Base("animagine-xl-3.1", "cagliostrolab/animagine-xl-3.1", "Animagine XL 3.1 (anime)",
                                     "Fair AI Public License 1.0-SD", False, 2.6, "anime"),
            "sdxl-base-1.0": Base("sdxl-base-1.0", "stabilityai/stable-diffusion-xl-base-1.0", "SDXL 1.0 base (general)",
                                  "CreativeML Open RAIL++-M", False, 2.6, "general"),
        },
        default_base="animagine-xl-3.1", methods=("lora", "full")),
    "LumiChat": Family(
        "LumiChat", "text", "Chat + text. Qwen2.5 Instruct, QLoRA on your text, merged to GGUF + RAG memory.",
        bases={
            "qwen2.5-1.5b": Base("qwen2.5-1.5b", "Qwen/Qwen2.5-1.5B-Instruct", "Qwen2.5 1.5B Instruct", "Apache-2.0",
                                 False, 1.5, "chat", gguf_repo="Qwen/Qwen2.5-1.5B-Instruct-GGUF"),
            "qwen2.5-3b": Base("qwen2.5-3b", "Qwen/Qwen2.5-3B-Instruct", "Qwen2.5 3B Instruct",
                               "Qwen Research License - NON-COMMERCIAL", True, 3.1, "chat",
                               gguf_repo="Qwen/Qwen2.5-3B-Instruct-GGUF"),
            "qwen2.5-7b": Base("qwen2.5-7b", "Qwen/Qwen2.5-7B-Instruct", "Qwen2.5 7B Instruct", "Apache-2.0",
                               False, 7.6, "chat", gguf_repo="Qwen/Qwen2.5-7B-Instruct-GGUF"),
            # LumiChat-v2+: tuned in the cloud (Training -> Train in cloud); never trained on the Mac
            "qwen3-8b": Base("qwen3-8b", "Qwen/Qwen3-8B", "Qwen3 8B (cloud-tuned)", "Apache-2.0",
                             False, 8.2, "chat", trainable=False, gguf_repo="Qwen/Qwen3-8B-GGUF"),
        },
        default_base="qwen2.5-1.5b", methods=("qlora",)),
}

DEFAULT_PERSONA = ("You are LumiChat, grim's own AI built into LumiAI. You are direct, creative and detailed. "
                   "You help with music, beats, sound design, anime/character art, images and anything else asked. "
                   "When reference notes from grim's crawled library are provided, use them and say which ones you used.")


def family(name: str) -> Family:
    for k, f in FAMILIES.items():
        if k.lower() == (name or "").lower():
            return f
    raise ValueError(f"unknown model family '{name}' (choose {', '.join(FAMILIES)})")


# ---------------------------------------------------------------- planner

# measured: SDXL UNet forward ~1.95 s/step at ~1.01 MP with model offload on RTX 4050 6 GB (l2pc).
L2PC_SDXL_FWD_S_PER_MP = 1.95 / 1.01


def default_config(fam: Family, base: Base, vram_gb: float) -> dict:
    if fam.name == "LumiAudio":
        return {"steps": 1200, "rank": 16, "lr": 1e-4, "batch": 2, "clip_seconds": 30, "grad_accum": 2,
                "caption_dropout": 0.1}
    if fam.name == "LumiImageGen":
        res = 512 if vram_gb < 8 else 768 if vram_gb < 16 else 1024
        return {"steps": 1500, "rank": 16, "lr": 1e-4, "batch": 1, "resolution": res, "trigger": "lumistyle",
                "method": "lora", "optimizer": "auto", "min_snr_gamma": 5.0, "caption_dropout": 0.05,
                "bucketing": True}
    return {"steps": 600, "rank": 16, "lr": 2e-4, "batch": 1, "max_len": 1024, "grad_accum": 8, "quant": "Q4_K_M",
            "packing": True, "unsloth": True}


RECIPES = {
    "LumiAudio": "MusicGen decoder LoRA on cached EnCodec tokens + cached T5 text states, 10% caption dropout, "
                 "AdamW8bit (CUDA), fp16 autocast, gradient checkpointing on <10 GB.",
    "LumiImageGen": "SDXL UNet LoRA: aspect-ratio buckets, cached latents + text embeddings, min-SNR-gamma 5, "
                    "5% caption dropout, gradient checkpointing, AdamW8bit or Prodigy (lr=1), fp8 base on <10 GB.",
    "LumiChat": "QLoRA (4-bit NF4) via Unsloth when installed (else transformers+bitsandbytes), sequence packing, "
                "cosine LR with warmup, paged AdamW8bit -> merged -> GGUF.",
}


def plan_compute(fam: Family, base: Base, hw: dict, cfg: dict | None = None, force: str = "auto") -> dict:
    """Decide local vs cloud for a training job. hw = HardwareInfo.to_dict(). Returns
    {where, reason, vram_gb, notes[], est_seconds_per_step, est_total_seconds, config}."""
    cfg = {**default_config(fam, base, float(hw.get("vram_gb") or 0)), **(cfg or {})}
    vram = float(hw.get("vram_gb") or 0)
    cuda = hw.get("device") == "cuda"
    notes: list[str] = []
    method = cfg.get("method", fam.methods[0] if fam.methods else "lora")
    if not base.trainable:
        return {"where": "none", "reason": f"{base.label} is inference-only; train LumiAudio on a MusicGen base",
                "vram_gb": vram, "notes": notes, "config": cfg, "est_seconds_per_step": None,
                "est_total_seconds": None}

    need = 0.0           # VRAM needed for a local run (GB), conservative
    sps = None           # seconds per step estimate on this GPU
    if fam.name == "LumiAudio":
        need = 5.0 if base.params_b <= 0.5 else 16.0
        sps = 0.6 * cfg.get("batch", 2) * cfg.get("grad_accum", 1) * (1 if base.params_b <= 0.5 else 4)
    elif fam.name == "LumiImageGen":
        res = int(cfg.get("resolution") or 512)
        if method == "full":
            need = 24.0
            notes.append("Full SDXL UNet fine-tune needs a >=24 GB GPU (A100/L4/RTX 4090). Free Colab/Kaggle "
                         "T4/P100 (16 GB) cannot hold it - the notebook falls back to LoRA there.")
        else:
            need = 6.0 if res <= 768 else 12.0
            if vram and vram < 10:
                if res > 768:
                    cfg["resolution"] = res = 768
                    notes.append("Resolution capped at 768 for a <10 GB GPU.")
                notes.append("Low-VRAM mode: UNet weights stored in fp8 (layerwise casting), gradient checkpointing, "
                             "8-bit AdamW, latents/text embeddings cached then encoders moved to CPU.")
        mp = res * res / 1e6
        sps = L2PC_SDXL_FWD_S_PER_MP * mp * 3.0 * cfg.get("batch", 1) * (6.0 / max(vram, 6.0)) ** 0.5
    else:
        p = base.params_b
        need = 6.0 if p <= 3.2 else 12.0
        sps = 0.35 * p * cfg.get("grad_accum", 8) * cfg.get("max_len", 1024) / 1024
        if p > 3.2:
            notes.append("QLoRA on 7B needs ~12 GB VRAM and ~16 GB RAM to merge; use the free cloud notebook.")
        notes.append("Export merges the adapter (CPU, needs ~2x model size in RAM) and converts to GGUF.")

    mps_ok = (hw.get("device") == "mps" and fam.name == "LumiChat" and base.params_b <= 1.6
              and float(hw.get("ram_gb") or 16) >= 16)
    if mps_ok and force != "cloud":
        cfg["quant"] = "none"
        cfg["max_len"] = min(int(cfg.get("max_len") or 1024), 512)
        notes.append("Apple Silicon: fp32 LoRA on Metal (MPS), no 4-bit quantisation; small base (<=1.5B), "
                     "max_len 512. Slower than a CUDA GPU but runs fully on this Mac.")
        sps = 0.9 * base.params_b * cfg.get("grad_accum", 8) * cfg["max_len"] / 512
        total = round(sps * cfg["steps"]) if sps else None
        return {"where": "local", "reason": "Apple Silicon (MPS) LoRA for small LumiChat bases", "vram_gb": vram,
                "need_gb": need, "notes": notes, "config": cfg, "recipe": RECIPES.get(fam.name, ""),
                "est_seconds_per_step": round(sps, 2), "est_total_seconds": total}
    if force == "local":
        where, reason = "local", "forced local"
        if not cuda:
            where, reason = "cloud", "no NVIDIA GPU on this PC"
        elif vram < need:
            reason = f"forced local although ~{need:.0f} GB VRAM is recommended (you have {vram:.0f} GB); may OOM"
    elif force == "cloud":
        where, reason = "cloud", "forced cloud"
    elif not cuda:
        where, reason = "cloud", "no NVIDIA GPU on this PC"
    elif vram + 0.3 < need:
        where, reason = "cloud", f"needs ~{need:.0f} GB VRAM, this GPU has {vram:.0f} GB"
    else:
        where, reason = "local", f"fits this GPU ({vram:.0f} GB >= ~{need:.0f} GB)"
    if where == "cloud":
        # free T4 is roughly 1.6x a 4050 laptop for these workloads
        sps = sps / 1.6 if sps else sps
    total = round(sps * cfg["steps"]) if sps else None
    return {"where": where, "reason": reason, "vram_gb": vram, "need_gb": need, "notes": notes, "config": cfg,
            "recipe": RECIPES.get(fam.name, ""), "est_seconds_per_step": round(sps, 2) if sps else None, "est_total_seconds": total}
