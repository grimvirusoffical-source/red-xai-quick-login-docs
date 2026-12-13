"""LumiAudio training: LoRA on the MusicGen decoder (transformers + peft).

Clips are encoded once to EnCodec tokens (4 codebooks @ 50 Hz) and captions once to T5 states, then the audio and
text encoders leave the GPU and only LoRA weights on the decoder's attention/FFN projections are trained with
MusicGen's codebook delay pattern and 10 % caption dropout (keeps classifier-free guidance working)."""
from __future__ import annotations
from ..hardware import torch_device as _torch_device

import json
import random
from pathlib import Path

import numpy as np

from .audio_data import decode_audio

LORA_TARGETS = ["q_proj", "k_proj", "v_proj", "out_proj", "fc1", "fc2"]


def delay_pattern(codes: np.ndarray, bos: int, pad: int) -> tuple[np.ndarray, np.ndarray]:
    """codes (K, T) -> (decoder_input (K, L), labels (K, L)), L = T + K - 1.
    Codebook k is shifted right by k steps (MusicGen 'delay' interleaving); positions outside the shifted
    window are ignored in the loss (-100) and fed as pad to the decoder."""
    K, T = codes.shape
    L = T + K - 1
    labels = np.full((K, L), -100, dtype=np.int64)
    for k in range(K):
        labels[k, k:k + T] = codes[k]
    dec = np.full((K, L), pad, dtype=np.int64)
    dec[:, 0] = bos
    prev = labels[:, :-1]
    dec[:, 1:] = np.where(prev == -100, pad, prev)
    return dec, labels


