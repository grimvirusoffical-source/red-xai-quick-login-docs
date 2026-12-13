"""LumiImageGen training: SDXL / Animagine UNet LoRA (default; Prodigy/AdamW8bit, min-SNR, buckets) or full UNet fine-tune (>=24 GB GPUs / cloud),
plus merging LoRAs into a standalone LumiImageGen checkpoint.

Latents and text embeddings are cached first so the VAE and both text encoders can leave the GPU. On <10 GB GPUs
the frozen UNet weights are stored in fp8 (diffusers layerwise casting) with gradient checkpointing and 8-bit AdamW
so a 6 GB laptop GPU can train LoRA at 512-768 px."""
from __future__ import annotations
from ..hardware import torch_device as _torch_device

import random
from pathlib import Path

LORA_TARGETS = ["to_k", "to_q", "to_v", "to_out.0"]


def center_crop_box(w: int, h: int) -> tuple[int, int, int, int]:
    side = min(w, h)
    left, top = (w - side) // 2, (h - side) // 2
    return left, top, left + side, top + side


def make_buckets(res: int, step: int = 64, max_ratio: float = 2.0) -> list[tuple[int, int]]:
    """SDXL-style aspect buckets (w, h): multiples of 64 with area <= res^2 and aspect <= max_ratio."""
    area = res * res
    out = set()
    w = step
    while w <= res * max_ratio:
        h = min(int(area // w) // step * step, int(w * max_ratio) // step * step)
        if h >= step and max(w, h) / min(w, h) <= max_ratio + 1e-6 and w * h >= 0.85 * area:
            out.add((w, h))
            out.add((h, w))
        w += step
    return sorted(out)


def bucket_for(w: int, h: int, buckets: list[tuple[int, int]]) -> tuple[int, int]:
    import math
    ar = math.log(w / h)
    return min(buckets, key=lambda b: (abs(math.log(b[0] / b[1]) - ar), -b[0] * b[1]))


def fit_to_bucket(img, bucket: tuple[int, int]):
    """Resize to cover the bucket then centre-crop. Returns (image, (crop_top, crop_left))."""
    from PIL import Image
    bw, bh = bucket
    w, h = img.size
    s = max(bw / w, bh / h)
    nw, nh = max(bw, round(w * s)), max(bh, round(h * s))
    img = img.resize((nw, nh), Image.BICUBIC)
    left, top = (nw - bw) // 2, (nh - bh) // 2
    return img.crop((left, top, left + bw, top + bh)), (top, left)


def min_snr_weights(alphas_cumprod, t, gamma: float, v_pred: bool = False):
    """Min-SNR-gamma loss weighting (Hang et al. 2023): w = min(SNR, gamma) / SNR (eps) or / (SNR + 1) (v-pred)."""
    import torch
    ac = alphas_cumprod.to(t.device)[t].float()
    snr = ac / (1 - ac)
    w = torch.clamp(snr, max=gamma)
    return w / (snr + 1) if v_pred else w / snr


class SdxlTrainer:
    """Recipe: aspect-ratio bucketing + cached latents/text embeddings, caption dropout, min-SNR-gamma weighting,
    gradient checkpointing, Prodigy (lr=1) or AdamW8bit, optional init from the previous LumiImageGen LoRA."""

    def __init__(self, base_dir: str, items: list[tuple[str, str]], cfg: dict, vram_gb: float = 0.0):
        if len(items) < 4:
            raise ValueError(f"LumiImageGen needs at least 4 training images (have {len(items)})")
        self.base, self.items, self.cfg = str(base_dir), items, cfg
        self.method = cfg.get("method", "lora")
        self.total_steps = int(cfg.get("steps", 1500))
        self.vram = vram_gb
        self.rng = random.Random(int(cfg.get("seed", 0)))
        self.caption_dropout = float(cfg.get("caption_dropout", 0.05))
        self.snr_gamma = float(cfg.get("min_snr_gamma", 5.0))

    def prepare(self, rep) -> None:
        import numpy as np
        import torch
        from diffusers import DDPMScheduler, StableDiffusionXLPipeline
        from PIL import Image

        torch.manual_seed(int(self.cfg.get("seed", 0)))
        self.dev = torch.device(_torch_device())
        cuda = self.dev.type == "cuda"
        dtype = torch.float16 if cuda else torch.float32
        res = int(self.cfg.get("resolution") or 512)
        kw = {"variant": "fp16"} if any(Path(self.base).glob("unet/*.fp16.safetensors")) else {}
        pipe = StableDiffusionXLPipeline.from_pretrained(self.base, torch_dtype=dtype, **kw)
        self.pipe = pipe
        pipe.text_encoder.to(self.dev)
        pipe.text_encoder_2.to(self.dev)
        vae = pipe.vae.to(self.dev, dtype=torch.float32)     # SDXL VAE overflows in fp16 while encoding
        buckets = make_buckets(res) if self.cfg.get("bucketing", True) else [(res, res)]
        rep.stage("LumiImageGen: caching latents + captions (aspect buckets)", len(self.items))
        self.buckets: dict[tuple[int, int], list] = {}
        with torch.no_grad():
            pe0, _, pooled0, _ = pipe.encode_prompt("", device=self.dev, num_images_per_prompt=1,
                                                    do_classifier_free_guidance=False)
            self.empty = (pe0.to(dtype).cpu(), pooled0.to(dtype).cpu())
            for i, (path, caption) in enumerate(self.items):
                img = Image.open(path).convert("RGB")
                w, h = img.size
                bk = bucket_for(w, h, buckets)
                im0, (ct, cl) = fit_to_bucket(img, bk)
                pe, _, pooled, _ = pipe.encode_prompt(caption, device=self.dev, num_images_per_prompt=1,
                                                      do_classifier_free_guidance=False)
                tids = torch.tensor([h, w, ct, cl, bk[1], bk[0]], dtype=dtype)
                for flip in (False, True):
                    im = im0.transpose(Image.FLIP_LEFT_RIGHT) if flip else im0
                    px = torch.from_numpy(np.asarray(im, dtype="float32") / 127.5 - 1.0).permute(2, 0, 1)[None].to(self.dev)
                    lat = vae.encode(px).latent_dist.sample() * vae.config.scaling_factor
                    self.buckets.setdefault(bk, []).append((lat.to(dtype).cpu(), pe.to(dtype).cpu(),
                                                            pooled.to(dtype).cpu(), tids))
                rep(i + 1)
        self.bucket_keys = sorted(self.buckets)
        self.bucket_weights = [len(self.buckets[k]) for k in self.bucket_keys]
        pipe.text_encoder.to("cpu")
        pipe.text_encoder_2.to("cpu")
        vae.to("cpu")
        if cuda:
            torch.cuda.empty_cache()
        rep.log("buckets: " + ", ".join(f"{w}x{h}:{len(v) // 2}" for (w, h), v in sorted(self.buckets.items())))

        unet = pipe.unet
        unet.requires_grad_(False)
        self.low_vram = cuda and self.vram and self.vram < 10
        if self.method == "full":
            unet.to(self.dev, dtype=torch.float32)
            unet.requires_grad_(True)
            self.params = list(unet.parameters())
        else:
            from peft import LoraConfig
            if self.low_vram and hasattr(unet, "enable_layerwise_casting"):
                unet.to(self.dev)
                unet.enable_layerwise_casting(storage_dtype=torch.float8_e4m3fn, compute_dtype=torch.float16)
                rep.log("low-VRAM: UNet stored in fp8, computed in fp16")
            else:
                unet.to(self.dev)
            rank = int(self.cfg.get("rank", 16))
            unet.add_adapter(LoraConfig(r=rank, lora_alpha=rank, init_lora_weights="gaussian",
                                        target_modules=LORA_TARGETS))
            if self.cfg.get("init_lora"):
                self._init_from(Path(self.cfg["init_lora"]), rep)
            self.params = [p for p in unet.parameters() if p.requires_grad]
            for p in self.params:
                p.data = p.data.float()
        if cuda or self.cfg.get("gradient_checkpointing"):
            unet.enable_gradient_checkpointing()
        unet.train()
        self.unet = unet
        self.opt, self.opt_name = self._optimizer(cuda, rep)
        self.sched = DDPMScheduler.from_pretrained(self.base, subfolder="scheduler")
        self.v_pred = self.sched.config.prediction_type == "v_prediction"
        self.scaler = torch.amp.GradScaler("cuda", enabled=cuda and self.opt_name != "Prodigy")
        self.amp_dtype = torch.float16
        n = sum(p.numel() for p in self.params)
        rep.log(f"LumiImageGen {self.method}: {len(self.items)} images @ ~{res}px, {n / 1e6:.1f}M trainable params, "
                f"{self.opt_name}, min-SNR gamma {self.snr_gamma or 'off'}, caption dropout {self.caption_dropout:.0%}, "
                f"device {self.dev}")

    def _init_from(self, lora_file: Path, rep) -> None:
        """Incremental training: start from the previous LumiImageGen version's LoRA instead of zero."""
        from diffusers import StableDiffusionXLPipeline
        from diffusers.utils import convert_unet_state_dict_to_peft
        from peft.utils import set_peft_model_state_dict
        sd, _ = StableDiffusionXLPipeline.lora_state_dict(str(lora_file.parent), weight_name=lora_file.name)
        unet_sd = {k.removeprefix("unet."): v for k, v in sd.items() if k.startswith("unet.")}
        res = set_peft_model_state_dict(self.pipe.unet, convert_unet_state_dict_to_peft(unet_sd))
        bad = [k for k in (getattr(res, "unexpected_keys", None) or []) if "lora" in k]
        rep.log(f"continuing from {self.cfg.get('parent') or lora_file.name}: loaded {len(unet_sd)} LoRA tensors"
                + (f" ({len(bad)} unexpected)" if bad else ""))

    def _optimizer(self, cuda: bool, rep):
        import torch
        want = (self.cfg.get("optimizer") or "auto").lower()
        lr = self.cfg.get("lr")
        if want == "prodigy":
            try:
                from prodigyopt import Prodigy
                return Prodigy(self.params, lr=float(lr or 1.0), weight_decay=1e-2, decouple=True,
                               use_bias_correction=True, safeguard_warmup=True), "Prodigy"
            except ImportError:
                rep.log("prodigyopt not installed; using AdamW instead")
        lr = float(lr if lr and float(lr) < 0.5 else (1e-4 if self.method == "lora" else 1e-6))
        if cuda and want in ("auto", "adamw8bit", "prodigy"):
            try:
                import bitsandbytes as bnb
                return bnb.optim.AdamW8bit(self.params, lr=lr, weight_decay=1e-2), "AdamW8bit"
            except Exception:
                pass
        return torch.optim.AdamW(self.params, lr=lr, weight_decay=1e-2), "AdamW"

    def _batch(self):
        k = self.rng.choices(self.bucket_keys, weights=self.bucket_weights)[0]
        pool = self.buckets[k]
        return self.rng.sample(pool, min(int(self.cfg.get("batch", 1)), len(pool)))

    def train_step(self, step: int) -> float:
        import torch
        b = self._batch()
        lat = torch.cat([x[0] for x in b]).to(self.dev)
        pes, pooleds = [], []
        for x in b:
            drop = self.rng.random() < self.caption_dropout
            pes.append(self.empty[0] if drop else x[1])
            pooleds.append(self.empty[1] if drop else x[2])
        pe = torch.cat(pes).to(self.dev)
        pooled = torch.cat(pooleds).to(self.dev)
        tids = torch.stack([x[3] for x in b]).to(self.dev)
        noise = torch.randn_like(lat)
        t = torch.randint(0, self.sched.config.num_train_timesteps, (lat.shape[0],), device=self.dev).long()
        noisy = self.sched.add_noise(lat, noise, t)
        with torch.autocast(self.dev.type, dtype=self.amp_dtype, enabled=self.dev.type == "cuda"):
            pred = self.unet(noisy, t, pe, added_cond_kwargs={"text_embeds": pooled, "time_ids": tids}).sample
        target = self.sched.get_velocity(lat, noise, t) if self.v_pred else noise
        per = ((pred.float() - target.float()) ** 2).mean(dim=(1, 2, 3))
        if self.snr_gamma > 0:
            per = per * min_snr_weights(self.sched.alphas_cumprod, t, self.snr_gamma, self.v_pred)
        loss = per.mean()
        self.opt.zero_grad(set_to_none=True)
        self.scaler.scale(loss).backward()
        self.scaler.unscale_(self.opt)
        torch.nn.utils.clip_grad_norm_(self.params, 1.0)
        self.scaler.step(self.opt)
        self.scaler.update()
        return float(loss)

    def _lora_sd(self):
        from diffusers.utils import convert_state_dict_to_diffusers
        from peft.utils import get_peft_model_state_dict
        return convert_state_dict_to_diffusers(get_peft_model_state_dict(self.unet))

    def save_checkpoint(self, path: Path) -> None:
        import torch
        from peft.utils import get_peft_model_state_dict
        weights = ({k: v.detach().cpu() for k, v in get_peft_model_state_dict(self.unet).items()}
                   if self.method == "lora" else {k: v.detach().cpu() for k, v in self.unet.state_dict().items()})
        torch.save({"weights": weights, "opt": self.opt.state_dict(), "scaler": self.scaler.state_dict(),
                    "rng": self.rng.getstate()}, Path(path) / "state.pt")

    def load_checkpoint(self, path: Path) -> None:
        import torch
        st = torch.load(Path(path) / "state.pt", map_location="cpu", weights_only=False)
        if self.method == "lora":
            from peft.utils import set_peft_model_state_dict
            set_peft_model_state_dict(self.unet, st["weights"])
        else:
            self.unet.load_state_dict(st["weights"])
        self.opt.load_state_dict(st["opt"])
        self.scaler.load_state_dict(st["scaler"])
        self.rng.setstate(st["rng"])

    def export(self, out_dir: Path, rep) -> dict:
        import torch
        from diffusers import StableDiffusionXLPipeline
        out_dir = Path(out_dir)
        metrics = {"images": len(self.items), "resolution": int(self.cfg.get("resolution") or 512),
                   "optimizer": self.opt_name, "min_snr_gamma": self.snr_gamma,
                   "caption_dropout": self.caption_dropout, "buckets": len(self.buckets),
                   "continued_from": self.cfg.get("parent") or ""}
        if self.method == "lora":
            d = out_dir / "lora"
            d.mkdir(parents=True)
            StableDiffusionXLPipeline.save_lora_weights(save_directory=str(d), unet_lora_layers=self._lora_sd(),
                                                        weight_name="lumi_lora.safetensors", safe_serialization=True)
            return {"files": {"lora": d / "lumi_lora.safetensors"}, "method": "lora", "metrics": metrics}
        rep.stage("LumiImageGen: saving full checkpoint")
        self.unet.to("cpu", dtype=torch.float16)
        self.pipe.unet = self.unet
        self.pipe.to(torch.float16)
        d = out_dir / "checkpoint"
        self.pipe.save_pretrained(str(d), safe_serialization=True)
        return {"files": {"checkpoint": d}, "method": "full", "metrics": metrics}

    def close(self) -> None:
        self.pipe = self.unet = None
        self.buckets = {}
        try:
            import torch
            if torch.cuda.is_available():
                torch.cuda.empty_cache()
        except ImportError:
            pass


def merge_loras(base_dir: str, loras: list[tuple[Path, float]], out_dir: Path, rep=None) -> Path:
    """Fuse one or more LoRAs (with weights) into the base UNet/text encoders and save a diffusers checkpoint.
    Runs on CPU in fp16-storage so it also works on 6 GB GPUs (needs ~10 GB system RAM)."""
    import torch
    from diffusers import StableDiffusionXLPipeline
    if not loras:
        raise ValueError("choose at least one LoRA to merge")
    if rep:
        rep.stage("merging LoRAs into a LumiImageGen checkpoint", len(loras) + 2)
    kw = {"variant": "fp16"} if any(Path(base_dir).glob("unet/*.fp16.safetensors")) else {}
    pipe = StableDiffusionXLPipeline.from_pretrained(str(base_dir), torch_dtype=torch.float32, **kw)
    names, weights = [], []
    for i, (p, w) in enumerate(loras):
        p = Path(p)
        pipe.load_lora_weights(str(p.parent), weight_name=p.name, adapter_name=f"l{i}")
        names.append(f"l{i}")
        weights.append(float(w))
        if rep:
            rep(i + 1)
    pipe.set_adapters(names, adapter_weights=weights)
    pipe.fuse_lora(adapter_names=names, lora_scale=1.0)
    pipe.unload_lora_weights()
    pipe.to(torch.float16)
    out_dir = Path(out_dir)
    pipe.save_pretrained(str(out_dir), safe_serialization=True)
    if rep:
        rep(len(loras) + 2)
    return out_dir
