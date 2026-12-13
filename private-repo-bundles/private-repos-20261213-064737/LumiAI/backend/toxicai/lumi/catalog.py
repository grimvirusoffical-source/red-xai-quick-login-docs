"""Per-tab model switcher: every installed model for a task (open bases + Lumi versions), with the choice saved
per tab in data/lumi/selection.json (shared by desktop and phone clients)."""
from __future__ import annotations

import json
import threading
from pathlib import Path

from ..chat_errors import LocalChatUnavailable
from ..models import is_downloaded, local_dir, in_cloud, ensure_model
from .families import FAMILIES

TABS = ("chat", "image", "anime", "video", "music", "sfx")
TAB_FAMILY = {"chat": "LumiChat", "image": "LumiImageGen", "anime": "LumiImageGen", "music": "LumiAudio",
              "sfx": "LumiAudio", "video": None}
_lock = threading.Lock()


def _base_options(ctx, tab: str) -> list[dict]:
    s = ctx.settings
    m = ctx.paths.models
    A, I, C = FAMILIES["LumiAudio"].bases, FAMILIES["LumiImageGen"].bases, FAMILIES["LumiChat"].bases

    def opt(oid, label, repo, lic, nc=False, **kw):
        return {"id": oid, "label": label, "kind": "base", "repo": repo, "license": lic, "non_commercial": nc,
                "installed": bool(repo) and (is_downloaded(m, repo) or in_cloud(m, repo)),
                "cloud_only": bool(repo) and not is_downloaded(m, repo) and in_cloud(m, repo), **kw}

    if tab in ("image", "anime"):
        anime = opt("base:animagine-xl-3.1", f"Animagine XL (base) - {s.image_model}", s.image_model,
                    I["animagine-xl-3.1"].license, base="animagine-xl-3.1")
        general = opt("base:sdxl-base-1.0", f"SDXL (base) - {s.general_image_model}", s.general_image_model,
                      I["sdxl-base-1.0"].license, base="sdxl-base-1.0")
        return [anime, general] if tab == "anime" else [general, anime]
    if tab == "video":
        o = opt("base:animatediff", f"AnimateDiff (base) - {s.video_base_model} + {s.motion_adapter}",
                s.video_base_model, "CreativeML OpenRAIL-M + Apache-2.0")
        o["installed"] = o["installed"] and (is_downloaded(m, s.motion_adapter) or in_cloud(m, s.motion_adapter))
        return [o]
    if tab == "music":
        return [opt(f"base:{k}", f"{b.label} (base)", b.repo, b.license, b.non_commercial, base=k, melody=b.melody)
                for k, b in A.items() if b.kind == "music"]
    if tab == "sfx":
        return [opt(f"base:{k}", f"{b.label} (base)", b.repo, b.license, b.non_commercial, base=k, gated=b.gated)
                for k, b in A.items() if b.kind == "sfx"]
    if tab == "chat":
        out = [opt("base:chat-main", f"Qwen2.5 GGUF (base) - {s.chat_model}", s.chat_model, "Apache-2.0")]
        for k, b in C.items():
            if b.gguf_repo and b.gguf_repo != s.chat_model:
                out.append(opt(f"base:{k}", f"{b.label} GGUF (base)", b.gguf_repo, b.license, b.non_commercial, base=k))
        return out
    raise ValueError(f"unknown tab {tab!r}")


def options(ctx, lumi, tab: str) -> list[dict]:
    out = _base_options(ctx, tab)
    fam = TAB_FAMILY.get(tab)
    if fam:
        for v in reversed(lumi.registry.versions(fam)):
            meta = v.meta
            if tab == "sfx" and meta.get("method") != "lora":
                continue
            if tab == "anime" and meta.get("base") == "sdxl-base-1.0":
                label_extra = " (general base)"
            else:
                label_extra = ""
            out.append({"id": f"lumi:{v.name}", "label": f"{v.name}{label_extra} - {meta.get('base')}, "
                        f"{meta.get('created', '')[:10]}", "kind": "lumi", "family": fam, "version": v.version,
                        "base": meta.get("base"), "license": meta.get("base_license", ""),
                        "non_commercial": meta.get("non_commercial", False),
                        "installed": lumi.version_installed(v)})
    return out


def _sel_file(lumi) -> Path:
    return lumi.root / "selection.json"


def get_selection(ctx, lumi, tab: str) -> str:
    f = _sel_file(lumi)
    data = json.loads(f.read_text("utf-8")) if f.exists() else {}
    sel = data.get(tab)
    opts = options(ctx, lumi, tab)
    ids = {o["id"] for o in opts}
    if sel in ids:
        return sel
    fam = TAB_FAMILY.get(tab)
    act = lumi.registry.active(fam) if fam else None
    if act and f"lumi:{act.name}" in ids and tab != "sfx":
        return f"lumi:{act.name}"
    return opts[0]["id"]


def set_selection(ctx, lumi, tab: str, model_id: str) -> str:
    if tab not in TABS:
        raise ValueError(f"unknown tab {tab!r}")
    if model_id not in {o["id"] for o in options(ctx, lumi, tab)}:
        raise ValueError(f"{model_id!r} is not a model for the {tab} tab")
    with _lock:
        f = _sel_file(lumi)
        data = json.loads(f.read_text("utf-8")) if f.exists() else {}
        data[tab] = model_id
        tmp = f.with_suffix(".tmp")
        tmp.write_text(json.dumps(data, indent=2), "utf-8")
        tmp.replace(f)
    return model_id


_pulling: dict[str, threading.Thread] = {}


