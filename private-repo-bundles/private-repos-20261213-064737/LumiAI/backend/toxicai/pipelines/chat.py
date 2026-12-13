"""LumiChat: local GGUF chat via llama-cpp-python (base Qwen2.5 or a trained LumiChat-vN), with the LumiChat
persona/system prompt and optional RAG context from crawled text."""
from __future__ import annotations

import threading
from pathlib import Path

# llama.cpp contexts are NOT thread-safe: two threads sampling one Llama (chat + idle banter + live narration +
# call replies) or one thread swapping the model while another streams segfaults in llama_sampler_sample and kills
# the whole backend. Every load/generate goes through this process-wide lock.
LLM_LOCK = threading.RLock()


class ChatEngine:
    def __init__(self, ctx):
        self.ctx = ctx
        self._llm = None
        self._path = None

    def _load(self, gguf: str):
        if self._llm is not None and self._path == gguf:
            return self._llm
        self._llm = None
        from llama_cpp import Llama
        n_gpu = 0 if self.ctx.hw.device == "cpu" else -1
        self._llm = Llama(model_path=str(gguf), n_ctx=self.ctx.settings.chat_context, n_gpu_layers=n_gpu, verbose=False)
        self._path = gguf
        return self._llm

    def chat(self, progress, messages: list[dict], use_rag: bool = True, max_tokens: int = 512, gguf: str | None = None,
             persona: bool = True, seed: int | None = None, temperature: float | None = None,
             model_id: str | None = None) -> dict:
        """messages: [{role, content}, ...] -> {text, sources, model}."""
        label = None
        if gguf is None:
            from ..lumi import catalog
            spec = catalog.resolve(self.ctx, self.ctx.lumi(), "chat", model_id)
            gguf, label = spec["gguf"], spec["label"]
        progress.stage(f"loading {label or Path(gguf).name}")
        with LLM_LOCK:
            return self._chat_locked(progress, messages, use_rag, max_tokens, gguf, persona, seed, temperature, label)

    def _chat_locked(self, progress, messages, use_rag, max_tokens, gguf, persona, seed, temperature, label):
        llm = self._load(gguf)
        sources = []
        msgs = [m for m in messages if m.get("role") != "system"]
        sys_parts = [m["content"] for m in messages if m.get("role") == "system"]
        if persona:
            sys_parts.insert(0, self.ctx.lumi().config()["persona"])
        if use_rag and msgs:
            q = msgs[-1].get("content") or ""
            try:
                hits = self.ctx.rag().search(q, k=4)
                hits = [h for h in hits if h["score"] > 0.05]
                if hits:
                    sources = hits
                    notes = "\n\n".join(f"[{i + 1}] {h['text'][:600]}" for i, h in enumerate(hits))
                    sys_parts.append(f"Reference notes from the local crawled library:\n{notes}")
            except Exception as e:
                progress.log(f"RAG skipped: {e}")
        qwen3 = _is_qwen3(llm)
        if qwen3:                  # Qwen3 / LumiChat-v2: fast non-thinking replies for chat and stream
            sys_parts.append("/no_think")
        if sys_parts:
            msgs = [{"role": "system", "content": "\n\n".join(sys_parts)}] + msgs
        progress.stage("generating reply", max_tokens)
        kw = {}
        if seed is not None:
            kw["seed"] = int(seed)
        if temperature is not None:
            kw["temperature"] = float(temperature)
        stream = llm.create_chat_completion(messages=msgs, max_tokens=max_tokens, stream=True, **kw)
        text, n = [], 0
        for chunk in stream:
            delta = chunk["choices"][0]["delta"].get("content") or ""
            if delta:
                text.append(delta)
                n += 1
                if n % 4 == 0:
                    progress(min(max_tokens - 1, n))
                    progress.log("".join(text)[-200:])
            progress.check()
        progress(max_tokens)
        out = "".join(text)
        if qwen3 or "<think>" in out:
            out = strip_think(out)
        return {"text": out, "model": label or Path(gguf).name,
                "sources": [{"score": s["score"], "text": s["text"][:300], "meta": s["meta"]} for s in sources]}


def _is_qwen3(llm) -> bool:
    try:
        return str((llm.metadata or {}).get("general.architecture", "")).startswith("qwen3")
    except Exception:
        return False


def strip_think(text: str) -> str:
    """Drop Qwen3 <think>...</think> blocks (also an unterminated one at the start)."""
    import re
    text = re.sub(r"<think>.*?</think>\s*", "", text, flags=re.S)
    if "<think>" in text:
        text = text.split("<think>")[0]
    return text.strip()
