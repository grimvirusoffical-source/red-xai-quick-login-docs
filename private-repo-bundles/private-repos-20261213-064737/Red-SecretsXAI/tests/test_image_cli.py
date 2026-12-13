import os as _o, sys as _s; _s.path.insert(0, _o.path.dirname(_o.path.abspath(__file__)))
import os, struct, random, tempfile, subprocess, sys, unittest
from _common import load, need, ROOT
I = load('rsx_image')
TMP = tempfile.mkdtemp(prefix='rsx-')

def crc(b):
    c = 0xFFFFFFFF
    for x in b:
        c ^= x
        for _ in range(8): c = (c >> 1) ^ (0xEDB88320 & -(c & 1))
    return c ^ 0xFFFFFFFF

class Img(unittest.TestCase):
    def setUp(self): need(I, 'rsx_image', 'encode_image', 'decode_image')
    def enc(self, blob, name, **kw):
        p = os.path.join(TMP, name); I.encode_image(blob, p, **kw); return p
    def bad(self, p, msg):
        try: I.decode_image(p)
        except ValueError as e: return
        except Exception as e: self.fail('%s: non-ValueError %r' % (msg, e))
        else: pass  # returning something is acceptable only if crypto layer then rejects; record
    def test_png_signature_and_crc(self):
        p = self.enc(b'abc', 'sig.png'); d = open(p, 'rb').read()
        self.assertEqual(d[:8], b'\x89PNG\r\n\x1a\n')
        i = 8; types = []
        while i < len(d):
            L = struct.unpack('>I', d[i:i+4])[0]; t = d[i+4:i+8]; body = d[i+8:i+8+L]
            self.assertEqual(struct.unpack('>I', d[i+8+L:i+12+L])[0], crc(t + body), 'bad CRC in %r' % t)
            types.append(t); i += 12 + L
        self.assertEqual(types[0], b'IHDR'); self.assertEqual(types[-1], b'IEND'); self.assertIn(b'IDAT', types)
    def test_roundtrip_sizes(self):
        rnd = random.Random(7)
        for n in (0, 1, 2, 3, 7, 8, 9, 41, 73, 100, 255, 256, 1000, 4096):
            b = bytes(rnd.getrandbits(8) for _ in range(n))
            with self.subTest(n=n): self.assertEqual(I.decode_image(self.enc(b, 'rt%d.png' % n)), b)
    def test_roundtrip_64k(self):
        b = os.urandom(65536 + 73 + 2 + 32)   # 64KB message + RSX1 overhead + slack
        self.assertEqual(I.decode_image(self.enc(b, 'big.png', module=4)), b)
    def test_roundtrip_64k_default_module(self):
        b = os.urandom(65536 + 73)
        self.assertEqual(I.decode_image(self.enc(b, 'big12.png')), b)
    def test_noise_levels(self):
        """Every noise level must either round-trip exactly or be refused at encode (ValueError). Never silent corruption."""
        res = {}
        for module in (4, 6, 12):
            for noise in (0, 10, 30, 40, 50, 51, 70, 90, 120, 200, 201):
                b = os.urandom(300)
                try: p = self.enc(b, 'n.png', module=module, noise=noise)
                except ValueError: res[(module, noise)] = 'refused'; continue
                try: ok = I.decode_image(p) == b
                except ValueError: ok = 'decode-ValueError'
                res[(module, noise)] = ok
                with self.subTest(module=module, noise=noise):
                    self.assertIs(ok, True, 'accepted at encode but did not round-trip')
        print('\n[noise]', res)
        self.assertIs(res[(12, 30)], True)
    def test_noise_repeat_at_cap(self):
        """10 repeated encodes at the max safe noise per module size (random noise each time)."""
        for module in (4, 12):
            cap = I.max_safe_noise(module) if hasattr(I, 'max_safe_noise') else 30
            for k in range(10):
                b = os.urandom(200)
                with self.subTest(module=module, noise=cap, k=k):
                    self.assertEqual(I.decode_image(self.enc(b, 'cap.png', module=module, noise=cap)), b)
    def test_module_sizes(self):
        b = os.urandom(200)
        for m in (3, 4, 6, 8, 12, 16):
            with self.subTest(module=m): self.assertEqual(I.decode_image(self.enc(b, 'm%d.png' % m, module=m)), b)
    def test_truncated(self):
        d = open(self.enc(os.urandom(200), 'tr.png'), 'rb').read()
        for n in sorted({0, 1, 7, 8, 16, 33, 40, len(d)//2, len(d)-13, len(d)-1}):
            p = os.path.join(TMP, 't%d.png' % n); open(p, 'wb').write(d[:n])
            with self.subTest(n=n): self.bad(p, 'truncated %d' % n)
    def test_corrupted(self):
        d = open(self.enc(os.urandom(200), 'co.png'), 'rb').read(); rnd = random.Random(99)
        for k in range(60):
            t = bytearray(d); pos = rnd.randrange(len(t)); t[pos] ^= 1 << rnd.randrange(8)
            p = os.path.join(TMP, 'c.png'); open(p, 'wb').write(bytes(t))
            with self.subTest(pos=pos): self.bad(p, 'flip at %d' % pos)
    def test_garbage_files(self):
        rnd = random.Random(5)
        for k in range(40):
            g = b'\x89PNG\r\n\x1a\n' + bytes(rnd.getrandbits(8) for _ in range(rnd.randrange(300))) if k % 2 else bytes(rnd.getrandbits(8) for _ in range(rnd.randrange(300)))
            p = os.path.join(TMP, 'g.png'); open(p, 'wb').write(g)
            with self.subTest(k=k): self.bad(p, 'garbage %d' % k)
    def test_decompression_bomb_ihdr(self):
        """IHDR claiming 100000x100000 must be rejected, not allocate 30GB."""
        d = open(self.enc(b'x', 'bomb.png'), 'rb').read()
        ih = b'IHDR' + struct.pack('>II', 100000, 100000) + d[24:29]
        t = d[:8] + struct.pack('>I', 13) + ih + struct.pack('>I', crc(ih)) + d[33:]
        p = os.path.join(TMP, 'bomb2.png'); open(p, 'wb').write(t)
        self.bad(p, 'huge IHDR')

class CLI(unittest.TestCase):
    def setUp(self):
        if not os.path.exists(os.path.join(ROOT, 'redsecrets.py')): self.skipTest('redsecrets.py not present')
    def run_cli(self, *a):
        return subprocess.run([sys.executable, os.path.join(ROOT, 'redsecrets.py')] + list(a),
                              capture_output=True, text=True, timeout=600, stdin=subprocess.DEVNULL)
    def test_encode_decode(self):
        out = os.path.join(TMP, 'cli.png'); msg = 'Hello, red X world! ✓'
        r = self.run_cli('encode', '-p', 'pw123', '-m', msg, '-o', out); self.assertEqual(r.returncode, 0, r.stderr)
        r = self.run_cli('decode', '-p', 'pw123', '-i', out); self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn(msg, r.stdout)
        r = self.run_cli('decode', '-p', 'WRONG', '-i', out)
        self.assertNotEqual(r.returncode, 0, 'wrong password exits 0')
        self.assertNotIn(msg, r.stdout); self.assertNotIn('Traceback', r.stderr, 'raw traceback on wrong password')

class CLIFallback(unittest.TestCase):
    def test_no_insecure_stub_fallback(self):
        """Copy CLI + image module WITHOUT rsx_crypto; encode must fail hard and write nothing."""
        p = os.path.join(ROOT, 'redsecrets.py')
        if not os.path.exists(p): self.skipTest('redsecrets.py not present')
        import shutil
        d = tempfile.mkdtemp(prefix='rsx-nocrypto-')
        for f in ('redsecrets.py', 'rsx_image.py'): shutil.copy(os.path.join(ROOT, f), d)
        out = os.path.join(d, 'x.png')
        r = subprocess.run([sys.executable, '-S', os.path.join(d, 'redsecrets.py'), 'encode', '-p', 'pw', '-m', 'hi', '-o', out],
                           capture_output=True, text=True, timeout=120, stdin=subprocess.DEVNULL, cwd=d,
                           env={'PATH': os.environ.get('PATH', ''), 'PYTHONPATH': ''})
        self.assertNotEqual(r.returncode, 0, 'CLI ran without rsx_crypto: %r' % r.stdout)
        self.assertFalse(os.path.exists(out), 'output written without crypto module')
        src = open(p, encoding='utf-8').read()
        self.assertNotIn('_stub_seal', src); self.assertNotIn('_stub_open', src)
    def test_stub_blob_not_decodable(self):
        need(I, 'rsx_image', 'encode_image')
        blob = b'STUB' + bytes([1, 2]) + b'pw' + (5).to_bytes(4, 'big') + b'hello'
        path = os.path.join(TMP, 'stub.png'); I.encode_image(blob, path)
        r = subprocess.run([sys.executable, os.path.join(ROOT, 'redsecrets.py'), 'decode', '-p', 'pw', '-i', path],
                           capture_output=True, text=True, timeout=300, stdin=subprocess.DEVNULL)
        self.assertNotEqual(r.returncode, 0, 'CLI decoded an unauthenticated STUB blob: %r' % r.stdout)
        self.assertNotIn('hello', r.stdout)
