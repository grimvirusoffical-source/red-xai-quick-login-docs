"""Red-SecretsXAI multi-image package framing (RXFC v2, v1 readable) — encode/decode helpers.

Copyright Red-XAI LLC / the Red-XAI team.

Splits ONE opaque sealed blob into chunk blobs; each chunk blob is what gets
passed to the public ``encode_image``.  Integrity framing only — authenticity
comes from the outer seal.  Never decrypts.

Matches the multi-image package framing (RXFC):
v2 (default, 60-byte header with a SHA-256 package digest) and v1
(28-byte header, still readable).  Shared unpack bounds are enforced before
any elimination.

Public API
----------
pack, unpack, wrap_chunk, unwrap_chunk,
encode_chunks, decode_and_reassemble,
write_package, read_package,
lt_neighbors, HEADER_LEN, MAGIC, SCHEME_SPLIT, SCHEME_FOUNTAIN
"""
from __future__ import annotations

import hashlib
import os
import struct
import zlib
from pathlib import Path
from typing import Iterable, Sequence, Union

from ._image import decode_image, encode_image

__all__ = [
    "MAGIC", "VERSION", "VERSION_V1", "HEADER_LEN", "HEADER_LEN_V1",
    "SCHEME_SPLIT", "SCHEME_FOUNTAIN",
    "MAX_K", "MAX_SYM_LEN", "MAX_CHUNKS", "MAX_WORK", "MAX_DUP_RETRIES",
    "package_digest", "chunk_cap", "check_bounds",
    "crc16_ccitt", "lt_neighbors",
    "wrap_chunk", "unwrap_chunk",
    "pack", "unpack",
    "encode_chunks", "decode_and_reassemble",
    "write_package", "read_package",
]

MAGIC = b"RXFC"
VERSION = 2            # default for pack / wrap_chunk
VERSION_V1 = 1
HEADER_LEN = 60        # v2
HEADER_LEN_V1 = 28
SCHEME_SPLIT = 0
SCHEME_FOUNTAIN = 1

# v1 header (big-endian):
# 0 magic 4 | 4 ver 1 | 5 scheme 1 | 6 pkg_id 8 | 14 k u16 | 16 idx u32 |
# 20 sym_len u16 | 22 total u32 | 26 hcrc u16
_HDR = struct.Struct(">4sBB8sHIHIH")  # 28
assert _HDR.size == HEADER_LEN_V1
# v2 header: same fields, 32-byte digest after total, hcrc over bytes 0..57
_HDR2 = struct.Struct(">4sBB8sHIHI32sH")  # 60
assert _HDR2.size == HEADER_LEN

# Shared unpack bounds (checked before any elimination).
MAX_K = 2048          # with k * chunks <= 2^22 and chunks >= k, 2048 is the largest usable k
MAX_SYM_LEN = 65535
MAX_CHUNKS = 16384
MAX_WORK = 1 << 22          # k * chunks considered
MAX_DUP_RETRIES = 8         # alternate duplicate combinations on digest mismatch


def package_digest(pkg_id: bytes, total: int, blob: bytes) -> bytes:
    """SHA-256(b"RXFC2" || pkg_id || total u32 BE || blob).  Integrity only."""
    return hashlib.sha256(b"RXFC2" + bytes(pkg_id) + struct.pack(">I", int(total)) + bytes(blob)).digest()


def chunk_cap(k: int) -> int:
    """Max chunks considered for a package with ``k`` source symbols."""
    return min(4 * int(k) + 64, MAX_CHUNKS)


def check_bounds(k: int, sym_len: int, total: int, n_chunks: int = 0) -> None:
    """Shared pre-elimination bounds.  Raises ValueError."""
    k, sym_len, total = int(k), int(sym_len), int(total)
    if not 1 <= k <= MAX_K:
        raise ValueError("k out of bounds (1..%d)" % MAX_K)
    if not 1 <= sym_len <= MAX_SYM_LEN:
        raise ValueError("sym_len out of bounds (1..%d)" % MAX_SYM_LEN)
    if not (k - 1) * sym_len < total <= k * sym_len:
        raise ValueError("inconsistent k/sym_len/total")
    if k * int(n_chunks) > MAX_WORK:
        raise ValueError("package work bound exceeded")

PathLike = Union[str, Path]


