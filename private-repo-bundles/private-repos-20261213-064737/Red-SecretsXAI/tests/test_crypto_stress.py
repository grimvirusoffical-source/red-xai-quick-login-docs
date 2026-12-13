import os as _o, sys as _s; _s.path.insert(0, _o.path.dirname(_o.path.abspath(__file__)))
import os, struct, random, time, unittest
from _common import load, need
C = load('rsx_crypto')
HDR = 4 + 1 + 4 + 16 + 12 + 4   # 41
PW = b'correct horse battery staple'

_blob_cache = {}
def sealed(pt, pw=PW):
    k = (pw, pt)
    if k not in _blob_cache:
        try: _blob_cache[k] = C.seal(pw, pt, iters=FAST_ITERS)   # cheap KDF; same code path otherwise
        except TypeError: _blob_cache[k] = C.seal(pw, pt)
    return _blob_cache[k]
FAST_ITERS = 200_000  # documented minimum (no weakened KDF)
def _unused():
    return _blob_cache[k]

class Base(unittest.TestCase):
    def setUp(self):
        need(C, 'rsx_crypto', 'seal', 'open_')
        self._min = getattr(C, 'MIN_ITERS', None)
        if self._min is not None: pass
    def tearDown(self):
        if getattr(self, '_min', None) is not None: C.MIN_ITERS = self._min
    def rejects(self, blob, pw=PW, msg=''):
        try:
            C.open_(pw, blob)
        except ValueError:
            return
        except Exception as e:
            self.fail('non-ValueError %r for %s (error-type oracle / crash)' % (e, msg))
        self.fail('tampered blob ACCEPTED: ' + msg)

class Format(Base):
    def test_layout_default_iters(self):
        b = C.seal(PW, b'hello')   # real default (slow: ~1 min in pure Python)
        self.assertEqual(C.open_(PW, b), b'hello')
        self.assertEqual(b[:4], b'RSX1')
        iters = struct.unpack('>I', b[5:9])[0]
        self.assertGreaterEqual(iters, 200000, 'iterations below spec minimum')
        self.assertEqual(struct.unpack('>I', b[37:41])[0], 5)
        self.assertEqual(len(b), HDR + 5 + 32)
    def test_fresh_salt_nonce(self):
        a, b = C.seal(PW, b'x', iters=FAST_ITERS), C.seal(PW, b'x', iters=FAST_ITERS)
        self.assertNotEqual(a[9:25], b[9:25], 'salt reused')
        self.assertNotEqual(a[25:37], b[25:37], 'nonce reused')
        self.assertNotEqual(a[HDR:], b[HDR:])

class RoundTrip(Base):
    SIZES = [0, 1, 2, 15, 16, 31, 32, 33, 63, 64, 65, 127, 128, 255, 256, 1023, 1024, 4095, 4096, 65535, 65536]
    def test_sizes(self):
        rnd = random.Random(1)
        for n in self.SIZES:
            pt = bytes(rnd.getrandbits(8) for _ in range(n))
            with self.subTest(n=n):
                self.assertEqual(C.open_(PW, sealed(pt)), pt)
    def test_passwords(self):
        for pw in (b'', b'a', b'\x00' * 5, 'pässwörd ✓'.encode(), b'x' * 1000):
            with self.subTest(pw=pw[:10]):
                self.assertEqual(C.open_(pw, sealed(b'msg', pw)), b'msg')

class WrongPassword(Base):
    def test_wrong(self):
        b = sealed(b'secret message')
        for pw in (b'', PW[:-1], PW.upper(), b'correct horse battery stapla'):
            with self.subTest(pw=pw): self.rejects(b, pw, 'wrong pw %r' % pw)

    @unittest.expectedFailure
    def test_known_limit_trailing_nul(self):
        """KNOWN LIMIT (documented, docs/spec/ 'RSX1/RSX2 known limits').
        RSX1/RSX2 use PBKDF2-HMAC-SHA256 with the password as the HMAC key. HMAC
        zero-pads keys shorter than the block size (64 B), so P and P||0x00...
        are the SAME key (RFC 2104 / RFC 8018 standard behaviour, not a bug in our
        code). Fixing it would change the frozen legacy formats; RSX3/KXAI use
        Argon2id, which is not affected. Kept as expectedFailure so a future
        change in behaviour is noticed."""
        b = sealed(b'secret message')
        self.rejects(b, PW + b'\x00', 'wrong pw with trailing NUL')

