# FROZEN v2.2 (2026-10-19, America/New_York) - image format VERSION=3 (header magic RSXV).
# The C++ port tracks this file: any change to rendering, layout, keyed streams, header or
# decode decisions needs a new freeze label and matching vectors.
"""Red-SecretsXAI visual carrier v2: keyed low-contrast micro-digit-glyph PNG.

The image layer only ever handles *opaque RSX ciphertext bytes* (plus ECC).
It never sees a plaintext or a password/key.

Pipeline (encode):
  blob --RS(255-32) interleaved--> coded bytes --> bits --> levels per module
  K_vis = SHA-256(seed || b"rsx visual"); seed = 16-byte PUBLIC header seed
          (derived from the RSX header when present, else os.urandom), stored in
          the image's public header strip.  K_vis is NOT derived from the password.
  K_vis --ChaCha20 keystream--> module permutation, pilot modules + values,
          per-module keyed base intensity, glyph assignment (digit/stroke/
          sub-pixel offset/intensity), blur sigma.
  red   = Gaussian(sigma) * (base + level_offset) + gloss + urandom noise
  green/blue = Gaussian(sigma) * (micro-digit glyph texture) + gloss + noise
Decode: locate the public header strip (module size / border search), RS-decode
it, derive K_vis from its seed, rebuild the known carrier (blurred base + gloss),
subtract it, sample module centres, fit gain/offset on keyed pilots, cancel
inter-module blur leakage, slice levels, de-interleave, RS-decode.

Dependencies: numpy, Pillow (PNG via zlib inside Pillow), hashlib, os.
"""
from __future__ import annotations

import hashlib
import io
import os
import struct
import zlib

import numpy as np
from PIL import Image

from . import rs

# Carrier helper modules shipped in this package.
from . import decode_math as dm  # noqa: E402
from . import chaff as _chaff, look as _look  # noqa: E402
from . import stencil_decode as sd  # noqa: E402


def _helper(name):
    """Import a carrier helper module from this package."""
    import importlib
    return importlib.import_module("redsecretsxai." + name)


_pyr, _chroma, _ops = _helper("pyramid"), _helper("chromatic"), _helper("operators")
_ct, _cmap = _helper("ct_sample"), _helper("confidence_map")

__all__ = [
    "encode_image", "decode_image", "encode", "decode",
    "write_png_rgb", "read_png_rgb", "max_safe_noise", "visual_key",
    "header_seed", "chacha20_keystream", "plan", "image_size", "max_payload", "band_total_size", "band_totals", "check_band_blob",
    "DEFAULT_MODULE", "DEFAULT_NOISE", "DEFAULT_BITS", "VERSION",
]

VERSION = 3                 # v3: chaff + keyed polarity, skeleton, optional bg
MAGIC = b"RSXV"
DEFAULT_MODULE = 5          # default module size (px)
DEFAULT_NOISE = 30          # percent of the safe noise budget scale (0..MAX_NOISE)
MAX_NOISE = 50
DEFAULT_BITS = 2            # bits per data module (4 low-contrast levels)
NSYM = 32                   # RS parity bytes per codeword (corrects 16 byte errors / cw)
HDR_NSYM = 24
BORDER_PX = 10              # optional visible red-X branding border
MIN_SIDE = 32               # modules per side (header strip needs 512 modules)
MAX_PIXELS = 80_000_000
MAX_DIM = 20_000
HB = 160.0                  # flat public base under the header strip
CHAFF_RED = 3.0             # keyed chaff-glyph amplitude in red (data region; decoder subtracts it)
F_CHAFF, F_SKEL, F_BG = 1, 2, 4   # header flag bits
F_CHROMA, F_PYR, F_OPS, F_DET = 8, 16, 32, 64
ALL_FLAGS = F_CHAFF | F_SKEL | F_BG | F_CHROMA | F_PYR | F_OPS | F_DET
DEFAULT_FLAGS = F_CHAFF | F_SKEL
CT_DECODE = True            # constant-time-style sampling / ISI path (ct_sample); see docs/spec/

_HDR = struct.Struct(">4sBBBBBB16sIHB3s")   # 36 bytes + crc32 -> 40
HDR_LEN = _HDR.size + 4
HDR_CODED = HDR_LEN + HDR_NSYM              # 64 bytes -> 512 modules @ 1 bit
HDR_MODULES = HDR_CODED * 8

Image.MAX_IMAGE_PIXELS = MAX_PIXELS


# ---------------------------------------------------------------- ChaCha20 PRNG
def _rotl(v, c):
    return ((v << np.uint32(c)) | (v >> np.uint32(32 - c))).astype(np.uint32)