# ---------------------------------------------------------------- CRC-16/CCITT-FALSE
def crc16_ccitt(data: bytes) -> int:
    """CRC-16/CCITT-FALSE: poly 0x1021, init 0xFFFF, refin/refout false, xorout 0."""
    crc = 0xFFFF
    for b in data:
        crc ^= b << 8
        for _ in range(8):
            if crc & 0x8000:
                crc = ((crc << 1) ^ 0x1021) & 0xFFFF
            else:
                crc = (crc << 1) & 0xFFFF
    return crc


# ---------------------------------------------------------------- LT neighbour set
def lt_neighbors(k: int, idx: int) -> list[int]:
    """Deterministic neighbour indices for a fountain repair symbol.

    Seeded only by ``(k, idx)`` via SHA-256 so encoders and decoders agree.
    Degree is chosen from a truncated robust-soliton-ish table (1..min(8,k)).
    """
    k = int(k)
    idx = int(idx)
    if k < 1:
        raise ValueError("k must be >= 1")
    if idx < k:
        return [idx]  # source symbols "depend" only on themselves
    # Degree table: prefer small degrees for peelability.
    # Use first byte of digest to pick degree.
    material = hashlib.sha256(b"RXFC-LT|" + k.to_bytes(2, "big") + idx.to_bytes(4, "big")).digest()
    max_d = min(8, k)
    # map to degrees with bias toward 2,3
    prefs = [1, 2, 2, 2, 3, 3, 3, 4, 4, 5, 6, 7, 8]
    prefs = [d for d in prefs if d <= max_d]
    deg = prefs[material[0] % len(prefs)]
    # Sample `deg` distinct indices from 0..k-1 without replacement.
    chosen: list[int] = []
    # Expand stream
    stream = bytearray(material)
    counter = 1
    while len(chosen) < deg:
        while len(stream) < 4:
            stream.extend(hashlib.sha256(material + counter.to_bytes(4, "big")).digest())
            counter += 1
        v = int.from_bytes(bytes(stream[:4]), "big")
        del stream[:4]
        j = v % k
        if j not in chosen:
            chosen.append(j)
    return sorted(chosen)


def _xor_bytes(parts: Sequence[bytes]) -> bytes:
    if not parts:
        raise ValueError("empty XOR")
    out = bytearray(parts[0])
    for p in parts[1:]:
        if len(p) != len(out):
            raise ValueError("XOR length mismatch")
        for i, b in enumerate(p):
            out[i] ^= b
    return bytes(out)


# ---------------------------------------------------------------- wrap / unwrap
def wrap_chunk(
    payload: bytes,
    *,
    scheme: int,
    pkg_id: bytes,
    k: int,
    idx: int,
    sym_len: int,
    total: int,
    digest: bytes | None = None,
    version: int = VERSION,
) -> bytes:
    """Build one RXFC chunk blob (header + payload + CRC-32).  v2 needs ``digest``."""
    if len(pkg_id) != 8:
        raise ValueError("pkg_id must be 8 bytes")
    if not (0 <= int(scheme) <= 255):
        raise ValueError("scheme out of range")
    if not (1 <= int(k) <= 65535):
        raise ValueError("k out of range")
    if not (0 <= int(sym_len) <= 65535):
        raise ValueError("sym_len out of range")
    if len(payload) != int(sym_len):
        raise ValueError("payload length must equal sym_len")
    version = int(version)
    if version == VERSION_V1:
        hdr = _HDR.pack(MAGIC, VERSION_V1, int(scheme), bytes(pkg_id),
                        int(k), int(idx), int(sym_len), int(total), 0)[:26]
    elif version == VERSION:
        if digest is None or len(digest) != 32:
            raise ValueError("v2 chunk needs a 32-byte digest")
        hdr = _HDR2.pack(MAGIC, VERSION, int(scheme), bytes(pkg_id),
                         int(k), int(idx), int(sym_len), int(total), bytes(digest), 0)[:58]
    else:
        raise ValueError("unsupported RXFC version")
    body = hdr + struct.pack(">H", crc16_ccitt(hdr)) + payload
    return body + struct.pack(">I", zlib.crc32(body) & 0xFFFFFFFF)


