"""Small in-tree Reed-Solomon codec over GF(2^8) (poly 0x11D, fcr=0, generator alpha=2).

Vectorised (numpy) systematic encoding and syndrome computation across many
codewords at once; Berlekamp-Massey / Chien / Forney error correction in pure
Python, run only for codewords whose syndromes are non-zero.

Layout helpers split a message into equal shortened codewords and interleave
them byte-wise so a burst of local image damage is spread over all codewords.
"""
from __future__ import annotations
import numpy as np

PRIM = 0x11D
EXP = [0] * 512
LOG = [0] * 256
_x = 1
for _i in range(255):
    EXP[_i] = _x
    LOG[_x] = _i
    _x <<= 1
    if _x & 0x100:
        _x ^= PRIM
for _i in range(255, 512):
    EXP[_i] = EXP[_i - 255]
EXP_NP = np.array(EXP, dtype=np.int32)
LOG_NP = np.array(LOG, dtype=np.int32)
# full 256x256 GF multiplication table: one fancy-index per vector multiply
_ii = np.arange(256)
MUL_NP = np.where((_ii[:, None] == 0) | (_ii[None, :] == 0), 0,
                  EXP_NP[(LOG_NP[_ii][:, None] + LOG_NP[_ii][None, :]) % 255]).astype(np.int32)
del _ii


class RSError(ValueError):
    pass


def gf_mul(a: int, b: int) -> int:
    if a == 0 or b == 0:
        return 0
    return EXP[LOG[a] + LOG[b]]


def gf_inv(a: int) -> int:
    if a == 0:
        raise ZeroDivisionError
    return EXP[255 - LOG[a]]


def _vmul(a: np.ndarray, b) -> np.ndarray:
    """Element-wise GF multiply (numpy int arrays)."""
    return MUL_NP[np.asarray(a, dtype=np.intp), np.asarray(b, dtype=np.intp)]


_GEN_CACHE: dict[int, list[int]] = {}


def _check_nsym(nsym: int) -> None:
    if not isinstance(nsym, (int, np.integer)) or not 1 <= nsym <= 254:
        raise RSError("nsym must be 1..254 (codeword length is limited to 255)")


def generator(nsym: int) -> list[int]:
    _check_nsym(nsym)
    g = _GEN_CACHE.get(nsym)
    if g is None:
        g = [1]
        for i in range(nsym):
            # g *= (x - alpha^i)
            ng = [0] * (len(g) + 1)
            for j, c in enumerate(g):
                ng[j] ^= c
                ng[j + 1] ^= gf_mul(c, EXP[i])
            g = ng
        _GEN_CACHE[nsym] = g
    return g


def encode_blocks(msgs: np.ndarray, nsym: int) -> np.ndarray:
    """msgs: (ncw, k) uint8 -> (ncw, k+nsym) systematic codewords."""
    msgs = np.asarray(msgs, dtype=np.int32)
    ncw, k = msgs.shape
    gen = np.array(generator(nsym)[1:], dtype=np.int32)  # leading coeff 1 dropped
    rem = np.zeros((ncw, nsym), dtype=np.int32)
    for i in range(k):
        fb = msgs[:, i] ^ rem[:, 0]
        rem = np.concatenate([rem[:, 1:], np.zeros((ncw, 1), np.int32)], axis=1)
        rem ^= _vmul(fb[:, None], gen[None, :])
    return np.concatenate([msgs, rem], axis=1).astype(np.uint8)


def syndromes(cws: np.ndarray, nsym: int) -> np.ndarray:
    """(ncw, n) -> (ncw, nsym) syndromes S_j = c(alpha^j)."""
    cws = np.asarray(cws, dtype=np.int32)
    ncw, n = cws.shape
    alph = np.array([EXP[j] for j in range(nsym)], dtype=np.int32)
    s = np.zeros((ncw, nsym), dtype=np.int32)
    for i in range(n):
        s = _vmul(s, alph[None, :]) ^ cws[:, i:i + 1]
    return s


def _poly_eval(p: list[int], x: int) -> int:
    # p highest degree first
    y = p[0]
    for c in p[1:]:
        y = gf_mul(y, x) ^ c
    return y


