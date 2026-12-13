"""Anime image generation: SDXL anime checkpoint + IP-Adapter (reference images) + ControlNet (drawings)."""
from __future__ import annotations

import time

from ..media import Reference, merged_tags
from ..metadata import write_sidecar
from .common import (apply_lora, build_prompt, offload_mode, pick_seed, place, require_model, resolve_lora, sample_evenly,
                     sketch_to_control, torch_dtype)

MAX_IP_IMAGES = 6   # reference images fed to IP-Adapter per generation (sampled evenly across all refs)


class ImageGenerator:
    def __init__(self, ctx):
        self.ctx = ctx
        self._base = None
        self._cn = None
        self._state: dict = {}

    def _pipes(self, need_cn: bool, need_ip: bool):
        from diffusers import (ControlNetModel, EulerAncestralDiscreteScheduler, StableDiffusionXLControlNetPipeline,
                               StableDiffusionXLPipeline)

        s, hw, models = self.ctx.settings, self.ctx.hw, self.ctx.paths.models
        dtype = torch_dtype(hw)
        if self._base is None:
            repo = getattr(self, "_model_override", None) or s.image_model
            # model switcher passes a local folder (base model dir or a merged LumiImageGen checkpoint)
            from pathlib import Path as _P
            base_dir = _P(repo) if _P(repo).is_dir() else require_model(models, repo, "Image")
            kw = {"variant": "fp16"} if any(base_dir.glob("unet/*.fp16.safetensors")) else {}
            self._base = StableDiffusionXLPipeline.from_pretrained(base_dir, torch_dtype=dtype, use_safetensors=True, **kw)
            self._base.scheduler = EulerAncestralDiscreteScheduler.from_config(self._base.scheduler.config)
            place(self._base, hw)
        pipe = self._base
        if need_cn:
            if self._cn is None:
                cn_dir = require_model(models, s.controlnet_sketch_model, "ControlNet")
                cn = ControlNetModel.from_pretrained(cn_dir, torch_dtype=dtype)
                self._cn = StableDiffusionXLControlNetPipeline.from_pipe(self._base, controlnet=cn)
                place(self._cn, hw)
            pipe = self._cn
        if need_ip and not self._state.get("ip"):
            ip_dir = require_model(models, s.ip_adapter_repo, "IP-Adapter")
            for p in {id(self._base): self._base, id(self._cn): self._cn}.values():
                if p is not None:
                    p.load_ip_adapter(str(ip_dir), subfolder="sdxl_models",
                                      weight_name="ip-adapter-plus_sdxl_vit-h.safetensors",
                                      image_encoder_folder="models/image_encoder")
            self._state["ip"] = True
        elif not need_ip and self._state.get("ip"):
            for p in (self._base, self._cn):
                if p is not None:
                    p.unload_ip_adapter()
            self._state["ip"] = False
        return pipe

    def generate(self, progress, prompt: str, negative: str, refs: list[Reference], seed: int | None = None,
                 count: int = 1, width: int | None = None, height: int | None = None, steps: int | None = None,
                 guidance: float | None = None, ref_strength: float = 0.6, sketch_strength: float = 0.8,
                 model_override: str | None = None, lora_override=None, model_label: str | None = None) -> dict:
        """model_override: HF repo id or local folder (model switcher). lora_override: path to a LumiImageGen LoRA,
        "none" to disable LoRAs, or None for the Settings -> Active LoRA behaviour."""
        import torch
        from pathlib import Path as _P

        s = self.ctx.settings
        want = model_override or s.image_model
        if want != (getattr(self, "_model_override", None) or s.image_model):
            # switch checkpoint: drop the loaded pipelines
            self._base = self._cn = None
            self._state = {}
        self._model_override = model_override
        width, height = width or s.width, height or s.height
        steps, guidance = steps or s.steps, guidance or s.guidance
        drawings = [r for r in refs if r.kind == "drawing"]
        ref_images = [f for r in refs if r.kind != "drawing" for f in r.frames]
        ip_images = sample_evenly(ref_images, MAX_IP_IMAGES)
        progress.stage("loading models")
        pipe = self._pipes(bool(drawings), bool(ip_images))
        if lora_override == "none":
            lora_path = None
        elif lora_override:
            lora_path = _P(lora_override)
        else:
            lora_path = resolve_lora(self.ctx.paths.loras, s.active_lora)
        lora_name = apply_lora(pipe, lora_path, s.lora_scale, self._state)
        if ip_images:
            pipe.set_ip_adapter_scale(ref_strength)
        full_prompt = build_prompt(prompt, merged_tags(refs))
        negative = negative or s.negative_prompt
        base_seed = pick_seed(seed)
        total = steps * count
        progress.stage(f"generating {count} image(s)", total)
        out_dir = self.ctx.paths.outputs / time.strftime("%Y-%m-%d")
        out_dir.mkdir(parents=True, exist_ok=True)
        results = []
        for i in range(count):
            cur_seed = base_seed + i
            t_start = time.time()

            def on_step(_pipe, step, _t, kw, _i=i):
                progress(_i * steps + step + 1)
                return kw

            gen_device = "cpu" if self.ctx.hw.device != "cuda" else "cuda"
            args = dict(prompt=full_prompt, negative_prompt=negative, width=width, height=height,
                        num_inference_steps=steps, guidance_scale=guidance,
                        generator=torch.Generator(gen_device).manual_seed(cur_seed), callback_on_step_end=on_step)
            control_file = None
            if ip_images:
                args["ip_adapter_image"] = [ip_images]
            if drawings:
                d = drawings[i % len(drawings)]
                args["image"] = sketch_to_control(d.frames[0], width, height)
                args["controlnet_conditioning_scale"] = sketch_strength
                control_file = d.path.name
            image = pipe(**args).images[0]
            path = out_dir / f"toxic_{time.strftime('%H%M%S')}_{cur_seed}.png"
            image.save(path)
            meta = dict(prompt=prompt, full_prompt=full_prompt, negative_prompt=negative, seed=cur_seed,
                        model=model_label or (_P(want).name if _P(want).is_dir() else want), lora=lora_name, lora_scale=s.lora_scale if lora_name else None,
                        steps=steps, guidance=guidance, width=width, height=height, scheduler="EulerAncestral",
                        tags=[t.strip() for t in full_prompt.split(",") if t.strip()],
                        caption=full_prompt, references=[r.describe() for r in refs],
                        ip_adapter_scale=ref_strength if ip_images else None, control_image=control_file,
                        device=self.ctx.hw.device, gpu=self.ctx.hw.gpu_name,
                        offload=offload_mode(self.ctx.hw) if self.ctx.hw.device == "cuda" else None,
                        seconds=round(time.time() - t_start, 2))
            write_sidecar(path, "image", **meta)
            self.ctx.db.add_output(str(path), "image", prompt, meta)
            results.append(str(path))
        return {"outputs": results, "seed": base_seed}
