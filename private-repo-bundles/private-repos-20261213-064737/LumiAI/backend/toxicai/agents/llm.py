"""Agent LLM calls: local llama.cpp only, one agent call at a time, always through the process-wide LLM lock.

Yielding: the process LLM lock is wrapped in a PriorityLock that counts non-agent waiters (stream brain, Lumi
Private, the Chat tab). An agent generation checks that counter while streaming and aborts the moment anyone
else wants the model; the step is retried after they're done. Agents also pause while Lumi is live on stream."""
from __future__ import annotations

import json
import threading
import time
from pathlib import Path

_tl = threading.local()
AGENT_GATE = threading.Lock()            # agents: one LLM call at a time


class PriorityLock:
    def __init__(self, inner):
        self._l = inner
        self._c = threading.Lock()
        self.waiting = 0
        self.last_other = 0.0
        self._agent_lumi_lock = True

    def acquire(self, blocking=True, timeout=-1):
        if getattr(_tl, "agent", False):
            return self._l.acquire(blocking, timeout)
        with self._c:
            self.waiting += 1
        try:
            return self._l.acquire(blocking, timeout)
        finally:
            with self._c:
                self.waiting -= 1
            self.last_other = time.time()

    def release(self):
        if not getattr(_tl, "agent", False):
            self.last_other = time.time()
        self._l.release()

    def __enter__(self):
        self.acquire()
        return self

    def __exit__(self, *a):
        self.release()

    def __getattr__(self, k):
        return getattr(self._l, k)


def install_priority_lock() -> PriorityLock:
    from ..pipelines import chat as pc
    if not getattr(pc.LLM_LOCK, "_agent_lumi_lock", False):
        pc.LLM_LOCK = PriorityLock(pc.LLM_LOCK)
    return pc.LLM_LOCK


def qwen_gguf(ctx, size: str) -> Path | None:
    d = Path(ctx.paths.models) / f"Qwen--Qwen2.5-{size}-Instruct-GGUF"
    g = sorted(d.glob("*00001-of-*.gguf")) or sorted(x for x in d.glob("*.gguf") if "-of-" not in x.name)
    return g[0] if g else None


def model_options(ctx) -> list[dict]:
    out = [{"id": "auto", "label": "Auto (keeps whatever Qwen is loaded, else Qwen2.5-3B)", "ok": True}]
    for k, s in (("qwen3b", "3B"), ("qwen7b", "7B")):
        g = qwen_gguf(ctx, s)
        out.append({"id": k, "label": f"Qwen2.5-{s} Instruct" + (" (smarter, ~2-3x slower)" if s == "7B" else " (fast)"),
                    "ok": bool(g)})
    try:
        from ..lumi import catalog
        lumi = ctx.lumi()
        sel = catalog.resolve(ctx, lumi, "chat", None)
        out.append({"id": "lumichat", "label": f"LumiChat - selected chat model ({sel.get('label')})", "ok": True})
        for o in catalog.options(ctx, lumi, "chat"):
            if o.get("kind") != "base" and o.get("installed", True):
                out.append({"id": "lumichat:" + o["id"], "label": o.get("label") or o["id"], "ok": True})
    except Exception as e:
        out.append({"id": "lumichat", "label": f"LumiChat (unavailable: {str(e)[:60]})", "ok": False})
    return out


def resolve_model(ctx, want: str) -> tuple[str, str]:
    """-> (label, gguf path)."""
    want = want or "auto"
    if want == "auto":
        try:
            cur = ctx.chat_engine()._path or ""
        except Exception:
            cur = ""
        if "Qwen2.5-3B" in cur or "Qwen2.5-7B" in cur or "qwen2.5-3b" in cur.lower() or "qwen2.5-7b" in cur.lower():
            return ("Qwen2.5-7B Instruct" if "7b" in cur.lower() else "Qwen2.5-3B Instruct"), cur
        want = "qwen3b"
    if want in ("qwen3b", "qwen7b"):
        g = qwen_gguf(ctx, "3B" if want == "qwen3b" else "7B")
        if g:
            return f"Qwen2.5-{'3B' if want == 'qwen3b' else '7B'} Instruct", str(g)
        g = qwen_gguf(ctx, "7B" if want == "qwen3b" else "3B")
        if g:
            return f"{g.parent.name} (fallback)", str(g)
    from ..lumi import catalog
    mid = want.split(":", 1)[1] if want.startswith("lumichat:") else None
    spec = catalog.resolve(ctx, ctx.lumi(), "chat", mid)
    return spec.get("label") or "LumiChat", spec["gguf"]


class Yielded(Exception):
    pass


class Stopped(Exception):
    pass


