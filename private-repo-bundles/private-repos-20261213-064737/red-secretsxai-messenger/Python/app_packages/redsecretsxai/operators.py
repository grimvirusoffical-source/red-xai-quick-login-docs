# Visual carrier: operator overlays (package-local).
"""Red-SecretsXAI: visual operator glyphs (brand texture / optional sync).

Atlas parallel to glyphs.build_atlas, but for operator symbols used as keyed
texture (and optionally as sync marks alongside digits).
"""
from __future__ import annotations

import numpy as np
from PIL import Image, ImageDraw, ImageFont

__all__ = [
    "OPERATORS", "N_OPS", "LEVELS", "STROKES",
    "build_operator_atlas", "stamp_operators",
]

# Stable order — index is the operator id.
OPERATORS = ("+", "-", "*", "/", "=", ".", "o", "x")
N_OPS = len(OPERATORS)
LEVELS = 3
STROKES = 2
_LEVEL_SCALES = (0.55, 0.78, 1.0)


def _draw_op(op: str, S: int, stroke: int) -> np.ndarray:
    """Render one operator into an SxS float32 [0,1] supersample canvas."""
    im = Image.new("L", (S, S), 0)
    draw = ImageDraw.Draw(im)
    # Stroke width in supersample px
    t = max(1, S // (10 if stroke == 0 else 6))
    margin = max(1, S // 8)
    x0, y0, x1, y1 = margin, margin, S - 1 - margin, S - 1 - margin
    cx, cy = (x0 + x1) // 2, (y0 + y1) // 2

    if op == "+":
        draw.line([(cx, y0), (cx, y1)], fill=255, width=t)
        draw.line([(x0, cy), (x1, cy)], fill=255, width=t)
    elif op == "-":
        draw.line([(x0, cy), (x1, cy)], fill=255, width=t)
    elif op == "*":
        draw.line([(x0, y0), (x1, y1)], fill=255, width=t)
        draw.line([(x1, y0), (x0, y1)], fill=255, width=t)
        draw.line([(cx, y0), (cx, y1)], fill=255, width=max(1, t - 1))
        draw.line([(x0, cy), (x1, cy)], fill=255, width=max(1, t - 1))
    elif op == "/":
        draw.line([(x1 - margin // 2, y0), (x0 + margin // 2, y1)], fill=255, width=t)
    elif op == "=":
        dy = max(2, S // 6)
        draw.line([(x0, cy - dy), (x1, cy - dy)], fill=255, width=t)
        draw.line([(x0, cy + dy), (x1, cy + dy)], fill=255, width=t)
    elif op == ".":
        r = max(1, S // 10 + stroke)
        draw.ellipse([cx - r, cy - r + S // 6, cx + r, cy + r + S // 6], fill=255)
    elif op == "o":
        draw.ellipse([x0, y0, x1, y1], outline=255, width=t)
    elif op == "x":
        draw.line([(x0, y0), (x1, y1)], fill=255, width=t)
        draw.line([(x1, y0), (x0, y1)], fill=255, width=t)
    else:
        # Fallback: try font glyph
        try:
            font = ImageFont.load_default()
            draw.text((x0, y0), op, fill=255, font=font)
        except Exception:
            draw.rectangle([x0, y0, x1, y1], outline=255, width=t)
    return np.asarray(im, np.float32) / 255.0


def build_operator_atlas(
    size_px: int,
    levels: int = LEVELS,
    strokes: int = STROKES,
    *,
    supersample: int = 4,
) -> np.ndarray:
    """Build operator glyph atlas.

    Returns float32 shape ``(N_OPS, levels, strokes, size_px, size_px)`` in [0,1].
    Operators ordered as OPERATORS.  Intensity pre-baked on the level axis
    (same convention as glyphs.build_atlas).
    """
    if not (1 <= size_px <= 64):
        raise ValueError("size_px must be 1..64")
    if levels < 1 or strokes < 1:
        raise ValueError("levels/strokes must be >= 1")
    g = int(size_px)
    S = int(supersample) * g
    if levels == len(_LEVEL_SCALES):
        scales = np.array(_LEVEL_SCALES, np.float32)
    elif levels == 1:
        scales = np.array([1.0], np.float32)
    else:
        scales = np.linspace(0.45, 1.0, levels, dtype=np.float32)

    atlas = np.zeros((N_OPS, levels, strokes, g, g), np.float32)
    for oi, op in enumerate(OPERATORS):
        for s in range(strokes):
            big = _draw_op(op, S, stroke=s)
            im = Image.fromarray(big, mode="F").resize((g, g), Image.LANCZOS)
            base = np.clip(np.asarray(im, np.float32), 0.0, 1.0)
            for lv in range(levels):
                atlas[oi, lv, s] = np.clip(base * float(scales[lv]), 0.0, 1.0)
    return atlas


def stamp_operators(
    field: np.ndarray,
    atlas: np.ndarray,
    op_ids: np.ndarray,
    *,
    side: int,
    module_px: int,
    level: int = -1,
    stroke: int = 0,
    amp: float = 1.0,
) -> np.ndarray:
    """Blit operators into a float HxW field (copy). ``op_ids`` length side*side."""
    out = np.array(field, np.float32, copy=True)
    ids = np.asarray(op_ids, np.int32).reshape(-1)
    m = int(module_px)
    g = atlas.shape[-1]
    lv = level if level >= 0 else atlas.shape[1] - 1
    o = (m - g) // 2
    N = side * side
    for i in range(min(N, ids.size)):
        r, c = divmod(i, side)
        y0, x0 = r * m + o, c * m + o
        glyph = atlas[int(ids[i]) % atlas.shape[0], lv, int(stroke) % atlas.shape[2]]
        out[y0:y0 + g, x0:x0 + g] += glyph * float(amp)
    return out
