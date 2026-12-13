# Visual carrier: spread-spectrum helpers (package-local).
"""spread-spectrum (DSSS) layer for module soft scores / residual fields.

Each symbol is spread over ``chips_per_symbol`` (cps) consecutive chips,
multiplied by a keyed ±1 chip sequence derived from ``seed`` (use K_vis).
Despreading is a fixed-size reshape + multiply + mean, so its work does not
depend on the data or the key (constant-shape numpy ops, no branches).

Tradeoff: processing gain ≈ 10*log10(cps) dB in SNR per symbol, at the cost of
1/cps capacity. At equal *per-chip* amplitude, cps=8 cuts SER by orders of
magnitude (see test_spread_spectrum). At equal *total* energy per symbol there
is no gain on AWGN; the win is robustness to local damage/narrowband
structure and making the stamped field look like keyed noise.

API: chip_sequence, spread, despread, symbols_to_bipolar, DEFAULTS_SS.
"""
from __future__ import annotations

import os
import sys

import numpy as np

_HERE = os.path.dirname(os.path.abspath(__file__))
if _HERE not in sys.path:
    sys.path.insert(0, _HERE)

try:
    from decode_math import default_prng as _prng
except Exception:  # pragma: no cover - standalone fallback
    import hashlib

    def _prng(seed: bytes, label: bytes, n: int) -> np.ndarray:
        out = bytearray()
        i = 0
        while len(out) < n:
            out += hashlib.sha256(bytes(seed) + bytes(label) + i.to_bytes(4, "big")).digest()
            i += 1
        return np.frombuffer(bytes(out[:n]), dtype=np.uint8).copy()

__all__ = ["chip_sequence", "symbols_to_bipolar", "spread", "despread", "DEFAULTS_SS"]

DEFAULTS_SS = {
    "chips_per_symbol": 8,   # 9 dB processing gain; use 16 for robust mode
    "amp_frac": 0.5,         # chip amplitude as a fraction of level half-spacing A
    "label": b"rsx ss",
}


def chip_sequence(seed: bytes, length: int, label: bytes = b"rsx ss") -> np.ndarray:
    """Keyed ±1 float32 chips: bit 0 of each SHA-256-counter byte → {-1,+1}."""
    n = int(length)
    if n < 0:
        raise ValueError("length must be >= 0")
    raw = _prng(bytes(seed), bytes(label), n)
    return (2.0 * (raw & 1).astype(np.float32) - 1.0).astype(np.float32)


def symbols_to_bipolar(symbols: np.ndarray) -> np.ndarray:
    """bool/int {0,1} → ±1; floats pass through unchanged (soft levels)."""
    s = np.asarray(symbols)
    if s.dtype == bool or np.issubdtype(s.dtype, np.integer):
        return (2.0 * s.astype(np.float32) - 1.0).astype(np.float32)
    return s.astype(np.float32)


def spread(symbols: np.ndarray, chips_per_symbol: int, seed: bytes,
           *, label: bytes = b"rsx ss") -> np.ndarray:
    """Baseband chips (unit amplitude) of length len(symbols)*cps.

    Bits (bool/int) map to ±1; float inputs are treated as bipolar soft
    levels. Multiply by your amplitude (e.g. amp_frac*A) before stamping.
    """
    cps = int(chips_per_symbol)
    if cps < 1:
        raise ValueError("chips_per_symbol must be >= 1")
    b = symbols_to_bipolar(symbols).reshape(-1)
    chips = chip_sequence(seed, b.size * cps, label)
    return (np.repeat(b, cps) * chips).astype(np.float32)


def despread(samples: np.ndarray, chips_per_symbol: int, seed: bytes,
             *, label: bytes = b"rsx ss") -> np.ndarray:
    """Correlate with the keyed chips → soft symbols (mean over each symbol).

    Output ≈ amplitude*bipolar_symbol + noise/sqrt(cps). Sign = hard bit;
    |value| is the matched-filter score usable by confidence_map. Trailing
    samples that don't fill a symbol are ignored (fixed shape, no branches
    on content).
    """
    cps = int(chips_per_symbol)
    if cps < 1:
        raise ValueError("chips_per_symbol must be >= 1")
    x = np.asarray(samples, dtype=np.float32).reshape(-1)
    n = x.size // cps
    x = x[: n * cps]
    chips = chip_sequence(seed, n * cps, label)
    return (x * chips).reshape(n, cps).mean(axis=1).astype(np.float32)
