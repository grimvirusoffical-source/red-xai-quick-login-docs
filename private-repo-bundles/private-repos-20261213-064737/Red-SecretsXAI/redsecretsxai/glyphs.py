# Visual carrier: glyph atlas and border drawing (package-local).
"""Red-SecretsXAI (the Red-XAI team): micro-digit glyph atlas + red-X branding.

Pure-function helpers for the visual carrier.  Integrated by
rsx_image.py / redsecretsxai/_image.py — do not edit those from this module.

Main API (locked):
  build_atlas(size_px, levels, strokes) -> (10, levels, strokes, h, w) float32 [0,1]
  draw_border(img, border_px=10, color=..., bg=...) -> RGB uint8

Aliases kept for drop-in parity with current _image.py shapes:
  glyph_atlas, glyph_atlas_with_offsets, stamp_glyphs, red_x_border, red_x_mark.
"""
from __future__ import annotations

import numpy as np
from PIL import Image, ImageDraw

__all__ = [
    "DIGITS", "LEVELS", "STROKES", "SUBPX", "INTENSITY", "BORDER_PX", "RED", "BG",
    "build_atlas", "draw_border",
    "glyph_atlas", "glyph_atlas_with_offsets", "stamp_glyphs",
    "red_x_border", "red_x_mark",
]

DIGITS = 10
LEVELS = 3
STROKES = 2
SUBPX = 4
INTENSITY = (0.55, 0.78, 1.0)  # matches redsecretsxai._image.INTENSITY
BORDER_PX = 10
RED = (214, 11, 14)            # ~#D60B0E brand red
BG = (18, 14, 15)              # near-black brand bg

# Classic 3x5 bitmaps (row-major, 5 rows x 3 cols) — same shapes as _image.py.
_DIGITS_3X5 = {
    0: "111101101101111",
    1: "010110010010111",
    2: "111001111100111",
    3: "111001111001111",
    4: "101101111001001",
    5: "111100111001111",
    6: "111100111101111",
    7: "111001010010010",
    8: "111101111101111",
    9: "111101111001111",
}

# Soft intensity ramps for LEVELS slots (index 0 = dimmest).
_LEVEL_DEFAULTS = (0.55, 0.78, 1.0)


def _level_scales(levels: int) -> np.ndarray:
    """Monotone [0,1] intensity scales of length `levels` (dimmest -> brightest)."""
    if levels < 1:
        raise ValueError("levels must be >= 1")
    if levels == len(_LEVEL_DEFAULTS):
        return np.array(_LEVEL_DEFAULTS, np.float32)
    if levels == 1:
        return np.array([1.0], np.float32)
    return np.linspace(0.45, 1.0, levels, dtype=np.float32)


def _render_digit_big(bits: np.ndarray, S: int, stroke: int) -> np.ndarray:
    """Render a 5x3 bitmap into an SxS float32 canvas via supersample NEAREST
    then optional morphological thicken.  Returns float32 [0,1] of shape (S,S)."""
    # Leave 1 px margin on each side at supersample res for AA bleed.
    ch = max(3, S - 2)
    cw = max(3, int(round((S - 2) * 0.6)))
    src = (bits * 255).astype(np.uint8)
    big = np.asarray(
        Image.fromarray(src, mode="L").resize((cw, ch), Image.NEAREST),
        dtype=np.float32,
    ) / 255.0
    if stroke >= 1:
        # 1-supersample-px dilation (cross) for thicker stroke.
        p = np.pad(big, 1)
        big = np.maximum.reduce([
            p[1:-1, 1:-1],
            p[:-2, 1:-1], p[2:, 1:-1],
            p[1:-1, :-2], p[1:-1, 2:],
        ])
        if stroke >= 2:
            # Extra diamond dilation for very thick (if STROKES>2 ever).
            p = np.pad(big, 1)
            big = np.maximum.reduce([
                p[1:-1, 1:-1],
                p[:-2, 1:-1], p[2:, 1:-1],
                p[1:-1, :-2], p[1:-1, 2:],
            ])
    canvas = np.zeros((S, S), np.float32)
    oy = (S - ch) // 2
    ox = (S - cw) // 2
    canvas[oy:oy + ch, ox:ox + cw] = big
    return canvas