def unwrap_chunk(blob: bytes) -> dict:
    """Parse and verify one RXFC chunk (v1 or v2).  Raises ValueError on any fault.

    v1 results carry ``digest=None`` (integrity of the whole package is then
    unchecked beyond per-chunk CRCs).
    """
    b = bytes(blob)
    if len(b) < 5 + 4:
        raise ValueError("chunk too short")
    if b[:4] != MAGIC:
        raise ValueError("bad RXFC magic")
    ver = b[4]
    if ver == VERSION:
        hl = HEADER_LEN
        if len(b) < hl + 4:
            raise ValueError("chunk too short")
        _m, _v, scheme, pkg_id, k, idx, sym_len, total, digest, hcrc = _HDR2.unpack(b[:hl])
    elif ver == VERSION_V1:
        hl = HEADER_LEN_V1
        if len(b) < hl + 4:
            raise ValueError("chunk too short")
        _m, _v, scheme, pkg_id, k, idx, sym_len, total, hcrc = _HDR.unpack(b[:hl])
        digest = None
    else:
        raise ValueError("unsupported RXFC version")
    if crc16_ccitt(b[:hl - 2]) != hcrc:
        raise ValueError("header CRC mismatch")
    if len(b) != hl + sym_len + 4:
        raise ValueError("chunk length mismatch")
    if (zlib.crc32(b[:-4]) & 0xFFFFFFFF) != struct.unpack(">I", b[-4:])[0]:
        raise ValueError("payload CRC mismatch")
    return {
        "version": int(ver),
        "scheme": int(scheme),
        "pkg_id": bytes(pkg_id),
        "k": int(k),
        "idx": int(idx),
        "sym_len": int(sym_len),
        "total": int(total),
        "digest": None if digest is None else bytes(digest),
        "payload": b[hl:hl + sym_len],
    }


# ---------------------------------------------------------------- pack / unpack
def _source_symbols(blob: bytes, k: int) -> tuple[list[bytes], int]:
    """Pad blob to k * sym_len and split.  Returns (symbols, sym_len)."""
    total = len(blob)
    if k < 1:
        raise ValueError("k must be >= 1")
    sym_len = (total + k - 1) // k if total > 0 else 1
    if sym_len > 65535:
        raise ValueError("symbol too large; increase k")
    padded = bytes(blob) + b"\0" * (k * sym_len - total)
    return [padded[i * sym_len:(i + 1) * sym_len] for i in range(k)], sym_len


def pack(blob: bytes, k: int, n: int, scheme: int = SCHEME_SPLIT,
         *, pkg_id: bytes | None = None, version: int = VERSION) -> list[bytes]:
    """Emit ``n`` RXFC chunk blobs covering ``blob``.

    Parameters
    ----------
    blob : opaque sealed ciphertext (never decrypted here)
    k : number of source symbols
    n : total symbols emitted (must be >= k; for scheme 1, n-k are repair)
    scheme : 0 = plain split (n must equal k), 1 = systematic LT fountain
    pkg_id : optional 8-byte package id (default: os.urandom(8))
    version : 2 (default, with package digest) or 1 (legacy)
    """
    blob = bytes(blob)
    k = int(k)
    n = int(n)
    scheme = int(scheme)
    if scheme not in (SCHEME_SPLIT, SCHEME_FOUNTAIN):
        raise ValueError("scheme must be 0 (split) or 1 (fountain)")
    if n < k:
        raise ValueError("n must be >= k")
    if scheme == SCHEME_SPLIT and n != k:
        raise ValueError("plain split requires n == k")
    if pkg_id is None:
        pkg_id = os.urandom(8)
    if len(pkg_id) != 8:
        raise ValueError("pkg_id must be 8 bytes")

    symbols, sym_len = _source_symbols(blob, k)
    total = len(blob)
    check_bounds(k, sym_len, total, n)
    if n > chunk_cap(k):
        raise ValueError("n exceeds chunk cap min(4k+64, %d)" % MAX_CHUNKS)
    digest = package_digest(pkg_id, total, blob) if int(version) == VERSION else None
    out: list[bytes] = []
    for idx in range(n):
        if idx < k:
            payload = symbols[idx]
        else:
            # repair: XOR of lt_neighbors
            neigh = lt_neighbors(k, idx)
            payload = _xor_bytes([symbols[j] for j in neigh])
        out.append(wrap_chunk(
            payload, scheme=scheme, pkg_id=pkg_id, k=k, idx=idx,
            sym_len=sym_len, total=total, digest=digest, version=version,
        ))
    return out


