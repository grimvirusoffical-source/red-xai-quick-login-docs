import os as _o, sys as _s; _s.path.insert(0, _o.path.dirname(_o.path.abspath(__file__)))
import unittest
from _common import load, need, call_chacha, call_pbkdf2
C = load('rsx_crypto')
H = bytes.fromhex

class SHA256(unittest.TestCase):
    def setUp(self): need(C, 'rsx_crypto', 'sha256')
    def h(self, m):
        r = C.sha256(m); return r if isinstance(r, bytes) else H(r)
    def test_empty(self): self.assertEqual(self.h(b''), H('e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855'))
    def test_abc(self): self.assertEqual(self.h(b'abc'), H('ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad'))
    def test_448bit(self): self.assertEqual(self.h(b'abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq'), H('248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1'))
    def test_million_a(self): self.assertEqual(self.h(b'a' * 1000000), H('cdc76e5c9914fb9281a1c7e284d73e67f1809a48a497200e046d39ccc7112cd0'))
    def test_padding_boundaries_consistent(self):
        for n in (55, 56, 63, 64, 65, 119, 120, 128):
            self.assertEqual(len(self.h(b'x' * n)), 32)
            self.assertNotEqual(self.h(b'x' * n), self.h(b'x' * (n + 1)))

class HMAC(unittest.TestCase):
    def setUp(self): need(C, 'rsx_crypto', 'hmac_sha256')
    def m(self, k, d): return C.hmac_sha256(k, d)
    def test_rfc4231_1(self): self.assertEqual(self.m(b'\x0b' * 20, b'Hi There'), H('b0344c61d8db38535ca8afceaf0bf12b881dc200c9833da726e9376c2e32cff7'))
    def test_rfc4231_2(self): self.assertEqual(self.m(b'Jefe', b'what do ya want for nothing?'), H('5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843'))
    def test_rfc4231_3(self): self.assertEqual(self.m(b'\xaa' * 20, b'\xdd' * 50), H('773ea91e36800e46854db8ebd09181a72959098b3ef8c122d9635514ced565fe'))
    def test_rfc4231_6_longkey(self): self.assertEqual(self.m(b'\xaa' * 131, b'Test Using Larger Than Block-Size Key - Hash Key First'), H('60e431591ee0b67f0d8a26aacbf5b77f8e0bc6213728c5140546040f0ee37f54'))

class PBKDF2(unittest.TestCase):
    def setUp(self): need(C, 'rsx_crypto', 'pbkdf2')
    def test_rfc7914_s11(self):
        self.assertEqual(call_pbkdf2(C, b'passwd', b'salt', 1, 64), H(
            '55ac046e56e3089fec1691c22544b605f94185216dde0465e68b9d57c20dacbc'
            '49ca9cccf179b645991664b39d77ef317c71b845b1e30bd509112041d3a19783'))
    def test_password_salt_c1(self): self.assertEqual(call_pbkdf2(C, b'password', b'salt', 1, 32), H('120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b'))
    def test_password_salt_c2(self): self.assertEqual(call_pbkdf2(C, b'password', b'salt', 2, 32), H('ae4d0c95af6b46d32d0adff928f06dd02a303f8ef3c251dfd6e2d85a95474c43'))
    def test_password_salt_c4096(self): self.assertEqual(call_pbkdf2(C, b'password', b'salt', 4096, 32), H('c5e478d59288c841aa530db6845c4c8d962893a001ce4e11a4963873aa98134a'))
    def test_prefix_property(self):
        self.assertEqual(call_pbkdf2(C, b'p', b's', 3, 64)[:20], call_pbkdf2(C, b'p', b's', 3, 20))

class ChaCha20(unittest.TestCase):
    def setUp(self): need(C, 'rsx_crypto', 'chacha20')
    def test_rfc8439_2_4_2(self):
        key = bytes(range(32)); nonce = H('000000000000004a00000000')
        pt = b"Ladies and Gentlemen of the class of '99: If I could offer you only one tip for the future, sunscreen would be it."
        ct = H('6e2e359a2568f98041ba0728dd0d6981e97e7aec1d4360c20a27afccfd9fae0b'
               'f91b65c5524733ab8f593dabcd62b3571639d624e65152ab8f530c359f0861d8'
               '07ca0dbf500d6a6156a38e088a22b65e52bc514d16ccf806818ce91ab7793736'
               '5af90bbf74a35be6b40b8eedf2785e42874d')
        self.assertEqual(call_chacha(C, key, nonce, pt, 1), ct)
        self.assertEqual(call_chacha(C, key, nonce, ct, 1), pt)
    def test_rfc8439_A1_zero_keystream(self):
        ks = H('76b8e0ada0f13d90405d6ae55386bd28bdd219b8a08ded1aa836efcc8b770dc7'
               'da41597c5157488d7724e03fb8d84a376a43b8f41518a11cc387b669b2ee6586')
        self.assertEqual(call_chacha(C, bytes(32), bytes(12), bytes(64), 0), ks)
    def test_lengths(self):
        for n in (0, 1, 63, 64, 65, 1000):
            self.assertEqual(len(call_chacha(C, bytes(32), bytes(12), bytes(n), 1)), n)

class CRC32(unittest.TestCase):
    def setUp(self): need(C, 'rsx_crypto', 'crc32')
    def test_check(self): self.assertEqual(C.crc32(b'123456789'), 0xCBF43926)
    def test_empty(self): self.assertEqual(C.crc32(b''), 0)
    def test_iend(self): self.assertEqual(C.crc32(b'IEND'), 0xAE426082)  # PNG IEND chunk CRC

if __name__ == '__main__': unittest.main()