def _downsample_offset(big: np.ndarray, g: int, dx: int, dy: int, subpx: int) -> np.ndarray:
    """Place `big` (S=subpx*g) onto a padded canvas with quarter-pixel shift
    (dx,dy) in [0, subpx), Lanczos-downsample to gxg, clip to [0,1]."""
    S = big.shape[0]
    pad = subpx  # room for subpixel shift
    canvas = np.zeros((S + 2 * pad, S + 2 * pad), np.float32)
    # Shift by dx,dy supersample pixels (= 1/subpx of a final pixel).
    oy = pad + dy
    ox = pad + dx
    canvas[oy:oy + S, ox:ox + S] = big
    # Crop back to SxS window starting at pad (so (0,0) offset is centered).
    window = canvas[pad:pad + S, pad:pad + S]
    im = Image.fromarray(window, mode="F").resize((g, g), Image.LANCZOS)
    return np.clip(np.asarray(im, dtype=np.float32), 0.0, 1.0)


def build_atlas(
    size_px: int,
    levels: int = LEVELS,
    strokes: int = STROKES,
    *,
    supersample: int = 4,
) -> np.ndarray:
    """Build the micro-digit glyph atlas.

    Parameters
    ----------
    size_px : int
        Glyph module size in pixels (typical 3–5).  Output h = w = size_px.
    levels : int
        Number of intensity variants (dimmest -> brightest).  Default 3.
    strokes : int
        Number of stroke weights.  Index 0 = thin, 1 = thick (dilated).
        Extra indices (>=2) get additional dilation.
    supersample : int
        Supersample factor before Lanczos downsample (default 4).

    Returns
    -------
    np.ndarray, dtype float32, shape (10, levels, strokes, size_px, size_px)
        Values in [0, 1].  Digits 0–9 along axis 0.
        Sub-pixel anti-aliasing is baked in via 4x supersample + Lanczos;
        the canonical (dx,dy)=(0,0) offset is used for this shape.  For the
        full 4x4 offset bank (parity with _image.glyph_atlas), call
        glyph_atlas_with_offsets().
    """
    if not (1 <= size_px <= 64):
        raise ValueError("size_px must be 1..64")
    if levels < 1 or strokes < 1:
        raise ValueError("levels and strokes must be >= 1")
    if supersample < 1:
        raise ValueError("supersample must be >= 1")

    g = int(size_px)
    S = supersample * g
    scales = _level_scales(levels)
    atlas = np.zeros((DIGITS, levels, strokes, g, g), np.float32)

    for d, bm in _DIGITS_3X5.items():
        bits = np.array([int(c) for c in bm], np.float32).reshape(5, 3)
        for s in range(strokes):
            big = _render_digit_big(bits, S, stroke=s)
            # Canonical zero offset; AA comes from Lanczos of the supersampled glyph.
            base = _downsample_offset(big, g, dx=0, dy=0, subpx=supersample)
            for lv in range(levels):
                atlas[d, lv, s] = np.clip(base * float(scales[lv]), 0.0, 1.0)
    return atlas


def glyph_atlas(module_px: int = 5, *, supersample: int = 4) -> np.ndarray:
    """Convenience: build_atlas(module_px, LEVELS, STROKES).

    Preferred shape: (10, LEVELS, STROKES, module_px, module_px) float32 [0,1].
    """
    return build_atlas(module_px, LEVELS, STROKES, supersample=supersample)


