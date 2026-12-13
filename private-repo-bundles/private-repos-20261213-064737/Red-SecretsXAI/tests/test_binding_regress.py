"""Regressions from the SDK stress findings, run against the real librsx."""
import os, sys, tempfile, threading, unittest
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
from redsecretsxai import _librsx as N

class BindingRegress(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.d = tempfile.mkdtemp()
        cls.s = N.session_open(b"regress pw", os.path.join(cls.d, "k.kxai"))
    @classmethod
    def tearDownClass(cls):
        cls.s.close()
    def test_int_plaintext_rejected(self):          # P01
        with self.assertRaises(TypeError): N.seal(self.s, 5)
    def test_none_and_str_rejected(self):
        for bad in (None, "text", [1, 2], 3.5):
            with self.subTest(bad=bad), self.assertRaises(TypeError): N.seal(self.s, bad)
        with self.assertRaises(TypeError): N.open_(self.s, None)
    def test_bytes_like_ok(self):
        for good in (b"x", bytearray(b"x"), memoryview(b"x")):
            self.assertEqual(N.open_(self.s, N.seal(self.s, good)), b"x")
    def test_auth_vs_format(self):
        b = bytearray(N.seal(self.s, b"x", aad=b"a")); b[-1] ^= 1
        with self.assertRaises(N.AuthError): N.open_(self.s, bytes(b), aad=b"a")
        with self.assertRaises(N.FormatError): N.open_(self.s, b"garbage-not-rsx", aad=b"a")
    def test_double_close_idempotent(self):
        s2 = N.session_open(b"regress pw", os.path.join(self.d, "k.kxai")); s2.close(); s2.close()
    def test_concurrent_one_session(self):
        errs = []
        def w(n):
            for i in range(30):
                m = b"t%d-%d" % (n, i)
                try:
                    if N.open_(self.s, N.seal(self.s, m)) != m: errs.append(m)
                except Exception as e: errs.append(e)
        ts = [threading.Thread(target=w, args=(n,)) for n in range(6)]
        [t.start() for t in ts]; [t.join() for t in ts]
        self.assertEqual(errs, [])

if __name__ == "__main__":
    unittest.main()