def _solve_fountain(k: int, sym_len: int, equations: list[tuple[list[int], bytes]]) -> list[bytes] | None:
    """GF(2) Gaussian elimination.  Each equation is (neighbour_indices, rhs_bytes).

    Returns list of k source symbols, or None if under-determined / singular.
    Shared bounds are enforced first (ValueError), before any elimination.
    """
    if not 1 <= int(k) <= MAX_K or not 1 <= int(sym_len) <= MAX_SYM_LEN:
        raise ValueError("fountain bounds exceeded")
    if len(equations) > chunk_cap(k) + int(k) or int(k) * len(equations) > MAX_WORK + int(k) * int(k):
        raise ValueError("fountain work bound exceeded")
    # Work over each byte independently via bit-matrix on symbols is heavy;
    # instead treat each symbol as a vector in GF(2)^ (8*sym_len) but XOR whole
    # bytes at once — same as GF(2) on the bit vector.
    eqs = [(list(neis), bytearray(rhs)) for neis, rhs in equations]
    # Augment: we want matrix A (m x k) over GF(2) with RHS vectors.
    # Represent each row as a bitset (int) of width k + the RHS bytes.
    rows: list[tuple[int, bytearray]] = []
    for neis, rhs in eqs:
        mask = 0
        for j in neis:
            mask |= 1 << j
        rows.append((mask, rhs))

    # Elimination
    pivot_for_col = [-1] * k
    for col in range(k):
        piv = None
        for r, (mask, _) in enumerate(rows):
            if mask & (1 << col):
                # Prefer rows not already used as pivots for earlier cols
                if all(pivot_for_col[c] != r for c in range(col)):
                    piv = r
                    break
        if piv is None:
            continue
        pivot_for_col[col] = piv
        piv_mask, piv_rhs = rows[piv]
        for r, (mask, rhs) in enumerate(rows):
            if r == piv:
                continue
            if mask & (1 << col):
                rows[r] = (mask ^ piv_mask, bytearray(a ^ b for a, b in zip(rhs, piv_rhs)))

    # Back-substitute into symbols
    symbols: list[bytes | None] = [None] * k
    # Process columns from high to low
    for col in range(k - 1, -1, -1):
        piv = pivot_for_col[col]
        if piv < 0:
            return None
        mask, rhs = rows[piv]
        # Remove known symbols
        val = bytearray(rhs)
        remaining = mask
        remaining &= ~(1 << col)
        ok = True
        bit = 0
        tmp = remaining
        while tmp:
            if tmp & 1:
                if symbols[bit] is None:
                    ok = False
                    break
                s = symbols[bit]
                for i in range(sym_len):
                    val[i] ^= s[i]
            tmp >>= 1
            bit += 1
        if not ok:
            return None
        # Row should only have this column left
        if remaining != 0:
            # Try again after more are known — schedule another pass
            symbols[col] = None  # mark unresolved for now
            # Actually do multi-pass:
            pass
        symbols[col] = bytes(val)

    # Multi-pass fill for residual dependencies
    for _ in range(k + 1):
        progress = False
        for col in range(k):
            piv = pivot_for_col[col]
            if piv < 0:
                return None
            mask, rhs = rows[piv]
            val = bytearray(rhs)
            unknown = False
            for j in range(k):
                if mask & (1 << j):
                    if j == col:
                        continue
                    if symbols[j] is None:
                        unknown = True
                        break
                    s = symbols[j]
                    for i in range(sym_len):
                        val[i] ^= s[i]
            if unknown:
                continue
            new = bytes(val)
            if symbols[col] != new:
                symbols[col] = new
                progress = True
        if all(s is not None for s in symbols):
            break
        if not progress:
            return None
    if any(s is None for s in symbols):
        return None
    return [s for s in symbols]  # type: ignore[misc]


def _reassemble(scheme: int, k: int, sym_len: int, total: int,
                by_idx: dict[int, bytes]) -> bytes:
    if scheme == SCHEME_SPLIT:
        if any(i >= k for i in by_idx):
            raise ValueError("split chunk idx >= k")
        missing = [i for i in range(k) if i not in by_idx]
        if missing:
            raise ValueError("missing source symbol(s): %s" % missing[:8])
        return b"".join(by_idx[i] for i in range(k))[:total]
    if scheme != SCHEME_FOUNTAIN:
        raise ValueError("unknown scheme")
    equations = [([i] if i < k else lt_neighbors(k, i), pl) for i, pl in by_idx.items()]
    solved = _solve_fountain(k, sym_len, equations)
    if solved is None:
        raise ValueError("cannot resolve fountain set")
    return b"".join(solved)[:total]


