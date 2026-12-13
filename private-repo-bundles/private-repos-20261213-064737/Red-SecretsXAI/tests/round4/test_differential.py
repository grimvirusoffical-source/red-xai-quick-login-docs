"""Differential tests: librsx vs hashlib / PyNaCl / argon2-cffi (test-only refs)."""
import os, sys, hashlib, hmac, unittest, secrets
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
try:
    import rsx_ctypes as R
except ImportError as e:
    raise unittest.SkipTest(str(e))

from nacl import bindings as nb
from argon2.low_level import hash_secret_raw, Type

class DiffSHA(unittest.TestCase):
    def test_random(self):
        for n in [0,1,55,56,63,64,65,1000,10000]:
            m = secrets.token_bytes(n)
            self.assertEqual(R.sha256(m), hashlib.sha256(m).digest())

class DiffHMAC(unittest.TestCase):
    def test_random(self):
        for klen, mlen in [(0,0),(16,100),(64,100),(65,100),(100,1000)]:
            k, m = secrets.token_bytes(klen), secrets.token_bytes(mlen)
            self.assertEqual(R.hmac_sha256(k,m), hmac.new(k,m,hashlib.sha256).digest())

class DiffHKDF(unittest.TestCase):
    def _hkdf(self, ikm, salt, info, L):
        if salt is None: salt = bytes(32)
        prk = hmac.new(salt, ikm, hashlib.sha256).digest()
        out=b''; t=b''; i=1
        while len(out)<L:
            t = hmac.new(prk, t + (info or b'') + bytes([i]), hashlib.sha256).digest(); out+=t; i+=1
        return out[:L]
    def test_rfc_and_random(self):
        for L in (16,32,42,64,100):
            ikm, salt, info = secrets.token_bytes(32), secrets.token_bytes(16), secrets.token_bytes(8)
            self.assertEqual(R.hkdf(ikm,salt,info,L), self._hkdf(ikm,salt,info,L))
        # RFC 5869 A.1
        ikm=bytes.fromhex('0b'*22); salt=bytes.fromhex('000102030405060708090a0b0c'); info=bytes.fromhex('f0f1f2f3f4f5f6f7f8f9')
        exp=bytes.fromhex('3cb25f25faacd57a90434f64d0362f2a2d2d0a90cf1a5a4c5db02d56ecc4c5bf34007208d5b887185865')
        self.assertEqual(R.hkdf(ikm,salt,info,42), exp)

class DiffPBKDF2(unittest.TestCase):
    def test_random(self):
        for c in (1,2,100,1000):
            pw, salt = secrets.token_bytes(12), secrets.token_bytes(16)
            self.assertEqual(R.pbkdf2(pw,salt,c,32), hashlib.pbkdf2_hmac('sha256', pw, salt, c, 32))

class DiffChaCha(unittest.TestCase):
    def test_vs_cryptography(self):
        from cryptography.hazmat.primitives.ciphers import Cipher, algorithms
        for counter in (0, 1):
            for n in (0,1,63,64,65,1000):
                key, nonce, msg = secrets.token_bytes(32), secrets.token_bytes(12), secrets.token_bytes(n)
                ours = R.chacha20(key, nonce, counter, msg)
                # cryptography ChaCha20 uses 16-byte nonce = counter(4 LE)+nonce(12) for IETF
                import struct
                full_nonce = struct.pack("<I", counter) + nonce
                enc = Cipher(algorithms.ChaCha20(key, full_nonce), mode=None).encryptor()
                ref = enc.update(msg) + enc.finalize()
                self.assertEqual(ours, ref, "counter=%d len=%d" % (counter, n))

class DiffAEAD(unittest.TestCase):
    def test_vs_nacl(self):
        for n in (0,1,15,16,64,1000):
            key, nonce, aad, pt = secrets.token_bytes(32), secrets.token_bytes(12), secrets.token_bytes(8), secrets.token_bytes(n)
            ct, tag = R.aead_encrypt(key, nonce, aad, pt)
            # PyNaCl combined: ct||tag
            box = nb.crypto_aead_chacha20poly1305_ietf_encrypt(pt, aad, nonce, key)
            self.assertEqual(ct + tag, box)
            rc, out = R.aead_decrypt(key, nonce, aad, ct, tag)
            self.assertEqual(rc, 0); self.assertEqual(out, pt)
            # bad tag
            bad = bytes([tag[0]^1]) + tag[1:]
            rc, out = R.aead_decrypt(key, nonce, aad, ct, bad)
            self.assertEqual(rc, R.RSX_E_AUTH)

class DiffBlake2b(unittest.TestCase):
    def test_vs_hashlib(self):
        for n, outlen in [(0,64),(3,64),(3,32),(100,64)]:
            m = b'abc' if n==3 else secrets.token_bytes(n)
            try:
                ours = R.blake2b(m, outlen)
            except RuntimeError as e:
                self.fail('blake2b raised %s (known FAIL in test_primitives)' % e)
            self.assertEqual(ours, hashlib.blake2b(m, digest_size=outlen).digest())

class DiffArgon2(unittest.TestCase):
    def test_vs_argon2_cffi(self):
        # Small params for speed; compare to argon2-cffi
        pw, salt = b'password', b'saltsaltsaltsalt'
        t, m, p = 1, 8, 1  # 8 KiB
        try:
            ours = R.argon2id(pw, salt, t, m, p, 32)
        except RuntimeError as e:
            self.fail('argon2id raised %s (known FAIL vs RFC in test_primitives)' % e)
        ref = hash_secret_raw(pw, salt, time_cost=t, memory_cost=m, parallelism=p, hash_len=32, type=Type.ID)
        self.assertEqual(ours, ref)

class Argon2Bounds(unittest.TestCase):
    """(e) Crafted headers must not force memory DoS — bounds checked before alloc."""
    def test_reject_oversize_m(self):
        # RSX_ARGON2_M_MAX = 2 GiB in KiB = 2*1024*1024
        rc, _ = R.argon2id_rc(b'p', b's'*16, 1, 2*1024*1024 + 1, 1, 32)
        self.assertEqual(rc, R.RSX_E_RANGE)
    def test_reject_oversize_t(self):
        rc, _ = R.argon2id_rc(b'p', b's'*16, 11, 8, 1, 32)
        self.assertEqual(rc, R.RSX_E_RANGE)
    def test_reject_oversize_p(self):
        rc, _ = R.argon2id_rc(b'p', b's'*16, 1, 8, 17, 32)
        self.assertEqual(rc, R.RSX_E_RANGE)
    def test_accept_small(self):
        rc, out = R.argon2id_rc(b'p', b's'*16, 1, 8, 1, 32)
        self.assertEqual(rc, 0); self.assertEqual(len(out), 32)

if __name__ == '__main__':
    unittest.main()