class Tamper(Base):
    def test_every_bit_flip(self):
        b = sealed(b'attack at dawn!!')
        # Real 200k KDF on every case; fewer cases (bits 0 and 7 of every byte), never weaker params.
        for i in range(len(b)):
            for bit in (0, 7):
                t = bytearray(b); t[i] ^= 1 << bit
                with self.subTest(byte=i, bit=bit): self.rejects(bytes(t), msg='flip byte %d bit %d' % (i, bit))
    def test_truncate_extend(self):
        b = sealed(b'attack at dawn!!')
        for n in range(len(b)):
            with self.subTest(trunc=n): self.rejects(b[:n], msg='truncated to %d' % n)
        for ext in (b'\x00', b'A' * 32, os.urandom(100)):
            self.rejects(b + ext, msg='extended by %d' % len(ext))
        self.rejects(b[:-32] + bytes(32), msg='zero tag')
    def test_length_field(self):
        b = sealed(b'0123456789abcdef')
        for L in (0, 1, 15, 17, 32, 0xFFFFFFFF, 0x7FFFFFFF):
            t = b[:37] + struct.pack('>I', L) + b[41:]
            with self.subTest(L=L): self.rejects(t, msg='len=%d' % L)
    def test_version_magic(self):
        b = sealed(b'hi')
        self.rejects(b'RSX2' + b[4:], msg='magic'); self.rejects(b[:4] + b'\x09' + b[5:], msg='version')
    def test_open_enforces_iteration_floor(self):
        """Spec says >=200k iterations. open_ should refuse weak blobs (anyone can mint iters=1 blobs)."""
        from _attack import craft_rsx1
        b = craft_rsx1(C, PW, b'hi', 4)   # attacker-crafted weak blob; must be REJECTED
        if self._min is not None: C.MIN_ITERS = self._min   # real floor
        self.assertGreaterEqual(C.MIN_ITERS, 200000)
        self.rejects(b, msg='blob with iters=%d accepted by open_ (no floor)' % 4)
    def test_seal_enforces_iteration_floor(self):
        if self._min is not None: C.MIN_ITERS = self._min
        try: C.seal(PW, b'x', iters=1)
        except ValueError: return
        self.fail('seal() accepts iters=1 (spec requires >=200k)')
    def test_iteration_cost_dos(self):
        """A crafted blob can make open_ run MAX_ITERS PBKDF2 rounds before the MAC check."""
        mx = getattr(C, 'MAX_ITERS', 0xFFFFFFFF)
        t0 = time.perf_counter(); C.pbkdf2(b'p', b's' * 16, 2000, 64); per = (time.perf_counter() - t0) / 2000
        est = per * mx
        print('\n[dos] MAX_ITERS=%d, est. open_ cost of crafted blob = %.0f s' % (mx, est))
        self.assertLess(est, 600, 'crafted header forces ~%.0f s of KDF per decode attempt' % est)
    def test_iteration_cap_fast_reject(self):
        mx = getattr(C, 'MAX_ITERS', None)
        if mx is None: self.skipTest('no MAX_ITERS')
        b = sealed(b'hi')
        for it in (mx + 1, 10_000_000, 0xFFFFFFFF):
            t = b[:5] + struct.pack('>I', it) + b[9:]
            t0 = time.time(); self.rejects(t, msg='iters=%d' % it)
            self.assertLess(time.time() - t0, 1.0, 'iters above cap not rejected before KDF')
        try: C.seal(PW, b'x', iters=mx + 1)
        except ValueError: pass
        else: self.fail('seal accepts iters above MAX_ITERS')
    def test_iteration_tamper_rejected(self):
        b = sealed(b'hi')
        for it in (0, 1, 5, 1000):
            t = b[:5] + struct.pack('>I', it) + b[9:]
            with self.subTest(iters=it): self.rejects(t, msg='iters=%d' % it)
    def test_huge_iters_fast_fail(self):
        """DoS: iters=0xFFFFFFFF must be refused quickly, not run billions of HMACs."""
        b = sealed(b'hi')
        t = b[:5] + b'\xff\xff\xff\xff' + b[9:]
        t0 = time.time(); self.rejects(t, msg='iters=2^32-1')
        self.assertLess(time.time() - t0, 30, 'huge iteration count not capped (DoS)')
    def test_splice_ciphertexts(self):
        a, b = sealed(b'AAAAAAAAAAAAAAAA'), sealed(b'BBBBBBBBBBBBBBBB')
        self.rejects(a[:HDR] + b[HDR:], msg='header of A + body of B')
        self.rejects(a[:-32] + b[-32:], msg='tag swap')

class Fuzz(Base):
    def test_random_garbage(self):
        rnd = random.Random(0xC0FFEE)
        for i in range(300):
            n = rnd.choice([0, 1, 40, 41, 72, 73, 100, rnd.randrange(500)])
            g = bytes(rnd.getrandbits(8) for _ in range(n))
            if rnd.random() < .5: g = b'RSX1\x01' + struct.pack('>I', 200000) + g[9:]
            with self.subTest(i=i): self.rejects(g, msg='garbage #%d' % i)
    def test_random_mutations(self):
        rnd = random.Random(1234)
        b = sealed(b'fuzz target payload')
        for i in range(300):
            t = bytearray(b)
            for _ in range(rnd.randint(1, 4)):
                op = rnd.randrange(3); p = rnd.randrange(len(t))
                if op == 0: t[p] = rnd.randrange(256)
                elif op == 1: del t[p]
                else: t.insert(p, rnd.randrange(256))
            if bytes(t) == b: continue
            with self.subTest(i=i): self.rejects(bytes(t), msg='mutation #%d' % i)

class TimingInfo(Base):
    """INFORMATIONAL: rough check that tag compare time doesn't depend on #matching prefix bytes."""
    def test_tag_compare_timing(self):
        f = None
        for nm in ('ct_equal', 'ct_eq', 'constant_time_eq', 'consteq', 'const_eq', 'compare_digest', '_ct_eq', 'ct_compare', 'bytes_eq'):
            if callable(getattr(C, nm, None)): f = getattr(C, nm); break
        if f is None: self.skipTest('no exposed constant-time compare function found')
        a = os.urandom(32)
        early = bytes([a[0] ^ 1]) + a[1:]; late = a[:31] + bytes([a[31] ^ 1])
        def t(x):
            best = 1e9
            for _ in range(30):
                s = time.perf_counter()
                for _ in range(2000): f(a, x)
                best = min(best, time.perf_counter() - s)
            return best
        te, tl = t(early), t(late)
        ratio = tl / te
        print('\n[timing] %s early-diff=%.3fms late-diff=%.3fms ratio=%.2f' % (f.__name__, te*1e3, tl*1e3, ratio))
        self.assertTrue(f(a, a)); self.assertFalse(f(a, early)); self.assertFalse(f(a, late))
        self.assertFalse(f(a, a[:31]), 'length mismatch compares equal')
        if ratio > 1.5: print('[timing] WARNING possible early-exit leak (informational)')
