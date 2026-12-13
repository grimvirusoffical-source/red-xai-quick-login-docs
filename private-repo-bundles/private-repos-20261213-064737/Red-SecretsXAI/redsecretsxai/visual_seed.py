# Visual carrier: reference seed helpers (package-local).
"""Red-SecretsXAI: reproducible visual seed (deterministic render contract).

``render_seed(seed, blob, **params) -> PNG bytes`` is a pure function of its
inputs: same seed+blob+params ⇒ byte-identical PNG.  Different seed ⇒ different
image (avalanche via keyed streams).

This is a **reference carrier** built only from the helper modules
+ numpy/Pillow (chaff, look, glyphs, operators, chromatic, pyramid).  It is
NOT a drop-in for redsecretsxai._image.encode_image — the package wires the full
RS/header pipeline.  The reproducibility *contract* and PRNG field layout are
what must hold after integration.

Seed convention: pass K_vis (32 bytes) OR a public header seed (16 bytes).
If len==16 we derive K_vis = SHA-256(seed || b"rsx visual"); if len==32 we
use it as K_vis directly.
"""
from __future__ import annotations

import hashlib
import importlib.util
import io
import struct
from pathlib import Path
from typing import Any, Optional

import numpy as np
from PIL import Image

__all__ = [
    "derive_kvis", "render_seed", "assert_reproducible",
    "png_sha256", "DEFAULTS",
]

DEFAULTS = {
    "side": 32,
    "module_px": 5,
    "bits": 2,
    "A": 2.0,
    "border": True,
    "border_px": 10,
    "use_pyramid": True,
    "use_chroma": True,
    "use_operators": True,
    "noise_amp": 0.0,  # must be 0 for reproducibility (no os.urandom)
}


def _load(name: str):
    p = Path(__file__).resolve().parent / f"{name}.py"
    key = f"_rsx_vs_{name}"
    spec = importlib.util.spec_from_file_location(key, p)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def derive_kvis(seed: bytes) -> bytes:
    """Accept 16-byte public seed or 32-byte K_vis → always return 32-byte K_vis."""
    seed = bytes(seed)
    if len(seed) == 32:
        return seed
    if len(seed) == 16:
        return hashlib.sha256(seed + b"rsx visual").digest()
    raise ValueError("seed must be 16 (public) or 32 (K_vis) bytes")


def png_sha256(png: bytes) -> str:
    return hashlib.sha256(bytes(png)).hexdigest()


def _params_fingerprint(params: dict) -> bytes:
    # Stable canonical encoding of numeric/bool params.
    items = sorted((k, params[k]) for k in params)
    parts = []
    for k, v in items:
        if isinstance(v, bool):
            parts.append(f"{k}=b{int(v)}")
        elif isinstance(v, int):
            parts.append(f"{k}=i{v}")
        elif isinstance(v, float):
            parts.append(f"{k}=f{v:.8g}")
        else:
            parts.append(f"{k}=s{v}")
    return hashlib.sha256("|".join(parts).encode()).digest()


