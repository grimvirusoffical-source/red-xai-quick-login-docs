import os as _o, sys as _s; _s.path.insert(0, _o.path.dirname(_o.path.abspath(__file__)))
import os, io, unittest, hashlib
import numpy as np
from PIL import Image
from _common import ROOT
import rsx_image as I
import rsx_crypto as C
from redsecretsxai import rs, _image as V


class Visual(unittest.TestCase):
    def test_chacha_matches_rsx_crypto(self):
        k = os.urandom(32)
        self.assertEqual(V.chacha20_keystream(k, 1000), C.chacha20(k, b'\0' * 12, b'\0' * 1000, counter=0))

    def test_kvis_from_public_seed_not_password(self):
        hdr = os.urandom(41)
        blob = b'RSX1' + hdr[4:] + os.urandom(64)
        s = V.header_seed(blob)
        self.assertEqual(s, hashlib.sha256(b'rsx public header seed' + blob[:41]).digest()[:16])
        self.assertEqual(V.visual_key(s), hashlib.sha256(s + b'rsx visual').digest())
        import inspect
        self.assertNotIn('password', inspect.signature(V.encode_image).parameters)
        self.assertNotIn('password', inspect.signature(V.decode_image).parameters)

    def test_roundtrip_sizes_modules_bits(self):
        for bits in (1, 2, 3):
            for m in (3, 5, 6, 9):
                for n in (0, 1, 17, 222, 223, 224, 1500, 5000):
                    b = os.urandom(n)
                    with self.subTest(bits=bits, m=m, n=n):
                        self.assertEqual(I.decode_image(I.encode_image(b, module=m, bits=bits)), b)

    def test_no_border(self):
        b = os.urandom(500)
        self.assertEqual(I.decode_image(I.encode_image(b, border=False)), b)

    def test_real_rsx_blob(self):
        blob = C.seal(b'pw', b'secret text', iters=C.MIN_ITERS)
        png = I.encode_image(blob)
        self.assertNotIn(b'secret text', png)
        self.assertEqual(C.open_(b'pw', I.decode_image(png)), b'secret text')

    def test_local_damage_corrected_by_rs(self):
        b = os.urandom(3000)
        png = I.encode_image(b, module=6)
        a = np.array(Image.open(io.BytesIO(png)).convert('RGB'))
        h = a.shape[0]
        a[h // 2:h // 2 + 18, h // 3:h // 3 + 18] = 255  # 3x3-module blob of damage, data region
        bio = io.BytesIO(); Image.fromarray(a).save(bio, 'PNG')
        self.assertEqual(I.decode_image(bio.getvalue()), b)

    def test_rs_codec(self):
        import random
        for L in (0, 5, 300, 4000):
            d = os.urandom(L); ncw, k = rs.plan(L, 32); n = k + 32
            c = bytearray(rs.encode_interleaved(d, 32))
            for cw in range(ncw):
                for p in random.sample(range(n), 16): c[p * ncw + cw] ^= random.randrange(1, 256)
            self.assertEqual(rs.decode_interleaved(bytes(c), L, 32)[0], d)

    def test_wrong_seed_fails(self):
        b = os.urandom(300)
        png = I.encode_image(b)
        a = np.array(Image.open(io.BytesIO(png)).convert('RGB'))
        # zero the public header strip -> no header -> ValueError, never garbage
        a[V.BORDER_PX:V.BORDER_PX + 6 * 18, :, 0] = 160
        bio = io.BytesIO(); Image.fromarray(a).save(bio, 'PNG')
        with self.assertRaises(ValueError): I.decode_image(bio.getvalue())

    def test_low_contrast(self):
        png = I.encode_image(os.urandom(2000), noise=0)
        a = np.array(Image.open(io.BytesIO(png)).convert('RGB')).astype(int)
        b = V.BORDER_PX
        core = a[b:-b, b:-b]
        self.assertLess(core[..., 0].std(), 12)   # red: base ±10 + levels ±6 + gloss, no hard edges

    def test_v3_options_roundtrip(self):
        for kw in ({}, {'chaff': False, 'skeleton': False}, {'procedural_bg': True}, {'chromatic': True},
                   {'pyramid': True, 'operators': True}, {'deterministic': True}):
            b = os.urandom(1200)
            with self.subTest(**kw):
                self.assertEqual(I.decode_image(I.encode_image(b, **kw)), b)

    def test_deterministic_flag(self):
        b = os.urandom(400)
        self.assertEqual(I.encode_image(b, deterministic=True), I.encode_image(b, deterministic=True))
        self.assertNotEqual(I.encode_image(b), I.encode_image(b))   # default: os.urandom noise

    def test_rotation_and_crop(self):
        b = os.urandom(600)
        a = np.array(Image.open(io.BytesIO(I.encode_image(b))).convert('RGB'))
        for name, x in (('rot90', np.rot90(a)), ('rot180', np.rot90(a, 2)), ('crop3', a[3:-3, 3:-3]),
                        ('pad2', np.pad(a, ((2, 2), (2, 2), (0, 0)), mode='edge'))):
            bio = io.BytesIO(); Image.fromarray(np.ascontiguousarray(x)).save(bio, 'PNG')
            with self.subTest(name): self.assertEqual(I.decode_image(bio.getvalue()), b)

    def test_never_wrong_under_heavy_noise(self):
        rng = np.random.default_rng(5)
        for t in range(6):
            b = os.urandom(1024)
            a = np.array(Image.open(io.BytesIO(I.encode_image(b))).convert('RGB')).astype(float)
            x = np.clip(np.rint(a + rng.normal(0, 5, a.shape)), 0, 255).astype(np.uint8)
            bio = io.BytesIO(); Image.fromarray(x).save(bio, 'PNG')
            try: out = I.decode_image(bio.getvalue())
            except ValueError: continue
            self.assertEqual(out, b, 'silent wrong output')

    def test_predecode_hook(self):
        b = os.urandom(300)
        png = I.encode_image(b)
        seen = {}
        def pre(rgb, hints):
            seen['shape'] = rgb.shape
            return np.ascontiguousarray(np.rot90(rgb)), dict(hints, rotated=True)
        self.assertEqual(I.decode_image(png, predecode=pre), b)
        self.assertEqual(len(seen['shape']), 3)
        with self.assertRaises(ValueError):
            I.decode_image(png, predecode=lambda rgb, h: rgb)

    def test_public_tree_has_no_internal_refs(self):
        pkg = os.path.join(ROOT, 'redsecretsxai')
        for f in os.listdir(pkg):
            if f.endswith('.py'):
                src = open(os.path.join(pkg, f), encoding='utf-8').read()
                with self.subTest(f):
                    self.assertNotIn('image_team', src); self.assertNotIn('image-team', src)


if __name__ == '__main__':
    unittest.main()