def wait_turn(ctx, store, stop_evt, on_status=None, lock=None):
    """Block while Lumi is live (if set) or someone else is using/just used the model."""
    lock = lock or install_priority_lock()
    said = ""
    while True:
        if stop_evt.is_set():
            raise Stopped()
        why = ""
        if store.settings()["pause_while_live"]:
            try:
                if ctx.vtuber().golive().state.get("live"):
                    why = "paused: Lumi is live on stream"
            except Exception:
                pass
        if not why and (lock.waiting > 0 or time.time() - lock.last_other < 4):
            why = "waiting: chat/stream is using the model"
        if not why:
            return
        if on_status and why != said:
            on_status(why)
            said = why
        time.sleep(1.0)


def call(ctx, store, messages: list[dict], schema: dict | None, model: str, stop_evt, max_tokens: int = 384,
         on_status=None, fake=None) -> tuple[str, str]:
    """-> (text, model label). Retries when it yields to chat/stream. `fake(messages, schema)` is for tests."""
    if fake is not None:
        return fake(messages, schema), "fake"
    if isinstance(model, str) and model.startswith("local:"):
        model = model.split(":", 1)[1] or "auto"
    lock = install_priority_lock()
    for attempt in range(8):
        wait_turn(ctx, store, stop_evt, on_status, lock)
        label, gguf = resolve_model(ctx, model)
        aborted = False
        with AGENT_GATE:
            _tl.agent = True
            try:
                with lock:
                    if on_status:
                        on_status(f"thinking ({label})")
                    eng = ctx.chat_engine()
                    llm = eng._load(str(gguf))
                    kw = {}
                    if schema is not None:
                        kw["response_format"] = {"type": "json_object", "schema": schema}
                    it = llm.create_chat_completion(messages=messages, max_tokens=max_tokens, temperature=0.2,
                                                    top_p=0.9, repeat_penalty=1.08, stream=True, **kw)
                    buf = []
                    for ch in it:
                        d = ch["choices"][0]["delta"].get("content") or ""
                        if d:
                            buf.append(d)
                        if stop_evt.is_set():
                            raise Stopped()
                        if lock.waiting > 0:
                            aborted = True
                            break
            finally:
                _tl.agent = False
        if not aborted:
            return "".join(buf), label
        if on_status:
            on_status("yielded the model to chat/stream, will retry")
        time.sleep(2)
    raise Yielded("the model stayed busy with chat/stream; try again later")


def parse_json(text: str) -> dict:
    t = (text or "").strip()
    try:
        return json.loads(t)
    except ValueError:
        pass
    a, b = t.find("{"), t.rfind("}")
    if a >= 0 and b > a:
        try:
            return json.loads(t[a:b + 1])
        except ValueError:
            pass
    raise ValueError("model didn't return valid JSON")



def step(ctx, store, messages, schema, model, stop_evt, tool_names, max_tokens=384, on_status=None, fake=None):
    """One agent reasoning step. Tries a cloud provider first when model is provider:…, else local.
    On provider failure, falls back to local when providers.fallback_local is set (default on).
    -> dict {thought, tool, args, label, provider, raw}"""
    from . import providers
    model = model or store.settings().get("model") or "local:auto"
    # Resolve "auto" / bare local aliases against global default_model from providers.json
    if model in ("auto", "local:auto"):
        try:
            model = providers.load_settings(store.root).get("default_model") or model
        except Exception:
            pass
    pid, mid = providers.parse_model(model)

    if fake is not None:
        raw, label = fake(messages, schema), "fake"
        act = parse_json(raw)
        return {"thought": str(act.get("thought") or "")[:300], "tool": str(act.get("tool") or ""),
                "args": act.get("args") if isinstance(act.get("args"), dict) else {},
                "label": label, "provider": "fake", "raw": raw}

    if pid != "local":
        if on_status:
            on_status(f"thinking ({pid}:{mid})")
        r = providers.provider_tool_chat(store.root, model, messages, tool_names, max_tokens=max_tokens)
        if r.get("ok"):
            return {"thought": r.get("thought") or "", "tool": r.get("tool") or "finish",
                    "args": r.get("args") or {}, "label": f"{r.get('provider')}:{r.get('model')}",
                    "provider": r.get("provider"), "raw": r.get("text") or "", "native": r.get("native_tools")}
        err = r.get("error") or "provider failed"
        if on_status:
            on_status(f"{pid} failed ({err[:80]}), falling back to local")
        fb = True
        try:
            fb = providers.load_settings(store.root).get("fallback_local", True)
        except Exception:
            pass
        if not fb:
            raise RuntimeError(err)
        # fall through to local
        model = "local:auto"

    # local path — keep using JSON schema ReAct
    local_model = providers.parse_model(model)[1] if model.startswith("local:") else model
    if local_model in ("auto",):
        local_model = "auto"
    raw, label = call(ctx, store, messages, schema, local_model, stop_evt, max_tokens=max_tokens,
                      on_status=on_status, fake=None)
    act = parse_json(raw)
    return {"thought": str(act.get("thought") or "")[:300], "tool": str(act.get("tool") or ""),
            "args": act.get("args") if isinstance(act.get("args"), dict) else {},
            "label": label, "provider": "local", "raw": raw}
