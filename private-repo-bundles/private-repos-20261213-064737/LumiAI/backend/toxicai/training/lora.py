"""LoRA fine-tuning of the anime SDXL UNet on the local dataset (diffusers + peft), with step progress/ETA.
Adapted from diffusers' train_text_to_image_lora_sdxl.py: latents + text embeddings are cached first so the
text encoders and VAE can leave the GPU, then only the UNet LoRA weights are trained."""
from __future__ import annotations

import json
import random
import time
from pathlib import Path

from ..hardware import PROFILE_DEFAULTS
from ..jobs import JobCancelled
from ..pipelines.common import require_model
from .dataset import build_training_set, center_crop_box


def train_lora(ctx, progress, name: str, steps: int, rank: int, lr: float, resolution: int = 0,
               batch: int = 1, trigger: str = "toxicstyle", save_every: int = 500) -> dict:
    import torch
    import torch.nn.functional as F
    from diffusers import DDPMScheduler, StableDiffusionXLPipeline
    from diffusers.utils import convert_state_dict_to_diffusers
    from peft import LoraConfig
    from peft.utils import get_peft_model_state_dict
    from PIL import Image

    hw, s = ctx.hw, ctx.settings
    if hw.device != "cuda":
        raise RuntimeError("LoRA training needs an NVIDIA GPU. Switch Settings -> Compute backend to Cloud.")
    res = resolution or PROFILE_DEFAULTS[hw.profile]["train_resolution"]
    items = build_training_set(ctx.db, trigger)
    progress.log(f"training on {len(items)} images at {res}px, rank {rank}, {steps} steps")

    progress.stage("loading base model")
    base_dir = require_model(ctx.paths.models, s.image_model, "Image")
    kw = {"variant": "fp16"} if any(base_dir.glob("unet/*.fp16.safetensors")) else {}
    pipe = StableDiffusionXLPipeline.from_pretrained(base_dir, torch_dtype=torch.float16, **kw)
    dev = torch.device("cuda")
    pipe.text_encoder.to(dev)
    pipe.text_encoder_2.to(dev)
    vae = pipe.vae.to(dev, dtype=torch.float32)   # SDXL VAE overflows in fp16 while encoding

    progress.stage("caching latents + captions", len(items))
    cache = []
    with torch.no_grad():
        for i, it in enumerate(items):
            img = Image.open(it.path).convert("RGB")
            w, h = img.size
            box = center_crop_box(w, h)
            img = img.crop(box).resize((res, res), Image.BICUBIC)
            if random.random() < 0.5:
                img = img.transpose(Image.FLIP_LEFT_RIGHT)
            px = torch.from_numpy(__import__("numpy").asarray(img, dtype="float32") / 127.5 - 1.0)
            px = px.permute(2, 0, 1).unsqueeze(0).to(dev)
            lat = vae.encode(px).latent_dist.sample() * vae.config.scaling_factor
            pe, _, pooled, _ = pipe.encode_prompt(it.caption, device=dev, num_images_per_prompt=1,
                                                  do_classifier_free_guidance=False)
            side = min(w, h)
            time_ids = torch.tensor([side, side, 0, 0, res, res], dtype=torch.float16)
            cache.append((lat.half().cpu(), pe.half().cpu(), pooled.half().cpu(), time_ids))
            progress(i + 1)
    pipe.text_encoder.to("cpu")
    pipe.text_encoder_2.to("cpu")
    vae.to("cpu")
    torch.cuda.empty_cache()

    progress.stage("preparing LoRA")
    unet = pipe.unet.to(dev)
    unet.requires_grad_(False)
    unet.add_adapter(LoraConfig(r=rank, lora_alpha=rank, init_lora_weights="gaussian",
                                target_modules=["to_k", "to_q", "to_v", "to_out.0"]))
    params = [p for p in unet.parameters() if p.requires_grad]
    for p in params:
        p.data = p.data.float()
    unet.enable_gradient_checkpointing()
    unet.train()
    try:
        import bitsandbytes as bnb
        opt = bnb.optim.AdamW8bit(params, lr=lr, weight_decay=1e-2)
        opt_name = "AdamW8bit"
    except Exception:
        opt = torch.optim.AdamW(params, lr=lr, weight_decay=1e-2)
        opt_name = "AdamW"
    sched = DDPMScheduler.from_pretrained(base_dir, subfolder="scheduler")
    scaler = torch.cuda.amp.GradScaler()
    loras = ctx.paths.loras
    loras.mkdir(parents=True, exist_ok=True)

    def save(tag: str) -> Path:
        sd = convert_state_dict_to_diffusers(get_peft_model_state_dict(unet))
        fname = f"{name}{tag}.safetensors"
        StableDiffusionXLPipeline.save_lora_weights(save_directory=str(loras), unet_lora_layers=sd,
                                                    weight_name=fname, safe_serialization=True)
        return loras / fname

    losses = []
    progress.stage(f"training ({opt_name})", steps)
    started = time.time()
    try:
        for step in range(steps):
            progress.check()
            batch_items = random.sample(cache, min(batch, len(cache)))
            lat = torch.cat([b[0] for b in batch_items]).to(dev)
            pe = torch.cat([b[1] for b in batch_items]).to(dev)
            pooled = torch.cat([b[2] for b in batch_items]).to(dev)
            tids = torch.stack([b[3] for b in batch_items]).to(dev)
            noise = torch.randn_like(lat)
            t = torch.randint(0, sched.config.num_train_timesteps, (lat.shape[0],), device=dev).long()
            noisy = sched.add_noise(lat, noise, t)
            with torch.autocast("cuda", dtype=torch.float16):
                pred = unet(noisy, t, pe, added_cond_kwargs={"text_embeds": pooled, "time_ids": tids}).sample
            target = sched.get_velocity(lat, noise, t) if sched.config.prediction_type == "v_prediction" else noise
            loss = F.mse_loss(pred.float(), target.float())
            opt.zero_grad(set_to_none=True)
            scaler.scale(loss).backward()
            scaler.unscale_(opt)
            torch.nn.utils.clip_grad_norm_(params, 1.0)
            scaler.step(opt)
            scaler.update()
            losses.append(float(loss))
            progress(step + 1)
            if (step + 1) % 50 == 0:
                progress.log(f"step {step + 1}/{steps} loss {sum(losses[-50:]) / 50:.4f}")
            if save_every and (step + 1) % save_every == 0 and step + 1 < steps:
                save(f"-step{step + 1}")
    except JobCancelled:
        p = save("-partial")
        progress.log(f"cancelled; partial LoRA saved to {p.name}")
        raise
    final = save("")
    info = {"schema": "toxicai.lora/v1", "name": name, "base_model": s.image_model, "trigger": trigger,
            "images": len(items), "steps": steps, "rank": rank, "lr": lr, "resolution": res,
            "optimizer": opt_name, "seconds": round(time.time() - started, 1),
            "loss_curve": [round(sum(losses[i:i + 50]) / len(losses[i:i + 50]), 5) for i in range(0, len(losses), 50)]}
    final.with_suffix(".safetensors.json").write_text(json.dumps(info, indent=2))
    unet.to("cpu")
    torch.cuda.empty_cache()
    return {"lora": final.name, **{k: info[k] for k in ("images", "steps", "resolution", "seconds")}}
