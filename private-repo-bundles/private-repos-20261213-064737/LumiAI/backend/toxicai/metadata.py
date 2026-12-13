"""AI-readable JSON sidecars written next to every output (image, video, frame, dataset item)."""
from __future__ import annotations

import hashlib
import json
import time
from pathlib import Path
from typing import Any

SCHEMA = "toxicai.sidecar/v1"
REQUIRED = ("schema", "kind", "file", "created", "sha256")


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def sidecar_path(media: Path) -> Path:
    return media.with_suffix(media.suffix + ".json")


def write_sidecar(media: Path, kind: str, **fields: Any) -> Path:
    """kind: image | video | dataset_image | reference. Extra fields: prompt, negative_prompt, seed, model,
    lora, tags, caption, references, frames (list of per-frame dicts), fps, width, height, source_url, license..."""
    media = Path(media)
    data: dict[str, Any] = {
        "schema": SCHEMA,
        "kind": kind,
        "file": media.name,
        "created": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
        "sha256": sha256_file(media),
        "bytes": media.stat().st_size,
    }
    data.update({k: v for k, v in fields.items() if v is not None})
    if kind == "video":
        frames = data.get("frames") or []
        data.setdefault("frame_count", len(frames))
        if data.get("fps") and data.get("frame_count"):
            data.setdefault("duration_seconds", round(data["frame_count"] / data["fps"], 3))
    out = sidecar_path(media)
    out.write_text(json.dumps(data, indent=2, ensure_ascii=False), "utf-8")
    return out


def read_sidecar(media: Path) -> dict[str, Any] | None:
    p = sidecar_path(Path(media))
    if not p.exists():
        return None
    return json.loads(p.read_text("utf-8"))


def validate(data: dict[str, Any]) -> list[str]:
    errs = [f"missing {k}" for k in REQUIRED if k not in data]
    if data.get("schema") != SCHEMA:
        errs.append("bad schema")
    if data.get("kind") == "video":
        for i, fr in enumerate(data.get("frames", [])):
            if "index" not in fr or "time" not in fr:
                errs.append(f"frame {i} missing index/time")
    return errs
