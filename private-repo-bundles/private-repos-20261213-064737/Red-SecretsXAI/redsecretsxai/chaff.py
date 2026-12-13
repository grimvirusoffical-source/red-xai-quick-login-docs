# Visual carrier: chaff / decoy helpers (package-local).
"""Red-SecretsXAI: keyed chaff digits + keyed polarity.

Every module cell (data, pilot, fill, header) gets the same class of keyed
micro-digit appearance so a contrast stretch cannot reveal which cells carry
payload.  Per-module polarity (±1) is keyed so the signed level offset is
scrambled without K_vis and restored with it.

All streams derive from K_vis (32-byte visual key) via ChaCha20 keystream
subkeys — same style as redsecretsxai/_image._ks / chacha20_keystream.
No new crypto libraries; stdlib hashlib + numpy only (ChaCha20 is the same
vectorised RFC 8439 PRNG used in _image.py, reimplemented here to stay
standalone).

Public API
----------
chacha20_keystream, ks,
chaff_layout, apply_polarity, undo_polarity,
render_module_field, contrast_stretch, cell_means, separability_score,
demo_contrast_reveal
"""
from __future__ import annotations

import hashlib
from pathlib import Path
from typing import Optional

import numpy as np
from PIL import Image

__all__ = [
    "chacha20_keystream", "ks",
    "chaff_layout", "apply_polarity", "undo_polarity",
    "render_module_field", "contrast_stretch", "cell_means",
    "separability_score", "demo_contrast_reveal",
    "INTENSITY", "SUBPX",
]

INTENSITY = (0.55, 0.78, 1.0)
SUBPX = 4


# ---------------------------------------------------------------- ChaCha20 PRNG
def _rotl(v, c):
    return ((v << np.uint32(c)) | (v >> np.uint32(32 - c))).astype(np.uint32)


