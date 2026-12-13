"""Cloud AI providers for Lumi Agents. API keys live in the OS Keychain only (never in JSON / logs).

Each provider exposes: list_models (cached), test(key), chat(messages, tools, model) -> assistant text + optional
tool calls in our unified shape {tool, args}. OpenAI-compatible providers share one client; Anthropic and Google
Gemini use their native function-calling formats. On any provider failure the caller falls back to local llama.cpp.
"""
from __future__ import annotations

import json
import re
import threading
import time
import urllib.error
import urllib.request
from typing import Any

# ---- catalog -----------------------------------------------------------------
# train_default: whether "Allow using outputs for training" defaults ON.
# Closed APIs whose terms restrict training competing models default OFF.
PROVIDERS = {
    "openai": {
        "label": "OpenAI", "base": "https://api.openai.com/v1", "kind": "openai",
        "key_env": "OPENAI_API_KEY", "train_default": False,
        "train_note": "OpenAI terms restrict using outputs to train competing models. Keep this OFF unless you have permission.",
        "models": ["gpt-4o-mini", "gpt-4o", "gpt-4.1-mini", "gpt-4.1", "o4-mini"],
    },
    "anthropic": {
        "label": "Anthropic", "base": "https://api.anthropic.com", "kind": "anthropic",
        "key_env": "ANTHROPIC_API_KEY", "train_default": False,
        "train_note": "Anthropic terms restrict using outputs to train competing models. Keep this OFF unless you have permission.",
        "models": ["claude-sonnet-4-20250514", "claude-3-5-haiku-20241022", "claude-opus-4-20250514"],
    },
    "xai": {
        "label": "xAI (Grok)", "base": "https://api.x.ai/v1", "kind": "openai",
        "key_env": "XAI_API_KEY", "train_default": False,
        "train_note": "xAI / Grok terms restrict using outputs to train competing models. Keep this OFF unless you have permission.",
        "models": ["grok-3-mini", "grok-3", "grok-2-1212"],
    },
    "google": {
        "label": "Google Gemini", "base": "https://generativelanguage.googleapis.com/v1beta", "kind": "google",
        "key_env": "GOOGLE_API_KEY", "train_default": False,
        "train_note": "Google Gemini terms restrict using outputs to train competing models. Keep this OFF unless you have permission.",
        "models": ["gemini-2.0-flash", "gemini-2.5-flash", "gemini-2.5-pro"],
    },
    "mistral": {
        "label": "Mistral", "base": "https://api.mistral.ai/v1", "kind": "openai",
        "key_env": "MISTRAL_API_KEY", "train_default": False,
        "train_note": "Off by default. Turn ON only if Mistral's terms allow using outputs for training.",
        "models": ["mistral-small-latest", "mistral-large-latest", "codestral-latest"],
    },
    "groq": {
        "label": "Groq", "base": "https://api.groq.com/openai/v1", "kind": "openai",
        "key_env": "GROQ_API_KEY", "train_default": False,
        "train_note": "Off by default. Turn ON only if Groq's terms allow using outputs for training.",
        "models": ["llama-3.3-70b-versatile", "llama-3.1-8b-instant", "mixtral-8x7b-32768", "qwen/qwen3-32b"],
    },
    "openrouter": {
        "label": "OpenRouter", "base": "https://openrouter.ai/api/v1", "kind": "openai",
        "key_env": "OPENROUTER_API_KEY", "train_default": False,
        "train_note": "Off by default. Turn ON only for routes whose terms allow training (e.g. some open-weight models).",
        "models": ["deepseek/deepseek-chat", "meta-llama/llama-3.3-70b-instruct", "mistralai/mistral-small",
                   "qwen/qwen-2.5-72b-instruct", "google/gemini-2.0-flash-001", "anthropic/claude-3.5-sonnet",
                   "openai/gpt-4o-mini"],
    },
    "deepseek": {
        "label": "DeepSeek", "base": "https://api.deepseek.com/v1", "kind": "openai",
        "key_env": "DEEPSEEK_API_KEY", "train_default": False,
        "train_note": "Off by default. Turn ON only if DeepSeek's terms allow using outputs for training.",
        "models": ["deepseek-chat", "deepseek-reasoner"],
    },
    "custom": {
        "label": "Custom (OpenAI-compatible)", "base": "", "kind": "openai",
        "key_env": "CUSTOM_API_KEY", "train_default": False,
        "train_note": "Off by default. Turn ON only if your endpoint's terms allow using outputs for training.",
        "models": [],
    },
}

