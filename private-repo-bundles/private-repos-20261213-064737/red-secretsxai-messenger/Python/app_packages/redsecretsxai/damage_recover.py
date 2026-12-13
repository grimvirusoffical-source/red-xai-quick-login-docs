"""Geometry / blur / screenshot recovery for RSX visual carriers. (c) Red-XAI LLC.

Self-contained: numpy + Pillow only. No internal-tree imports.

    recover(rgb, hints) -> (rgb, hints)   # predecode hook; wall <= BUDGET_S
    decode_robust(path_or_bytes) -> bytes # lab helper

Shared wall with the decoder blur-undo ladder via hints["deadline"] (monotonic)
so (ladder + recover) stay under TOTAL_BUDGET_S (<= 3.0 s).
"""
from __future__ import annotations
import time
from typing import Any, Iterator, Optional
import numpy as np
from PIL import Image, ImageFilter

TOTAL_BUDGET_S = 3.0
BUDGET_S = 2.5
BORDER_PX = 10
# Coarser skew search keeps the angle stage under budget at 2k px.
ANGLES = tuple(a / 2.0 for a in range(-8, 9) if a)  # +-4 deg, 0.5 step
_busy = False
# Step units charged once for the skew estimate (decoder StepBudget; see _image.STEP_*).
STEP_ANGLE_UNITS = 4.0


def _wall_scale() -> float:
    """TEST HARNESS ONLY (RSX_TEST_BUDGET_SCALE, default 1.0): stretches the outer
    wall-clock cap; never changes step units, so the attempt set is identical."""
    import os
    try:
        v = float(os.environ.get("RSX_TEST_BUDGET_SCALE", "1.0"))
    except ValueError:
        return 1.0
    return min(max(v, 1.0), 50.0)

BLUR_WIENER = ((0.70, 0.01), (0.85, 0.01), (0.55, 0.01))
GAMMA_CANDS = (1.0 / 0.9, 1.0 / 1.1, 1.0 / 1.2, 0.9)
SCALE_LADDER = (0.5, 0.8, 1.25, 1.5, 2.0, 1.1, 0.9)
MAX_SCALE_CANDS = 6
MAX_GAMMA_SCALE = 2
MAX_UNSHARP = 2


def _sharpness(red: np.ndarray) -> float:
    m = red > 100
    return float(np.abs(np.diff(m.mean(0))).max() + np.abs(np.diff(m.mean(1))).max())


