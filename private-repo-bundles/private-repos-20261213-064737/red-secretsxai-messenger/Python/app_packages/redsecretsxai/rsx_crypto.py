"""rsx_crypto: from-scratch crypto core for Red-SecretsXAI.
No hashlib/hmac/secrets/zlib/crypto libs. Only os.urandom, struct, sys, time.
Primitives: SHA-256 (FIPS 180-4), HMAC-SHA256 (RFC 2104), PBKDF2-HMAC-SHA256 (RFC 8018),
ChaCha20 (RFC 8439), CRC32 (IEEE, reflected 0xEDB88320). seal()/open_() = encrypt-then-MAC.
Run `python3 rsx_crypto.py` for self-test."""
import os, struct, sys, time

# ---------------- SHA-256 ----------------
_K = [
0x428a2f98,0x71374491,0xb5c0fbcf,0xe9b5dba5,0x3956c25b,0x59f111f1,0x923f82a4,0xab1c5ed5,
0xd807aa98,0x12835b01,0x243185be,0x550c7dc3,0x72be5d74,0x80deb1fe,0x9bdc06a7,0xc19bf174,
0xe49b69c1,0xefbe4786,0x0fc19dc6,0x240ca1cc,0x2de92c6f,0x4a7484aa,0x5cb0a9dc,0x76f988da,
0x983e5152,0xa831c66d,0xb00327c8,0xbf597fc7,0xc6e00bf3,0xd5a79147,0x06ca6351,0x14292967,
0x27b70a85,0x2e1b2138,0x4d2c6dfc,0x53380d13,0x650a7354,0x766a0abb,0x81c2c92e,0x92722c85,
0xa2bfe8a1,0xa81a664b,0xc24b8b70,0xc76c51a3,0xd192e819,0xd6990624,0xf40e3585,0x106aa070,
0x19a4c116,0x1e376c08,0x2748774c,0x34b0bcb5,0x391c0cb3,0x4ed8aa4a,0x5b9cca4f,0x682e6ff3,
0x748f82ee,0x78a5636f,0x84c87814,0x8cc70208,0x90befffa,0xa4506ceb,0xbef9a3f7,0xc67178f2]
_H0 = (0x6a09e667,0xbb67ae85,0x3c6ef372,0xa54ff53a,0x510e527f,0x9b05688c,0x1f83d9ab,0x5be0cd19)
M32 = 0xFFFFFFFF

def _compress(state, block):
    """One SHA-256 compression of a 64-byte block; returns new 8-tuple state."""
    w = list(struct.unpack('>16I', block))
    for i in range(16, 64):
        x = w[i-15]; y = w[i-2]
        s0 = ((x >> 7 | x << 25) ^ (x >> 18 | x << 14) ^ (x >> 3)) & M32
        s1 = ((y >> 17 | y << 15) ^ (y >> 19 | y << 13) ^ (y >> 10)) & M32
        w.append((w[i-16] + s0 + w[i-7] + s1) & M32)
    a, b, c, d, e, f, g, h = state
    K = _K
    for i in range(64):
        S1 = ((e >> 6 | e << 26) ^ (e >> 11 | e << 21) ^ (e >> 25 | e << 7)) & M32
        t1 = h + S1 + ((e & f) ^ (~e & g)) + K[i] + w[i]
        S0 = ((a >> 2 | a << 30) ^ (a >> 13 | a << 19) ^ (a >> 22 | a << 10)) & M32
        t2 = S0 + ((a & b) ^ (a & c) ^ (b & c))
        h = g; g = f; f = e; e = (d + t1) & M32
        d = c; c = b; b = a; a = (t1 + t2) & M32
    return ((state[0]+a)&M32, (state[1]+b)&M32, (state[2]+c)&M32, (state[3]+d)&M32,
            (state[4]+e)&M32, (state[5]+f)&M32, (state[6]+g)&M32, (state[7]+h)&M32)

