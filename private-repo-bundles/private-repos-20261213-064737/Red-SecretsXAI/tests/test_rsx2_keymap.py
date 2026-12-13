"""RSX2 + keymap/keyd tests (real rsx_keyd.py serve subprocess; only the SSH hop is not exercised)."""
import os, sys, tempfile, unittest, importlib.util, io
from contextlib import redirect_stdout
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import rsx_crypto as r
import rsx_keymap as km

def _load_keyd():
    p = os.path.join(os.path.dirname(__file__), '..', 'server', 'rsx_keyd.py')
    spec = importlib.util.spec_from_file_location('rsx_keyd', p)
    m = importlib.util.module_from_spec(spec); spec.loader.exec_module(m); return m

class RSX2(unittest.TestCase):
    def setUp(self):
        self._saved = r.MIN_ITERS; pass
        self.sk = os.urandom(32)
    def tearDown(self):
        r.MIN_ITERS = self._saved
    def test_roundtrip_needs_both(self):
        b = r.seal2(b'pw', b'msg', self.sk, 3, iters=200_000)
        self.assertEqual(r.open2(b'pw', b, self.sk), b'msg')
        with self.assertRaises(ValueError): r.open2(b'bad', b, self.sk)
        with self.assertRaises(ValueError): r.open2(b'pw', b, os.urandom(32))
    def test_rsx1_still_works(self):
        b = r.seal(b'pw', b'msg', iters=200_000)
        self.assertEqual(r.open_(b'pw', b), b'msg')
        self.assertEqual(r.open_any(b'pw', b), b'msg')
    def test_header_tamper(self):
        b = r.seal2(b'pw', b'msg', self.sk, 1, iters=200_000)
        for i in range(r.HEADER2_LEN):
            mut = b[:i] + bytes([b[i]^1]) + b[i+1:]
            with self.assertRaises(ValueError): r.open2(b'pw', mut, self.sk)
    def test_fp_mismatch(self):
        b = r.seal2(b'pw', b'msg', self.sk, 1, iters=200_000)
        hdr = bytearray(b[:r.HEADER2_LEN]); hdr[13:21] = os.urandom(8)
        with self.assertRaises(ValueError): r.open2(b'pw', bytes(hdr)+b[r.HEADER2_LEN:], self.sk)

class KeydGetMap(unittest.TestCase):
    def setUp(self):
        self.keyd = _load_keyd()
        self.td = tempfile.mkdtemp(); self.sd = tempfile.mkdtemp()
        self.keyd.KEYDIR = self.td; self.keyd.STATEDIR = self.sd
        os.environ.update(RSX_KEYDIR=self.td, RSX_STATEDIR=self.sd,
                          RSX_LOGFILE=os.path.join(self.td,'log'))
        self.n1 = self.keyd.rotate(self.td); self.n2 = self.keyd.rotate(self.td)
        r.MIN_ITERS = 200_000; km.clear_cache()  # real floor
    def tearDown(self):
        r.MIN_ITERS = 200_000
    def _keyd_transport(self, cmd):
        """Starts the real server/rsx_keyd.py serve process per request (same as the SSH forced command)."""
        import subprocess, sys
        env = dict(os.environ, SSH_ORIGINAL_COMMAND=cmd, SSH_CLIENT="127.0.0.1 1 22",
                   RSX_KEYDIR=self.td, RSX_STATEDIR=self.sd)
        r = subprocess.run([sys.executable, os.path.join(os.path.dirname(__file__), "..", "server", "rsx_keyd.py"), "serve"],
                           env=env, capture_output=True, text=True, timeout=30)
        out = r.stdout.strip()
        return out.splitlines()[-1] if out else ""
    def test_getmap_and_open(self):
        kid, key = km.GetMap(self.n1, transport=self._keyd_transport)
        self.assertEqual(kid, self.n1)
        blob = r.seal2(b'pw', b'hi', key, kid, iters=200_000)
        out = r.open2(b'pw', blob, km.as_open2_provider(transport=self._keyd_transport))
        self.assertEqual(out, b'hi')
    def test_revoke(self):
        kid, key = km.GetMap(self.n1, transport=self._keyd_transport)
        blob = r.seal2(b'pw', b'hi', key, kid, iters=200_000)
        self.keyd.revoke(self.n1, self.td); km.clear_cache()
        with self.assertRaises(Exception):
            r.open2(b'pw', blob, km.as_open2_provider(transport=self._keyd_transport))
    def test_rate_limit(self):
        self.keyd.RATE_MAX = 2; self.keyd.RATE_WINDOW = 60
        os.environ['SSH_CLIENT'] = '1.1.1.1 1 22'
        os.environ['SSH_ORIGINAL_COMMAND'] = 'get'
        codes = []
        for _ in range(4):
            buf = io.StringIO()
            with redirect_stdout(buf): codes.append(self.keyd.serve())
        self.assertEqual(codes[-1], 1)

if __name__ == '__main__':
    unittest.main()