def estimate_angle(rgb: np.ndarray) -> float:
    im = Image.fromarray(rgb[..., 0])
    s = max(1, max(im.size) // 512)
    small = im.resize((im.size[0] // s, im.size[1] // s), Image.BILINEAR) if s > 1 else im
    best, best_a = _sharpness(np.asarray(small)), 0.0
    for a in ANGLES:
        sc = _sharpness(np.asarray(small.rotate(a, Image.BILINEAR)))
        if sc > best * 1.05:
            best, best_a = sc, a
    return best_a


def deskew(rgb: np.ndarray, angle: float) -> np.ndarray:
    if not angle:
        return rgb
    return np.asarray(Image.fromarray(rgb).rotate(angle, Image.BICUBIC, fillcolor=(0, 0, 0)))


def trim_fill(rgb: np.ndarray, pad_frac: float = 0.0) -> np.ndarray:
    nz = rgb.max(axis=2) > 12
    ys, xs = np.nonzero(nz.mean(1) > 0.5)[0], np.nonzero(nz.mean(0) > 0.5)[0]
    if len(ys) < 16 or len(xs) < 16:
        return rgb
    return np.ascontiguousarray(rgb[ys[0]:ys[-1] + 1, xs[0]:xs[-1] + 1])


def deblur(rgb: np.ndarray, radius: float, percent: int = 150) -> np.ndarray:
    return np.asarray(Image.fromarray(rgb).filter(
        ImageFilter.UnsharpMask(radius=radius, percent=percent, threshold=0)))


def wiener(rgb: np.ndarray, sigma: float, k: float = 0.01) -> np.ndarray:
    a = rgb.astype(np.float32)
    H, W = a.shape[:2]
    y = np.fft.fftfreq(H)[:, None]
    x = np.fft.fftfreq(W)[None, :]
    G = np.exp(-2 * (np.pi * sigma) ** 2 * (x * x + y * y))
    F = (G / (G * G + k)).astype(np.float32)
    out = np.fft.irfft2(np.fft.rfft2(a, axes=(0, 1)) * F[:, :W // 2 + 1, None], s=(H, W), axes=(0, 1))
    return np.clip(out, 0, 255).round().astype(np.uint8)


def apply_gamma(a: np.ndarray, g: float) -> np.ndarray:
    x = np.maximum(a.astype(np.float32) / 255.0, 0.0)
    return np.clip(np.rint(255.0 * np.power(x, float(g))), 0, 255).astype(np.uint8)


def _core_bbox(red: np.ndarray):
    cm = np.median(red, axis=0) > 100
    rm = np.median(red, axis=1) > 100
    if not cm.any() or not rm.any():
        return None
    xs, ys = np.nonzero(cm)[0], np.nonzero(rm)[0]
    return int(ys[0]), int(ys[-1] + 1), int(xs[0]), int(xs[-1] + 1)


def border_scale(rgb: np.ndarray) -> Optional[float]:
    red = rgb[..., 0].astype(np.float32)
    bb = _core_bbox(red)
    if bb is None:
        return None
    y0, y1, x0, x1 = bb
    left, top = float(x0), float(y0)
    if left < 2 or top < 2:
        return None
    return (left + top) / (2.0 * BORDER_PX)


def scale_candidates(rgb: np.ndarray, *, max_cands: int = MAX_SCALE_CANDS,
                     t_end: float | None = None) -> list[tuple[np.ndarray, float]]:
    H, W = rgb.shape[:2]
    scales: list[float] = []
    est = border_scale(rgb)
    if est is not None and 0.35 <= est <= 2.8:
        for f in (est, est * 0.96, est * 1.04, round(est * 8) / 8.0):
            scales.append(float(f))
    scales.extend(float(s) for s in SCALE_LADDER)
    uniq: list[float] = []
    for s in scales:
        if 0.35 <= s <= 2.8 and abs(s - 1.0) > 0.02 and all(abs(s - o) > 0.015 for o in uniq):
            uniq.append(s)
    if max(H, W) >= 1400:
        max_cands = min(max_cands, 4)
    out: list[tuple[np.ndarray, float]] = []
    for s in uniq[:max_cands]:
        if t_end is not None and time.monotonic() + 0.2 >= t_end:
            break
        nw, nh = max(16, int(round(W / s))), max(16, int(round(H / s)))
        if nw * nh > 20_000_000:
            continue
        img = np.asarray(Image.fromarray(rgb).resize((nw, nh), Image.BICUBIC), np.uint8)
        out.append((img, s))
    return out


def _candidates(rgb: np.ndarray, hints: dict, *, skip_wiener: bool = False,
                t_end: float | None = None) -> Iterator[tuple[str, np.ndarray]]:
    # Skip expensive skew when little budget remains (< 0.4 s).
    remain = None if t_end is None else (t_end - time.monotonic())
    if remain is not None and remain < 0.35:
        a = 0.0
    else:
        a = estimate_angle(rgb)
    hints["angle"] = a
    base = trim_fill(deskew(rgb, a)) if a else rgb
    yield ("deskew" if a else "identity"), base

    # Order by likelihood: if the brand border shows no rescale, gamma comes first.
    est = border_scale(base)
    gamma_first = est is None or abs(est - 1.0) < 0.03

    def _gammas():
        for g in GAMMA_CANDS:
            if t_end is not None and time.monotonic() >= t_end:
                return
            yield "gamma%.3f" % g, apply_gamma(base, g)

    if gamma_first:
        yield from _gammas()
    for img, s in scale_candidates(base, t_end=t_end):
        if t_end is not None and time.monotonic() >= t_end:
            return
        yield "scale%.3f" % s, img
    if not gamma_first:
        yield from _gammas()
    for g in GAMMA_CANDS[:2]:
        if t_end is not None and time.monotonic() >= t_end:
            return
        g_arr = apply_gamma(base, g)
        for img, s in scale_candidates(g_arr, max_cands=MAX_GAMMA_SCALE, t_end=t_end):
            yield "gamma%.3f+scale%.3f" % (g, s), img

    if not skip_wiener:
        for sg, k in BLUR_WIENER:
            if t_end is not None and time.monotonic() >= t_end:
                return
            yield "wiener%.2f/%g" % (sg, k), wiener(base, sg, k)
    for r, pct in ((1.0, 120), (1.5, 160))[:MAX_UNSHARP]:
        if t_end is not None and time.monotonic() >= t_end:
            return
        yield "unsharp%.1f/%d" % (r, pct), deblur(base, r, pct)


def _verify(arr: np.ndarray) -> bool:
    from redsecretsxai import _image as rimg
    fn = getattr(rimg, "_decode_arr", None)
    try:
        if fn is not None:
            fn(np.ascontiguousarray(arr), fast=True)
        else:
            rimg.decode_image(arr_to_png(arr))
        return True
    except Exception:
        return False


def arr_to_png(arr: np.ndarray) -> bytes:
    import io
    b = io.BytesIO()
    Image.fromarray(arr, "RGB").save(b, format="PNG", compress_level=1)
    return b.getvalue()


def recover(rgb: np.ndarray, hints) -> tuple[np.ndarray, Any]:
    """rgb uint8 HxWx3 -> (rgb, hints). Hard-stops at deadline / BUDGET_S."""
    global _busy
    hints = dict(hints or {})
    rgb = np.ascontiguousarray(np.asarray(rgb, np.uint8))
    if _busy:
        return rgb, hints
    _busy = True
    now = time.monotonic()
    deadline = hints.get("deadline")
    if deadline is None:
        t_end = now + BUDGET_S * _wall_scale()
    else:
        t_end = min(float(deadline), now + BUDGET_S * _wall_scale())
    skip_w = bool(hints.get("blur_undo_tried"))
    steps = hints.pop("steps", None)   # decoder StepBudget (duck-typed); primary limiter
    if steps is not None and not steps.charge(STEP_ANGLE_UNITS):
        hints["recover"] = "none"
        _busy = False
        return rgb, hints
    first = None
    # Leave slack so a late _verify cannot push far past the deadline (outer cap only).
    VERIFY_SLACK = 0.35
    try:
        for name, cand in _candidates(rgb, hints, skip_wiener=skip_w, t_end=t_end):
            if time.monotonic() + VERIFY_SLACK >= t_end:
                break
            if steps is not None and not (steps.prep(rgb.shape) and steps.decode(cand.shape)):
                break
            first = first if first is not None else cand
            if _verify(cand):
                hints["recover"] = name
                return cand, hints
            if time.monotonic() >= t_end:
                break
        hints["recover"] = "none"
        return (first if first is not None else rgb), hints
    finally:
        _busy = False


def decode_robust(path_or_bytes) -> bytes:
    from redsecretsxai import _image as rimg
    try:
        return rimg.decode_image(path_or_bytes)
    except ValueError:
        arr = np.asarray(Image.open(path_or_bytes if not isinstance(path_or_bytes, bytes)
                                    else __import__("io").BytesIO(path_or_bytes)).convert("RGB"))
        out, _ = recover(arr, {})
        return rimg.decode_image(arr_to_png(out))
