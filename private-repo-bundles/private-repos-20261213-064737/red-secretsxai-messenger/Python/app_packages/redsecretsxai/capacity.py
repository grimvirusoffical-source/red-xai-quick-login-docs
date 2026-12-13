"""Capacity calculator + auto image sizing (Python reference).

Mirrors the framing of the *current* redsecretsxai/_image.py. Constants are read from it at
import time when it can be imported, with the v2 defaults as fallback:
  coded = RS-interleaved(payload, nsym) ; nsyms = ceil(coded*8 / bits)
  data modules available on an S x S grid: nd - max(32, nd//40), nd = S*S - HDR_MODULES
  image side px = S*module + 2*border

API
  PROFILES, get_profile(name, allow_gated=False) -> Profile
  required_side_modules(payload_len, bits, nsym) -> int
  image_size(payload_len, module, bits, nsym, border=True) -> (w, h)   # px
  max_payload(side_px, module, bits, nsym, border=True) -> int        # bytes; -1 if geometry invalid
  plan(payload_len, profile="original") -> Plan                       # auto sizing
  capacity_table(profile, sizes) -> list[Plan]
Errors: ValueError for bad params, gated profiles, or payloads exceeding the image limits.
"""
from __future__ import annotations
import importlib, os, sys, types
from dataclasses import dataclass, asdict

_ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def _load_ref():
    if _ROOT not in sys.path:
        sys.path.insert(0, _ROOT)
    try:
        import redsecretsxai._image as im
        from redsecretsxai import rs
        return im, rs
    except ImportError:
        try:
            if "redsecretsxai" not in sys.modules:
                pkg = types.ModuleType("redsecretsxai"); pkg.__path__ = [os.path.join(_ROOT, "redsecretsxai")]
                sys.modules["redsecretsxai"] = pkg
            return importlib.import_module("redsecretsxai._image"), importlib.import_module("redsecretsxai.rs")
        except Exception:
            return None, importlib.import_module("redsecretsxai.rs")


_im, _rs = _load_ref()
NSYM = getattr(_im, "NSYM", 32)
HDR_MODULES = getattr(_im, "HDR_MODULES", 512)
MIN_SIDE = getattr(_im, "MIN_SIDE", 32)
BORDER_PX = getattr(_im, "BORDER_PX", 10)
MAX_DIM = getattr(_im, "MAX_DIM", 20_000)
MAX_PIXELS = getattr(_im, "MAX_PIXELS", 80_000_000)


@dataclass(frozen=True)
class Profile:
    name: str
    enabled: bool
    module: int
    bits: int
    nsym: int
    noise: int
    border: bool
    note: str


PROFILES = {
    "original": Profile("Original PNG", True, getattr(_im, "DEFAULT_MODULE", 5), getattr(_im, "DEFAULT_BITS", 2),
                        NSYM, getattr(_im, "DEFAULT_NOISE", 30), True,
                        "Lossless PNG file transfer only (email/drive/USB)."),
    "screenshot": Profile("Screenshot", False, 8, 1, NSYM, 30, True,
                          "GATED: needs lab evidence for display scaling/resampling + re-encode."),
    "print": Profile("Print", False, 12, 1, NSYM, 30, True,
                     "GATED: needs lab evidence for print/scan (blur, noise, scale, rotation)."),
}


def get_profile(name: str, allow_gated: bool = False) -> Profile:
    p = PROFILES.get(name.lower())
    if p is None:
        raise ValueError("unknown profile %r (have %s)" % (name, ", ".join(PROFILES)))
    if not p.enabled and not allow_gated:
        raise ValueError("profile %r is gated off pending robustness lab results" % p.name)
    return p


def _check(module, bits, nsym):
    if not 3 <= module <= 64: raise ValueError("module must be 3..64")
    if bits not in (1, 2, 3): raise ValueError("bits must be 1..3")
    if not 1 <= nsym <= 254: raise ValueError("nsym must be 1..254")