CONN_ID = "ai_providers"
_lock = threading.RLock()
_model_cache: dict[str, tuple[float, list[str]]] = {}


def _secrets():
    from ..cloudsync.secrets import SecretStore
    return SecretStore()


def _mask(v: str | None) -> str:
    if not v:
        return ""
    if len(v) <= 8:
        return "••••"
    return v[:3] + "…" + v[-4:]


def has_key(pid: str) -> bool:
    try:
        return bool(_secrets().get(CONN_ID, f"{pid}_key"))
    except Exception:
        return False


def get_key(pid: str) -> str | None:
    try:
        return _secrets().get(CONN_ID, f"{pid}_key")
    except Exception:
        return None


def set_key(pid: str, value: str | None) -> dict:
    if pid not in PROVIDERS:
        raise ValueError(f"unknown provider {pid}")
    ss = _secrets()
    field = f"{pid}_key"
    if value is None or value.strip() == "":
        ss.delete(CONN_ID, field)
        return {"ok": True, "set": False}
    # never log the value
    ss.set(CONN_ID, field, value.strip())
    return {"ok": True, "set": True, "hint": _mask(value.strip())}


def get_custom_base() -> str:
    try:
        return _secrets().get(CONN_ID, "custom_base") or ""
    except Exception:
        return ""


def set_custom_base(url: str) -> dict:
    ss = _secrets()
    url = (url or "").strip().rstrip("/")
    if not url:
        ss.delete(CONN_ID, "custom_base")
        return {"ok": True, "base": ""}
    if not re.match(r"^https?://", url):
        raise ValueError("custom base must be http(s)://…")
    ss.set(CONN_ID, "custom_base", url)
    return {"ok": True, "base": url}


def settings_file(root) -> Any:
    from pathlib import Path
    return Path(root) / "providers.json"


def load_settings(root) -> dict:
    from pathlib import Path
    p = settings_file(root)
    try:
        d = json.loads(Path(p).read_text("utf-8"))
    except (OSError, ValueError):
        d = {}
    train = dict(d.get("train_allow") or {})
    for pid, meta in PROVIDERS.items():
        train.setdefault(pid, meta["train_default"])
    train.setdefault("local", True)
    return {
        "default_model": d.get("default_model") or "local:auto",
        "train_allow": {k: bool(v) for k, v in train.items()},
        "fallback_local": bool(d.get("fallback_local", True)),
    }


def save_settings(root, patch: dict) -> dict:
    from pathlib import Path
    cur = load_settings(root)
    if "default_model" in patch and patch["default_model"]:
        cur["default_model"] = str(patch["default_model"])[:120]
    if "fallback_local" in patch:
        cur["fallback_local"] = bool(patch["fallback_local"])
    if isinstance(patch.get("train_allow"), dict):
        for k, v in patch["train_allow"].items():
            if k in PROVIDERS or k == "local":
                cur["train_allow"][k] = bool(v)
    Path(settings_file(root)).parent.mkdir(parents=True, exist_ok=True)
    Path(settings_file(root)).write_text(json.dumps(cur, indent=2), "utf-8")
    return cur


def train_allowed(root, model_id: str) -> bool:
    s = load_settings(root)
    pid = parse_model(model_id)[0]
    return bool(s["train_allow"].get(pid if pid != "local" else "local", pid == "local"))