def glyph_atlas_with_offsets(
    module_px: int = 5,
    *,
    supersample: int = 4,
) -> np.ndarray:
    """Drop-in parity with redsecretsxai._image.glyph_atlas.

    Returns float32 shape (10, STROKES, 4, 4, g, g) — digits x strokes x
    dx x dy x h x w, values in [0,1].  Intensity levels are NOT in this
    array (apply INTENSITY externally, as _image.py does).
    """
    if not (1 <= module_px <= 64):
        raise ValueError("module_px must be 1..64")
    g = int(module_px)
    S = supersample * g
    a = np.zeros((DIGITS, STROKES, SUBPX, SUBPX, g, g), np.float32)
    for d, bm in _DIGITS_3X5.items():
        bits = np.array([int(c) for c in bm], np.float32).reshape(5, 3)
        for s in range(STROKES):
            big = _render_digit_big(bits, S, stroke=s)
            for dx in range(SUBPX):
                for dy in range(SUBPX):
                    a[d, s, dx, dy] = _downsample_offset(
                        big, g, dx=dx, dy=dy, subpx=supersample
                    )
    return a


def stamp_glyphs(
    field: np.ndarray,
    atlas: np.ndarray,
    digits,
    levels,
    strokes,
    offsets_xy,
    module_px: int,
    *,
    mode: str = "replace",
) -> np.ndarray:
    """Blit selected glyphs into a float HxW field.

    Parameters
    ----------
    field : (H, W) float array — modified copy is returned (input not mutated).
    atlas : either (10, LEVELS, STROKES, g, g) from build_atlas / glyph_atlas,
            or (10, STROKES, 4, 4, g, g) from glyph_atlas_with_offsets.
    digits, levels, strokes : length-N int arrays selecting per-glyph indices.
    offsets_xy : length-N of (dx, dy) with dx,dy in 0..SUBPX-1.  Used only when
                 atlas has the offset bank; ignored (zeros assumed) for the
                 main shape (10, L, S, g, g).
    module_px : side length of each module cell in `field`.
    mode : "replace" (default) overwrites the module window; "add" adds.

    Layout: glyphs are placed on a grid of module_px cells covering field,
    centered inside each cell (same centering as _image._render).
    N must equal n_rows * n_cols where n_rows = H // module_px,
    n_cols = W // module_px (row-major order).
    """
    out = np.array(field, dtype=np.float32, copy=True)
    H, W = out.shape
    m = int(module_px)
    n_rows, n_cols = H // m, W // m
    N = n_rows * n_cols
    digits = np.asarray(digits, np.int32).reshape(-1)
    levels = np.asarray(levels, np.int32).reshape(-1)
    strokes = np.asarray(strokes, np.int32).reshape(-1)
    if len(digits) != N:
        raise ValueError("digits length %d != %d modules" % (len(digits), N))

    # Detect atlas layout.
    if atlas.ndim != 6 and atlas.ndim != 5:
        raise ValueError("atlas must be 5D (main) or 6D (offsets)")
    has_offsets = atlas.ndim == 6
    g = atlas.shape[-1]
    o = (m - g) // 2

    if offsets_xy is None:
        offsets_xy = np.zeros((N, 2), np.int32)
    else:
        offsets_xy = np.asarray(offsets_xy, np.int32).reshape(N, 2)

    for i in range(N):
        r, c = divmod(i, n_cols)
        y0, x0 = r * m + o, c * m + o
        d = int(digits[i]) % DIGITS
        s = int(strokes[i])
        if has_offsets:
            dx, dy = int(offsets_xy[i, 0]), int(offsets_xy[i, 1])
            # shape (10, STROKES, 4, 4, g, g) — no level dim; scale by INTENSITY
            s = s % atlas.shape[1]
            dx = dx % atlas.shape[2]
            dy = dy % atlas.shape[3]
            glyph = atlas[d, s, dx, dy]
            lv = int(levels[i]) % len(INTENSITY)
            glyph = glyph * float(INTENSITY[lv])
        else:
            # shape (10, LEVELS, STROKES, g, g)
            lv = int(levels[i]) % atlas.shape[1]
            s = s % atlas.shape[2]
            glyph = atlas[d, lv, s]
        patch = out[y0:y0 + g, x0:x0 + g]
        if mode == "add":
            patch += glyph
        else:
            patch[:] = glyph
    return out