def _gen_compress():
    """Build a fully unrolled SHA-256 compression (~2x faster in CPython). Same math as above."""
    L = ["def _compress_u(state, block, _up=struct.unpack, K=_K):",
         "    w0,w1,w2,w3,w4,w5,w6,w7,w8,w9,w10,w11,w12,w13,w14,w15 = _up('>16I', block)"]
    for i in range(16, 64):
        L.append("    x=w%d; y=w%d" % (i-15, i-2))
        L.append("    w%d=(w%d+(((x>>7|x<<25)^(x>>18|x<<14)^(x>>3))&0xFFFFFFFF)+w%d+(((y>>17|y<<15)^(y>>19|y<<13)^(y>>10))&0xFFFFFFFF))&0xFFFFFFFF" % (i, i-16, i-7))
    L.append("    a,b,c,d,e,f,g,h = state")
    v = list('abcdefgh')
    for i in range(64):
        a,b,c,d,e,f,g,h = v
        L.append("    t1=%s+(((%s>>6|%s<<26)^(%s>>11|%s<<21)^(%s>>25|%s<<7))&0xFFFFFFFF)+(%s&%s^(~%s&%s))+%d+w%d" % (h,e,e,e,e,e,e,e,f,e,g,_K[i],i))
        L.append("    %s=(%s+t1)&0xFFFFFFFF" % (d,d))
        L.append("    %s=(t1+(((%s>>2|%s<<30)^(%s>>13|%s<<19)^(%s>>22|%s<<10))&0xFFFFFFFF)+(%s&%s^%s&%s^%s&%s))&0xFFFFFFFF" % (h,a,a,a,a,a,a,a,b,a,c,b,c))
        v = [h,a,b,c,d,e,f,g]
    L.append("    s=state")
    L.append("    return ((s[0]+%s)&0xFFFFFFFF,(s[1]+%s)&0xFFFFFFFF,(s[2]+%s)&0xFFFFFFFF,(s[3]+%s)&0xFFFFFFFF,(s[4]+%s)&0xFFFFFFFF,(s[5]+%s)&0xFFFFFFFF,(s[6]+%s)&0xFFFFFFFF,(s[7]+%s)&0xFFFFFFFF)" % tuple(v))
    ns = {'struct': struct, '_K': _K}
    exec("\n".join(L), ns)
    return ns['_compress_u']

_compress_ref = _compress
_compress = _gen_compress()

def _pad(msglen_bytes):
    return b'\x80' + b'\x00' * ((55 - msglen_bytes) % 64) + struct.pack('>Q', msglen_bytes * 8)

def _sha256_from(state, data, prefix_len=0):
    data = bytes(data)
    data += _pad(prefix_len + len(data))
    for i in range(0, len(data), 64):
        state = _compress(state, data[i:i+64])
    return state

def sha256(data: bytes) -> bytes:
    return struct.pack('>8I', *_sha256_from(_H0, data))

# ---------------- HMAC-SHA256 ----------------
def _hmac_states(key):
    key = bytes(key)
    if len(key) > 64: key = sha256(key)
    key = key.ljust(64, b'\x00')
    ist = _compress(_H0, bytes(k ^ 0x36 for k in key))
    ost = _compress(_H0, bytes(k ^ 0x5c for k in key))
    return ist, ost

def hmac_sha256(key: bytes, msg: bytes) -> bytes:
    ist, ost = _hmac_states(key)
    inner = struct.pack('>8I', *_sha256_from(ist, msg, 64))
    return struct.pack('>8I', *_sha256_from(ost, inner, 64))

# ---------------- PBKDF2-HMAC-SHA256 ----------------
_PAD32 = _pad(64 + 32)  # padding for a 32-byte message after a 64-byte key block

def pbkdf2(password: bytes, salt: bytes, iterations: int, dklen: int = 32) -> bytes:
    """RFC 8018 PBKDF2 with HMAC-SHA256. Pad states precomputed: 2 compressions/iteration."""
    ist, ost = _hmac_states(password)
    out = b''
    blk = 1
    pk = struct.pack; comp = _compress; pad = _PAD32
    while len(out) < dklen:
        u = struct.pack('>8I', *_sha256_from(ist, salt + pk('>I', blk), 64))
        u = comp(ost, u + pad)
        acc = list(u)
        for _ in range(iterations - 1):
            u = comp(ist, pk('>8I', *u) + pad)
            u = comp(ost, pk('>8I', *u) + pad)
            acc[0]^=u[0];acc[1]^=u[1];acc[2]^=u[2];acc[3]^=u[3]
            acc[4]^=u[4];acc[5]^=u[5];acc[6]^=u[6];acc[7]^=u[7]
        out += pk('>8I', *acc)
        blk += 1
    return out[:dklen]

# ---------------- ChaCha20 (RFC 8439) ----------------
def _chacha_block(key_words, counter, nonce_words):
    s = [0x61707865, 0x3320646e, 0x79622d32, 0x6b206574] + list(key_words) + [counter & M32] + list(nonce_words)
    x = s[:]
    def qr(a, b, c, d):
        x[a] = (x[a] + x[b]) & M32; t = x[d] ^ x[a]; x[d] = (t << 16 | t >> 16) & M32
        x[c] = (x[c] + x[d]) & M32; t = x[b] ^ x[c]; x[b] = (t << 12 | t >> 20) & M32
        x[a] = (x[a] + x[b]) & M32; t = x[d] ^ x[a]; x[d] = (t << 8 | t >> 24) & M32
        x[c] = (x[c] + x[d]) & M32; t = x[b] ^ x[c]; x[b] = (t << 7 | t >> 25) & M32
    for _ in range(10):
        qr(0,4,8,12); qr(1,5,9,13); qr(2,6,10,14); qr(3,7,11,15)
        qr(0,5,10,15); qr(1,6,11,12); qr(2,7,8,13); qr(3,4,9,14)
    return struct.pack('<16I', *[(x[i] + s[i]) & M32 for i in range(16)])

