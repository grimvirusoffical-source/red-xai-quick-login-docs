"""Explicit main-Chat backup route. Never hooks training, VTuber, Private, or agents.

This is ChatGPT-plan OAuth, not the AI Providers API-key client. Do not call
agents.providers from here: that path is separately billed and has its own
training switch. Lumi Connect replies stay training: false.
"""
from __future__ import annotations

import ipaddress
import hmac
from urllib.parse import urlsplit

from fastapi import HTTPException

from . import lumi_connect as connect
from . import lumi_connect_settings as preferences
from .chat_errors import LocalChatUnavailable
from .jobs import JobCancelled


def require_local(request):
    """Peer plus Host/Origin checks: a loopback peer alone permits DNS rebinding/CSRF."""
    try:
        peer = request.client.host if request.client else ""
        if not ipaddress.ip_address(peer).is_loopback:
            raise ValueError()
        raw_host = request.headers.get("host", "")
        parsed = urlsplit("http://" + raw_host)
        if parsed.username or parsed.password or parsed.path or parsed.query or parsed.fragment:
            raise ValueError()
        host = parsed.hostname
        if host != "localhost" and not ipaddress.ip_address(host or "").is_loopback:
            raise ValueError()
        # Accessing .port validates malformed and out-of-range ports too.
        _ = parsed.port
        origin = request.headers.get("origin")
        if origin:
            source = urlsplit(origin)
            if (source.scheme != "http" or source.netloc != parsed.netloc or source.path
                    or source.query or source.fragment or source.username or source.password):
                raise ValueError()
        if request.headers.get("sec-fetch-site") == "cross-site":
            raise ValueError()
    except (ValueError, TypeError):
        raise HTTPException(403, "Lumi Connect is available only from this computer's local Lumi app.") from None


def require_native(request):
    require_local(request)
    expected = getattr(request.app.state, "lumi_connect_native", "")
    actual = request.headers.get("x-lumi-connect-native", "")
    if (len(expected) < 32 or not expected.isascii() or not actual.isascii()
            or not hmac.compare_digest(actual, expected)):
        raise HTTPException(403, "Use Lumi Connect from the native LumiAI desktop window.")


def is_native(request):
    try:
        require_native(request)
        return True
    except HTTPException:
        return False


class QuietProgress:
    """Keep progress/cancellation, but never copy partial text or upstream details into job logs."""
    def __init__(self, progress):
        self.progress = progress

    def stage(self, name, total=0, start=0):
        self.progress.stage("Using local Lumi", total, start)

    def __call__(self, *args):
        self.progress(*args)

    def check(self):
        self.progress.check()

    def log(self, message):
        pass


def _local(ctx, rep, params, message):
    from .pipelines.chat import LLM_LOCK
    if not LLM_LOCK.acquire(timeout=20):
        raise LocalChatUnavailable("The local chat model is busy.")
    try:
        rep.check()
        ctx.free_vram(keep="chat")
        try:
            result = ctx.chat_engine().chat(QuietProgress(rep), [{"role": "user", "content": message}],
                use_rag=bool(params.get("use_rag", True)), max_tokens=512, model_id=params.get("model") or None)
        except ModuleNotFoundError as exc:
            if exc.name == "llama_cpp":
                raise LocalChatUnavailable("The local llama.cpp runtime is unavailable.") from None
            raise
        if not isinstance(result, dict) or not isinstance(result.get("text"), str) or not result["text"].strip():
            raise connect.ConnectError("The local model returned no valid text. No backup request was made.")
        return result | {"provider_label": "Local Lumi", "fallback_used": False}
    finally:
        LLM_LOCK.release()


def _shareable_history(ctx) -> list[dict]:
    """Recent main-Chat turns only. Private, VTuber, and agent transcripts live elsewhere and are not read."""
    turns = []
    for item in ctx.db.chat_history(8):
        meta = item.get("meta") if isinstance(item.get("meta"), dict) else {}
        if meta.get("private") or meta.get("lumi_private"):
            continue
        role, content = item.get("role"), item.get("content")
        if role in ("user", "assistant") and isinstance(content, str) and content.strip():
            turns.append({"role": role, "content": content})
    return turns


def _backup(ctx, rep, settings, message, fallback):
    if not settings["connect_cloud_consent"] or not settings["connect_plan_consent"]:
        raise connect.ConnectError("Review cloud-data and ChatGPT plan usage choices in Settings > Lumi Connect first.")
    rep.stage("Using ChatGPT plan")
    instructions = str(ctx.lumi().config().get("persona") or "You are Lumi, a helpful assistant.")
    inputs, sources, warning = [], [], ""
    if settings["connect_share_history"]:
        inputs = _shareable_history(ctx)
    if settings["connect_share_memory"]:
        try:
            hits = ctx.rag().search(message, k=4)
            sources = [item for item in hits if item.get("score", 0) > 0.05]
            if sources:
                notes = "\n\n".join(str(item.get("text", ""))[:600] for item in sources)
                instructions += "\n\nReference notes from Lumi's local crawled library:\n" + notes
        except Exception:
            warning = "Optional local retrieval was unavailable and was not sent."
    inputs.append({"role": "user", "content": message})

    def authorize():
        if preferences.load(ctx.paths.root) != settings:
            raise connect.ConnectError("Lumi Connect settings changed while this request was waiting. Review the route and send again.")

    text = connect.chat(settings["connect_model"], instructions, inputs,
                        account_id=settings["connect_account_id"], check=rep.check, authorize=authorize)
    rep.check()
    return {"text": text, "model": settings["connect_model"], "sources": sources,
            "provider_label": "Using ChatGPT plan", "fallback_used": fallback, "warning": warning}


def start_chat(ctx, params):
    # Only the current user message is accepted here; previous turns are fetched
    # locally under the explicit share-history preference, never trusted from HTTP.
    message = params.get("prompt")
    if message is None:
        rows = params.get("messages")
        if isinstance(rows, list) and rows and isinstance(rows[-1], dict) and rows[-1].get("role") == "user":
            message = rows[-1].get("content")
    if not isinstance(message, str) or not message.strip() or len(message) > 32_000:
        raise HTTPException(400, "Enter a message of at most 32,000 characters.")
    message = message.strip()

    def work(rep):
        with connect.use_home(ctx.paths.root):
            settings = preferences.load(ctx.paths.root)
            try:
                if settings["connect_mode"] == "backup":
                    result = _backup(ctx, rep, settings, message, False)
                else:
                    try:
                        result = _local(ctx, rep, params, message)
                    except LocalChatUnavailable:
                        if settings["connect_mode"] != "local_first":
                            raise connect.ConnectError("The local chat model is unavailable. Download a model or choose a Lumi Connect backup route.") from None
                        result = _backup(ctx, rep, settings, message, True)
                rep.check()
            except (connect.ConnectError, JobCancelled):
                raise
            except Exception:
                raise connect.ConnectError("Lumi Connect could not complete this chat. No automatic paid API fallback was used.") from None
            # Ordinary local history only. Never call learn_chat/learn_session,
            # memory.observe, RAG ingest, model data stores, or agent trajectories.
            meta = {"lumi_connect": True, "training": False, "model": result["model"],
                    "provider_label": result["provider_label"], "sources": result.get("sources", [])}
            ctx.db.add_chat("user", message, meta=meta)
            ctx.db.add_chat("assistant", result["text"], meta=meta)
            return result

    return ctx.jobs.submit("lumi-connect", "Lumi Connect chat", work)
