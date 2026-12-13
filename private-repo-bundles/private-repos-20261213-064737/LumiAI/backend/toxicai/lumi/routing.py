"""Red-XAI-Hunt -> Lumi datasets. Each manifest item is routed by media type:
image -> LumiImageGen (quality-filtered, near-dup checked, auto-tagged), audio -> LumiAudio (sliced + captioned),
video -> LumiAudio (its soundtrack) + media library, text -> LumiChat (boilerplate stripped) + RAG memory."""
from __future__ import annotations

import hashlib
import json
import shutil
from pathlib import Path

from ..metadata import write_sidecar
from .audio_data import AUDIO_EXT, VIDEO_AUDIO_EXT

IMAGE_EXT = {".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".avif"}
TEXT_EXT = {".txt", ".md", ".html", ".htm", ".json"}


def media_type(item: dict, path: Path) -> str:
    t = (item.get("type") or "").lower()
    ext = path.suffix.lower()
    if ext in AUDIO_EXT:
        return "audio"
    if ext in VIDEO_AUDIO_EXT and t != "image":
        return "video"
    if ext in IMAGE_EXT:
        return "image"
    if t in ("image", "video", "audio", "text"):
        return t
    if ext in TEXT_EXT:
        return "text"
    mime = (item.get("mime") or item.get("contentType") or "").lower()
    for k in ("image", "audio", "video"):
        if mime.startswith(k):
            return k
    return "text" if mime.startswith("text") else "other"


FAMILY_OF = {"image": "LumiImageGen", "audio": "LumiAudio", "video": "LumiAudio", "text": "LumiChat"}


def route_manifest(ctx, out_dir: Path, train: bool | None = None) -> dict:
    lumi = ctx.lumi()
    cfg = lumi.config()
    train = cfg.get("train_on_crawl", False) if train is None else bool(train)
    out_dir = Path(out_dir)
    manifest = out_dir / "manifest.jsonl"
    counts = {"image": 0, "audio": 0, "video": 0, "text": 0, "audio_clips": 0, "rejected": 0, "duplicates": 0,
              "LumiImageGen": 0, "LumiAudio": 0, "LumiChat": 0, "train": train}
    if not manifest.exists():
        return {"imported": 0, **counts}
    items = []
    for line in manifest.read_text("utf-8").splitlines():
        if line.strip():
            try:
                it = json.loads(line)
            except json.JSONDecodeError:
                continue
            src = out_dir / it.get("localPath", "")
            if it.get("localPath") and src.exists():
                items.append((it, src))
    # site chrome (menus/footers) = lines repeated on most pages of this crawl
    from .quality import NearDupIndex, image_quality, repeated_lines
    texts = [(it, src) for it, src in items if media_type(it, src) == "text"]
    common = repeated_lines([s.read_text("utf-8", errors="replace") for _, s in texts])
    dups = NearDupIndex(lumi.store.dhashes())
    tagger = ctx.tagger()
    aest = None
    for it, src in items:
        typ = media_type(it, src)
        url = it.get("url", "")
        try:
            if typ == "image":
                r = _image(ctx, lumi, it, src, train, dups, tagger, cfg, aest)
            elif typ in ("audio", "video"):
                r = _audio(ctx, lumi, it, src, typ, train)
            elif typ == "text":
                body = src.read_text("utf-8", errors="replace")
                r = lumi.ingest_text(body, source="red-xai-hunt", url=url, title=it.get("pageTitle") or "",
                                     use_for_training=True if train else False, common_lines=common)
                r = {"added": r.get("added", 0), "rejected": 1 if r.get("skipped") and "duplicate" not in r.get(
                    "skipped", "") and r.get("skipped") != "too short" else 0}
            else:
                continue
        except Exception as e:      # never abort a whole import for one bad file
            lumi.store.add_reject(typ, url, f"{type(e).__name__}: {e}"[:300])
            counts["rejected"] += 1
            continue
        counts[typ] += r.get("added", 0)
        counts["rejected"] += r.get("rejected", 0)
        counts["duplicates"] += r.get("duplicate", 0)
        counts["audio_clips"] += r.get("clips", 0)
        if r.get("added"):
            counts[FAMILY_OF[typ]] += r.get("clips", r["added"]) if typ in ("audio", "video") else r["added"]
    counts["imported"] = counts["image"] + counts["audio"] + counts["video"] + counts["text"]
    return counts


def _image(ctx, lumi, it, src, train, dups, tagger, cfg, aest) -> dict:
    from PIL import Image
    data = src.read_bytes()
    sha = it.get("sha256") or hashlib.sha256(data).hexdigest()
    if ctx.db.has_sha(sha):
        return {"duplicate": 1}
    img = Image.open(src)
    img.load()
    img = img.convert("RGB")
    from .quality import image_quality
    q = image_quality(img, min_side=int(cfg.get("min_image_side") or 384))
    if not q["ok"]:
        lumi.store.add_reject("image", it.get("url", ""), "; ".join(q["reasons"]))
        return {"rejected": 1}
    if dups.seen(q["dhash"]):
        lumi.store.add_reject("image", it.get("url", ""), "near-duplicate")
        return {"duplicate": 1}
    tags, cap = (tagger(img) if tagger else ([], ""))
    alt = it.get("caption") or it.get("alt") or ""
    caption = ", ".join(x for x in (alt, cap) if x)
    dest = ctx.paths.dataset_images / "hunt" / sha[:2] / f"{sha}{src.suffix.lower() or '.png'}"
    dest.parent.mkdir(parents=True, exist_ok=True)
    if not dest.exists():
        shutil.copyfile(src, dest)
    write_sidecar(dest, "dataset_image", source="red-xai-hunt", source_url=it.get("url", ""),
                  page_url=it.get("pageUrl", ""), license=it.get("license") or "", author=it.get("author") or "",
                  tags=tags, caption=caption, width=img.width, height=img.height, sharpness=q["blur"],
                  text_context=it.get("textContext") or "", lumi_family="LumiImageGen")
    ctx.db.add_image(sha256=sha, path=str(dest), source="red-xai-hunt", source_url=it.get("url", ""),
                     page_url=it.get("pageUrl", ""), license=it.get("license") or "", author=it.get("author") or "",
                     tags=tags, caption=caption, width=img.width, height=img.height, use_for_training=train)
    dups.add(q["dhash"])
    lumi.store.add_dhash(sha, q["dhash"])
    return {"added": 1}


def _audio(ctx, lumi, it, src, typ, train) -> dict:
    sha = it.get("sha256") or hashlib.sha256(src.read_bytes()).hexdigest()
    media_root = ctx.paths.dataset / "media" / typ
    dest = media_root / sha[:2] / f"{sha}{src.suffix.lower() or '.bin'}"
    dest.parent.mkdir(parents=True, exist_ok=True)
    if not dest.exists():
        shutil.copyfile(src, dest)
        write_sidecar(dest, typ, source="red-xai-hunt", source_url=it.get("url", ""), page_url=it.get("pageUrl", ""),
                      license=it.get("license") or "", caption=it.get("caption") or "",
                      text_context=it.get("textContext") or "", duration=it.get("duration"))
    ctx.db.add_media(sha256=sha, path=str(dest), kind=typ, source="red-xai-hunt", source_url=it.get("url", ""), meta=it)
    hint = " ".join(x for x in (it.get("caption") or "", it.get("pageTitle") or "") if x)
    try:
        r = lumi.ingest_audio(dest, source="red-xai-hunt", source_url=it.get("url", ""), hint=hint,
                              use_for_training=train)
    except RuntimeError as e:          # e.g. a video without an audio track
        lumi.store.add_reject("audio", it.get("url", ""), str(e)[:300])
        return {"added": 1, "clips": 0, "rejected": 1}
    return {"added": 1, "clips": r.get("clips", 0), "rejected": r.get("rejected", 0),
            "duplicate": 1 if r.get("skipped") == "duplicate" else 0}
