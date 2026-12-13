"""Unit tests for redsecretsxai/rs.py (Reed-Solomon GF(2^8) + interleaving)."""
import importlib.util, os, random, unittest

_P = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "redsecretsxai", "rs.py")
_spec = importlib.util.spec_from_file_location("rs_under_test", _P)
rs = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(rs)


def _enc(d, nsym):
    return bytearray(rs.encode_interleaved(d, nsym))


class TestRS(unittest.TestCase):
    def setUp(self):
        self.r = random.Random(1234)

    def rb(self, n):
        return bytes(self.r.getrandbits(8) for _ in range(n))

    def test_gf_tables(self):
        for a in range(1, 256):
            self.assertEqual(rs.gf_mul(a, rs.gf_inv(a)), 1)
            for b in (0, 1, 2, 87, 255):
                self.assertEqual(int(rs.MUL_NP[a, b]), rs.gf_mul(a, b))

    def test_clean_roundtrip_and_systematic(self):
        for L in (0, 1, 2, 64, 223, 224, 1000, 16384):
            d = self.rb(L)
            c = rs.encode_interleaved(d, 32)
            self.assertEqual(len(c), rs.coded_len(L, 32))
            self.assertEqual(rs.decode_interleaved(c, L, 32), (d, 0))

    def test_random_errors_up_to_t(self):
        for _ in range(150):
            nsym = self.r.choice([1, 2, 3, 8, 17, 32, 64])
            L = self.r.randint(1, 2500)
            d = self.rb(L)
            c = _enc(d, nsym)
            ncw, k = rs.plan(L, nsym)
            n = k + nsym
            tot = 0
            for cw in range(ncw):
                for p in self.r.sample(range(n), self.r.randint(0, nsym // 2)):
                    c[p * ncw + cw] ^= self.r.randint(1, 255)
                    tot += 1
            out, fixed = rs.decode_interleaved(bytes(c), L, nsym)
            self.assertEqual(out, d)
            self.assertEqual(fixed, tot)

    def test_shortened_full_length(self):
        # k = 255-nsym exactly (unshortened) and heavily shortened (k=1)
        for L, nsym in ((223, 32), (1, 32), (1, 254), (254, 1)):
            d = self.rb(L)
            c = _enc(d, nsym)
            for p in self.r.sample(range(len(c)), nsym // 2):
                c[p] ^= 0xA5
            self.assertEqual(rs.decode_interleaved(bytes(c), L, nsym)[0], d)

    def test_beyond_t_detected_not_crash(self):
        mis = 0
        for _ in range(200):
            d = self.rb(50)
            c = _enc(d, 8)
            for p in self.r.sample(range(len(c)), 9):
                c[p] ^= self.r.randint(1, 255)
            try:
                out, _ = rs.decode_interleaved(bytes(c), 50, 8)
                mis += out != d
            except rs.RSError:
                pass
        self.assertLessEqual(mis, 2)  # miscorrection is possible but rare

    def test_burst_spread_by_interleave(self):
        d = self.rb(4000)
        nsym = 32
        ncw, _ = rs.plan(len(d), nsym)
        c = _enc(d, nsym)
        for i in range(500, 500 + 16 * ncw):  # burst of 16*ncw consecutive bytes
            c[i] ^= 0xFF
        self.assertEqual(rs.decode_interleaved(bytes(c), len(d), nsym)[0], d)
        c = _enc(d, nsym)
        for i in range(500, 500 + 17 * ncw):
            c[i] ^= 0xFF
        with self.assertRaises(rs.RSError):
            rs.decode_interleaved(bytes(c), len(d), nsym)

    def test_erasures(self):
        for _ in range(100):
            nsym = self.r.choice([4, 8, 16, 32])
            L = self.r.randint(1, 1500)
            d = self.rb(L)
            c = _enc(d, nsym)
            ncw, k = rs.plan(L, nsym)
            n = k + nsym
            er = []
            for cw in range(ncw):
                v = self.r.randint(0, nsym)
                e = (nsym - v) // 2
                pos = self.r.sample(range(n), v + e)
                for j, p in enumerate(pos):
                    off = p * ncw + cw
                    if j < v:
                        er.append(off)
                        if self.r.random() < 0.8:
                            c[off] ^= self.r.randint(1, 255)
                    else:
                        c[off] ^= self.r.randint(1, 255)
            self.assertEqual(rs.decode_interleaved(bytes(c), L, nsym, erasures=er)[0], d)

    def test_erasures_double_capacity(self):
        d = self.rb(100)
        c = _enc(d, 16)
        for p in range(16):
            c[p] = 0
        with self.assertRaises(rs.RSError):
            rs.decode_interleaved(bytes(c), 100, 16)
        self.assertEqual(rs.decode_interleaved(bytes(c), 100, 16, erasures=range(16))[0], d)

    def test_bad_params(self):
        for nsym in (0, -1, 255, 300):
            with self.assertRaises(rs.RSError):
                rs.encode_interleaved(b"abc", nsym)
            with self.assertRaises(ValueError):
                rs.decode_interleaved(b"x" * 600, 3, nsym)
        with self.assertRaises(rs.RSError):
            rs.decode_interleaved(b"abc", 100, 8)  # short stream
        with self.assertRaises(rs.RSError):
            rs.plan(-1, 8)


if __name__ == "__main__":
    unittest.main()