def _unpack_group(group: list[dict]) -> bytes:
    p0 = group[0]
    k, sym_len, total, scheme = p0["k"], p0["sym_len"], p0["total"], p0["scheme"]
    check_bounds(k, sym_len, total)
    group = group[:chunk_cap(k)]                     # extras dropped, never processed
    check_bounds(k, sym_len, total, len(group))
    copies: dict[int, list[bytes]] = {}
    for p in group:
        lst = copies.setdefault(p["idx"], [])
        if p["payload"] not in lst:
            lst.append(p["payload"])
    first = {i: v[0] for i, v in copies.items()}
    if p0["version"] == VERSION_V1:                  # no package digest: keep-first
        return _reassemble(scheme, k, sym_len, total, first)
    digest = p0["digest"]
    out = _reassemble(scheme, k, sym_len, total, first)
    if package_digest(p0["pkg_id"], total, out) == digest:
        return out
    dups = [(i, v) for i, v in sorted(copies.items()) if len(v) > 1]
    tried = 0
    if dups:
        import itertools
        for combo in itertools.product(*[range(len(v)) for _, v in dups]):
            if not any(combo):
                continue                              # that is the first choice
            if tried >= MAX_DUP_RETRIES:
                break
            tried += 1
            choice = dict(first)
            for (i, v), c in zip(dups, combo):
                choice[i] = v[c]
            try:
                out = _reassemble(scheme, k, sym_len, total, choice)
            except ValueError:
                continue
            if package_digest(p0["pkg_id"], total, out) == digest:
                return out
    raise ValueError("package digest mismatch")


def unpack(chunks: Sequence[bytes]) -> bytes:
    """Reassemble the original blob from RXFC chunk blobs.  Fail closed.

    v2: chunks are grouped by (version, scheme, pkg_id, k, sym_len, total,
    digest); groups never merge.  The largest group that reassembles to its
    digest wins.  v1 packages must be homogeneous (no digest to arbitrate).
    """
    if not chunks:
        raise ValueError("no chunks")
    parsed = [unwrap_chunk(c) for c in list(chunks)[:MAX_CHUNKS]]
    groups: dict[tuple, list[dict]] = {}
    for p in parsed:
        key = (p["version"], p["scheme"], p["pkg_id"], p["k"], p["sym_len"], p["total"], p["digest"])
        groups.setdefault(key, []).append(p)
    if any(key[0] == VERSION_V1 for key in groups) and len(groups) > 1:
        raise ValueError("mismatched package parameters")
    last: Exception | None = None
    for key in sorted(groups, key=lambda kk: -len(groups[kk])):
        try:
            return _unpack_group(groups[key])
        except ValueError as e:
            last = e
    raise ValueError(str(last) if last else "cannot unpack")


# ---------------------------------------------------------------- PNG helpers
def encode_chunks(
    blob: bytes,
    k: int,
    n: int,
    scheme: int = SCHEME_SPLIT,
    *,
    pkg_id: bytes | None = None,
    **encode_params,
) -> list[bytes]:
    """``pack`` then ``encode_image`` each chunk → list of PNG bytes."""
    chunks = pack(blob, k, n, scheme, pkg_id=pkg_id)
    return [encode_image(c, **encode_params) for c in chunks]


def decode_and_reassemble(pngs: Sequence[bytes]) -> bytes:
    """``decode_image`` each PNG, then ``unpack`` the chunk blobs."""
    chunks = [decode_image(p) for p in pngs]
    return unpack(chunks)


def write_package(dir_or_prefix: PathLike, pngs: Sequence[bytes],
                  *, stem: str = "part") -> list[Path]:
    """Write PNGs as ``{dir}/{stem}_{i:04d}.png`` or ``{prefix}_{i:04d}.png``."""
    p = Path(dir_or_prefix)
    if p.suffix.lower() == ".png" or (not p.exists() and not p.suffix and "%" not in str(p)):
        # Treat as directory if it exists as dir or has no suffix
        pass
    if p.exists() and p.is_dir():
        base_dir, prefix = p, stem
    elif str(p).endswith(('/', '\\')) or (not p.suffix):
        base_dir, prefix = p, stem
        base_dir.mkdir(parents=True, exist_ok=True)
    else:
        base_dir, prefix = p.parent, p.name
        base_dir.mkdir(parents=True, exist_ok=True)
    paths = []
    for i, png in enumerate(pngs):
        out = base_dir / ("%s_%04d.png" % (prefix, i))
        out.write_bytes(png)
        paths.append(out)
    return paths


def read_package(dir_or_glob: PathLike) -> list[bytes]:
    """Read ``*_XXXX.png`` from a directory (sorted) or a glob pattern."""
    p = Path(dir_or_glob)
    if p.is_dir():
        files = sorted(p.glob("*.png"))
    else:
        files = sorted(Path().glob(str(p)) if "*" in str(p) else [p])
    if not files:
        raise ValueError("no PNG files found")
    return [f.read_bytes() for f in files]
