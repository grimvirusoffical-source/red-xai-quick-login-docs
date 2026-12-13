"""Anime animation: AnimateDiff (SD1.5 anime base + motion adapter), IP-Adapter for character refs,
video-to-video when a reference video is supplied. Saves MP4 + GIF + per-frame PNGs + JSON sidecar."""
from __future__ import annotations

import time

from ..media import Reference, merged_tags
from ..metadata import write_sidecar
from .common import build_prompt, pick_seed, place, require_model, sample_evenly, torch_dtype

MAX_IP_IMAGES = 4


class VideoGenerator:
    def __init__(self, ctx):
        self.ctx = ctx
        self._pipes: dict = {}
        self._ip = False

    def _pipe(self, v2v: bool, need_ip: bool):
        from diffusers import (AnimateDiffPipeline, AnimateDiffVideoToVideoPipeline, DDIMScheduler,
                               MotionAdapter)

        s, hw, models = self.ctx.settings, self.ctx.hw, self.ctx.paths.models
        dtype = torch_dtype(hw)
        if "t2v" not in self._pipes:
            adapter = MotionAdapter.from_pretrained(require_model(models, s.motion_adapter, "Motion adapter"),
                                                    torch_dtype=dtype)
            base = require_model(models, s.video_base_model, "Animation base")
            p = AnimateDiffPipeline.from_pretrained(base, motion_adapter=adapter, torch_dtype=dtype)
            p.scheduler = DDIMScheduler.from_config(p.scheduler.config, beta_schedule="linear", clip_sample=False,
                                                    timestep_spacing="linspace", steps_offset=1)
            place(p, hw)
            self._pipes["t2v"] = p
        if v2v and "v2v" not in self._pipes:
            p = AnimateDiffVideoToVideoPipeline.from_pipe(self._pipes["t2v"])
            place(p, hw)
            self._pipes["v2v"] = p
        if need_ip != self._ip:
            for p in self._pipes.values():
                if need_ip:
                    p.load_ip_adapter(str(require_model(models, s.ip_adapter_repo, "IP-Adapter")), subfolder="models",
                                      weight_name="ip-adapter-plus_sd15.safetensors",
                                      image_encoder_folder="models/image_encoder")
                else:
                    p.unload_ip_adapter()
            self._ip = need_ip
        return self._pipes["v2v" if v2v else "t2v"]

    def generate(self, progress, prompt: str, negative: str, refs: list[Reference], seed: int | None = None,
                 frames: int | None = None, fps: int | None = None, width: int = 512, height: int = 768,
                 steps: int = 25, guidance: float = 7.0, ref_strength: float = 0.6, motion_strength: float = 0.6) -> dict:
        import torch
        from diffusers.utils import export_to_gif, export_to_video

        s = self.ctx.settings
        frames, fps = frames or s.video_frames, fps or s.video_fps
        videos = [r for r in refs if r.kind == "video"]
        stills = [f for r in refs if r.kind != "video" for f in r.frames]
        ip_images = sample_evenly(stills or [f for v in videos for f in v.frames], MAX_IP_IMAGES)
        progress.stage("loading animation models")
        pipe = self._pipe(bool(videos), bool(ip_images))
        if frames > 16 and hasattr(pipe, "enable_free_noise"):
            pipe.enable_free_noise(context_length=16, context_stride=4)
        if ip_images:
            pipe.set_ip_adapter_scale(ref_strength)
        full_prompt = build_prompt(prompt, merged_tags(refs))
        negative = negative or s.negative_prompt
        seed = pick_seed(seed)
        eff_steps = int(steps * motion_strength) if videos else steps
        progress.stage(f"animating {frames} frames", max(1, eff_steps))

        def on_step(_p, step, _t, kw):
            progress(step + 1)
            return kw

        args = dict(prompt=full_prompt, negative_prompt=negative, num_inference_steps=steps,
                    guidance_scale=guidance, generator=torch.Generator("cpu").manual_seed(seed),
                    callback_on_step_end=on_step)
        if ip_images:
            args["ip_adapter_image"] = [ip_images]
        source_video = None
        if videos:
            v = videos[0]
            src = sample_evenly(v.frames, frames)
            args.update(video=[f.resize((width, height)) for f in src], strength=motion_strength)
            source_video = v.path.name
        else:
            args.update(num_frames=frames, width=width, height=height)
        out_frames = pipe(**args).frames[0]
        progress.stage("encoding video", len(out_frames))
        stamp = time.strftime("%H%M%S")
        out_dir = self.ctx.paths.outputs / time.strftime("%Y-%m-%d")
        frame_dir = out_dir / f"toxic_anim_{stamp}_{seed}_frames"
        frame_dir.mkdir(parents=True, exist_ok=True)
        frame_meta = []
        for i, fr in enumerate(out_frames):
            fp = frame_dir / f"frame_{i:04d}.png"
            fr.save(fp)
            frame_meta.append({"index": i, "time": round(i / fps, 4), "file": f"{frame_dir.name}/{fp.name}"})
            progress(i + 1)
        mp4 = out_dir / f"toxic_anim_{stamp}_{seed}.mp4"
        export_to_video(out_frames, str(mp4), fps=fps)
        gif = mp4.with_suffix(".gif")
        export_to_gif(out_frames, str(gif), fps=fps)
        meta = dict(prompt=prompt, full_prompt=full_prompt, negative_prompt=negative, seed=seed,
                    model=s.video_base_model, motion_adapter=s.motion_adapter, steps=steps, guidance=guidance,
                    width=out_frames[0].width, height=out_frames[0].height, fps=fps, frames=frame_meta,
                    frames_dir=frame_dir.name, gif=gif.name, source_video=source_video,
                    motion_strength=motion_strength if videos else None,
                    tags=[t.strip() for t in full_prompt.split(",") if t.strip()], caption=full_prompt,
                    references=[r.describe() for r in refs], device=self.ctx.hw.device)
        write_sidecar(mp4, "video", **meta)
        self.ctx.db.add_output(str(mp4), "video", prompt, meta)
        return {"outputs": [str(mp4), str(gif)], "seed": seed}