def chacha20_block(key: bytes, counter: int, nonce: bytes) -> bytes:
    return _chacha_block(struct.unpack('<8I', key), counter, struct.unpack('<3I', nonce))

def chacha20(key: bytes, nonce: bytes, data: bytes, counter: int = 1) -> bytes:
    """Encrypt/decrypt (same op). key 32B, nonce 12B, initial counter default 1 per RFC 8439."""
    if len(key) != 32 or len(nonce) != 12: raise ValueError("bad key/nonce length")
    if (len(data) + 63) // 64 + counter > 1 << 32: raise ValueError("message too long")
    kw = struct.unpack('<8I', key); nw = struct.unpack('<3I', nonce)
    out = bytearray(len(data))
    for off in range(0, len(data), 64):
        ks = _chacha_block(kw, counter + off // 64, nw)
        chunk = data[off:off+64]
        n = len(chunk)
        v = int.from_bytes(chunk, 'little') ^ int.from_bytes(ks[:n], 'little')
        out[off:off+n] = v.to_bytes(n, 'little')
    return bytes(out)

# ---------------- CRC32 ----------------
_CRC_T = []
for _n in range(256):
    _c = _n
    for _ in range(8):
        _c = (_c >> 1) ^ 0xEDB88320 if _c & 1 else _c >> 1
    _CRC_T.append(_c)

def crc32(data: bytes, crc: int = 0) -> int:
    """IEEE CRC-32 (same as zlib/PNG). Pass previous value as crc to continue."""
    c = crc ^ M32; T = _CRC_T
    for b in bytes(data):
        c = T[(c ^ b) & 0xFF] ^ (c >> 8)
    return c ^ M32

# ---------------- utilities ----------------
def ct_equal(a: bytes, b: bytes) -> bool:
    """Constant-time comparison (time independent of where bytes differ)."""
    if len(a) != len(b): return False
    r = 0
    for x, y in zip(a, b): r |= x ^ y
    return r == 0

# ---------------- seal / open ----------------
MAGIC = b"RSX1"
VERSION = 1
DEFAULT_ITERS = 200_000        # message (image) mode
FILE_ITERS = 1_000_000         # file mode default ("highest settings")
MIN_ITERS = 200_000            # enforced in seal() and open_(); never lowered, including in tests
MAX_ITERS = 1_000_000          # open_ rejects larger header values BEFORE running PBKDF2 (DoS guard)
_HDR = struct.Struct('>4sBI16s12sI')   # 41 bytes
HEADER_LEN = _HDR.size
TAG_LEN = 32

_native_pbkdf2 = None
def _get_native_pbkdf2():
    """Native librsx PBKDF2 (same RFC 8018 output, ~100x faster). Falls back to pure Python."""
    global _native_pbkdf2
    if _native_pbkdf2 is None:
        try:
            from . import _librsx as _n
            if _n.pbkdf2_sha256(b"p", b"saltsaltsaltsalt", 1, 32) != pbkdf2(b"p", b"saltsaltsaltsalt", 1, 32):
                raise RuntimeError("native pbkdf2 mismatch")
            _native_pbkdf2 = _n.pbkdf2_sha256
        except Exception:
            _native_pbkdf2 = False
    return _native_pbkdf2 or None

def derive_keys(password: bytes, salt: bytes, iters: int):
    """master = PBKDF2-HMAC-SHA256(password, salt, iters, 32); enc = HMAC(master,"RSX1 enc"),
    mac = HMAC(master,"RSX1 mac"). One PBKDF2 block instead of two (halves runtime, same attacker cost)."""
    nat = _get_native_pbkdf2()
    master = nat(password, salt, iters, 32) if nat else pbkdf2(password, salt, iters, 32)
    return hmac_sha256(master, b"RSX1 enc"), hmac_sha256(master, b"RSX1 mac")

def seal(password: bytes, plaintext: bytes, iters: int = DEFAULT_ITERS) -> bytes:
    if isinstance(password, str): password = password.encode('utf-8')
    if not (MIN_ITERS <= iters <= MAX_ITERS): raise ValueError("iteration count out of range")
    salt = os.urandom(16); nonce = os.urandom(12)
    ek, mk = derive_keys(password, salt, iters)
    ct = chacha20(ek, nonce, bytes(plaintext))
    hdr = _HDR.pack(MAGIC, VERSION, iters, salt, nonce, len(ct))
    return hdr + ct + hmac_sha256(mk, hdr + ct)

def open_(password: bytes, blob: bytes) -> bytes:
    """Raises ValueError on malformed blob, wrong password, or tampering."""
    if isinstance(password, str): password = password.encode('utf-8')
    blob = bytes(blob)
    if len(blob) < HEADER_LEN + TAG_LEN: raise ValueError("blob too short")
    magic, ver, iters, salt, nonce, n = _HDR.unpack(blob[:HEADER_LEN])
    if magic != MAGIC or ver != VERSION: raise ValueError("bad magic/version")
    if not (MIN_ITERS <= iters <= MAX_ITERS): raise ValueError("bad iteration count")
    if len(blob) != HEADER_LEN + n + TAG_LEN: raise ValueError("bad length")
    ct = blob[HEADER_LEN:HEADER_LEN+n]; tag = blob[HEADER_LEN+n:]
    ek, mk = derive_keys(password, salt, iters)
    if not ct_equal(hmac_sha256(mk, blob[:HEADER_LEN+n]), tag):
        raise ValueError("authentication failed (wrong password or tampered data)")
    return chacha20(ek, nonce, ct)

# ---------------- file mode (SPEC Additions) ----------------
# Encrypted payload = name_len(2,BE) | filename(UTF-8, basename only) | size(8,BE) | file bytes.
# Outer container is the ordinary RSX1 seal() blob. Nothing plaintext is ever written to disk.
FILE_EXT = ".Red_SecretXAI"

def _pack_file_payload(filename: str, data: bytes) -> bytes:
    name = os.path.basename(filename.replace('\\', '/')).encode('utf-8')
    if not name or len(name) > 255: raise ValueError("bad filename")
    return struct.pack('>H', len(name)) + name + struct.pack('>Q', len(data)) + data

def _unpack_file_payload(p: bytes):
    if len(p) < 10: raise ValueError("bad file payload")
    nl = struct.unpack('>H', p[:2])[0]
    if len(p) < 2 + nl + 8: raise ValueError("bad file payload")
    name = p[2:2+nl].decode('utf-8')
    size = struct.unpack('>Q', p[2+nl:10+nl])[0]
    data = p[10+nl:]
    if size != len(data): raise ValueError("file size mismatch")
    if nl > 255: raise ValueError("filename too long (>255 bytes)")
    from redsecretsxai.safe_names import safe_output_name
    name = safe_output_name(os.path.basename(name.replace('\\', '/')))
    return name, data

def seal_file(password, filename: str, data: bytes, iters: int = FILE_ITERS) -> bytes:
    return seal(password, _pack_file_payload(filename, data), iters)

def open_file(password, blob: bytes):
    """Returns (original_filename, data). ValueError on wrong password/tamper."""
    return _unpack_file_payload(open_(password, blob))

def encrypt_file(password, in_path: str, out_path: str = None, iters: int = FILE_ITERS) -> str:
    with open(in_path, 'rb') as f: data = f.read()
    out_path = out_path or in_path + FILE_EXT
    blob = seal_file(password, in_path, data, iters)
    with open(out_path, 'xb') as f: f.write(blob)   # 'x': never overwrite
    return out_path

def decrypt_file(password, in_path: str, out_dir: str = None, out_path: str = None,
                 overwrite: bool = False) -> str:
    """Decrypt; the stored filename is sanitized (basename only, no '..', drive, UNC,
    NUL, separators, Windows reserved names or leading dots). Never overwrites unless
    overwrite=True. An explicit out_path is trusted as the caller's choice."""
    from redsecretsxai.safe_names import resolve_output, write_output, OutputExistsError
    with open(in_path, 'rb') as f: blob = f.read()
    name, data = open_file(password, blob)          # verified before anything is written
    if out_path is None:
        out_path = resolve_output(out_dir or os.path.dirname(os.path.abspath(in_path)), name, overwrite)
    elif os.path.lexists(out_path) and not overwrite:
        raise OutputExistsError(out_path)
    write_output(out_path, data, overwrite)
    return out_path

# ---------------- RSX2: password + rotating server key (two-factor) ----------------
# Blob: MAGIC b"RSX2" | ver=2 | iters(4,BE) | key_id(4,BE) | fp(8) | salt(16) | nonce(12) | len(4,BE)
#       | ciphertext | tag(32).   Header (53 B) + ciphertext are covered by the HMAC tag.
# Keys: P   = PBKDF2-HMAC-SHA256(password, salt, iters, 32)
#       okm = HKDF-SHA256(salt=salt, ikm = P || server_key_v, info="RSX2", L=64)  (RFC 5869, our HMAC)
#       enc = okm[:32], mac = okm[32:]
# fp = SHA-256("RSX2 fp" || server_key)[:8]: lets open2 reject a wrong server key before PBKDF2.
MAGIC2 = b"RSX2"
VERSION2 = 2
_HDR2 = struct.Struct('>4sBII8s16s12sI')   # 53 bytes
HEADER2_LEN = _HDR2.size
SERVER_KEY_LEN = 32

def hkdf_sha256(ikm: bytes, salt: bytes, info: bytes, length: int) -> bytes:
    """RFC 5869 HKDF built on our hmac_sha256."""
    if length > 255 * 32: raise ValueError("hkdf length")
    prk = hmac_sha256(salt if salt else bytes(32), ikm)
    out = b''; t = b''; i = 1
    while len(out) < length:
        t = hmac_sha256(prk, t + info + bytes([i])); out += t; i += 1
    return out[:length]

def server_key_fingerprint(server_key: bytes) -> bytes:
    return sha256(b"RSX2 fp" + bytes(server_key))[:8]

def derive_keys2(password: bytes, salt: bytes, iters: int, server_key: bytes):
    if len(server_key) != SERVER_KEY_LEN: raise ValueError("server key must be 32 bytes")
    nat = _get_native_pbkdf2()
    p = nat(password, salt, iters, 32) if nat else pbkdf2(password, salt, iters, 32)
    okm = hkdf_sha256(p + bytes(server_key), salt, b"RSX2", 64)
    return okm[:32], okm[32:]

def seal2(password, plaintext: bytes, server_key: bytes, key_id: int, iters: int = DEFAULT_ITERS) -> bytes:
    if isinstance(password, str): password = password.encode('utf-8')
    if not (MIN_ITERS <= iters <= MAX_ITERS): raise ValueError("iteration count out of range")
    if not (0 <= key_id <= 0xFFFFFFFF): raise ValueError("key_id")
    salt = os.urandom(16); nonce = os.urandom(12)
    ek, mk = derive_keys2(password, salt, iters, server_key)
    ct = chacha20(ek, nonce, bytes(plaintext))
    hdr = _HDR2.pack(MAGIC2, VERSION2, iters, key_id, server_key_fingerprint(server_key), salt, nonce, len(ct))
    return hdr + ct + hmac_sha256(mk, hdr + ct)

def rsx2_key_id(blob: bytes) -> int:
    """Read key_id from an RSX2 header (unauthenticated hint, used only to fetch the key)."""
    if len(blob) < HEADER2_LEN or blob[:4] != MAGIC2: raise ValueError("not an RSX2 blob")
    return _HDR2.unpack(bytes(blob[:HEADER2_LEN]))[3]

def open2(password, blob: bytes, server_key) -> bytes:
    """server_key: 32 bytes, or a callable key_id -> 32 bytes (e.g. rsx_keymap.GetMap)."""
    if isinstance(password, str): password = password.encode('utf-8')
    blob = bytes(blob)
    if len(blob) < HEADER2_LEN + TAG_LEN: raise ValueError("blob too short")
    magic, ver, iters, key_id, fp, salt, nonce, n = _HDR2.unpack(blob[:HEADER2_LEN])
    if magic != MAGIC2 or ver != VERSION2: raise ValueError("bad magic/version")
    if not (MIN_ITERS <= iters <= MAX_ITERS): raise ValueError("bad iteration count")
    if len(blob) != HEADER2_LEN + n + TAG_LEN: raise ValueError("bad length")
    if callable(server_key): server_key = server_key(key_id)
    if not ct_equal(server_key_fingerprint(server_key), fp):
        raise ValueError("server key fingerprint mismatch (wrong/revoked key version)")
    ct = blob[HEADER2_LEN:HEADER2_LEN+n]; tag = blob[HEADER2_LEN+n:]
    ek, mk = derive_keys2(password, salt, iters, server_key)
    if not ct_equal(hmac_sha256(mk, blob[:HEADER2_LEN+n]), tag):
        raise ValueError("authentication failed (wrong password, wrong server key, or tampered data)")
    return chacha20(ek, nonce, ct)

def open_any(password, blob: bytes, server_key=None) -> bytes:
    """Dispatch on magic: RSX1 (password only) or RSX2 (needs server_key bytes/callable)."""
    m = bytes(blob[:4])
    if m == MAGIC: return open_(password, blob)
    if m == MAGIC2:
        if server_key is None: raise ValueError("RSX2 blob needs the server key")
        return open2(password, blob, server_key)
    raise ValueError("unknown blob magic")

def seal_file2(password, filename, data, server_key, key_id, iters=FILE_ITERS):
    return seal2(password, _pack_file_payload(filename, data), server_key, key_id, iters)

def open_file2(password, blob, server_key):
    return _unpack_file_payload(open2(password, blob, server_key))

# ---------------- self-test ----------------
def _h(s): return bytes.fromhex(s.replace(' ', '').replace('\n', ''))

def selftest(verbose=True, pbkdf2_bench=True):
    ok = [0]; fails = []
    def check(name, got, exp):
        if got == exp: ok[0] += 1
        else: fails.append(name)
        if verbose: print(('PASS ' if got == exp else 'FAIL ') + name, flush=True)
    # SHA-256 (FIPS 180-2 / NIST examples)
    check('sha256 ""', sha256(b''), _h('e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855'))
    check('sha256 abc', sha256(b'abc'), _h('ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad'))
    check('sha256 448-bit', sha256(b'abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq'),
          _h('248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1'))
    check('sha256 896-bit', sha256(b'abcdefghbcdefghicdefghijdefghijkefghijklfghijklmghijklmnhijklmnoijklmnopjklmnopqklmnopqrlmnopqrsmnopqrstnopqrstu'),
          _h('cf5b16a778af8380036ce59e7b0492370b249b11e8f07a51afac45037afee9d1'))
    check('sha256 1M a', sha256(b'a' * 1000000), _h('cdc76e5c9914fb9281a1c7e284d73e67f1809a48a497200e046d39ccc7112cd0'))
    # HMAC RFC 4231
    check('hmac rfc4231 tc1', hmac_sha256(b'\x0b'*20, b'Hi There'),
          _h('b0344c61d8db38535ca8afceaf0bf12b881dc200c9833da726e9376c2e32cff7'))
    check('hmac rfc4231 tc2', hmac_sha256(b'Jefe', b'what do ya want for nothing?'),
          _h('5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843'))
    check('hmac rfc4231 tc3', hmac_sha256(b'\xaa'*20, b'\xdd'*50),
          _h('773ea91e36800e46854db8ebd09181a72959098b3ef8c122d9635514ced565fe'))
    check('hmac rfc4231 tc4', hmac_sha256(_h('0102030405060708090a0b0c0d0e0f10111213141516171819'), b'\xcd'*50),
          _h('82558a389a443c0ea4cc819899f2083a85f0faa3e578f8077a2e3ff46729665b'))
    check('hmac rfc4231 tc5 (trunc128)', hmac_sha256(b'\x0c'*20, b'Test With Truncation')[:16],
          _h('a3b6167473100ee06e0c796c2955552b'))
    check('hmac rfc4231 tc6', hmac_sha256(b'\xaa'*131, b'Test Using Larger Than Block-Size Key - Hash Key First'),
          _h('60e431591ee0b67f0d8a26aacbf5b77f8e0bc6213728c5140546040f0ee37f54'))
    check('hmac rfc4231 tc7', hmac_sha256(b'\xaa'*131, b'This is a test using a larger than block-size key and a larger than block-size data. The key needs to be hashed before being used by the HMAC algorithm.'),
          _h('9b09ffa71b942fcb27635fbcd5b0e944bfdc63644f0713938a7f51535c3a35e2'))
    # PBKDF2-HMAC-SHA256 (RFC 7914 sec 11 + widely published vectors)
    check('pbkdf2 RFC7914 passwd/salt c=1', pbkdf2(b'passwd', b'salt', 1, 64),
          _h('55ac046e56e3089fec1691c22544b605f94185216dde0465e68b9d57c20dacbc49ca9cccf179b645991664b39d77ef317c71b845b1e30bd509112041d3a19783'))
    check('pbkdf2 password/salt c=1', pbkdf2(b'password', b'salt', 1, 32),
          _h('120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b'))
    check('pbkdf2 password/salt c=2', pbkdf2(b'password', b'salt', 2, 32),
          _h('ae4d0c95af6b46d32d0adff928f06dd02a303f8ef3c251dfd6e2d85a95474c43'))
    check('pbkdf2 password/salt c=4096', pbkdf2(b'password', b'salt', 4096, 32),
          _h('c5e478d59288c841aa530db6845c4c8d962893a001ce4e11a4963873aa98134a'))
    check('pbkdf2 long pw/salt c=4096 dk=40', pbkdf2(b'passwordPASSWORDpassword', b'saltSALTsaltSALTsaltSALTsaltSALTsalt', 4096, 40),
          _h('348c89dbcbd32b2f32d814b8116e84cf2b17347ebc1800181c4e2a1fb8dd53e1c635518c7dac47e9'))
    check('pbkdf2 RFC7914 Password/NaCl c=80000', pbkdf2(b'Password', b'NaCl', 80000, 64),
          _h('4ddcd8f60b98be21830cee5ef22701f9641a4418d04c0414aeff08876b34ab56a1d425a1225833549adb841b51c9b3176a272bdebba1d078478f62b397f33c8d'))
    # ChaCha20 RFC 8439
    key = bytes(range(32))
    check('chacha20 block rfc8439 2.3.2', chacha20_block(key, 1, _h('000000090000004a00000000')),
          _h('10f1e7e4d13b5915500fdd1fa32071c4c7d1f4c733c068030422aa9ac3d46c4e'
             'd2826446079faa0914c2d705d98b02a2b5129cd1de164eb9cbd083e8a2503c4e'))
    pt = (b"Ladies and Gentlemen of the class of '99: If I could offer you only one tip for the future, sunscreen would be it.")
    exp = _h('6e2e359a2568f98041ba0728dd0d6981e97e7aec1d4360c20a27afccfd9fae0b'
             'f91b65c5524733ab8f593dabcd62b3571639d624e65152ab8f530c359f0861d8'
             '07ca0dbf500d6a6156a38e088a22b65e52bc514d16ccf806818ce91ab7793736'
             '5af90bbf74a35be6b40b8eedf2785e42874d')
    n = _h('000000000000004a00000000')
    check('chacha20 encrypt rfc8439 2.4.2', chacha20(key, n, pt, 1), exp)
    check('chacha20 decrypt rfc8439 2.4.2', chacha20(key, n, exp, 1), pt)
    check('chacha20 A.1 tv1 zero key', chacha20_block(bytes(32), 0, bytes(12)),
          _h('76b8e0ada0f13d90405d6ae55386bd28bdd219b8a08ded1aa836efcc8b770dc7'
             'da41597c5157488d7724e03fb8d84a376a43b8f41518a11cc387b669b2ee6586'))
    # CRC32
    check('crc32 123456789', crc32(b'123456789'), 0xCBF43926)
    check('crc32 empty', crc32(b''), 0)
    check('crc32 incremental', crc32(b'6789', crc32(b'12345')), 0xCBF43926)
    # policy checks at real limits
    def raises(fn):
        try: fn(); return False
        except ValueError: return True
    check('seal rejects iters < 200k', raises(lambda: seal(b'p', b'x', 199_999)), True)
    check('seal rejects iters > 1M', raises(lambda: seal(b'p', b'x', 1_000_001)), True)
    good_hdr = _HDR.pack(MAGIC, VERSION, 200_000, bytes(16), bytes(12), 0) + bytes(32)
    for bad in (1, 4, 199_999, 1_000_001, 10_000_000, 0xFFFFFFFF):
        bl = good_hdr[:5] + struct.pack('>I', bad) + good_hdr[9:]
        t0 = time.perf_counter(); r = raises(lambda: open_(b'p', bl)); dt = time.perf_counter() - t0
        check('open_ rejects header iters=%d fast (%.4fs)' % (bad, dt), r and dt < 0.05, True)
    # seal/open with floor lowered ONLY for test speed (format identical)
    global MIN_ITERS
    saved_min = MIN_ITERS; MIN_ITERS = 200_000  # real floor; no weakened KDF in tests
    try:
        _fast_tests(check)
    finally:
        MIN_ITERS = saved_min
    # ---- RSX2 (two-factor) ----
    sk1 = os.urandom(32); sk2 = os.urandom(32)
    saved = MIN_ITERS; MIN_ITERS = 200_000  # real floor; no weakened KDF in tests
    try:
        msg = b"two factor secrets"
        b2 = seal2(b'pw', msg, sk1, key_id=7, iters=200_000)
        check('RSX2 magic', b2[:4], MAGIC2)
        check('RSX2 header len', len(b2), HEADER2_LEN + len(msg) + TAG_LEN)
        check('RSX2 key_id readable', rsx2_key_id(b2), 7)
        check('RSX2 roundtrip both factors', open2(b'pw', b2, sk1), msg)
        def rejects2(bl, pw=b'pw', sk=sk1):
            try: open2(pw, bl, sk); return False
            except ValueError: return True
        check('RSX2 wrong password rejected', rejects2(b2, b'nope'), True)
        check('RSX2 wrong server key rejected (fp)', rejects2(b2, sk=sk2), True)
        try: open_any(b'pw', b2); r=False
        except ValueError: r=True
        check('RSX2 open_any without key fails', r, True)
        check('RSX2 open_any with key', open_any(b'pw', b2, sk1), msg)
        b1 = seal(b'pw', msg, iters=200_000)
        check('RSX1 still opens via open_', open_(b'pw', b1), msg)
        check('RSX1 still opens via open_any', open_any(b'pw', b1), msg)
        flip_ok = True
        for i in range(HEADER2_LEN):
            mut = b2[:i] + bytes([b2[i]^0x01]) + b2[i+1:]
            if not rejects2(mut): flip_ok = False; break
        check('RSX2 every header bit-flip rejected', flip_ok, True)
        hdr = bytearray(b2[:HEADER2_LEN]); hdr[13:21] = os.urandom(8)
        bad = bytes(hdr) + b2[HEADER2_LEN:]
        t0 = time.perf_counter(); r = rejects2(bad); dt = time.perf_counter()-t0
        check('RSX2 fp mismatch fast (%.4fs)' % dt, r and dt < 0.05, True)
        check('RSX2 callable provider', open2(b'pw', b2, lambda kid: sk1 if kid==7 else sk2), msg)
        data = os.urandom(100)
        fb = seal_file2(b'pw', '/tmp/a.bin', data, sk1, 7, iters=200_000)
        check('RSX2 file mode', open_file2(b'pw', fb, sk1), ('a.bin', data))
        ikm = bytes.fromhex('0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b')
        salt = bytes.fromhex('000102030405060708090a0b0c')
        info = bytes.fromhex('f0f1f2f3f4f5f6f7f8f9')
        okm = hkdf_sha256(ikm, salt, info, 42)
        check('hkdf rfc5869 A.1', okm, bytes.fromhex('3cb25f25faacd57a90434f64d0362f2a2d2d0a90cf1a5a4c5db02d56ecc4c5bf34007208d5b887185865'))
        # A.3 zero-length salt/info (salt defaults to HashLen zeros)
        okm3 = hkdf_sha256(bytes.fromhex('0b'*22), b'', b'', 42)
        check('hkdf rfc5869 A.3', okm3, bytes.fromhex(
            '8da4e775a563c18f71594a291db64501f12f7a2e3f8f289c0e9a712cbfc2d2e7'
            '05ca3db0d5732ea7'))
    finally:
        MIN_ITERS = saved

    if pbkdf2_bench:
        for it in (DEFAULT_ITERS, FILE_ITERS):
            t = time.perf_counter(); derive_keys(b'benchmark', bytes(16), it)
            dt = time.perf_counter() - t
            if verbose: print('PBKDF2 %d iters (seal/open key derivation): %.2fs' % (it, dt), flush=True)
    print('%d passed, %d failed' % (ok[0], len(fails)))
    return not fails

def _fast_tests(check):
    for size in (0, 1, 63, 64, 65, 1000):
        m = os.urandom(size)
        b = seal(b'pw', m, iters=200_000)
        check('seal/open roundtrip %dB' % size, open_(b'pw', b), m)
        check('blob length %dB' % size, len(b), HEADER_LEN + size + TAG_LEN)
    b = seal(b'correct horse', b'attack at dawn', iters=200_000)
    def rejects(bl, pw=b'correct horse'):
        try: open_(pw, bl); return False
        except ValueError: return True
    check('wrong password rejected', rejects(b, b'wrong'), True)
    allflip = all(rejects(b[:i] + bytes([b[i] ^ (1 << (i % 8))]) + b[i+1:]) for i in range(len(b)))
    check('every single-byte bit-flip rejected', allflip, True)
    check('truncated rejected', rejects(b[:-1]), True)
    check('extended rejected', rejects(b + b'\x00'), True)
    check('two seals differ (fresh salt/nonce)', seal(b'p', b'x', 2) != seal(b'p', b'x', 2), True)
    check('str password accepted', open_('pw', seal('pw', b'hi', 3)), b'hi')
    # file mode
    data = os.urandom(3000)
    fb = seal_file(b'pw', '/some/dir/photo.jpg', data, 3)
    check('file mode roundtrip name+data', open_file(b'pw', fb), ('photo.jpg', data))
    check('file mode empty file', open_file(b'pw', seal_file(b'pw', 'e.txt', b'', 3)), ('e.txt', b''))
    check('file mode unicode name', open_file(b'pw', seal_file(b'pw', 'r\u00e9sum\u00e9.pdf', b'x', 3))[0], 'r\u00e9sum\u00e9.pdf')
    check('file mode wrong pw rejected', rejects(fb, b'nope'), True)
    evil = seal(b'pw', struct.pack('>H', 9) + b'../../etc' + struct.pack('>Q', 1) + b'z', 3)
    check('file mode traversal stripped', open_file(b'pw', evil)[0], 'etc')
    bad = seal(b'pw', struct.pack('>H', 1) + b'a' + struct.pack('>Q', 5) + b'z', 3)
    try: open_file(b'pw', bad); r = False
    except ValueError: r = True
    check('file mode size mismatch rejected', r, True)
    import tempfile
    with tempfile.TemporaryDirectory() as d:
        src = os.path.join(d, 'doc.bin')
        with open(src, 'wb') as f: f.write(data)
        enc = encrypt_file(b'pw', src, iters=200_000)
        check('encrypt_file ext', enc.endswith('doc.bin' + FILE_EXT), True)
        outd = os.path.join(d, 'out'); os.mkdir(outd)
        dec = decrypt_file(b'pw', enc, out_dir=outd)
        with open(dec, 'rb') as f: check('decrypt_file restores bytes+name', (os.path.basename(dec), f.read()), ('doc.bin', data))

if __name__ == '__main__':
    sys.exit(0 if selftest(pbkdf2_bench='--no-bench' not in sys.argv) else 1)