def render_seed(
    seed: bytes,
    blob: bytes,
    **params: Any,
) -> bytes:
    """Deterministic PNG bytes from seed + blob + params.

    Pipeline (all keyed from K_vis / blob digest — no os.urandom):
      1. K_vis = derive_kvis(seed)
      2. payload stream = ChaCha20(SHA256(K_vis||blob||params_fp))
      3. levels + chaff polarity → red field
      4. optional pyramid combine, chromatic G/B parity, operator texture
      5. look procedural bg + optional red-X border
      6. PNG via Pillow compress_level=6 (fixed)
    """
    cfg = dict(DEFAULTS)
    cfg.update(params)
    kvis = derive_kvis(seed)
    blob = bytes(blob)
    side = int(cfg["side"])
    m = int(cfg["module_px"])
    bits = int(cfg["bits"])
    A = float(cfg["A"])
    n_levels = 1 << bits
    N = side * side
    if cfg.get("noise_amp", 0) not in (0, 0.0):
        raise ValueError("noise_amp must be 0 for reproducible render_seed")

    chaff = _load("chaff")
    look = _load("look")
    glyphs = _load("glyphs")

    fp = _params_fingerprint({k: cfg[k] for k in sorted(cfg)})
    # Master stream seed material
    material = hashlib.sha256(kvis + b"|blob|" + hashlib.sha256(blob).digest() + b"|p|" + fp).digest()
    stream = chaff.chacha20_keystream(material, N * 8 + 64)

    # Level indices from stream
    lv = np.frombuffer(stream[:N], np.uint8).astype(np.int32) % n_levels
    # Mix in blob-length-dependent salt so different blobs diverge even if
    # first bytes collide (already in material; keep lv tied to stream).
    centres = (2 * lv.astype(np.float32) - (n_levels - 1)) * np.float32(A)

    lay = chaff.chaff_layout(kvis, N)
    signed = chaff.apply_polarity(centres, lay["polarity"])

    # Amplitude mask
    amp_mask = look.amplitude_mask(kvis, side, side, m)
    signed = signed * amp_mask

    # Base red field via chaff renderer (glyphs on every cell)
    red = chaff.render_module_field(
        signed, lay, side=side, module_px=m, use_chaff_glyphs=True,
    )
    # Procedural bg
    bg = look.procedural_bg(side * m, side * m, kvis, amp=8.0, sigma=6.0)
    red = red + bg

    # Pyramid: blend half/native/double
    if cfg.get("use_pyramid", True):
        pyr = _load("pyramid")
        layers = []
        weights = []
        for spec in pyr.pyramid_scales(m):
            layer = pyr.render_pyramid_layer(
                signed, side=side, module_px=spec["module_px"],
                scale=spec["scale"], kvis=kvis, base=0.0, glyph_amp=18.0,
                base_module_px=m,
            )
            # Resize to native if needed (render_pyramid_layer already does)
            if layer.shape != red.shape:
                layer = np.asarray(
                    Image.fromarray(layer, mode="F").resize(red.shape[::-1], Image.LANCZOS),
                    np.float32,
                )
            layers.append(layer)
            weights.append(spec["weight"])
        red = red * 0.55 + pyr.combine_pyramid(layers, weights) * 0.45

    # Green / blue base from texture + chroma parity
    tex = (red - float(np.mean(red))) * 0.15
    green = np.full_like(red, 26.0) + tex + 0.4 * bg
    blue = np.full_like(red, 34.0) + 0.85 * tex + 0.5 * bg

    if cfg.get("use_chroma", True):
        chr_mod = _load("chromatic")
        # Exclude nothing in the reference carrier (header reserved by the encoder).
        pl = chr_mod.parity_layout(kvis, N, rate=1.0 / 16.0, n_levels=n_levels)
        enc = chr_mod.encode_parity(lv, pl)
        green, blue = chr_mod.apply_chroma_field(
            green, blue, enc["g_off"], enc["b_off"], side=side, module_px=m,
        )

    if cfg.get("use_operators", True):
        ops = _load("operators")
        atlas = ops.build_operator_atlas(min(m, 5), 3, 2)
        op_ids = np.frombuffer(stream[N:N + N], np.uint8).astype(np.int32) % ops.N_OPS
        # Stamp into green as brand texture (low amp)
        green = ops.stamp_operators(green, atlas, op_ids, side=side, module_px=m, amp=8.0)

    # Skeleton marks on RGB
    core = np.stack([
        np.clip(red, 0, 255),
        np.clip(green, 0, 255),
        np.clip(blue, 0, 255),
    ], -1)
    img = np.clip(np.rint(core), 0, 255).astype(np.uint8)
    n_marks = look.default_n_marks(side, side)
    y_mod, x_mod = look.skeleton_points(kvis, side, side, n_marks=n_marks)
    img = look.stamp_skeleton(img, y_mod, x_mod, m)

    if cfg.get("border", True):
        img = glyphs.draw_border(img, int(cfg.get("border_px", 10)))

    bio = io.BytesIO()
    Image.fromarray(img, "RGB").save(bio, format="PNG", compress_level=6)
    return bio.getvalue()


def assert_reproducible(
    seed: bytes,
    blob: bytes,
    **params: Any,
) -> dict:
    """Render twice; raise AssertionError if PNG bytes differ.

    Also checks that a different seed yields a different digest.
    Returns {"sha256", "size", "alt_seed_differs": bool}.
    """
    a = render_seed(seed, blob, **params)
    b = render_seed(seed, blob, **params)
    if a != b:
        raise AssertionError(
            "render_seed not reproducible: len %d vs %d, sha %s vs %s"
            % (len(a), len(b), png_sha256(a), png_sha256(b))
        )
    # Alternate seed
    seed2 = bytes((x ^ 0xA5) for x in derive_kvis(seed)[:16])  # 16-byte public-ish
    # If original was 32, flip first 16 of a derived public form
    if len(seed) == 32:
        alt = bytes((x ^ 0x5A) for x in seed)
    else:
        alt = bytes((x ^ 0x5A) for x in seed)
    c = render_seed(alt, blob, **params)
    differs = c != a
    if not differs:
        raise AssertionError("different seed produced identical PNG")
    return {
        "sha256": png_sha256(a),
        "size": len(a),
        "alt_seed_differs": differs,
        "alt_sha256": png_sha256(c),
    }
