"""ABI freeze: rsx_open1 / rsx_open2 KATs, tamper, wrong password, version confusion."""
import os, sys, struct, unittest, secrets
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
sys.path.insert(0, ROOT)
try:
    import rsx_ctypes as R
    from ctypes import c_uint8, c_size_t, c_uint32, POINTER, byref
except ImportError as e:
    raise ImportError("librsx binding required for gate: %s" % e) from e
import rsx_crypto as C  # helpers; KATs use ITERS=200_000

ITERS = 200_000  # enforced by open1/open2

def build_rsx1(password: bytes, plaintext: bytes, *, salt=None, nonce=None, iters=ITERS) -> bytes:
    """Build RSX1 blob using librsx primitives (fast) matching rsx_crypto derive_keys."""
    salt = salt or os.urandom(16)
    nonce = nonce or os.urandom(12)
    master = R.pbkdf2(password, salt, iters, 32)
    ek = R.hmac_sha256(master, b'RSX1 enc')
    mk = R.hmac_sha256(master, b'RSX1 mac')
    ct = R.chacha20(ek, nonce, 1, plaintext)
    hdr = b'RSX1' + bytes([1]) + struct.pack('>I', iters) + salt + nonce + struct.pack('>I', len(ct))
    tag = R.hmac_sha256(mk, hdr + ct)
    return hdr + ct + tag

def build_rsx2(password: bytes, plaintext: bytes, server_key: bytes, key_id: int=7,
               *, salt=None, nonce=None, iters=ITERS) -> bytes:
    salt = salt or os.urandom(16)
    nonce = nonce or os.urandom(12)
    fp = R.sha256(b'RSX2 fp' + server_key)[:8]
    P = R.pbkdf2(password, salt, iters, 32)
    okm = R.hkdf(P + server_key, salt, b'RSX2', 64)
    ek, mk = okm[:32], okm[32:]
    ct = R.chacha20(ek, nonce, 1, plaintext)
    hdr = (b'RSX2' + bytes([2]) + struct.pack('>I', iters) + struct.pack('>I', key_id)
           + fp + salt + nonce + struct.pack('>I', len(ct)))
    tag = R.hmac_sha256(mk, hdr + ct)
    return hdr + ct + tag

class Open1(unittest.TestCase):
    def test_kat_roundtrip(self):
        pw, pt = b'vector-password', b'hello RSX vectors'
        salt = bytes(range(16)); nonce = bytes(range(12))
        blob = build_rsx1(pw, pt, salt=salt, nonce=nonce)
        rc, out = R.open1(pw, blob)
        self.assertEqual(rc, 0); self.assertEqual(out, pt)
    def test_empty_plaintext(self):
        blob = build_rsx1(b'pw', b'')
        rc, out = R.open1(b'pw', blob)
        self.assertEqual(rc, 0); self.assertEqual(out, b'')
    def test_wrong_password(self):
        blob = build_rsx1(b'pw', b'secret')
        rc, out = R.open1(b'nope', blob)
        self.assertEqual(rc, R.RSX_E_AUTH); self.assertIsNone(out)
    def test_tag_tamper(self):
        blob = bytearray(build_rsx1(b'pw', b'secret')); blob[-1] ^= 1
        rc, _ = R.open1(b'pw', bytes(blob))
        self.assertEqual(rc, R.RSX_E_AUTH)
    def test_header_bitflip(self):
        blob = build_rsx1(b'pw', b'secret')
        for i in range(min(41, len(blob))):
            t = bytearray(blob); t[i] ^= 0x80
            rc, _ = R.open1(b'pw', bytes(t))
            self.assertNotEqual(rc, 0, 'flip byte %d accepted' % i)
    def test_low_iters_rejected(self):
        # Forge low iters on a real-param blob; open1 must RANGE before KDF (no MIN_ITERS weaken)
        blob = bytearray(build_rsx1(b'pw', b'x'))
        blob[5:9] = struct.pack('>I', 4)
        rc, _ = R.open1(b'pw', bytes(blob))
        self.assertEqual(rc, R.RSX_E_RANGE)


    def test_truncation(self):
        blob = build_rsx1(b'pw', b'secret')
        rc, _ = R.open1(b'pw', blob[:-1])
        self.assertEqual(rc, R.RSX_E_FORMAT)

class Open2(unittest.TestCase):
    def setUp(self):
        self.sk = bytes(range(0x20, 0x40))
    def test_kat_roundtrip(self):
        pw, pt = b'vector-password', b'hello RSX2'
        blob = build_rsx2(pw, pt, self.sk, 7)
        rc, out = R.open2(pw, self.sk, blob)
        self.assertEqual(rc, 0); self.assertEqual(out, pt)
    def test_wrong_password(self):
        blob = build_rsx2(b'pw', b'secret', self.sk)
        rc, _ = R.open2(b'nope', self.sk, blob)
        self.assertEqual(rc, R.RSX_E_AUTH)
    def test_wrong_server_key(self):
        blob = build_rsx2(b'pw', b'secret', self.sk)
        rc, _ = R.open2(b'pw', os.urandom(32), blob)
        self.assertEqual(rc, R.RSX_E_AUTH)  # fp mismatch before KDF
    def test_fp_tamper(self):
        blob = bytearray(build_rsx2(b'pw', b'secret', self.sk))
        blob[13] ^= 1  # fingerprint
        rc, _ = R.open2(b'pw', self.sk, bytes(blob))
        self.assertEqual(rc, R.RSX_E_AUTH)
    def test_tag_tamper(self):
        blob = bytearray(build_rsx2(b'pw', b'secret', self.sk)); blob[-1] ^= 1
        rc, _ = R.open2(b'pw', self.sk, bytes(blob))
        self.assertEqual(rc, R.RSX_E_AUTH)

class VersionConfusion(unittest.TestCase):
    def test_rsx2_blob_via_open1(self):
        sk = os.urandom(32)
        blob = build_rsx2(b'pw', b'x', sk)
        rc, _ = R.open1(b'pw', blob)
        self.assertEqual(rc, R.RSX_E_FORMAT)
    def test_rsx1_blob_via_open2(self):
        blob = build_rsx1(b'pw', b'x')
        rc, _ = R.open2(b'pw', os.urandom(32), blob)
        self.assertEqual(rc, R.RSX_E_FORMAT)
    def test_magic_rewrite_rsx2_to_rsx1(self):
        sk = os.urandom(32)
        b2 = build_rsx2(b'pw', b'downgrade', sk)
        fake = b'RSX1' + b2[4:]
        rc, _ = R.open1(b'pw', fake)
        self.assertNotEqual(rc, 0)
    def test_rsx3_not_open1(self):
        # If seal3 available, ensure open1 rejects
        if not hasattr(R.lib, 'rsx_seal3'):
            self.skipTest('no seal3')
        # session needed — skip heavy; just check magic
        rc, _ = R.open1(b'pw', b'RSX3' + b'\x00'*80)
        self.assertEqual(rc, R.RSX_E_FORMAT)

if __name__ == '__main__':
    unittest.main()