def correct(cw: list[int], synd: list[int], nsym: int, erase_pos=None) -> list[int]:
    """Correct one codeword (list, highest-degree coefficient first) given its syndromes.
    `erase_pos`: optional known-bad positions (index from left). Corrects e errors and
    v erasures whenever 2e + v <= nsym."""
    n = len(cw)
    erase_pos = sorted(set(int(p) for p in (erase_pos or ())))
    v = len(erase_pos)
    if v > nsym:
        raise RSError("too many erasures")
    if any(not 0 <= p < n for p in erase_pos):
        raise RSError("erasure position out of range")
    # erasure locator Gamma(x) = prod (1 - X_j x), lowest degree first
    G = [1]
    for p in erase_pos:
        X = EXP[n - 1 - p]
        ng = G + [0]
        for j in range(len(G)):
            ng[j + 1] ^= gf_mul(G[j], X)
        G = ng
    # Berlekamp-Massey seeded with Gamma -> errata locator (lowest degree first)
    C = G + [0] * (nsym + 1 - len(G))
    B = C[:]
    L, m, b = v, 1, 1
    for i in range(v, nsym):
        d = synd[i]
        for j in range(1, L + 1):
            d ^= gf_mul(C[j], synd[i - j])
        if d == 0:
            m += 1
            continue
        coef = gf_mul(d, gf_inv(b))
        T = C[:]
        for j in range(nsym + 1 - m):
            C[j + m] ^= gf_mul(coef, B[j])
        if 2 * L <= i + v:
            L, B, b, m = i + 1 - L + v, T, d, 1
        else:
            m += 1
    C = C[:L + 1]
    if L == 0 or 2 * (L - v) + v > nsym:
        raise RSError("too many errors")
    # Chien search: position p (index from left) has locator X = alpha^(n-1-p)
    errpos = []
    for p in range(n):
        xinv = EXP[(255 - (n - 1 - p)) % 255]
        v = 0
        for j in range(L, -1, -1):
            v = gf_mul(v, xinv) ^ C[j]
        if v == 0:
            errpos.append(p)
    if len(errpos) != L:
        raise RSError("locator roots mismatch")
    # Forney (fcr = 0): Omega = S(x)*Lambda(x) mod x^nsym
    omega = [0] * nsym
    for i in range(nsym):
        acc = 0
        for j in range(min(i, L) + 1):
            acc ^= gf_mul(C[j], synd[i - j])
        omega[i] = acc
    out = list(cw)
    for p in errpos:
        e = n - 1 - p
        X = EXP[e]
        xinv = gf_inv(X)
        num = 0
        for i in range(nsym - 1, -1, -1):
            num = gf_mul(num, xinv) ^ omega[i]
        den = 0  # Lambda'(xinv): odd terms
        for j in range(1, L + 1, 2):
            den ^= gf_mul(C[j], EXP[(LOG[xinv] * (j - 1)) % 255]) if xinv else 0
        if den == 0:
            raise RSError("forney div0")
        # fcr=0 => magnitude = X * Omega(Xinv)/Lambda'(Xinv)
        mag = gf_mul(X, gf_mul(num, gf_inv(den)))
        out[p] ^= mag
    return out


def plan(length: int, nsym: int, kmax: int | None = None) -> tuple[int, int]:
    """Return (ncw, k) for `length` data bytes with `nsym` parity per codeword."""
    _check_nsym(nsym)
    if length < 0:
        raise RSError("negative length")
    if kmax is None:
        kmax = 255 - nsym
    if not 1 <= kmax <= 255 - nsym:
        raise RSError("kmax must be 1..255-nsym")
    ncw = max(1, -(-length // kmax))
    k = max(1, -(-length // ncw))
    return ncw, k


def encode_interleaved(data: bytes, nsym: int) -> bytes:
    ncw, k = plan(len(data), nsym)
    buf = np.zeros(ncw * k, np.uint8)
    buf[:len(data)] = np.frombuffer(data, np.uint8)
    cws = encode_blocks(buf.reshape(ncw, k), nsym)       # (ncw, n)
    return cws.T.copy().tobytes()                         # byte i of every cw, then i+1 ...


def coded_len(length: int, nsym: int) -> int:
    ncw, k = plan(length, nsym)
    return ncw * (k + nsym)


def decode_interleaved(coded: bytes, length: int, nsym: int, erasures=None) -> tuple[bytes, int]:
    """Returns (data, number_of_corrected_bytes). Raises RSError if uncorrectable.
    `erasures`: optional iterable of byte offsets into `coded` known to be unreliable."""
    ncw, k = plan(length, nsym)
    n = k + nsym
    if len(coded) < ncw * n:
        raise RSError("short codeword stream")
    cws = np.frombuffer(coded[:ncw * n], np.uint8).reshape(n, ncw).T.copy()
    S = syndromes(cws, nsym)
    er: dict[int, list[int]] = {}
    for off in (erasures or ()):
        off = int(off)
        if 0 <= off < ncw * n:
            er.setdefault(off % ncw, []).append(off // ncw)
    bad = np.nonzero(S.any(axis=1))[0]
    fixed = 0
    for r in bad:
        row = cws[r].tolist()
        new = correct(row, S[r].tolist(), nsym, er.get(int(r)))
        chk = syndromes(np.array([new]), nsym)
        if chk.any():
            raise RSError("correction failed")
        fixed += sum(1 for a, b in zip(row, new) if a != b)
        cws[r] = new
    return cws[:, :k].reshape(-1)[:length].tobytes(), fixed
