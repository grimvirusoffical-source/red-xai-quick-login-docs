"""LumiChat training: QLoRA (4-bit NF4 base via bitsandbytes + LoRA via peft) on your text / chat transcripts,
then merge -> GGUF -> Q4_K_M so it runs in llama.cpp like the base chat model. Without CUDA (CPU) it falls back to
plain LoRA in fp32 (slow; meant for tiny models / testing)."""
from __future__ import annotations

import json
import math
import random
from pathlib import Path

from .text_data import pack, tokenize_record

TARGETS = ["q_proj", "k_proj", "v_proj", "o_proj", "gate_proj", "up_proj", "down_proj"]


def _ram_gb() -> float:
    try:
        import os
        return os.sysconf("SC_PAGE_SIZE") * os.sysconf("SC_PHYS_PAGES") / 2 ** 30
    except Exception:
        return 0.0


def perplexity_from_logits(logits, tokens) -> tuple[float, int]:
    """numpy logits (n, vocab) predicting tokens[1:]; returns (sum NLL, count)."""
    import numpy as np
    lg = np.asarray(logits[:-1], dtype=np.float64)
    tg = np.asarray(tokens[1:])
    m = lg.max(axis=1, keepdims=True)
    lse = (m[:, 0] + np.log(np.exp(lg - m).sum(axis=1)))
    nll = lse - lg[np.arange(len(tg)), tg]
    return float(nll.sum()), int(len(tg))