def parse_model(model_id: str) -> tuple[str, str]:
    """'openai:gpt-4o-mini' | 'local:qwen3b' | 'auto' -> (provider, model)."""
    m = (model_id or "local:auto").strip()
    if m in ("auto", "qwen3b", "qwen7b", "lumichat") or m.startswith("lumichat:"):
        return "local", m if m != "auto" else "auto"
    if m.startswith("local:"):
        return "local", m.split(":", 1)[1] or "auto"
    if ":" in m:
        pid, rest = m.split(":", 1)
        if pid in PROVIDERS:
            return pid, rest
    return "local", m


def public_status(root) -> dict:
    s = load_settings(root)
    out = []
    for pid, meta in PROVIDERS.items():
        key = get_key(pid)
        out.append({
            "id": pid, "label": meta["label"], "kind": meta["kind"],
            "has_key": bool(key), "key_hint": _mask(key) if key else "",
            "train_allow": bool(s["train_allow"].get(pid, meta["train_default"])),
            "train_default": meta["train_default"], "train_note": meta["train_note"],
            "models": list_models(pid, live=False),
            "base": get_custom_base() if pid == "custom" else meta["base"],
        })
    return {"providers": out, "default_model": s["default_model"], "fallback_local": s["fallback_local"],
            "train_allow": s["train_allow"],
            "local_models": [{"id": "local:auto", "label": "Local · Auto (Qwen / LumiChat)"},
                             {"id": "local:qwen3b", "label": "Local · Qwen2.5-3B"},
                             {"id": "local:qwen7b", "label": "Local · Qwen2.5-7B"},
                             {"id": "local:lumichat", "label": "Local · LumiChat (selected)"}]}


def list_models(pid: str, live: bool = False) -> list[str]:
    meta = PROVIDERS.get(pid) or {}
    cached = _model_cache.get(pid)
    if cached and time.time() - cached[0] < 3600 and not live:
        return cached[1]
    models = list(meta.get("models") or [])
    if live and has_key(pid) and meta.get("kind") == "openai":
        try:
            data = _http("GET", _base(pid) + "/models", pid)
            ids = sorted({m.get("id") for m in (data.get("data") or []) if m.get("id")})
            if ids:
                models = ids[:80]
        except Exception:
            pass
    _model_cache[pid] = (time.time(), models)
    return models


def _base(pid: str) -> str:
    if pid == "custom":
        b = get_custom_base()
        if not b:
            raise RuntimeError("set a custom OpenAI-compatible base URL first")
        return b.rstrip("/")
    return PROVIDERS[pid]["base"].rstrip("/")


def _http(method: str, url: str, pid: str, body: dict | None = None, extra_headers: dict | None = None,
          timeout: float = 60) -> dict:
    key = get_key(pid)
    if not key:
        raise RuntimeError(f"{PROVIDERS[pid]['label']} API key not set")
    headers = {"Content-Type": "application/json", "User-Agent": "LumiAI-Agents/1.0"}
    if PROVIDERS[pid]["kind"] == "anthropic":
        headers["x-api-key"] = key
        headers["anthropic-version"] = "2023-06-01"
    elif PROVIDERS[pid]["kind"] == "google":
        sep = "&" if "?" in url else "?"
        url = f"{url}{sep}key={urllib.parse.quote(key)}"
    else:
        headers["Authorization"] = f"Bearer {key}"
    if extra_headers:
        headers.update(extra_headers)
    data = None if body is None else json.dumps(body).encode("utf-8")
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            raw = r.read().decode("utf-8", errors="replace")
            return json.loads(raw) if raw else {}
    except urllib.error.HTTPError as e:
        err = e.read().decode("utf-8", errors="replace")[:400]
        # never include the key even if the server echoed it
        err = err.replace(key, "[redacted]") if key else err
        raise RuntimeError(f"{PROVIDERS[pid]['label']} HTTP {e.code}: {err}") from None
    except Exception as e:
        raise RuntimeError(f"{PROVIDERS[pid]['label']}: {e}") from None