def chacha20_keystream(
    key: bytes,
    nbytes: int,
    nonce: bytes = b"\0" * 12,
    counter: int = 0,
) -> bytes:
    """RFC 8439 ChaCha20 keystream (keyed PRNG only).  key=32B, nonce=12B."""
    if len(key) != 32 or len(nonce) != 12:
        raise ValueError("chacha20 key/nonce size")
    nblk = max(1, -(-int(nbytes) // 64))
    const = np.frombuffer(b"expand 32-byte k", "<u4")
    k = np.frombuffer(key, "<u4")
    n = np.frombuffer(nonce, "<u4")
    st = np.empty((16, nblk), np.uint32)
    st[0:4] = const[:, None]
    st[4:12] = k[:, None]
    st[12] = (np.arange(nblk, dtype=np.uint64) + counter).astype(np.uint32)
    st[13:16] = n[:, None]
    x = [st[i].copy() for i in range(16)]

    def qr(a, b, c, d):
        x[a] += x[b]; x[d] = _rotl(x[d] ^ x[a], 16)
        x[c] += x[d]; x[b] = _rotl(x[b] ^ x[c], 12)
        x[a] += x[b]; x[d] = _rotl(x[d] ^ x[a], 8)
        x[c] += x[d]; x[b] = _rotl(x[b] ^ x[c], 7)

    with np.errstate(over="ignore"):
        for _ in range(10):
            qr(0, 4, 8, 12); qr(1, 5, 9, 13); qr(2, 6, 10, 14); qr(3, 7, 11, 15)
            qr(0, 5, 10, 15); qr(1, 6, 11, 12); qr(2, 7, 8, 13); qr(3, 4, 9, 14)
        out = np.stack(x) + st
    return out.T.astype("<u4").tobytes()[:nbytes]


def ks(kvis: bytes, label: bytes, n: int) -> np.ndarray:
    """Subkey = SHA-256(K_vis || '/' || label); return n uint8 keystream bytes."""
    if len(kvis) != 32:
        raise ValueError("kvis must be 32 bytes")
    sub = hashlib.sha256(bytes(kvis) + b"/" + bytes(label)).digest()
    return np.frombuffer(chacha20_keystream(sub, int(n)), np.uint8)


# ---------------------------------------------------------------- layout
def chaff_layout(kvis: bytes, n_modules: int) -> dict:
    """Keyed chaff assignment for every module cell.

    Returns dict of length-N int/float arrays (N = n_modules), all derived
    from K_vis — identical on encode and decode:

    - digit   : 0..9
    - stroke  : 0..1
    - dx, dy  : 0..3 quarter-pixel offsets
    - inten   : 0..2 intensity index into INTENSITY
    - polarity: ±1.0  (sign flip for the level offset; decoder undoes)

    Placement of *which* cells are data vs fill is the encoder's permutation;
    this module only ensures every cell *looks* like a chaff digit and that
    polarity is keyed.
    """
    N = int(n_modules)
    if N < 1:
        raise ValueError("n_modules must be >= 1")
    gb = ks(kvis, b"chaff/glyph", 2 * N)
    digit = (gb[0::2] % 10).astype(np.int32)
    q = gb[1::2]
    stroke = (q & 1).astype(np.int32)
    dx = ((q >> 1) & 3).astype(np.int32)
    dy = ((q >> 3) & 3).astype(np.int32)
    inten = ((q >> 5) % 3).astype(np.int32)
    pol_b = ks(kvis, b"chaff/polarity", N)
    polarity = np.where(pol_b & 1, 1.0, -1.0).astype(np.float32)
    return {
        "digit": digit,
        "stroke": stroke,
        "dx": dx,
        "dy": dy,
        "inten": inten,
        "polarity": polarity,
    }


def apply_polarity(levels: np.ndarray, polarity: np.ndarray) -> np.ndarray:
    """Encode-side: multiply level offsets by keyed ±1."""
    return (np.asarray(levels, np.float32) * np.asarray(polarity, np.float32)).astype(np.float32)


def undo_polarity(observed: np.ndarray, polarity: np.ndarray) -> np.ndarray:
    """Decode-side: same multiply ( involution ) restores signed levels."""
    return apply_polarity(observed, polarity)


# ---------------------------------------------------------------- render (demo / texture)
def _mini_atlas(g: int) -> np.ndarray:
    """Tiny (10,2,g,g) atlas without depending on glyphs.py import cycles."""
    # Lazy import preferred path.
    try:
        from pathlib import Path
        import importlib.util
        p = Path(__file__).resolve().parent / "glyphs.py"
        spec = importlib.util.spec_from_file_location("_rsx_glyphs_chaff", p)
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        full = mod.glyph_atlas_with_offsets(g)  # (10,2,4,4,g,g)
        # collapse offsets to (0,0) for simple demo stamps; keep strokes
        return full[:, :, 0, 0]  # (10,2,g,g)
    except Exception:
        # Fallback: flat disks differentiated by digit index (still keyed look).
        a = np.zeros((10, 2, g, g), np.float32)
        yy, xx = np.mgrid[0:g, 0:g]
        c = (g - 1) / 2.0
        for d in range(10):
            r = 0.3 + 0.05 * d
            mask = ((yy - c) ** 2 + (xx - c) ** 2) <= (r * g) ** 2
            a[d, 0] = mask.astype(np.float32) * 0.7
            a[d, 1] = mask.astype(np.float32) * 1.0
        return a


def render_module_field(
    offsets: np.ndarray,
    layout: dict,
    *,
    side: int,
    module_px: int,
    base: float = 160.0,
    glyph_amp: float = 28.0,
    use_chaff_glyphs: bool = True,
) -> np.ndarray:
    """Synthesize a float HxW red-channel-like carrier for demos/tests.

    ``offsets`` length N=side*side — bipolar level offsets (already polarity-
    applied if desired).  When ``use_chaff_glyphs`` is True every cell gets
    the keyed micro-digit from ``layout``; when False, only cells with
    |offset| above a tiny epsilon get a fixed bright mark (leaky baseline
    that contrast-stretch can exploit).
    """
    off = np.asarray(offsets, np.float32).reshape(-1)
    N = side * side
    if off.shape[0] != N:
        raise ValueError("offsets length must be side*side")
    m = int(module_px)
    g = 3 if m <= 4 else (4 if m <= 6 else 5)
    g = min(g, m)
    atlas = _mini_atlas(g)
    inten = np.array(INTENSITY, np.float32)
    field = np.full((side * m, side * m), float(base), np.float32)
    # tile offsets into modules
    for i in range(N):
        r, c = divmod(i, side)
        y0, x0 = r * m, c * m
        field[y0:y0 + m, x0:x0 + m] += float(off[i])
        if use_chaff_glyphs:
            d = int(layout["digit"][i])
            s = int(layout["stroke"][i])
            lv = int(layout["inten"][i])
            glyph = atlas[d, s] * float(inten[lv])
            o = (m - g) // 2
            field[y0 + o:y0 + o + g, x0 + o:x0 + o + g] += glyph * float(glyph_amp)
        else:
            # Leaky: stamp a bright blob only where |offset| is large (data-ish).
            if abs(float(off[i])) > 0.5:
                o = (m - g) // 2
                field[y0 + o:y0 + o + g, x0 + o:x0 + o + g] += 40.0
    return field


def contrast_stretch(img: np.ndarray, *, local: bool = True, win: int = 31) -> np.ndarray:
    """Per-image min-max stretch, optionally followed by local contrast equalisation.

    Returns float32 roughly in [0, 1].
    """
    x = np.asarray(img, np.float32)
    lo, hi = float(x.min()), float(x.max())
    if hi - lo < 1e-6:
        y = np.zeros_like(x)
    else:
        y = (x - lo) / (hi - lo)
    if not local:
        return y.astype(np.float32)
    # Local contrast via integral image (vectorised).
    w = int(win) | 1
    pad = w // 2
    p = np.pad(y, pad, mode="reflect")
    # padded cumsum with leading zeros for inclusive box sums
    c = np.pad(np.cumsum(np.cumsum(p, 0), 1), ((1, 0), (1, 0)), mode="constant")
    c2 = np.pad(np.cumsum(np.cumsum(p * p, 0), 1), ((1, 0), (1, 0)), mode="constant")
    H, W = y.shape
    # For output pixel (i,j), box in padded space is [i, i+w) x [j, j+w)
    # which in cumsum-with-zero-pad coords is corners (i,j), (i,j+w), (i+w,j), (i+w,j+w)
    ii = np.arange(H)[:, None]
    jj = np.arange(W)[None, :]
    s = c[ii + w, jj + w] - c[ii, jj + w] - c[ii + w, jj] + c[ii, jj]
    s2 = c2[ii + w, jj + w] - c2[ii, jj + w] - c2[ii + w, jj] + c2[ii, jj]
    area = float(w * w)
    mu = s / area
    var = np.maximum(s2 / area - mu * mu, 1e-8)
    out = (y - mu) / np.sqrt(var)
    lo, hi = float(out.min()), float(out.max())
    if hi - lo < 1e-6:
        return np.zeros_like(out, dtype=np.float32)
    return ((out - lo) / (hi - lo)).astype(np.float32)


def cell_means(field: np.ndarray, side: int, module_px: int) -> np.ndarray:
    """Mean of each module cell → length side*side."""
    m = int(module_px)
    f = np.asarray(field, np.float32)
    blocks = f[:side * m, :side * m].reshape(side, m, side, m)
    return blocks.mean(axis=(1, 3)).reshape(-1).astype(np.float32)


def separability_score(
    cell_vals: np.ndarray,
    data_mask: np.ndarray,
) -> dict:
    """How separable data cells are from fill cells after attack.

    Returns mean_data, mean_fill, abs_mean_gap, pooled_std, effect_size
    (Cohen's d), and auc (Mann–Whitney / Wilcoxon-style rank AUC).
    """
    v = np.asarray(cell_vals, np.float64).reshape(-1)
    m = np.asarray(data_mask, bool).reshape(-1)
    if m.shape != v.shape:
        raise ValueError("mask shape mismatch")
    d = v[m]
    f = v[~m]
    if d.size < 2 or f.size < 2:
        raise ValueError("need >=2 data and >=2 fill cells")
    md, mf = float(d.mean()), float(f.mean())
    sd = float(d.std(ddof=1))
    sf = float(f.std(ddof=1))
    # pooled std
    pooled = (((d.size - 1) * sd ** 2 + (f.size - 1) * sf ** 2) / (d.size + f.size - 2)) ** 0.5
    effect = abs(md - mf) / pooled if pooled > 1e-12 else 0.0
    # AUC: P(data > fill)
    # rank all; for ties use average
    order = np.argsort(v, kind="mergesort")
    ranks = np.empty(v.size, np.float64)
    ranks[order] = np.arange(1, v.size + 1, dtype=np.float64)
    # average ties
    sorted_v = v[order]
    i = 0
    while i < v.size:
        j = i + 1
        while j < v.size and sorted_v[j] == sorted_v[i]:
            j += 1
        if j - i > 1:
            avg = 0.5 * (i + 1 + j)
            ranks[order[i:j]] = avg
        i = j
    rank_sum_data = float(ranks[m].sum())
    auc = (rank_sum_data - d.size * (d.size + 1) / 2.0) / (d.size * f.size)
    # fold so 0.5 = chance, 1 = perfectly separable either direction
    auc_sep = max(auc, 1.0 - auc)
    return {
        "mean_data": md,
        "mean_fill": mf,
        "abs_mean_gap": abs(md - mf),
        "pooled_std": pooled,
        "effect_size": float(effect),
        "auc": float(auc),
        "auc_separability": float(auc_sep),
    }


def demo_contrast_reveal(
    kvis: bytes,
    *,
    side: int = 24,
    module_px: int = 5,
    out_dir: Optional[str | Path] = None,
    seed_data_frac: float = 0.25,
) -> dict:
    """Render with/without chaff, contrast-stretch, score separability, save PNGs.

    Without chaff: polarity = +1 everywhere and glyphs only on high-offset
    (data) cells → stretch reveals data cells (high AUC).
    With chaff: full chaff_layout glyphs on every cell + keyed polarity →
    AUC near chance (~0.5).
    """
    N = side * side
    layout = chaff_layout(kvis, N)
    # Synthetic payload: first quarter of non-trivial cells get large ±offsets
    # as "data"; rest are small fill noise.  Indices chosen by keyed perm so
    # the split is reproducible but not spatially trivial.
    perm = np.argsort(np.frombuffer(ks(kvis, b"chaff/demo_perm", 4 * N).tobytes()[: 4 * N], "<u4"),
                      kind="stable")
    n_data = max(8, int(N * seed_data_frac))
    data_idx = perm[:n_data]
    fill_idx = perm[n_data:]
    data_mask = np.zeros(N, bool)
    data_mask[data_idx] = True

    A = 6.0
    raw = np.zeros(N, np.float32)
    # data: alternating constellation ±A, ±3A
    lv = ks(kvis, b"chaff/demo_lv", n_data) % 4
    centres = (2 * lv.astype(np.float32) - 3) * A  # -3,-1,+1,+3 * A
    raw[data_idx] = centres
    raw[fill_idx] = ((ks(kvis, b"chaff/demo_fill", len(fill_idx)).astype(np.float32) / 255.0) - 0.5) * 0.4

    # --- without chaff (leaky) ---
    field_leak = render_module_field(
        raw, layout, side=side, module_px=module_px, use_chaff_glyphs=False,
    )
    stretch_leak = contrast_stretch(field_leak, local=True)
    score_leak = separability_score(cell_means(stretch_leak, side, module_px), data_mask)

    # --- with chaff ---
    signed = apply_polarity(raw, layout["polarity"])
    field_chaff = render_module_field(
        signed, layout, side=side, module_px=module_px, use_chaff_glyphs=True,
    )
    stretch_chaff = contrast_stretch(field_chaff, local=True)
    score_chaff = separability_score(cell_means(stretch_chaff, side, module_px), data_mask)

    paths = {}
    if out_dir is not None:
        out = Path(out_dir)
        out.mkdir(parents=True, exist_ok=True)

        def _save(name, arr):
            u8 = np.clip(np.rint(arr * 255.0), 0, 255).astype(np.uint8)
            rgb = np.stack([u8, (u8 * 0.15).astype(np.uint8), (u8 * 0.18).astype(np.uint8)], -1)
            p = out / name
            Image.fromarray(rgb, "RGB").save(p)
            paths[name] = str(p)

        _save("without_a2_raw.png", contrast_stretch(field_leak, local=False))
        _save("without_a2_stretched.png", stretch_leak)
        _save("with_a2_raw.png", contrast_stretch(field_chaff, local=False))
        _save("with_a2_stretched.png", stretch_chaff)
        # Mask visualisation (white = data cells)
        mask_img = np.repeat(np.repeat(data_mask.reshape(side, side).astype(np.float32),
                                       module_px, 0), module_px, 1)
        _save("data_mask.png", mask_img)

    return {
        "without_a2": score_leak,
        "with_a2": score_chaff,
        "n_data": int(n_data),
        "n_fill": int(N - n_data),
        "paths": paths,
        "side": side,
        "module_px": module_px,
    }