def local_gguf(root: Path) -> Path | None:
    """A complete, usable .gguf in `root` (no partial downloads/restores, every shard present) or None."""
    root = Path(root)
    if not root.exists() or any(root.rglob("*.part")) or any(root.rglob("*.lumi-dl")):
        return None
    try:
        g = _pick_gguf(root)
    except RuntimeError:
        return None
    import re as _re
    m = _re.search(r"-(\d{5})-of-(\d{5})\.gguf$", g.name)
    if m and len(list(root.rglob(g.name.replace(f"-{m.group(1)}-of-", "-*-of-")))) < int(m.group(2)):
        return None
    return g


def pull_in_background(models_root: Path, repo: str) -> bool:
    """Start (once) the sha256-verified pull of an offloaded model from the bucket. True if one is running."""
    t = _pulling.get(repo)
    if t and t.is_alive():
        return True

    def run():
        try:
            d = local_dir(models_root, repo)
            if (d / ".complete").exists() and local_gguf(d) is None:
                (d / ".complete").unlink()             # stale marker from an interrupted restore: pull again
            ensure_model(models_root, repo)
        except Exception:
            pass
    t = threading.Thread(target=run, name=f"pull-{repo}", daemon=True)
    _pulling[repo] = t
    t.start()
    return True


def _resolve_chat(m, spec: dict, opt: dict, opts: list[dict]) -> dict:
    """Chat: use the chosen model if it's on disk; if it's in the bucket, pull it in the background and answer with
    any other complete local chat model meanwhile - she never goes brainless because a model was offloaded."""
    spec.update(repo=opt["repo"], path=str(local_dir(m, opt["repo"])), base=opt.get("base"))
    g = local_gguf(local_dir(m, opt["repo"]))
    if g:
        spec["gguf"] = str(g)
        return spec
    pulling = in_cloud(m, opt["repo"]) and pull_in_background(m, opt["repo"])
    for o in opts:
        if o["kind"] == "base" and o.get("repo") and o["id"] != opt["id"]:
            g2 = local_gguf(local_dir(m, o["repo"]))
            if g2:
                return {**spec, "gguf": str(g2), "repo": o["repo"], "path": str(local_dir(m, o["repo"])),
                        "label": o["label"].split(" - ")[0], "fallback_for": spec["label"], "pulling": pulling}
    if pulling:
        raise LocalChatUnavailable(f"{spec['label']} is coming back from cloud storage right now - give me a minute.")
    raise LocalChatUnavailable(f"{spec['label']} is not downloaded yet ({opt['repo']}). Open Models and download it.")


def resolve(ctx, lumi, tab: str, model_id: str | None = None) -> dict:
    """Turn a switcher id into what a generator needs. Raises with a clear message if not installed."""
    model_id = model_id or get_selection(ctx, lumi, tab)
    opt = next((o for o in options(ctx, lumi, tab) if o["id"] == model_id), None)
    if opt is None:
        raise ValueError(f"{model_id!r} is not available for the {tab} tab")
    m = ctx.paths.models
    spec = {"id": model_id, "label": opt["label"].split(" - ")[0], "kind": opt["kind"],
            "license": opt.get("license", ""), "non_commercial": opt.get("non_commercial", False)}
    if opt["kind"] == "base" and tab == "chat":
        return _resolve_chat(m, spec, opt, options(ctx, lumi, tab))
    if opt["kind"] == "base":
        if not opt["installed"]:
            raise RuntimeError(f"{spec['label']} is not downloaded yet ({opt['repo']}). Open Models and download it.")
        spec.update(repo=opt["repo"], path=str(local_dir(m, opt["repo"])), base=opt.get("base"))
        if tab in ("music", "sfx"):
            b = FAMILIES["LumiAudio"].bases[opt["base"]]
            spec.update(engine="musicgen" if b.kind == "music" else opt["base"], melody=b.melody)
        if tab == "chat":
            spec["gguf"] = str(_pick_gguf(local_dir(m, opt["repo"])))
        return spec
    v = lumi.registry.get(model_id.split(":", 1)[1])
    meta = v.meta
    fam = FAMILIES[meta["family"]]
    base = fam.base(meta["base"])
    spec.update(version=v.name, base=meta["base"], method=meta["method"])
    if meta["family"] == "LumiChat":
        g = v.artifact("gguf")
        if not g:
            raise LocalChatUnavailable(f"{v.name} has no GGUF artifact")
        spec.update(gguf=str(g), persona=True)
        return spec
    base_repo = meta["base_repo"]
    if meta["family"] == "LumiImageGen":
        base_repo = ctx.settings.image_model if meta["base"] == "animagine-xl-3.1" and \
            not is_downloaded(m, base_repo) else base_repo
    if meta["method"] in ("full", "merged"):
        spec.update(path=str(v.artifact("checkpoint")), repo=v.name, lora=None)
        return spec
    if not ensure_model(m, base_repo):
        raise RuntimeError(f"{v.name} needs its base {base.label} ({base_repo}) downloaded. Open Models and download it.")
    spec.update(repo=base_repo, path=str(local_dir(m, base_repo)))
    if meta["family"] == "LumiAudio":
        spec.update(engine="musicgen", adapter=str(v.artifact("adapter")), melody=base.melody)
    else:
        spec.update(lora=str(v.artifact("lora")))
    return spec


def _pick_gguf(root: Path) -> Path:
    ggufs = sorted(Path(root).rglob("*.gguf"))
    if not ggufs:
        raise RuntimeError(f"No .gguf file under {root}")
    prefer = [p for p in ggufs if any(q in p.name.lower() for q in ("q4_k_m", "q5_k_m"))] or ggufs
    prefer = [p for p in prefer if "-of-" not in p.name or "-00001-of-" in p.name] or prefer
    return prefer[0]