import urllib.parse  # after _http uses it  # noqa: E402


def test_provider(pid: str) -> dict:
    """Hit a tiny completion; never returns the key."""
    if pid not in PROVIDERS:
        raise ValueError("unknown provider")
    if not has_key(pid):
        return {"ok": False, "error": "no API key saved"}
    if pid == "custom" and not get_custom_base():
        return {"ok": False, "error": "custom base URL not set"}
    try:
        models = list_models(pid, live=True)
        model = (models or PROVIDERS[pid].get("models") or ["gpt-4o-mini"])[0]
        text, _tools, raw_model = chat(
            pid, model,
            [{"role": "user", "content": "Reply with exactly: pong"}],
            tools=None, max_tokens=16)
        ok = bool(text and "pong" in text.lower())
        return {"ok": ok or bool(text), "model": raw_model or model, "reply": (text or "")[:80],
                "models": len(models)}
    except Exception as e:
        return {"ok": False, "error": str(e)[:300]}


# ---- tool schema adapters ----------------------------------------------------
def _openai_tools(schema: dict | None) -> list[dict] | None:
    if not schema:
        return None
    props = (schema.get("properties") or {})
    # Our agent schema is {thought, tool, args} with tool enum — convert SPECS-style if passed as tools list
    # Runner passes the JSON schema from tools.schema_for. For providers we instead pass a list of function defs.
    return None  # replaced by tools_from_specs


def tools_from_specs(tool_names: list[str]) -> list[dict]:
    from .tools import SPECS
    out = []
    for n in tool_names:
        if n not in SPECS:
            continue
        desc, props, req = SPECS[n]
        out.append({"type": "function", "function": {
            "name": n, "description": desc,
            "parameters": {"type": "object", "properties": props, "required": req, "additionalProperties": False}}})
    return out


def _anthropic_tools(openai_tools: list[dict]) -> list[dict]:
    out = []
    for t in openai_tools or []:
        f = t.get("function") or {}
        out.append({"name": f["name"], "description": f.get("description") or "",
                    "input_schema": f.get("parameters") or {"type": "object", "properties": {}}})
    return out


def _google_tools(openai_tools: list[dict]) -> list[dict]:
    decls = []
    for t in openai_tools or []:
        f = t.get("function") or {}
        decls.append({"name": f["name"], "description": f.get("description") or "",
                      "parameters": f.get("parameters") or {"type": "object", "properties": {}}})
    return [{"functionDeclarations": decls}] if decls else []


# ---- chat -------------------------------------------------------------------
def chat(pid: str, model: str, messages: list[dict], tools: list[dict] | None = None,
         max_tokens: int = 512) -> tuple[str, list[dict], str]:
    """-> (text, tool_calls[{name,args}], model_used). tool_calls empty if the model replied in prose."""
    kind = PROVIDERS[pid]["kind"]
    if kind == "openai":
        return _chat_openai(pid, model, messages, tools, max_tokens)
    if kind == "anthropic":
        return _chat_anthropic(pid, model, messages, tools, max_tokens)
    if kind == "google":
        return _chat_google(pid, model, messages, tools, max_tokens)
    raise RuntimeError(f"unsupported kind {kind}")


def _chat_openai(pid, model, messages, tools, max_tokens):
    body = {"model": model, "messages": _strip_system_dup(messages), "max_tokens": max_tokens, "temperature": 0.2}
    if tools:
        body["tools"] = tools
        body["tool_choice"] = "auto"
    data = _http("POST", _base(pid) + "/chat/completions", pid, body, timeout=90)
    ch = (data.get("choices") or [{}])[0]
    msg = ch.get("message") or {}
    text = msg.get("content") or ""
    calls = []
    for tc in msg.get("tool_calls") or []:
        fn = tc.get("function") or {}
        try:
            args = json.loads(fn.get("arguments") or "{}")
        except ValueError:
            args = {"_raw": fn.get("arguments")}
        calls.append({"name": fn.get("name") or "", "args": args if isinstance(args, dict) else {}})
    return text, calls, data.get("model") or model