class QLoraTrainer:
    def __init__(self, base: str, train_jsonl: Path, eval_jsonl: Path | None, cfg: dict):
        self.base, self.cfg = base, cfg
        self.train_jsonl, self.eval_jsonl = Path(train_jsonl), Path(eval_jsonl) if eval_jsonl else None
        self.total_steps = int(cfg.get("steps", 600))
        self.rng = random.Random(int(cfg.get("seed", 0)))

    def _load_samples(self, path: Path) -> list[tuple[list[int], list[int]]]:
        L = int(self.cfg.get("max_len", 1024))
        chat, text = [], []
        for line in path.read_text("utf-8").splitlines():
            if not line.strip():
                continue
            rec = json.loads(line)
            ids, lab = tokenize_record(self.tok, rec, L)
            if len(ids) < 4 or all(x == -100 for x in lab):
                continue
            (chat if "messages" in rec else text).append((ids, lab))
        if self.cfg.get("packing", True):       # pack short dialogues + text chunks into full max_len rows
            allx = chat + text
            self.rng.shuffle(allx)
            return pack(allx, L)
        return chat + pack(text, L)

    def prepare(self, rep) -> None:
        import torch
        from peft import LoraConfig, get_peft_model, prepare_model_for_kbit_training
        from transformers import AutoModelForCausalLM, AutoTokenizer

        torch.manual_seed(int(self.cfg.get("seed", 0)))
        self.cuda = torch.cuda.is_available()
        mps = (not self.cuda) and getattr(torch.backends, "mps", None) is not None and torch.backends.mps.is_available()
        self.dev = torch.device("cuda" if self.cuda else "mps" if mps else "cpu")
        self.tok = AutoTokenizer.from_pretrained(self.base)
        if self.tok.pad_token_id is None:
            self.tok.pad_token = self.tok.eos_token
        rep.stage("LumiChat: tokenizing dataset")
        self.samples = self._load_samples(self.train_jsonl)
        if not self.samples:
            raise ValueError("LumiChat dataset is empty: upload .txt/.md/.jsonl or crawl sites with text first")
        self.eval_samples = self._load_samples(self.eval_jsonl)[:64] if self.eval_jsonl and self.eval_jsonl.exists() else []
        r = int(self.cfg.get("rank", 16))
        init = Path(self.cfg["init_adapter"]) if self.cfg.get("init_adapter") else None
        if init:
            from peft import LoraConfig as _LC
            r = int(_LC.from_pretrained(str(init)).r)     # keep the previous version's rank so weights load
        rep.stage("LumiChat: loading base model" + (" in 4-bit (QLoRA)" if self.cuda else " (Apple MPS bf16 LoRA)" if mps else " (CPU fp32 LoRA)"))
        unsloth = None
        if self.cuda and self.cfg.get("unsloth", True):
            try:
                from unsloth import FastLanguageModel as unsloth   # optional; 2x faster, less VRAM
            except Exception:
                unsloth = None
        if unsloth is not None:
            model, _tok = unsloth.from_pretrained(model_name=self.base, max_seq_length=int(self.cfg.get("max_len", 1024)),
                                                  load_in_4bit=True, dtype=None)
            self.model = unsloth.get_peft_model(model, r=r, lora_alpha=2 * r, lora_dropout=0, target_modules=TARGETS,
                                                use_gradient_checkpointing="unsloth",
                                                random_state=int(self.cfg.get("seed", 0)))
            self.lora_cfg = self.model.peft_config["default"]
            self.method = "qlora-unsloth"
            model = None
        elif self.cuda:
            from transformers import BitsAndBytesConfig
            q = BitsAndBytesConfig(load_in_4bit=True, bnb_4bit_quant_type="nf4", bnb_4bit_use_double_quant=True,
                                   bnb_4bit_compute_dtype=torch.float16)
            model = AutoModelForCausalLM.from_pretrained(self.base, quantization_config=q, device_map={"": 0},
                                                         dtype=torch.float16)
            model = prepare_model_for_kbit_training(model, use_gradient_checkpointing=True,
                                                    gradient_checkpointing_kwargs={"use_reentrant": False})
            self.method = "qlora"
        elif self.dev.type == "mps":
            # 16 GB Macs: frozen base in bf16 (half the RAM of fp32) + gradient checkpointing; LoRA weights stay fp32
            model = AutoModelForCausalLM.from_pretrained(self.base, dtype=torch.bfloat16, low_cpu_mem_usage=True,
                                                         attn_implementation="eager")   # SDPA+bf16 on MPS -> NaN
            model.gradient_checkpointing_enable(gradient_checkpointing_kwargs={"use_reentrant": False})
            model.enable_input_require_grads()
            model.config.use_cache = False
            model = model.to(self.dev)
            self.method = "lora"
        else:
            model = AutoModelForCausalLM.from_pretrained(self.base, dtype=torch.float32).to(self.dev)
            self.method = "lora"
        if model is not None:
            self.lora_cfg = LoraConfig(r=r, lora_alpha=2 * r, lora_dropout=0.05, target_modules=TARGETS,
                                       task_type="CAUSAL_LM")
            self.model = get_peft_model(model, self.lora_cfg)
            if self.dev.type == "mps":
                for p_ in self.model.parameters():
                    if p_.requires_grad:
                        p_.data = p_.data.float()
        if init:
            from peft.utils import set_peft_model_state_dict
            from safetensors.torch import load_file
            set_peft_model_state_dict(self.model, load_file(str(init / "adapter_model.safetensors")))
            rep.log(f"continuing from {self.cfg.get('parent') or init.name}")
        self.params = [p for p in self.model.parameters() if p.requires_grad]
        lr = float(self.cfg.get("lr", 2e-4))
        try:
            if not self.cuda:
                raise ImportError
            import bitsandbytes as bnb
            self.opt = bnb.optim.PagedAdamW8bit(self.params, lr=lr, weight_decay=0.0)
        except Exception:
            self.opt = torch.optim.AdamW(self.params, lr=lr, weight_decay=0.0)
        self.model.train()
        self._snapshot()
        n = sum(p.numel() for p in self.params)
        rep.log(f"LumiChat {self.method}: {len(self.samples)} sequences, {len(self.eval_samples)} held-out, "
                f"{n / 1e6:.1f}M LoRA params, device {self.dev}")

    def _tensor(self, s):
        import torch
        ids, lab = s
        return (torch.tensor([ids], device=self.dev), torch.tensor([lab], device=self.dev))

    def train_step(self, step: int) -> float:
        import torch
        accum = int(self.cfg.get("grad_accum", 8))
        total = 0.0
        warm = max(1, int(0.05 * self.total_steps))
        lr = float(self.cfg.get("lr", 2e-4)) * getattr(self, "lr_scale", 1.0) * min(1.0, (step + 1) / warm) * \
            (0.5 * (1 + math.cos(math.pi * min(1.0, step / max(1, self.total_steps)))) * 0.9 + 0.1)
        for g in self.opt.param_groups:
            g["lr"] = lr
        good = 0
        for _ in range(accum):
            ids, lab = self._tensor(self.rng.choice(self.samples))
            with torch.autocast(self.dev.type, dtype=torch.float16, enabled=self.cuda):
                loss = self.model(input_ids=ids, labels=lab).loss.float() / accum
            if not torch.isfinite(loss):          # one bad micro-batch must not poison the adapter
                self.skipped = getattr(self, "skipped", 0) + 1
                continue
            loss.backward()
            total += float(loss)       # NB: never torch.mps.empty_cache() here - it corrupts grads (NaN)
            good += 1
        # Root cause of the MPS NaNs: the loss can be finite while the bf16 backward overflows. clip_grad_norm_ of an
        # inf norm turns every grad into NaN and AdamW then writes NaN into all LoRA weights (every later loss = NaN).
        # So: check the grad norm, skip the optimizer step when it is non-finite, verify weights after each step and
        # roll back to the last good copy; after repeated overflows switch the frozen base to fp32.
        norm = torch.nn.utils.clip_grad_norm_(self.params, 1.0) if good else torch.tensor(float("nan"))
        if good and torch.isfinite(norm):
            self.opt.step()
            self.opt.zero_grad(set_to_none=True)
            if all(bool(torch.isfinite(p_).all()) for p_ in self.params):
                self._snapshot()
                self.bad_steps = 0
                self.last_loss = total * accum / good
                return self.last_loss
            self._restore()
        self.opt.zero_grad(set_to_none=True)
        self.bad_steps = getattr(self, "bad_steps", 0) + 1
        self.bad_total = getattr(self, "bad_total", 0) + 1
        self.lr_scale = max(0.25, getattr(self, "lr_scale", 1.0) * 0.8)   # back off the LR after an overflow
        if self.bad_steps >= 3 and self.dev.type == "mps" and not getattr(self, "fp32_base", False) and _ram_gb() >= 32:
            self.model.float()                    # escalate only on big-RAM Macs: fp32 base needs ~3x RAM (16 GB swaps)
            self.fp32_base = True
        if self.bad_steps > 8 or self.bad_total > max(20, self.total_steps // 4):
            raise FloatingPointError(f"LumiChat: {self.bad_total} non-finite steps ({getattr(self, 'skipped', 0)} "
                                     "bad micro-batches); stopping")
        return getattr(self, "last_loss", 0.0) or 0.0

    def _snapshot(self) -> None:
        self._good = [p_.detach().clone() for p_ in self.params]
        self._good_opt = None

    def _restore(self) -> None:
        import torch
        if getattr(self, "_good", None):
            with torch.no_grad():
                for p_, g_ in zip(self.params, self._good):
                    p_.copy_(g_)
        for st in self.opt.state.values():       # NaN moments would re-poison the weights on the next step
            for k, v in list(st.items()):
                if hasattr(v, "dtype") and v.dtype.is_floating_point and v.dim() > 0:
                    st[k] = torch.nan_to_num(v, nan=0.0, posinf=0.0, neginf=0.0)

    def eval_loss(self) -> float | None:
        import torch
        if not self.eval_samples:
            return None
        self.model.eval()
        tot = n = 0.0
        with torch.no_grad():
            for s in self.eval_samples:
                ids, lab = self._tensor(s)
                k = int((lab[:, 1:] != -100).sum())
                if k == 0:
                    continue
                tot += float(self.model(input_ids=ids, labels=lab).loss) * k
                n += k
        self.model.train()
        return tot / n if n else None

    def save_checkpoint(self, path: Path) -> None:
        import torch
        from peft.utils import get_peft_model_state_dict
        torch.save({"lora": {k: v.detach().cpu() for k, v in get_peft_model_state_dict(self.model).items()},
                    "opt": self.opt.state_dict(), "rng": self.rng.getstate()}, Path(path) / "state.pt")

    def load_checkpoint(self, path: Path) -> None:
        import torch
        from peft.utils import set_peft_model_state_dict
        st = torch.load(Path(path) / "state.pt", map_location="cpu", weights_only=False)
        set_peft_model_state_dict(self.model, st["lora"])
        self.opt.load_state_dict(st["opt"])
        self.rng.setstate(st["rng"])

    def export(self, out_dir: Path, rep, tools_dir: Path | None = None, quant: str | None = None) -> dict:
        """adapter -> merged fp16 HF model (CPU) -> GGUF f16 -> quantized GGUF."""
        import gc

        import torch
        from transformers import AutoModelForCausalLM

        from .gguf_export import convert_to_gguf, quantize
        out_dir = Path(out_dir)
        el = self.eval_loss()
        metrics = {"sequences": len(self.samples), "method": self.method, "packing": bool(self.cfg.get("packing", True)),
                   "continued_from": self.cfg.get("parent") or ""}
        if el is not None:
            metrics.update(eval_loss=round(el, 4), eval_perplexity=round(math.exp(min(el, 50)), 3))
        adapter = out_dir / "adapter"
        self.model.save_pretrained(str(adapter))
        self.model = None
        self.opt = None
        gc.collect()
        if self.cuda:
            torch.cuda.empty_cache()
        rep.stage("LumiChat: merging adapter into base (CPU)")
        from peft import PeftModel
        base = AutoModelForCausalLM.from_pretrained(self.base, dtype=torch.float16, low_cpu_mem_usage=True)
        merged = PeftModel.from_pretrained(base, str(adapter)).merge_and_unload()
        hf = out_dir / "merged-hf"
        merged.save_pretrained(str(hf), safe_serialization=True)
        self.tok.save_pretrained(str(hf))
        del merged, base
        gc.collect()
        rep.stage("LumiChat: converting to GGUF")
        tools = Path(tools_dir or (out_dir / "tools"))
        f16 = convert_to_gguf(hf, out_dir / "lumichat-f16.gguf", tools, log=rep.log)
        q = (quant or self.cfg.get("quant") or "Q4_K_M").upper()
        rep.stage(f"LumiChat: quantizing {q}")
        gguf = quantize(f16, out_dir / f"lumichat-{q.lower()}.gguf", q)
        if f16.exists() and f16 != gguf:
            f16.unlink()
        import shutil
        shutil.rmtree(hf, ignore_errors=True)
        return {"files": {"gguf": gguf, "adapter": adapter}, "method": self.method, "metrics": metrics}

    def close(self) -> None:
        self.model = None
        self.opt = None
        try:
            import torch
            if torch.cuda.is_available():
                torch.cuda.empty_cache()
        except ImportError:
            pass


def gguf_perplexity(gguf: Path, texts: list[str], n_ctx: int = 512, max_chunks: int = 24, n_gpu_layers: int = 0) -> dict:
    """Perplexity of a GGUF on held-out texts with llama.cpp (same numbers for base and every LumiChat version)."""
    import math as m

    from llama_cpp import Llama
    llm = Llama(model_path=str(gguf), n_ctx=n_ctx, logits_all=True, n_gpu_layers=n_gpu_layers, verbose=False)
    nll = cnt = 0
    chunks = 0
    for t in texts:
        toks = llm.tokenize(t.encode("utf-8"), add_bos=False)
        for i in range(0, len(toks), n_ctx):
            piece = toks[i:i + n_ctx]
            if len(piece) < 16:
                continue
            llm.reset()
            llm.eval(piece)
            s, c = perplexity_from_logits(llm.scores[:len(piece)], piece)
            nll += s
            cnt += c
            chunks += 1
            if chunks >= max_chunks:
                break
        if chunks >= max_chunks:
            break
    del llm
    return {"perplexity": round(m.exp(nll / cnt), 3) if cnt else None, "tokens": cnt, "chunks": chunks}
