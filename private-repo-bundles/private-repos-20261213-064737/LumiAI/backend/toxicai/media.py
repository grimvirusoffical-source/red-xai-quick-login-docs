"""Reference handling: classify uploads (image / drawing / video), extract video frames, build conditioning."""
from __future__ import annotations

from dataclasses import dataclass, field
from pathlib import Path

MAX_REFERENCES = 20
IMAGE_EXT = {".png", ".jpg", ".jpeg", ".webp", ".bmp", ".gif"}
VIDEO_EXT = {".mp4", ".mov", ".webm", ".mkv", ".avi", ".m4v"}


@dataclass
class Reference:
    path: Path
    kind: str                       # image | drawing | video
    frames: list = field(default_factory=list)   # PIL images (videos: sampled frames; images: [img])
    frame_times: list[float] = field(default_factory=list)
    fps: float = 0.0
    tags: list[str] = field(default_factory=list)
    caption: str = ""

    def describe(self) -> dict:
        return {"file": self.path.name, "kind": self.kind, "frames_used": len(self.frames),
                "frame_times": [round(t, 3) for t in self.frame_times], "fps": self.fps,
                "tags": self.tags[:40], "caption": self.caption}


class ReferenceError_(ValueError):
    pass


def kind_from_ext(path: Path) -> str:
    ext = path.suffix.lower()
    if ext in VIDEO_EXT:
        return "video"
    if ext in IMAGE_EXT:
        return "image"
    raise ReferenceError_(f"unsupported reference type: {path.name}")


def looks_like_drawing(img) -> bool:
    """Line art / sketches: mostly white-ish background, very low colour saturation."""
    import numpy as np

    small = img.convert("RGB").resize((128, 128))
    hsv = np.asarray(small.convert("HSV"), dtype=np.float32) / 255.0
    sat, val = hsv[..., 1], hsv[..., 2]
    return float(sat.mean()) < 0.10 and float((val > 0.85).mean()) > 0.55


def sample_video_frames(path: Path, max_frames: int = 16):
    """Evenly sample up to max_frames frames. Returns (frames, times, fps)."""
    import imageio.v3 as iio
    from PIL import Image

    meta = iio.immeta(path, plugin="pyav")
    fps = float(meta.get("fps") or 24.0)
    frames_all = [Image.fromarray(f) for f in iio.imiter(path, plugin="pyav")]
    n = len(frames_all)
    if n == 0:
        raise ReferenceError_(f"no frames decoded from {path.name}")
    k = min(max_frames, n)
    idx = [round(i * (n - 1) / max(1, k - 1)) for i in range(k)]
    return [frames_all[i] for i in idx], [i / fps for i in idx], fps


def load_references(paths: list[Path], kinds: dict[str, str] | None = None, max_video_frames: int = 16,
                    tagger=None) -> list[Reference]:
    from PIL import Image

    if len(paths) > MAX_REFERENCES:
        raise ReferenceError_(f"at most {MAX_REFERENCES} references (got {len(paths)})")
    kinds = kinds or {}
    refs = []
    for p in paths:
        p = Path(p)
        k = kind_from_ext(p)
        if k == "video":
            frames, times, fps = sample_video_frames(p, max_video_frames)
            ref = Reference(p, "video", frames, times, fps)
        else:
            img = Image.open(p).convert("RGB")
            forced = kinds.get(p.name)
            if forced in ("image", "drawing"):
                k = forced
            elif looks_like_drawing(img):
                k = "drawing"
            ref = Reference(p, k, [img], [0.0])
        if tagger is not None:
            try:
                ref.tags, ref.caption = tagger(ref.frames[len(ref.frames) // 2])
            except Exception:
                pass
        refs.append(ref)
    return refs


def merged_tags(refs: list[Reference], limit: int = 25) -> list[str]:
    """Tags shared across references first (they describe the common character), then the rest."""
    counts: dict[str, int] = {}
    for r in refs:
        for t in dict.fromkeys(r.tags):
            if not t.startswith("rating:"):
                counts[t] = counts.get(t, 0) + 1
    return [t for t, _ in sorted(counts.items(), key=lambda kv: -kv[1])][:limit]