def _chat_anthropic(pid, model, messages, tools, max_tokens):
    sys = "\n\n".join(m["content"] for m in messages if m.get("role") == "system")
    msgs = [{"role": "user" if m["role"] == "user" else "assistant", "content": m["content"]}
            for m in messages if m.get("role") != "system"]
    body = {"model": model, "max_tokens": max_tokens, "messages": msgs or [{"role": "user", "content": "hi"}]}
    if sys:
        body["system"] = sys
    if tools:
        body["tools"] = _anthropic_tools(tools)
    data = _http("POST", _base(pid) + "/v1/messages", pid, body, timeout=90)
    text_parts, calls = [], []
    for block in data.get("content") or []:
        if block.get("type") == "text":
            text_parts.append(block.get("text") or "")
        elif block.get("type") == "tool_use":
            calls.append({"name": block.get("name") or "", "args": block.get("input") or {}})
    return "\n".join(text_parts), calls, data.get("model") or model


def _chat_google(pid, model, messages, tools, max_tokens):
    sys = "\n\n".join(m["content"] for m in messages if m.get("role") == "system")
    contents = []
    for m in messages:
        if m.get("role") == "system":
            continue
        role = "user" if m["role"] == "user" else "model"
        contents.append({"role": role, "parts": [{"text": m["content"]}]})
    body: dict[str, Any] = {"contents": contents or [{"role": "user", "parts": [{"text": "hi"}]}],
                            "generationConfig": {"maxOutputTokens": max_tokens, "temperature": 0.2}}
    if sys:
        body["systemInstruction"] = {"parts": [{"text": sys}]}
    if tools:
        body["tools"] = _google_tools(tools)
    url = f"{_base(pid)}/models/{urllib.parse.quote(model)}:generateContent"
    data = _http("POST", url, pid, body, timeout=90)
    cand = (data.get("candidates") or [{}])[0]
    parts = ((cand.get("content") or {}).get("parts")) or []
    text_parts, calls = [], []
    for p in parts:
        if "text" in p:
            text_parts.append(p["text"])
        fc = p.get("functionCall")
        if fc:
            calls.append({"name": fc.get("name") or "", "args": fc.get("args") or {}})
    return "\n".join(text_parts), calls, model


def _strip_system_dup(messages):
    return [{"role": m["role"], "content": m["content"]} for m in messages]


def provider_tool_chat(root, model_id: str, messages: list[dict], tool_names: list[str],
                       max_tokens: int = 384) -> dict:
    """High-level: run one step on a cloud provider. Returns
    {ok, text, tool, args, provider, model, error?} — tool/args filled when the model used native tools
    or when it returned our JSON {thought,tool,args} in text."""
    pid, model = parse_model(model_id)
    if pid == "local":
        return {"ok": False, "error": "local model — use llm.call", "provider": "local"}
    try:
        oai_tools = tools_from_specs(tool_names)
        text, calls, used = chat(pid, model, messages, oai_tools, max_tokens=max_tokens)
        if calls:
            c0 = calls[0]
            return {"ok": True, "text": text or "", "thought": text[:300], "tool": c0["name"],
                    "args": c0["args"], "provider": pid, "model": used, "native_tools": True}
        # fall back: parse JSON from text (same as local ReAct)
        from . import llm as _llm
        try:
            act = _llm.parse_json(text)
            return {"ok": True, "text": text, "thought": str(act.get("thought") or "")[:300],
                    "tool": str(act.get("tool") or ""), "args": act.get("args") if isinstance(act.get("args"), dict) else {},
                    "provider": pid, "model": used, "native_tools": False}
        except ValueError:
            return {"ok": True, "text": text, "thought": text[:300], "tool": "finish",
                    "args": {"summary": text[:1500]}, "provider": pid, "model": used, "native_tools": False}
    except Exception as e:
        return {"ok": False, "error": str(e)[:300], "provider": pid, "model": model}