class MusicGenLoraTrainer:
    def __init__(self, base: str, items: list[tuple[str, str]], cfg: dict, low_vram: bool = False):
        if not items:
            raise ValueError("LumiAudio needs training clips: upload songs/sounds or crawl a site with audio")
        self.base, self.items, self.cfg = base, items, cfg
        self.total_steps = int(cfg.get("steps", 1000))
        self.low_vram = low_vram
        self.rng = random.Random(int(cfg.get("seed", 0)))

    # ------------------------------------------------------------ prepare
    def prepare(self, rep) -> None:
        import torch
        from peft import LoraConfig, inject_adapter_in_model
        from transformers import AutoTokenizer, MusicgenForConditionalGeneration

        torch.manual_seed(int(self.cfg.get("seed", 0)))
        self.dev = torch.device(_torch_device())
        self.amp = self.dev.type == "cuda"
        self.tokenizer = AutoTokenizer.from_pretrained(self.base)
        model = MusicgenForConditionalGeneration.from_pretrained(self.base, torch_dtype=torch.float32)
        model.requires_grad_(False)
        self.model = model
        sr = model.config.audio_encoder.sampling_rate
        fps = model.config.audio_encoder.frame_rate
        self.max_frames = int(float(self.cfg.get("clip_seconds", 30)) * fps)
        gc = model.generation_config
        self.pad = int(gc.pad_token_id if gc.pad_token_id is not None else model.config.decoder.pad_token_id)
        self.bos = int(gc.decoder_start_token_id if gc.decoder_start_token_id is not None else self.pad)
        self.K = model.decoder.config.num_codebooks

        model.audio_encoder.to(self.dev)
        model.text_encoder.to(self.dev)
        self.cache = []
        rep.stage("LumiAudio: encoding clips (EnCodec) + captions (T5)", len(self.items))
        tok = self.tokenizer
        with torch.no_grad():
            for i, (path, caption) in enumerate(self.items):
                y = decode_audio(Path(path), sr)[: int(sr * 30)]
                x = torch.from_numpy(np.ascontiguousarray(y, dtype=np.float32))[None, None].to(self.dev)  # (1,1,n)
                codes = self._encode(x)                                       # (K, T)
                t = tok(caption or "", return_tensors="pt", truncation=True, max_length=96)
                h = model.text_encoder(input_ids=t["input_ids"].to(self.dev),
                                       attention_mask=t["attention_mask"].to(self.dev)).last_hidden_state
                self.cache.append((codes, h[0].to(torch.float16).cpu(), t["attention_mask"][0].cpu()))
                rep(i + 1)
        model.audio_encoder.to("cpu")
        model.text_encoder.to("cpu")
        if self.dev.type == "cuda":
            torch.cuda.empty_cache()

        init = Path(self.cfg["init_adapter"]) if self.cfg.get("init_adapter") else None
        if init:        # incremental: same rank/targets as the previous LumiAudio version, start from its weights
            self.lora_cfg = LoraConfig.from_pretrained(str(init))
        else:
            self.lora_cfg = LoraConfig(r=int(self.cfg.get("rank", 16)), lora_alpha=int(self.cfg.get("rank", 16)),
                                       lora_dropout=0.05, target_modules=LORA_TARGETS)
        inject_adapter_in_model(self.lora_cfg, model.decoder)
        if init:
            from peft.utils import set_peft_model_state_dict
            from safetensors.torch import load_file
            set_peft_model_state_dict(model.decoder, load_file(str(init / "adapter_model.safetensors")))
            rep.log(f"continuing from {self.cfg.get('parent') or init.name}")
        self.params = [p for n, p in model.decoder.named_parameters() if "lora_" in n]
        for p in self.params:
            p.requires_grad_(True)
            p.data = p.data.float()
        model.decoder.to(self.dev)
        if hasattr(model, "enc_to_dec_proj"):
            model.enc_to_dec_proj.to(self.dev)
        if self.low_vram:
            model.decoder.gradient_checkpointing_enable(gradient_checkpointing_kwargs={"use_reentrant": False})
        model.decoder.train()
        lr = float(self.cfg.get("lr", 1e-4))
        try:
            if self.dev.type != "cuda":
                raise ImportError
            import bitsandbytes as bnb
            self.opt = bnb.optim.AdamW8bit(self.params, lr=lr, weight_decay=0.01)
        except Exception:
            self.opt = torch.optim.AdamW(self.params, lr=lr, weight_decay=0.01)
        self.scaler = torch.amp.GradScaler("cuda", enabled=self.amp)
        rep.log(f"LumiAudio: {len(self.cache)} clips, {sum(p.numel() for p in self.params) / 1e6:.2f}M LoRA params, "
                f"device {self.dev}")

    def _encode(self, x):
        """EnCodec tokens with exactly K codebooks (picks the matching target bandwidth once)."""
        import torch
        ae = self.model.audio_encoder
        mask = torch.ones_like(x[:, 0], dtype=torch.long)
        if not hasattr(self, "_bw"):
            self._bw = None
            for bw in [None] + list(getattr(ae.config, "target_bandwidths", []) or []):
                c = ae.encode(x, mask, bandwidth=bw).audio_codes
                if c.shape[2] >= self.K:
                    self._bw = bw
                    break
            else:
                raise RuntimeError(f"audio encoder cannot produce {self.K} codebooks")
        c = ae.encode(x, mask, bandwidth=self._bw).audio_codes
        return c[0, 0, : self.K].to(torch.int32).cpu()

    # ------------------------------------------------------------ step
    def _batch(self):
        import torch
        B = min(int(self.cfg.get("batch", 2)), len(self.cache))
        picks = self.rng.sample(self.cache, B)
        decs, labs, hs, ms = [], [], [], []
        for codes, h, m in picks:
            T = codes.shape[1]
            if T > self.max_frames:
                s = self.rng.randrange(0, T - self.max_frames + 1)
                codes = codes[:, s:s + self.max_frames]
            d, l = delay_pattern(codes.numpy(), self.bos, self.pad)
            decs.append(d)
            labs.append(l)
            if self.rng.random() < 0.1:                                    # caption dropout for CFG
                h, m = torch.zeros_like(h), torch.zeros_like(m)
            hs.append(h)
            ms.append(m)
        L = max(d.shape[1] for d in decs)
        dec = np.full((B, self.K, L), self.pad, dtype=np.int64)
        lab = np.full((B, self.K, L), -100, dtype=np.int64)
        for i, (d, l) in enumerate(zip(decs, labs)):
            dec[i, :, :d.shape[1]] = d
            lab[i, :, :l.shape[1]] = l
        S = max(h.shape[0] for h in hs)
        H = torch.zeros(B, S, hs[0].shape[1], dtype=torch.float32)
        M = torch.zeros(B, S, dtype=torch.long)
        for i, (h, m) in enumerate(zip(hs, ms)):
            H[i, :h.shape[0]] = h.float()
            M[i, :m.shape[0]] = m
        return (torch.from_numpy(dec).to(self.dev), torch.from_numpy(lab).to(self.dev), H.to(self.dev), M.to(self.dev))

    def loss_on(self, dec, lab, H, M):
        import torch
        import torch.nn.functional as F
        B, K, L = dec.shape
        with torch.autocast(self.dev.type, dtype=torch.float16, enabled=self.amp):
            out = self.model(attention_mask=M, encoder_outputs=(H,), decoder_input_ids=dec.reshape(B * K, L))
        logits = out.logits
        V = logits.shape[-1]
        logits = logits.reshape(B, K, -1, V)[:, :, -L:]
        return F.cross_entropy(logits.float().reshape(-1, V), lab.reshape(-1), ignore_index=-100)

    def train_step(self, step: int) -> float:
        import torch
        accum = int(self.cfg.get("grad_accum", 1))
        total = 0.0
        for _ in range(accum):
            loss = self.loss_on(*self._batch()) / accum
            self.scaler.scale(loss).backward()
            total += float(loss)
        self.scaler.unscale_(self.opt)
        torch.nn.utils.clip_grad_norm_(self.params, 1.0)
        self.scaler.step(self.opt)
        self.scaler.update()
        self.opt.zero_grad(set_to_none=True)
        return total

    # ------------------------------------------------------------ checkpoint / export
    def _lora_state(self):
        from peft.utils import get_peft_model_state_dict
        return {k: v.detach().cpu().contiguous() for k, v in get_peft_model_state_dict(self.model.decoder).items()}

    def save_checkpoint(self, path: Path) -> None:
        import torch
        torch.save({"lora": self._lora_state(), "opt": self.opt.state_dict(), "scaler": self.scaler.state_dict(),
                    "rng": self.rng.getstate()}, Path(path) / "state.pt")

    def load_checkpoint(self, path: Path) -> None:
        import torch
        from peft.utils import set_peft_model_state_dict
        st = torch.load(Path(path) / "state.pt", map_location="cpu", weights_only=False)
        set_peft_model_state_dict(self.model.decoder, st["lora"])
        self.opt.load_state_dict(st["opt"])
        self.scaler.load_state_dict(st["scaler"])
        self.rng.setstate(st["rng"])

    def export(self, out_dir: Path, rep) -> dict:
        from safetensors.torch import save_file
        d = Path(out_dir) / "lora"
        d.mkdir(parents=True, exist_ok=True)
        save_file(self._lora_state(), str(d / "adapter_model.safetensors"))
        self.lora_cfg.save_pretrained(str(d))
        (d / "lumi_adapter.json").write_text(json.dumps({"applies_to": "decoder", "base": self.base,
                                                         "targets": LORA_TARGETS}, indent=2))
        return {"files": {"adapter": d}, "method": "lora", "metrics": {"clips": len(self.cache),
                                                                         "continued_from": self.cfg.get("parent") or ""}}

    def close(self) -> None:
        self.model = None
        self.cache = []
        try:
            import torch
            if torch.cuda.is_available():
                torch.cuda.empty_cache()
        except ImportError:
            pass


def apply_lumiaudio_adapter(model, adapter_dir: Path, merge: bool = True) -> None:
    """Load a LumiAudio LoRA into a MusicgenForConditionalGeneration (inference)."""
    from peft import LoraConfig, inject_adapter_in_model
    from peft.utils import set_peft_model_state_dict
    from safetensors.torch import load_file
    cfg = LoraConfig.from_pretrained(str(adapter_dir))
    inject_adapter_in_model(cfg, model.decoder)
    res = set_peft_model_state_dict(model.decoder, load_file(str(Path(adapter_dir) / "adapter_model.safetensors")))
    bad = [k for k in getattr(res, "unexpected_keys", []) if "lora_" in k]
    if bad:
        raise RuntimeError(f"LumiAudio adapter does not match this base model ({len(bad)} unexpected keys)")
    if merge:
        from peft.tuners.tuners_utils import BaseTunerLayer
        for m in model.decoder.modules():
            if isinstance(m, BaseTunerLayer):
                m.merge()