def red_x_mark(size: int) -> np.ndarray:
    """Generate a square RGB uint8 red-X on near-black, brand palette.

    Two anti-aliased diagonals (thickness ~ size/8) in RED on BG.
    """
    if size < 1:
        raise ValueError("size must be >= 1")
    # Draw at 4x then Lanczos down for AA.
    ss = 4
    big = ss * size
    im = Image.new("RGB", (big, big), BG)
    draw = ImageDraw.Draw(im)
    # Thickness proportional to size; at least 1 supersample px.
    t = max(ss, int(round(big / 8)))
    # Inset so the X doesn't clip the corners harshly.
    inset = t // 2
    draw.line([(inset, inset), (big - 1 - inset, big - 1 - inset)], fill=RED, width=t)
    draw.line([(big - 1 - inset, inset), (inset, big - 1 - inset)], fill=RED, width=t)
    # Slight end-caps via ellipses for cleaner joints.
    r = t // 2
    for (x, y) in (
        (inset, inset), (big - 1 - inset, big - 1 - inset),
        (big - 1 - inset, inset), (inset, big - 1 - inset),
    ):
        draw.ellipse([x - r, y - r, x + r, y + r], fill=RED)
    out = im.resize((size, size), Image.LANCZOS)
    return np.asarray(out, dtype=np.uint8)


def draw_border(
    img: np.ndarray,
    border_px: int = BORDER_PX,
    *,
    color=RED,
    bg=BG,
    marks: bool = True,
) -> np.ndarray:
    """Pad an RGB uint8 image with the red-X branding border.

    Parameters
    ----------
    img : (H, W, 3) uint8 RGB core image.
    border_px : border thickness in pixels (default BORDER_PX=10).
    color : RGB tuple for the X marks (default ~#D60B0E).
    bg : RGB tuple for the border fill (default near-black).
    marks : if True, stamp small X motifs every 2*border_px along the frame
            (same pattern as _image._add_border).

    Returns
    -------
    (H+2b, W+2b, 3) uint8.
    """
    core = np.asarray(img)
    if core.ndim != 3 or core.shape[2] != 3:
        raise ValueError("img must be HxWx3")
    if core.dtype != np.uint8:
        core = np.clip(core, 0, 255).astype(np.uint8)
    b = int(border_px)
    if b <= 0:
        return core.copy()
    h, w, _ = core.shape
    out = np.empty((h + 2 * b, w + 2 * b, 3), np.uint8)
    out[...] = np.asarray(bg, np.uint8).reshape(1, 1, 3)
    out[b:b + h, b:b + w] = core
    if marks and b >= 2:
        yy, xx = np.mgrid[0:b, 0:b]
        # Two-pixel-wide diagonals (tolerance <=1), matching _image._add_border.
        xm = (np.abs(yy - xx) <= 1) | (np.abs(yy + xx - (b - 1)) <= 1)
        H, W = out.shape[:2]
        c = tuple(int(x) for x in color)
        for p in list(range(0, W - b + 1, 2 * b)) + [W - b]:
            for q in (0, H - b):
                out[q:q + b, p:p + b][xm] = c
        for q in list(range(0, H - b + 1, 2 * b)) + [H - b]:
            for p in (0, W - b):
                out[q:q + b, p:p + b][xm] = c
    return out


def red_x_border(
    core_rgb: np.ndarray,
    border_px: int = BORDER_PX,
    *,
    color=RED,
    bg=BG,
) -> np.ndarray:
    """Alias for draw_border (legacy name)."""
    return draw_border(core_rgb, border_px, color=color, bg=bg)