def chacha20_keystream(key: bytes, nbytes: int, nonce: bytes = b"\0" * 12, counter: int = 0) -> bytes:
    """RFC 8439 ChaCha20 keystream, vectorised over blocks (used only as a keyed PRNG)."""
    if len(key) != 32 or len(nonce) != 12:
        raise ValueError("chacha20 key/nonce size")
    nblk = max(1, -(-nbytes // 64))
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


def header_seed(blob: bytes) -> bytes:
    """16-byte PUBLIC seed. For RSX1/RSX2 blobs it is bound to the public RSX
    header (magic/version/iters/salt/nonce - all public, random per seal);
    otherwise fresh os.urandom(16). Never touches the password."""
    if len(blob) >= 41 and blob[:3] == b"RSX":
        return hashlib.sha256(b"rsx public header seed" + bytes(blob[:41])).digest()[:16]
    return os.urandom(16)


def visual_key(seed: bytes) -> bytes:
    """K_vis = SHA-256(seed || "rsx visual"). Public-seed derived, NOT password derived."""
    return hashlib.sha256(bytes(seed) + b"rsx visual").digest()


def _ks(kvis: bytes, label: bytes, n: int) -> np.ndarray:
    sub = hashlib.sha256(kvis + b"/" + label).digest()
    return np.frombuffer(chacha20_keystream(sub, n), np.uint8)


# ---------------------------------------------------------------- glyph atlas
# Atlas + border come from the .glyphs module.
from .glyphs import glyph_atlas_with_offsets as _glyph_atlas, draw_border as _glyph_border  # noqa: E402
from .glyphs import INTENSITY  # noqa: E402,F401


def glyph_atlas(g: int) -> np.ndarray:
    """(10 digits, 2 strokes, 4 dx, 4 dy, g, g) float32 in [0,1] (4x supersample + Lanczos)."""
    return _glyph_atlas(g)


# ---------------------------------------------------------------- field helpers
def _gauss_kernel(sigma: float) -> np.ndarray:
    r = max(1, int(np.ceil(3 * sigma)))
    x = np.arange(-r, r + 1, dtype=np.float64)
    k = np.exp(-x * x / (2 * sigma * sigma))
    return (k / k.sum()).astype(np.float32)


def _blur(f: np.ndarray, sigma: float) -> np.ndarray:
    """Separable Gaussian (reflect edges)."""
    k = _gauss_kernel(sigma)
    r = len(k) // 2
    p = np.pad(f, ((0, 0), (r, r)), mode="reflect")
    out = np.zeros_like(f)
    for i, w in enumerate(k):
        out += w * p[:, i:i + f.shape[1]]
    p = np.pad(out, ((r, r), (0, 0)), mode="reflect")
    out2 = np.zeros_like(f)
    for i, w in enumerate(k):
        out2 += w * p[i:i + f.shape[0], :]
    return out2


def _tile(vals: np.ndarray, S: int, m: int) -> np.ndarray:
    return np.repeat(np.repeat(vals.reshape(S, S).astype(np.float32), m, 0), m, 1)


def _window(m: int) -> tuple[int, int]:
    if m <= 4:
        return 1, m - 1 if m == 4 else 2
    if m < 8:
        return 1, m - 1
    return 2, m - 2


def _sample(f: np.ndarray, S: int, m: int, rows: int | None = None) -> np.ndarray:
    lo, hi = _window(m)
    R = S if rows is None else rows
    return f[:R * m, :S * m].reshape(R, m, S, m)[:, lo:hi, :, lo:hi].mean(axis=(1, 3)).reshape(-1)


def _gloss(H: int, W: int, rows: int | None = None) -> np.ndarray:
    """Public gloss field; `rows` limits computation to the first rows (same values)."""
    y = np.linspace(0, 1, H, dtype=np.float32)[:rows if rows else H, None]
    x = np.linspace(0, 1, W, dtype=np.float32)[None, :]
    return 12.0 * (1 - (x + y) / 2) + 10.0 * np.exp(-((x - 0.3) ** 2 + (y - 0.25) ** 2) / 0.05)


def _params(m: int, bits: int) -> tuple[float, float]:
    """(A = half level spacing, header amplitude). Offsets = (2i-(L-1))*A -> ±2,±6 at m>=5."""
    small = m <= 4
    A = {1: 4.0, 2: 2.0, 3: 1.25}[bits] * (1.5 if small else 1.0)
    return A, (9.0 if small else 6.0)


def _sigma(kvis: bytes, m: int) -> float:
    u = _ks(kvis, b"sigma", 1)[0] / 255.0
    return 0.7 + (0.5 if m >= 5 else 0.1) * u


def max_safe_noise(module: int) -> int:
    return MAX_NOISE


def _noise_amp(noise: int, A: float) -> float:
    # uniform ±amp, amp <= 0.75*A < half level spacing (spacing = 2A)
    return noise / 100.0 * 1.5 * A


def _urand_uniform(shape, amp: float) -> np.ndarray:
    if amp <= 0:
        return np.zeros(shape, np.float32)
    n = int(np.prod(shape))
    u = np.frombuffer(os.urandom(2 * n), np.uint16).astype(np.float32) / 65535.0
    return ((u * 2 - 1) * amp).reshape(shape)


_GRAY = {1: [0, 1], 2: [0, 1, 3, 2], 3: [0, 1, 3, 2, 6, 7, 5, 4]}


def _bytes_to_syms(data: bytes, bits: int) -> np.ndarray:
    b = np.unpackbits(np.frombuffer(data, np.uint8))
    pad = (-len(b)) % bits
    b = np.concatenate([b, np.zeros(pad, np.uint8)]).reshape(-1, bits)
    v = (b * (1 << np.arange(bits - 1, -1, -1))).sum(1)
    inv = np.argsort(_GRAY[bits])          # value -> level index
    return inv[v].astype(np.int32)


def _syms_to_bytes(levels: np.ndarray, bits: int, nbytes: int) -> bytes:
    v = np.array(_GRAY[bits])[levels]
    b = ((v[:, None] >> np.arange(bits - 1, -1, -1)) & 1).astype(np.uint8).reshape(-1)
    return np.packbits(b[:nbytes * 8]).tobytes()


# ---------------------------------------------------------------- layout
def _n_skel(S: int, flags: int) -> int:
    return _look.default_n_marks(S, S) if flags & F_SKEL else 0


class _NoHeader(ValueError):
    pass


class _Layout:
    def __init__(self, kvis: bytes, S: int, m: int, bits: int, nsyms: int, flags: int = 0):
        self.S, self.m, self.bits, self.flags = S, m, bits, flags
        N = S * S
        nd = N - HDR_MODULES
        self.L = 1 << bits
        keys = np.frombuffer(_ks(kvis, b"perm", 4 * nd).tobytes(), "<u4")
        order = np.argsort(keys, kind="stable") + HDR_MODULES
        self.skel = np.zeros(0, np.int64)
        self.skel_lv = np.zeros(0, np.int32)
        if flags & F_SKEL:
            y, x = _look.skeleton_points(kvis, S, S, n_marks=_n_skel(S, flags))
            idx = y.astype(np.int64) * S + x
            self.skel = idx[idx >= HDR_MODULES]          # never inside the public header strip
            order = order[~np.isin(order, self.skel)]
            self.skel_lv = (_ks(kvis, b"skel-level", len(self.skel)) % self.L).astype(np.int32)
        self.npilot = max(32, nd // 40)
        if self.npilot + nsyms > len(order):
            raise ValueError("payload does not fit")
        self.pilots = order[:self.npilot]
        self.pilot_lv = (_ks(kvis, b"pilot", self.npilot) % self.L).astype(np.int32)
        self.data = order[self.npilot:self.npilot + nsyms]
        self.fill = order[self.npilot + nsyms:]
        base = 150.0 + (_ks(kvis, b"base", N) % 21).astype(np.float32)
        base[:HDR_MODULES] = HB
        self.base = base
        self.sigma = _sigma(kvis, m)
        if flags & F_CHAFF:
            cl = _chaff.chaff_layout(kvis, N)   # keyed chaff digit in EVERY cell + polarity
            self.digit, self.stroke, self.dx, self.dy, self.inten = (cl[k] for k in ("digit", "stroke", "dx", "dy", "inten"))
            self.flip = cl["polarity"] < 0
        else:
            gb = _ks(kvis, b"glyph", 2 * N)
            self.digit = gb[0::2] % 10
            q = gb[1::2]
            self.stroke, self.dx, self.dy = q & 1, (q >> 1) & 3, (q >> 3) & 3
            self.inten = (q >> 5) % 3
            self.flip = np.zeros(N, bool)
        self.flip[:HDR_MODULES] = False
        self.kvis = kvis

    def tx(self, idx, lv):
        """Keyed polarity: transmitted level = L-1-lv where polarity is -1 (an involution)."""
        lv = np.asarray(lv, np.int32)
        return np.where(self.flip[idx], self.L - 1 - lv, lv).astype(np.int32)

    def glyph_tex(self, n: int) -> np.ndarray:
        S, m = self.S, self.m
        g = 3 if m <= 4 else (4 if m <= 6 else 5)
        atlas = glyph_atlas(g)
        gl = atlas[self.digit, self.stroke, self.dx, self.dy] * np.array(INTENSITY, np.float32)[self.inten][:, None, None]
        tex = np.zeros((S, m, S, m), np.float32)
        o = (m - g) // 2
        tex[:, o:o + g, :, o:o + g] = gl.reshape(S, S, g, g).transpose(0, 2, 1, 3)
        return tex.reshape(n, n)

    def gb_tex(self, n: int) -> np.ndarray:
        """Blurred G/B texture: chaff digits (+ optional pyramid / operator glyphs)."""
        t = self.glyph_tex(n)
        if self.flags & F_PYR:
            t = _pyr.stamp_multiscale_glyphs(t, self.digit, side=self.S, base_module_px=self.m, amp=0.35)
        if self.flags & F_OPS:
            g = 3 if self.m <= 4 else (4 if self.m <= 6 else 5)
            atl = _ops.build_operator_atlas(g)
            ids = _ks(self.kvis, b"ops", self.S * self.S) % atl.shape[0]
            t = _ops.stamp_operators(t, atl, ids, side=self.S, module_px=self.m, amp=0.4)
        return _blur(t, self.sigma) * 34.0

    def chroma_layout(self):
        excl = np.concatenate([np.arange(HDR_MODULES), self.skel])
        return _chroma.parity_layout(self.kvis, self.S * self.S, n_levels=self.L, exclude=excl)

    def red_static(self, n: int) -> np.ndarray:
        """Pre-blur keyed red carrier: base + chaff glyph (data region) ; + optional procedural bg after blur."""
        f = _tile(self.base, self.S, self.m)
        if self.flags & F_CHAFF:
            t = self.glyph_tex(n) * CHAFF_RED
            t[:_hdr_rows_px(self.S, self.m)] = 0.0
            f = f + t
        return f

    def post(self, n: int) -> np.ndarray:
        g = _gloss(n, n)
        if self.flags & F_BG:
            bg = _look.procedural_bg(n, n, self.kvis, amp=2.0)
            bg[:_hdr_rows_px(self.S, self.m)] = 0.0
            g = g + bg
        return g


def _hdr_rows_px(S: int, m: int) -> int:
    return (-(-HDR_MODULES // S) + 1) * m


# ---------------------------------------------------------------- RSXC v1 size bands
N_BANDS = 10


def _band_total_formula(band: int, aad: int = 0) -> int:
    P = 256 * 4 ** band
    return 8 + 100 + aad + P + 19 * (P // 65536 + 1)


_BAND_FN = None


def band_total_size(band: int, aad: int = 0) -> int:
    """Exact RSXC v1 container size for `band` (authoritative: librsx rsx_band_total_size;
    falls back to the frozen formula when the native library is not available)."""
    global _BAND_FN
    if _BAND_FN is None:
        _BAND_FN = False
        try:
            import ctypes
            from . import _librsx
            if _librsx.available():
                f = _librsx.lib().rsx_band_total_size
                f.restype, f.argtypes = ctypes.c_uint64, [ctypes.c_uint32, ctypes.c_size_t]
                _BAND_FN = f
        except Exception:
            _BAND_FN = False
    if _BAND_FN:
        return int(_BAND_FN(band, aad))
    return _band_total_formula(band, aad)


def band_totals(aad: int = 0) -> tuple:
    return tuple(band_total_size(b, aad) for b in range(N_BANDS))


# L2: reject forged header length above the largest RSXC v1 band total (aad=0).
MAX_HEADER_LENGTH = _band_total_formula(N_BANDS - 1)


def check_band_blob(blob: bytes, aad: int = 0) -> int:
    """Return the band index whose total equals len(blob); ValueError otherwise."""
    try:
        return band_totals(aad).index(len(blob))
    except ValueError:
        raise ValueError("blob length %d is not an RSXC v1 band total" % len(blob)) from None


def _capacity():
    """Capacity calculator (plan / image_size / max_payload); imported lazily (it reads this module)."""
    return _helper("capacity")


def _capacity_side(nsyms: int, bits: int, flags: int = 0) -> int:
    """Smallest square side (modules) holding `nsyms` data symbols. Starts from the capacity
    module's closed form, then verifies against this layout's exact rule for `flags`."""
    S = max(MIN_SIDE, int((nsyms + HDR_MODULES) ** 0.5) - 1)

    def avail(S):
        nd = S * S - HDR_MODULES
        return nd - max(32, nd // 40) - _n_skel(S, flags)

    while avail(S) < nsyms:
        S += 1
    while S > MIN_SIDE and avail(S - 1) >= nsyms:
        S -= 1
    return S


def plan(payload_len: int, profile: str = "original"):
    """Auto-sizing plan for a payload (module, bits, side, image px, efficiency)."""
    return _capacity().plan(payload_len, profile)


def image_size(payload_len: int, module: int = DEFAULT_MODULE, bits: int = DEFAULT_BITS, border: bool = True):
    return _capacity().image_size(payload_len, module, bits, NSYM, border)


def max_payload(side_px: int, module: int = DEFAULT_MODULE, bits: int = DEFAULT_BITS, border: bool = True) -> int:
    return _capacity().max_payload(side_px, module, bits, NSYM, border)


def _offsets(levels: np.ndarray, L: int, A: float) -> np.ndarray:
    return (2 * levels.astype(np.float32) - (L - 1)) * A


# ---------------------------------------------------------------- encode
def _det_uniform(key: bytes, label: bytes, shape, amp: float) -> np.ndarray:
    """Deterministic twin of _urand_uniform (ChaCha20 keyed on K_vis + blob digest)."""
    n = int(np.prod(shape))
    if amp <= 0:
        return np.zeros(shape, np.float32)
    u = np.frombuffer(_ks(key, label, 2 * n).tobytes(), "<u2").astype(np.float32) / 65535.0
    return ((u * 2 - 1) * amp).reshape(shape)


def _render(blob: bytes, m: int, noise: int, bits: int, border: bool, seed: bytes,
            flags: int = DEFAULT_FLAGS) -> np.ndarray:
    coded = rs.encode_interleaved(blob, NSYM)
    syms = _bytes_to_syms(coded, bits)
    S = _capacity_side(len(syms), bits, flags)
    if S * m + 2 * BORDER_PX > MAX_DIM or (S * m + 2 * BORDER_PX) ** 2 > MAX_PIXELS:
        raise ValueError("payload too large for module=%d" % m)
    kvis = visual_key(seed)
    lay = _Layout(kvis, S, m, bits, len(syms), flags)
    A, HA = _params(m, bits)
    b = BORDER_PX if border else 0

    hdr = _HDR.pack(MAGIC, VERSION, m, bits, b, int(A * 4), NSYM, seed, len(blob), S, flags,
                     struct.pack(">I", zlib.crc32(blob))[1:])  # 24-bit payload CRC: guards RS miscorrection
    hdr += struct.pack(">I", zlib.crc32(hdr))
    hcoded = rs.encode_interleaved(hdr, HDR_NSYM)
    hbits = np.unpackbits(np.frombuffer(hcoded, np.uint8)).astype(np.float32)

    L = lay.L
    off = np.zeros(S * S, np.float32)
    off[:HDR_MODULES] = (2 * hbits - 1) * HA
    off[lay.pilots] = _offsets(lay.pilot_lv, L, A)                      # pilots: transmitted levels
    off[lay.data] = _offsets(lay.tx(lay.data, syms), L, A)
    det_key = hashlib.sha256(kvis + hashlib.sha256(blob).digest() + b"rsx det render").digest()
    if flags & F_DET:
        rnd = lambda label, shape, amp: _det_uniform(det_key, label, shape, amp)  # noqa: E731
        fill_lv = (_ks(det_key, b"fill", len(lay.fill)) % L).astype(np.int32)
    else:
        rnd = lambda label, shape, amp: _urand_uniform(shape, amp)  # noqa: E731
        fill_lv = (np.frombuffer(os.urandom(len(lay.fill)), np.uint8) % L).astype(np.int32)
    off[lay.fill] = _offsets(fill_lv, L, A)
    if len(lay.skel):
        off[lay.skel] = _offsets(lay.skel_lv, L, A)

    n = S * m
    post = lay.post(n)
    red = _blur(lay.red_static(n) + _tile(off, S, m), lay.sigma) + post \
        + rnd(b"noise-r", (n, n), _noise_amp(noise, A))
    gloss = _gloss(n, n)
    tex = lay.gb_tex(n)
    gn = 1.0 + noise / 6.0
    green = 26 + tex + 0.6 * gloss + rnd(b"noise-g", (n, n), gn)
    blue = 34 + 0.85 * tex + 0.8 * gloss + rnd(b"noise-b", (n, n), gn)
    if flags & F_CHROMA:  # chromatic parity: keyed check cells carry neighbour-level parity in G-B
        tx_all = np.zeros(S * S, np.int32)
        tx_all[:HDR_MODULES] = (hbits > 0) * (L - 1)
        tx_all[lay.pilots] = lay.pilot_lv
        tx_all[lay.data] = lay.tx(lay.data, syms)
        tx_all[lay.fill] = fill_lv
        if len(lay.skel):
            tx_all[lay.skel] = lay.skel_lv
        enc = _chroma.encode_parity(tx_all, lay.chroma_layout())
        green = green + _tile(enc["g_off"], S, m)
        blue = blue + _tile(enc["b_off"], S, m)
    img = np.clip(np.rint(np.stack([red, green, blue], -1)), 0, 255).astype(np.uint8)
    if len(lay.skel):  # sparse red-X alignment skeleton (stamped after blur; cells carry no data)
        img = _look.stamp_skeleton(img, lay.skel // S, lay.skel % S, m)
    if b:
        img = _add_border(img, b)
    return img


def _add_border(core: np.ndarray, b: int) -> np.ndarray:
    out = _glyph_border(core, b)
    if out.shape[0] != core.shape[0] + 2 * b or out.shape[1] != core.shape[1] + 2 * b:
        raise ValueError("border helper changed geometry")
    return out


# ---------------------------------------------------------------- PNG writer
# Size-leak mitigation: compress at a FIXED zlib level, then pad the zlib stream
# with spec-valid empty deflate blocks to a fixed per-dimension byte ceiling, so
# the file length depends only on HxW, never on pixel content. One IHDR, one
# IDAT, IEND; no other chunks, no extra pixels. Readers decode identical pixels.
PNG_ZLEVEL = 6
PNG_FILTER = 1          # PNG "Sub" filter on every row
# IDAT ceilings for the default-profile band geometries (side px -> bytes).
# Worst observed compressed size over random seeds, max noise and all optional
# render flags (b0-b3: 64+16+12 samples; b4/b5 extrapolated x1.10), +5%,
# rounded up to 4 KiB. Table source: Red-XAI capacity measurements.
IDAT_CEILING = {
    265: 135168,      # band 0
    415: 339968,      # band 1
    740: 1142784,     # band 2
    1435: 4374528,    # band 3
    2825: 17174528,   # band 4
    5615: 67112960,   # band 5
}
_EMPTY_STORED = b"\x00\x00\x00\xff\xff"   # non-final empty stored block (byte-aligned)


def _deflate_tail(m: int, final_stored: bool) -> bytes:
    """m empty fixed-Huffman non-final blocks, then an empty final block."""
    bits = []
    for _ in range(m):
        bits += [0, 1, 0] + [0] * 7          # BFINAL=0, BTYPE=01, EOB (code 256 = 7 zero bits)
    if final_stored:
        bits += [1, 0, 0]                    # BFINAL=1, BTYPE=00; then pad, LEN=0, NLEN=0xFFFF
    else:
        bits += [1, 1, 0] + [0] * 7          # BFINAL=1, BTYPE=01, EOB
    out = bytearray((len(bits) + 7) // 8)
    for i, b in enumerate(bits):
        if b:
            out[i >> 3] |= 1 << (i & 7)
    return bytes(out) + (b"\x00\x00\xff\xff" if final_stored else b"")


_DEFLATE_TAILS: dict = {}
for _m in range(8):
    for _fs in (True, False):
        _DEFLATE_TAILS.setdefault(len(_deflate_tail(_m, _fs)), _deflate_tail(_m, _fs))
# tail lengths 2..6 cover every residue mod 5, so any room >= 2 bytes is reachable


def idat_ceiling(h: int, w: int, carrier: bool = True) -> int:
    """Fixed IDAT byte length for an HxW RGB image (content-independent).

    Carrier band geometries use the measured table; anything else (or
    ``carrier=False``) uses a bound no zlib output can exceed."""
    if carrier and h == w and h in IDAT_CEILING:
        return IDAT_CEILING[h]
    raw = h * (w * 3 + 1)
    return raw + (raw >> 12) + (raw >> 14) + (raw >> 25) + 64   # >= zlib worst case


def _padded_zlib(raw: bytes, target: int) -> bytes:
    c = zlib.compressobj(PNG_ZLEVEL, zlib.DEFLATED, 15, 9, zlib.Z_DEFAULT_STRATEGY)
    body = c.compress(raw) + c.flush(zlib.Z_SYNC_FLUSH)        # byte-aligned, stream still open
    room = target - len(body) - 4                               # 4 = Adler-32
    for tl in sorted(_DEFLATE_TAILS):
        if tl <= room and (room - tl) % 5 == 0:
            return (body + _EMPTY_STORED * ((room - tl) // 5) + _DEFLATE_TAILS[tl]
                    + struct.pack(">I", zlib.adler32(raw) & 0xFFFFFFFF))
    raise ValueError("compressed image (%d B) exceeds its fixed IDAT ceiling (%d B)"
                     % (len(body) + 6, target))


def _png_chunk(tag: bytes, data: bytes) -> bytes:
    return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data) & 0xFFFFFFFF)


def _to_png(img: np.ndarray, carrier: bool = True) -> bytes:
    img = np.ascontiguousarray(img, np.uint8)
    h, w = int(img.shape[0]), int(img.shape[1])
    a = img.reshape(h, w * 3).astype(np.int16)
    filt = np.empty((h, w * 3 + 1), np.uint8)
    filt[:, 0] = PNG_FILTER
    filt[:, 1:4] = a[:, :3]
    filt[:, 4:] = (a[:, 3:] - a[:, :-3]) & 0xFF
    idat = _padded_zlib(filt.tobytes(), idat_ceiling(h, w, carrier))
    return (b"\x89PNG\r\n\x1a\n"
            + _png_chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0))
            + _png_chunk(b"IDAT", idat) + _png_chunk(b"IEND", b""))


def _largest_band_fitting(module: int, bits: int, flags: int, border: bool) -> int:
    best = -1
    for band in range(N_BANDS):
        if _geometry_ok(band_total_size(band), module, bits, flags, border)[0]:
            best = band
    return best


def _geometry_ok(n: int, module: int, bits: int, flags: int, border: bool):
    """Arithmetic-only capacity check (no ECC, no arrays). Returns (ok, side_px)."""
    nsyms = -(-rs.coded_len(n, NSYM) * 8 // bits)
    side = _capacity_side(nsyms, bits, flags) * module + (2 * BORDER_PX if border else 0)
    return side <= MAX_DIM and side * side <= MAX_PIXELS, side


def encode_image(blob: bytes, path: str | None = None, module: int = DEFAULT_MODULE,
                 noise: int = DEFAULT_NOISE, verify: bool = True, bits: int = DEFAULT_BITS,
                 border: bool = True, seed: bytes | None = None,
                 chaff: bool = True, skeleton: bool = True, procedural_bg: bool = False,
                 chromatic: bool = False, pyramid: bool = False, operators: bool = False,
                 deterministic: bool = False, require_band: bool = False) -> bytes:
    """Encode opaque ciphertext bytes into a PNG. Returns PNG bytes; writes `path` if given.
    Raises ValueError for bad parameters or if self-verification fails."""
    blob = bytes(blob)
    if require_band:   # RSXC v1: exactly one opaque blob whose length is a band total
        check_band_blob(blob)
    if not 3 <= module <= 64:
        raise ValueError("module size must be 3..64")
    if not 0 <= noise <= 200:
        raise ValueError("noise must be 0..200")
    if noise > max_safe_noise(module):
        raise ValueError("noise=%d too high (max safe %d)" % (noise, max_safe_noise(module)))
    if bits not in (1, 2, 3):
        raise ValueError("bits must be 1..3")
    if len(blob) > 0xFFFFFFFF:
        raise ValueError("payload too large")
    if seed is None:
        if deterministic and not (len(blob) >= 41 and blob[:3] == b"RSX"):
            seed = hashlib.sha256(b"rsx deterministic seed" + blob).digest()[:16]
        else:
            seed = header_seed(blob)
    if len(seed) != 16:
        raise ValueError("seed must be 16 bytes")
    flags = (F_CHAFF if chaff else 0) | (F_SKEL if skeleton else 0) | (F_BG if procedural_bg else 0) \
        | (F_CHROMA if chromatic else 0) | (F_PYR if pyramid else 0) | (F_OPS if operators else 0) \
        | (F_DET if deterministic else 0)
    ok, side = _geometry_ok(len(blob), module, bits, flags, border)   # before any ECC / allocation
    if not ok:
        best = _largest_band_fitting(module, bits, flags, border)
        raise ValueError(
            "payload of %d B needs a %dx%d px image at module=%d bits=%d (limit %d px per side, %d px);"
            " the largest band that fits at module=%d is band %d (%d B). Larger bands are not"
            " supported at this module size yet."
            % (len(blob), side, side, module, bits, MAX_DIM, MAX_PIXELS, module, best,
               band_total_size(best) if best >= 0 else 0))
    last = None
    for _ in range(1 if deterministic else 3):  # deterministic: identical bytes, so no re-draw  # fresh urandom noise each attempt
        png = _to_png(_render(blob, module, noise, bits, border, seed, flags))
        if not verify:
            break
        try:
            if decode_image(png) == blob:
                break
        except ValueError as e:
            last = e
    else:
        raise ValueError("self-verify failed (%s); raise module or lower noise/bits" % last)
    if path:
        with open(path, "wb") as f:
            f.write(png)
    return png


# ---------------------------------------------------------------- decode
def _load(path_or_bytes) -> np.ndarray:
    if isinstance(path_or_bytes, (bytes, bytearray, memoryview)):
        data = bytes(path_or_bytes)
    else:
        with open(path_or_bytes, "rb") as f:
            data = f.read()
    if data[:8] != b"\x89PNG\r\n\x1a\n":
        raise ValueError("not a PNG")
    import warnings
    _BombErr = getattr(Image, "DecompressionBombError", None)
    _BombWarn = getattr(Image, "DecompressionBombWarning", None)
    try:
        with warnings.catch_warnings():
            if _BombWarn is not None:
                warnings.simplefilter("error", _BombWarn)
            im = Image.open(io.BytesIO(data), formats=["PNG"])
            w, h = im.size
            if w > MAX_DIM or h > MAX_DIM or w * h > MAX_PIXELS:
                raise ValueError("image too large")
            im.load()
            return np.asarray(im.convert("RGB"))
    except ValueError:
        raise
    except Exception as e:  # Pillow errors, bombs, truncation, zlib errors
        if (_BombErr is not None and isinstance(e, _BombErr)) or (
                _BombWarn is not None and isinstance(e, _BombWarn)) or (
                "DecompressionBomb" in type(e).__name__):
            raise ValueError("image too large") from None
        raise ValueError("unreadable PNG: %s" % type(e).__name__) from None


SEARCH_PX = 4            # alignment search radius (px) around each candidate origin
ERASE_THRESH = (0.15, 0.3)          # confidence_to_erasures thresholds
ERASE_BUDGETS = (8, 16, 24)         # then: lowest-confidence bytes per codeword


def _extract(red: np.ndarray, oy: int, ox: int, n: int, fill: np.ndarray | float):
    """n x n window of `red` with top-left (oy, ox); out-of-image pixels taken from `fill`.
    Returns (window, valid_mask)."""
    H, W = red.shape
    if isinstance(fill, np.ndarray):
        out = fill.astype(np.float32).copy()
    else:
        out = np.full((n, n), fill, np.float32)
    valid = np.zeros((n, n), bool)
    y0, x0 = max(0, oy), max(0, ox)
    y1, x1 = min(H, oy + n), min(W, ox + n)
    if y1 > y0 and x1 > x0:
        out[y0 - oy:y1 - oy, x0 - ox:x1 - ox] = red[y0:y1, x0:x1]
        valid[y0 - oy:y1 - oy, x0 - ox:x1 - ox] = True
    return out, valid


def _header_rows(S: int) -> int:
    return -(-HDR_MODULES // S)


_HEADER_PROBES = [0]   # deterministic work counter (sum of probe module pitch) read by StepBudget


def _header_resid(red, oy, ox, m, S):
    _HEADER_PROBES[0] += m   # probe work grows with module pitch (px)
    rows = _header_rows(S)
    n = S * m
    g = _GLOSS_CACHE.get((n, rows * m))
    if g is None:
        g = _GLOSS_CACHE.setdefault((n, rows * m), _gloss(n, n, rows * m))
    win = _extract_rows(red, oy, ox, rows * m, n, HB)  # missing pixels -> residual ~0
    return _sample(win - g - HB, S, m, rows)[:HDR_MODULES]


_GLOSS_CACHE: dict = {}


def _extract_rows(red, oy, ox, h, w, fill):
    H, W = red.shape
    out = np.full((h, w), fill, np.float32)
    y0, x0, y1, x1 = max(0, oy), max(0, ox), min(H, oy + h), min(W, ox + w)
    if y1 > y0 and x1 > x0:
        out[y0 - oy:y1 - oy, x0 - ox:x1 - ox] = red[y0:y1, x0:x1]
    return out


def _try_header_at(red, oy, ox, m, S):
    r = _header_resid(red, oy, ox, m, S)
    try:
        h, _ = rs.decode_interleaved(np.packbits((r > 0).astype(np.uint8)).tobytes(), HDR_LEN, HDR_NSYM)
    except rs.RSError:
        return None
    if struct.unpack(">I", h[-4:])[0] != zlib.crc32(h[:-4]):
        return None
    f = _HDR.unpack(h[:-4])
    if f[0] != MAGIC or f[1] != VERSION or f[2] != m or f[9] != S:
        return None
    if f[8] > MAX_HEADER_LENGTH:  # L2: forged / absurd payload length
        return None
    return dict(module=m, bits=f[3], border=f[4], A=f[5] / 4.0, nsym=f[6], seed=f[7],
                length=f[8], side=S, flags=f[10], pcrc=f[11], oy=oy, ox=ox)


def _header_score(red, oy, ox, m, S):
    """Cheap alignment score: header modules sit at ±HA on a flat base, so |r| is
    uniform when aligned and smeared when not."""
    a = np.abs(_header_resid(red, oy, ox, m, S))
    return float(a.mean() / (a.std() + 0.25))


def _core_bbox(red: np.ndarray):
    """Border-detect: core columns/rows have red median ~150-200, the brand frame < 60."""
    cm = np.median(red, axis=0) > 100
    rm = np.median(red, axis=1) > 100
    if not cm.any() or not rm.any():
        return None
    xs, ys = np.nonzero(cm)[0], np.nonzero(rm)[0]
    return ys[0], ys[-1] + 1, xs[0], xs[-1] + 1


def _geometry_candidates(red: np.ndarray, fast: bool = False):
    """Yield (oy, ox, m, S) guesses, most likely first. Tolerates a few px of
    crop/pad on any side and small shifts."""
    H, W = red.shape
    order = [DEFAULT_MODULE] + [m for m in range(3, 65) if m != DEFAULT_MODULE]
    if fast:  # geometric-fallback passes: common module sizes only, bbox-anchored first
        order = [DEFAULT_MODULE] + [m for m in (4, 6, 3, 8, 12) if m != DEFAULT_MODULE]
    seen = set()
    bb = _core_bbox(red)
    groups = []
    if bb is not None:
        y0, y1, x0, x1 = bb
        ny, nx = y1 - y0, x1 - x0
        for m in order:
            for S in {int(round(max(ny, nx) / m)) + d for d in (-1, 0, 1)}:
                if S < MIN_SIDE or abs(S * m - max(ny, nx)) > SEARCH_PX:
                    continue
                n = S * m
                anchors = {(y0, x0), (y1 - n, x0), (y0, x1 - n), (y1 - n, x1 - n)}
                groups.append((m, S, anchors, 1))
    for b in (BORDER_PX, 0):
        for m in order:
            for S in {int(round((min(H, W) - 2 * b) / m)) + d for d in (0, 1)}:
                if S < MIN_SIDE or abs(S * m + 2 * b - max(H, W)) > 2 * SEARCH_PX + 2:
                    continue
                groups.append((m, S, {(b, b)}, SEARCH_PX))
    for m, S, anchors, rad in groups:
        exact = [(ay, ax) for ay, ax in anchors]
        for oy, ox in exact:
            if (oy, ox, m, S) not in seen:
                seen.add((oy, ox, m, S))
                yield oy, ox, m, S
        # local search ranked by the cheap score; RS-try the best few
        cand = []
        for ay, ax in anchors:
            for dy in range(-rad, rad + 1):
                for dx in range(-rad, rad + 1):
                    k = (ay + dy, ax + dx, m, S)
                    if k not in seen:
                        seen.add(k)
                        cand.append(k)
        if cand:
            sc = [(_header_score(red, oy, ox, mm, SS), (oy, ox, mm, SS)) for oy, ox, mm, SS in cand]
            sc.sort(key=lambda t: -t[0])
            for _, k in sc[:4]:
                yield k


def _find_header(red: np.ndarray, fast: bool = False):
    H, W = red.shape
    if min(H, W) < MIN_SIDE * 3 - 2 * SEARCH_PX:
        raise ValueError("image too small for an RSX visual carrier")
    for oy, ox, m, S in _geometry_candidates(red, fast=fast):
        h = _try_header_at(red, oy, ox, m, S)
        if h:
            return h
    raise _NoHeader("no RSX visual header found")


def decode_image(path_or_bytes, predecode=None) -> bytes:
    """Decode a PNG made by encode_image back to the opaque ciphertext bytes.

    `predecode`, if given, is called as ``predecode(rgb, hints) -> (rgb, hints)`` on the
    loaded HxWx3 uint8 image before any decoding (e.g. a caller-side clean-up step).
    Fallback chain: normal decode -> bounded geometry search -> damage_recover.recover
    (if that optional module is installed).
    Raises ValueError on any malformed / damaged / foreign input."""
    try:
        return _decode(path_or_bytes, predecode)
    except _NoHeader as e:
        # M2: never leak the internal _NoHeader type across the public API.
        raise ValueError(str(e) or "no RSX visual header found") from None
    except ValueError:
        raise
    except Exception as e:
        raise ValueError("decode failed: %s" % type(e).__name__) from None


GEOM_ANGLES = (90, 180, 270)
GEOM_SCALES = (0.95, 1.05, 0.9, 1.1)


GEOM_BUDGET_S = 1.6  # within TOTAL_DECODE_BUDGET_S; remainder for recover


def _scale_guesses(img: np.ndarray):
    """Coarse-to-fine scale hypotheses (observed/true). The brand border gives a direct
    estimate (left/top frame width vs BORDER_PX); then a small fixed ladder."""
    out = []
    bb = _core_bbox(img[..., 0].astype(np.float32))
    if bb is not None and bb[0] > 0 and bb[2] > 0:
        est = (bb[0] + bb[2]) / (2.0 * BORDER_PX)
        if 0.8 <= est <= 1.25 and abs(est - 1) > 0.02:
            out += [est, est - 0.01, est + 0.01, est - 0.02, est + 0.02]
    out += [s for s in GEOM_SCALES if all(abs(s - o) > 0.005 for o in out)]
    return out



def _carrier_signal(rgb: np.ndarray) -> bool:
    """True when the raster looks like a bordered RSX visual carrier (M1 gate).

    Requires a bright red core surrounded by a darker brand frame. Plain gray /
    noise fields must return False so non-carriers skip recover.
    """
    red = rgb[..., 0].astype(np.float32)
    bb = _core_bbox(red)
    if bb is None:
        return False
    y0, y1, x0, x1 = bb
    H, W = red.shape
    if y0 < 4 or x0 < 4 or (H - y1) < 4 or (W - x1) < 4:
        return False
    frame = np.concatenate([
        red[:y0].reshape(-1), red[y1:].reshape(-1),
        red[:, :x0].reshape(-1), red[:, x1:].reshape(-1),
    ])
    core = red[y0:y1, x0:x1]
    if frame.size < 16 or core.size < 256:
        return False
    return float(np.median(frame)) < 80.0 and float(np.median(core)) > 120.0

def _damage_recover():
    """Optional damage-recovery stage; absent today (stub guard)."""
    try:
        from . import damage_recover  # type: ignore
    except ImportError:
        return None
    return getattr(damage_recover, "recover", None)


# Step budget (primary limiter; deterministic, load-independent; C++ parity).
# One unit ~= 45 ms of idle work (calibrated 2026-10-19 on the 8-core box). Cost of an attempt on a raster of P megapixels:
#   decode attempt (fast or full):   STEP_DECODE_BASE + STEP_DECODE_PER_MP * P
#   Wiener deconvolution:            STEP_WIENER_PER_MP * P
#   resample / rotate / gamma prep:  STEP_PREP_BASE + STEP_PREP_PER_MP * P
# Units are charged before an attempt; an attempt that would exceed the cap is not started.
STEP_BUDGET_UNITS = 64.0
STEP_GEOM_UNITS = 12.0          # rescale-stage sub-cap (from its start), inside STEP_BUDGET_UNITS
STEP_RECOVER_RESERVE = 28.0     # geometry may not start an attempt that eats into this
STEP_DECODE_BASE = 1.4
STEP_DECODE_PER_MP = 4.0
STEP_WIENER_PER_MP = 9.0
STEP_PREP_BASE = 0.5
STEP_PREP_PER_MP = 0.5
STEP_PER_HEADER_PROBE = 0.00025 # per module-px of each _header_resid call, charged after the fact


class StepBudget:
    """Deterministic work-unit budget shared by geometry, blur ladder and recover."""

    def __init__(self, cap: float = STEP_BUDGET_UNITS):
        self.cap = float(cap)
        self.used = 0.0
        self._probes = _HEADER_PROBES[0]

    def _sync(self) -> None:
        # Header-search work is data-dependent but deterministic: count it as done.
        n = _HEADER_PROBES[0]
        self.used += (n - self._probes) * STEP_PER_HEADER_PROBE
        self._probes = n

    @staticmethod
    def mp(shape) -> float:
        return float(shape[0]) * float(shape[1]) / 1e6

    def charge(self, units: float, sub_cap: float | None = None) -> bool:
        self._sync()
        lim = self.cap if sub_cap is None else min(self.cap, sub_cap)
        if self.used + units > lim:
            return False
        self.used += units
        return True

    def decode(self, shape, sub_cap: float | None = None) -> bool:
        return self.charge(STEP_DECODE_BASE + STEP_DECODE_PER_MP * self.mp(shape), sub_cap)

    def wiener(self, shape) -> bool:
        return self.charge(STEP_WIENER_PER_MP * self.mp(shape))

    def prep(self, shape, sub_cap: float | None = None) -> bool:
        return self.charge(STEP_PREP_BASE + STEP_PREP_PER_MP * self.mp(shape), sub_cap)


def _wall_scale() -> float:
    """TEST HARNESS ONLY: RSX_TEST_BUDGET_SCALE stretches the outer wall-clock safety
    cap so loaded CI machines hit the step budget, not the wall. Default 1.0 (production).
    It never changes STEP_* constants, so the attempt set is identical."""
    import os
    try:
        v = float(os.environ.get("RSX_TEST_BUDGET_SCALE", "1.0"))
    except ValueError:
        return 1.0
    return min(max(v, 1.0), 50.0)


# M1: one shared wall for geometry search + blur-undo ladder + damage_recover.
TOTAL_DECODE_BUDGET_S = 3.0
DECODE_TAIL_S = 0.4
RECOVER_BUDGET_S = 2.5          # soft cap when no shared deadline is passed
BLUR_UNDO_MAX_STEPS = 2


def _blur_undo_ladder(img: np.ndarray, deadline: float | None = None,
                      steps: "StepBudget | None" = None):
    """Wiener undo of external GaussianBlur (Pillow radius ~1.0). Format-unchanged.
    Limited by the step budget; the wall deadline is only an outer safety cap."""
    import time
    undo = getattr(dm, "wiener_deconv", None)
    sigmas = list(getattr(dm, "BLUR_UNDO_SIGMAS", (0.70, 0.85)))
    if undo is None:
        return None
    sb = steps if steps is not None else StepBudget()
    t_end = deadline if deadline is not None else (time.monotonic() + RECOVER_BUDGET_S * _wall_scale())
    large = max(img.shape[:2]) >= 1200
    if max(img.shape[:2]) < 600:
        sigmas += [1.5]   # heavier blur (radius ~1.5+); cheap on small rasters
    max_steps = BLUR_UNDO_MAX_STEPS + (1 if len(sigmas) > BLUR_UNDO_MAX_STEPS else 0)
    for sg in sigmas[:max_steps]:
        if time.monotonic() >= t_end or not sb.wiener(img.shape):
            break
        try:
            cand = undo(img, float(sg))
        except Exception:
            continue
        if not large:
            if not sb.decode(img.shape):
                break
            try:
                return _decode_arr(cand, fast=True)
            except ValueError:
                pass
        if time.monotonic() >= t_end or not sb.decode(img.shape):
            break
        try:
            return _decode_arr(cand, fast=False)
        except ValueError:
            continue
    return None


def _decode(path_or_bytes, predecode=None) -> bytes:
    import time
    # Stages share deadline; DECODE_TAIL_S is reserved for the last attempt in flight.
    # Outer wall-clock safety cap; StepBudget is the primary (deterministic) limiter.
    deadline = time.monotonic() + (TOTAL_DECODE_BUDGET_S - DECODE_TAIL_S) * _wall_scale()
    steps = StepBudget()
    img = _load(path_or_bytes)
    hints: dict = {}
    if predecode is not None:
        out = predecode(img, hints)
        if not (isinstance(out, tuple) and len(out) == 2):
            raise ValueError("predecode must return (rgb, hints)")
        img, hints = out
        img = np.asarray(img)
        if img.dtype != np.uint8 or img.ndim != 3 or img.shape[2] != 3:
            raise ValueError("predecode must return HxWx3 uint8")
        hints = dict(hints or {})
    try:
        return _geom_chain(img, deadline=deadline, steps=steps)
    except _NoHeader:
        # M1: no header. Skip blur ladder. Recover only if a carrier-like core exists.
        if not _carrier_signal(img):
            raise
        if time.monotonic() >= deadline:
            raise
        hints["deadline"] = deadline
        hints["steps"] = steps
        hints["blur_undo_tried"] = True
        rec = _damage_recover()
        if rec is None:
            raise
        img2, hints = rec(img, hints)
        if hints.get("recover", "none") == "none":
            raise  # nothing verified: do not spend a full decode past the deadline
        return _decode_arr(np.asarray(img2, np.uint8))
    except ValueError as err:
        # Header found but ECC failed — blur undo then recover, same deadline.
        if time.monotonic() < deadline:
            got = _blur_undo_ladder(img, deadline=deadline, steps=steps)
            if got is not None:
                return got
        hints["deadline"] = deadline
        hints["steps"] = steps
        hints["blur_undo_tried"] = True
        rec = _damage_recover()
        if rec is None:
            raise
        try:
            img2, hints = rec(img, hints)
            if hints.get("recover", "none") == "none":
                raise err
            return _decode_arr(np.asarray(img2, np.uint8))
        except ValueError:
            raise err from None


def _geom_chain(img: np.ndarray, deadline: float | None = None,
                steps: "StepBudget | None" = None) -> bytes:
    sb = steps if steps is not None else StepBudget()
    sb.decode(img.shape)                           # axis-aligned attempt is always run
    try:
        return _decode_arr(img)                     # axis-aligned first (fast path)
    except _NoHeader as first:   # no header on axis-aligned pass -> try geometry
        err = first
    # Geometric fallback: rot90 x3, then coarse-to-fine rescale. Limited by the step
    # budget (STEP_GEOM_UNITS); the wall clock is only an outer safety cap.
    import time
    t_end = deadline if deadline is not None else (time.monotonic() + GEOM_BUDGET_S * _wall_scale())
    t_end = min(t_end, time.monotonic() + GEOM_BUDGET_S * _wall_scale())
    # rot90 hypotheses are limited by the total cap only; rescale ones by the geometry
    # sub-cap, measured from where the rescale stage starts.
    geom_lim = sb.cap - STEP_RECOVER_RESERVE   # recover always keeps its reserve
    for ang in GEOM_ANGLES:
        if time.monotonic() > t_end or not sb.decode(img.shape, geom_lim):
            raise err
        try:
            return _decode_arr(np.ascontiguousarray(np.rot90(img, k=ang // 90)), fast=True)
        except ValueError:
            pass
    H, W = img.shape[:2]
    sb._sync()
    geom_cap = min(sb.used + STEP_GEOM_UNITS, geom_lim)
    for sc in _scale_guesses(img):
        nw, nh = int(round(W / sc)), int(round(H / sc))
        if nw * nh > MAX_PIXELS or min(nw, nh) < 16:
            continue
        if time.monotonic() > t_end:
            break
        if not (sb.prep(img.shape, geom_cap) and sb.decode((nh, nw), geom_cap)):
            break
        rs_img = np.asarray(Image.fromarray(img).resize((nw, nh), Image.BICUBIC))
        try:
            return _decode_arr(rs_img, fast=True)
        except ValueError:
            pass
    raise err


def decode_rgb_once(rgb: np.ndarray, fast: bool = True) -> bytes:
    """Stable internal entry: one decode attempt on an HxWx3 uint8 array, no fallback chain.
    Used by damage_recover to verify candidates without recursion."""
    return _decode_arr(np.ascontiguousarray(rgb), fast=fast)


def _decode_arr(img: np.ndarray, fast: bool = False) -> bytes:
    red = img[..., 0].astype(np.float32)
    h = _find_header(red, fast=fast)
    m, S, bits, nsym = h["module"], h["side"], h["bits"], h["nsym"]
    if bits not in (1, 2, 3) or nsym != NSYM:
        raise ValueError("unsupported visual parameters")
    clen = rs.coded_len(h["length"], nsym)
    nsyms = -(-clen * 8 // bits)
    kvis = visual_key(h["seed"])
    flags = h["flags"]
    if flags & ~ALL_FLAGS:
        raise ValueError("unsupported visual flags")
    lay = _Layout(kvis, S, m, bits, nsyms, flags)
    if not flags & F_SKEL:
        pl = dm.pilot_layout(kvis, S, S, lay.npilot, lay.L, prng=_ks)
        if not (np.array_equal(pl["indices"], lay.pilots) and np.array_equal(pl["levels"], lay.pilot_lv)):
            raise ValueError("pilot layout mismatch")
    A = h["A"]
    L = lay.L
    n = S * m
    carrier = dm.blur(lay.red_static(n), lay.sigma) + lay.post(n)

    # fine alignment: skeleton via locate_with_skeleton (when present) proposes an
    # origin; keyed pilots arbitrate between it and integer ±1 px around the header origin
    pe = _offsets(lay.pilot_lv, L, A)
    best = None
    shifts = [(0, 0)] + [(dy, dx) for dy in (-1, 0, 1) for dx in (-1, 0, 1) if (dy, dx) != (0, 0)]
    if len(lay.skel):
        win0, _ = _extract(red, h["oy"], h["ox"], n, 0.0)
        loc = sd.locate_with_skeleton(win0, m, S, S, (lay.skel // S, lay.skel % S), lay.sigma,
                                      search_px=2.0, step=1.0)
        sk = (int(round(loc["origin_y"])), int(round(loc["origin_x"])))
        if sk not in shifts:
            shifts.append(sk)
    for dy, dx in shifts:
            win, valid = _extract(red, h["oy"] + dy, h["ox"] + dx, n, carrier)
            rr = dm.sample_modules(win - carrier, dm.Grid(0, 0, m, S, S), mode="centre")[lay.pilots]
            M = np.stack([pe, np.ones_like(pe)], 1)
            (g_, o_), *_ = np.linalg.lstsq(M, rr, rcond=None)
            err = float(np.mean((rr - (g_ * pe + o_)) ** 2)) - 0.01 * g_
            if best is None or err < best[0]:
                best = (err, win, valid, dy, dx)
    _, win, valid, sdy, sdx = best
    resid = win - carrier
    grid = dm.Grid(0, 0, m, S, S)
    lo, hi = _window(m)
    missing = ~valid.reshape(S, m, S, m)[:, lo:hi, :, lo:hi].all(axis=(1, 3)).reshape(-1)

    c0 = float(dm.sample_modules(dm.blur(_tile(np.eye(1, 9, 4).reshape(-1), 3, m), lay.sigma),
                                 dm.Grid(0, 0, m, 3, 3), mode="centre")[4])
    sample = _ct.sample_modules_ct if CT_DECODE else dm.sample_modules
    isi = _ct.cancel_isi_ct if CT_DECODE else dm.cancel_isi
    r = sample(resid, grid, mode="centre")
    okp = ~missing[lay.pilots]
    gain, o = dm.fit_pilots(r[lay.pilots][okp], _offsets(lay.pilot_lv[okp], L, A) * c0)
    _, HA = _params(m, bits)
    step = gain * c0 * A

    def zpos(x):
        return ((x - o) / step + (L - 1)) / 2  # constellation coordinate 0..L-1

    def slice_levels(x):
        return np.clip(np.rint(zpos(x)), 0, L - 1).astype(np.int32)

    lv_all = slice_levels(r)
    lv_all[lay.pilots] = lay.pilot_lv
    pin_i = np.concatenate([lay.pilots, lay.skel]).astype(np.int64)
    pin_l = np.concatenate([lay.pilot_lv, lay.skel_lv if len(lay.skel) else np.zeros(0, np.int32)])
    lv_all[pin_i] = pin_l
    cleaned = isi(r, lv_all, grid, lay.sigma, gain, A, L, passes=2, offset=o,
                            pilot_indices=pin_i, pilot_levels=pin_l,
                            header_amp=HA, header_bits=(r[:HDR_MODULES] > o))
    zall = zpos(cleaned)
    cmap = _cmap.confidence_map(zall, L, missing=missing)          # full raster [0,1]
    cmap = np.where(((zall < 0) | (zall > L - 1)) & ~missing, 1.0, cmap).astype(np.float32)
    if flags & F_CHROMA:   # chromatic parity -> mismatching checks demote their neighbours
        tx_hat = np.clip(np.rint(zall), 0, L - 1).astype(np.int32)
        tx_hat[:HDR_MODULES] = np.where(r[:HDR_MODULES] > o, L - 1, 0)
        tx_hat[pin_i] = pin_l
        img_al, _ = _extract(img[..., 1].astype(np.float32), h["oy"] + sdy, h["ox"] + sdx, n, 0.0), None
        gwin = img_al[0]
        bwin = _extract(img[..., 2].astype(np.float32), h["oy"] + sdy, h["ox"] + sdx, n, 0.0)[0]
        tex = lay.gb_tex(n)
        gl = _gloss(n, n)
        gs = sample(gwin - (26 + tex + 0.6 * gl), grid, mode="centre")
        bs = sample(bwin - (34 + 0.85 * tex + 0.8 * gl), grid, mode="centre")
        cl = lay.chroma_layout()
        chk = _chroma.check_parity(tx_hat, gs, bs, cl)
        nb = cl["neighbors"][chk["mismatches"]].reshape(-1)
        nb = nb[nb >= 0]
        cmap[nb] = np.minimum(cmap[nb], 0.1)
    conf = cmap[lay.data]
    zd = zall[lay.data]
    syms = lay.tx(lay.data, np.clip(np.rint(zd), 0, L - 1).astype(np.int32))   # undo keyed polarity
    coded = _syms_to_bytes(syms, bits, clen)

    # per-byte confidence = weakest symbol touching the byte; missing modules -> -1
    sc = np.where(missing[lay.data], -1.0, conf).astype(np.float32)
    bitc = np.repeat(sc, bits)[:clen * 8]
    if bitc.size < clen * 8:
        bitc = np.concatenate([bitc, np.ones(clen * 8 - bitc.size, np.float32)])
    bytec = bitc.reshape(clen, 8).min(1)
    ncw, _k = rs.plan(h["length"], nsym)
    cwi = np.arange(clen) % ncw

    def erasures(budget):
        """Lowest-confidence `budget` bytes per codeword (+ all missing, capped at nsym)."""
        out = []
        for c in range(ncw):
            idx = np.nonzero(cwi == c)[0]
            o_ = idx[np.argsort(bytec[idx], kind="stable")]
            miss = o_[bytec[o_] < 0]
            take = max(budget, len(miss))
            out.extend(o_[:min(take, nsym - 8)].tolist())   # keep >=8 parity for detection
        return out

    # erasure ladder: plain -> missing -> confidence thresholds -> per-codeword budgets
    dmiss = missing[lay.data]
    ladder = [[], sd.confidence_to_erasures(conf, bits, thresh=-1.0, missing=dmiss).tolist()]
    ladder += [_cmap.erasures_from_map(cmap, bits, thresh=t, data_indices=lay.data).tolist()
               for t in ERASE_THRESH]
    ladder += [erasures(bu) for bu in ERASE_BUDGETS]
    last, tried = None, set()
    for er in ladder:
        key = tuple(er)
        if key in tried:
            continue
        tried.add(key)
        try:
            data, _ = rs.decode_interleaved(coded, h["length"], nsym, erasures=er)
            if struct.pack(">I", zlib.crc32(data))[1:] != h["pcrc"]:
                last = rs.RSError("payload CRC mismatch (RS miscorrection rejected)")
                continue
            return data
        except rs.RSError as ex:
            last = ex
    raise ValueError("ECC failure: %s" % last)


# ---------------------------------------------------------------- compat helpers
def encode(data: bytes, noise: int = DEFAULT_NOISE, module: int = DEFAULT_MODULE, **kw) -> bytes:
    return encode_image(data, None, module=module, noise=noise, **kw)


def decode(png) -> bytes:
    return decode_image(png)


def write_png_rgb(width: int, height: int, rgb: bytes) -> bytes:
    arr = np.frombuffer(bytes(rgb), np.uint8).reshape(height, width, 3)
    return _to_png(arr, carrier=False)


def read_png_rgb(data: bytes) -> tuple[int, int, bytes]:
    a = _load(data)
    return a.shape[1], a.shape[0], a.tobytes()