DEFAULT_FLAGS = getattr(_im, "DEFAULT_FLAGS", 0)
_n_skel = getattr(_im, "_n_skel", None)   # v2.1 red-X skeleton modules (depends on S, flags)


def _avail(S: int, flags: int | None = None) -> int:
    nd = S * S - HDR_MODULES
    if nd <= 0:
        return -1
    sk = _n_skel(S, DEFAULT_FLAGS if flags is None else flags) if _n_skel else 0
    return nd - max(32, nd // 40) - sk


def nsyms_for(payload_len: int, bits: int, nsym: int) -> int:
    return -(-_rs.coded_len(payload_len, nsym) * 8 // bits)


def required_side_modules(payload_len: int, bits: int, nsym: int = NSYM) -> int:
    if payload_len < 0: raise ValueError("negative payload")
    need = nsyms_for(payload_len, bits, nsym)
    # closed-form start then step (avail is monotone in S)
    S = max(MIN_SIDE, int((need + HDR_MODULES) ** 0.5) - 1)
    while _avail(S) < need:
        S += 1
    while S > MIN_SIDE and _avail(S - 1) >= need:
        S -= 1
    return S


def image_size(payload_len: int, module: int, bits: int, nsym: int = NSYM, border: bool = True) -> tuple[int, int]:
    _check(module, bits, nsym)
    side = required_side_modules(payload_len, bits, nsym) * module + (2 * BORDER_PX if border else 0)
    if side > MAX_DIM or side * side > MAX_PIXELS:
        raise ValueError("payload %d B does not fit at module=%d bits=%d (needs %d px side)" % (payload_len, module, bits, side))
    return side, side


def max_payload(side_px: int, module: int, bits: int, nsym: int = NSYM, border: bool = True) -> int:
    """Largest payload (bytes) whose image fits in a side_px x side_px square (-1 if none)."""
    _check(module, bits, nsym)
    S = (side_px - (2 * BORDER_PX if border else 0)) // module
    if S < MIN_SIDE:
        return -1
    cap = _avail(S)
    lo, hi = 0, cap * bits // 8 + 1          # payload <= raw symbol capacity
    if nsyms_for(0, bits, nsym) > cap:
        return -1
    while lo < hi:                            # largest L with nsyms_for(L) <= cap
        mid = (lo + hi + 1) // 2
        if nsyms_for(mid, bits, nsym) <= cap: lo = mid
        else: hi = mid - 1
    return lo


@dataclass
class Plan:
    profile: str
    payload: int
    module: int
    bits: int
    nsym: int
    coded_bytes: int
    data_modules: int
    side_modules: int
    width: int
    height: int
    pixels: int
    max_payload_same_size: int
    efficiency: float          # payload bits per image pixel

    def asdict(self): return asdict(self)


def plan(payload_len: int, profile: str | Profile = "original", allow_gated: bool = False) -> Plan:
    p = profile if isinstance(profile, Profile) else get_profile(profile, allow_gated)
    if not p.enabled and not allow_gated:
        raise ValueError("profile %r is gated off" % p.name)
    w, h = image_size(payload_len, p.module, p.bits, p.nsym, p.border)
    S = required_side_modules(payload_len, p.bits, p.nsym)
    return Plan(p.name, payload_len, p.module, p.bits, p.nsym, _rs.coded_len(payload_len, p.nsym),
                nsyms_for(payload_len, p.bits, p.nsym), S, w, h, w * h,
                max_payload(w, p.module, p.bits, p.nsym, p.border), round(payload_len * 8 / (w * h), 4))


def capacity_table(profile: str | Profile = "original", sizes=(64, 1024, 16384, 65536), allow_gated=False):
    return [plan(n, profile, allow_gated) for n in sizes]


if __name__ == "__main__":
    for name in PROFILES:
        for n in (64, 1024, 16384, 65536):
            try:
                print(plan(n, name, allow_gated=True))
            except ValueError as e:
                print(name, n, "->", e)
