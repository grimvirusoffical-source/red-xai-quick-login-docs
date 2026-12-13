"""Training-set preparation from the local SQLite dataset (pure Python; unit-tested without a GPU)."""
from __future__ import annotations

import random
from dataclasses import dataclass
from pathlib import Path

MIN_IMAGES = 10


@dataclass
class TrainItem:
    path: Path
    caption: str


def caption_for(row: dict, trigger: str, max_tags: int = 40) -> str:
    tags = [t for t in row.get("tags", []) if not t.startswith("rating:") and len(t) < 60]
    if not tags and row.get("caption"):
        tags = [row["caption"]]
    head, rest = tags[:1], tags[1:]
    random.Random(row.get("sha256", "")).shuffle(rest)   # deterministic per image, avoids tag-order bias
    parts = ([trigger] if trigger else []) + (head + rest)[:max_tags]
    return ", ".join(p.replace("_", " ") for p in parts)


def build_training_set(db, trigger: str = "toxicstyle", limit: int = 100000) -> list[TrainItem]:
    items = []
    for row in db.images(limit=limit, training_only=True):
        p = Path(row["path"])
        if p.exists():
            items.append(TrainItem(p, caption_for(row, trigger)))
    if len(items) < MIN_IMAGES:
        raise ValueError(f"need at least {MIN_IMAGES} training images in the dataset (have {len(items)}). Crawl first.")
    return items


def center_crop_box(w: int, h: int) -> tuple[int, int, int, int]:
    side = min(w, h)
    left, top = (w - side) // 2, (h - side) // 2
    return left, top, left + side, top + side
