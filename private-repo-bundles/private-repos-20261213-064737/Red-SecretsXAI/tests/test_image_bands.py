import os as _o, sys as _s; _s.path.insert(0, _o.path.dirname(_o.path.abspath(__file__)))
import io, json, os, unittest
from PIL import Image
from _common import ROOT
from redsecretsxai import _image as V

BANDS_AAD0 = (383, 1151, 4223, 16511, 65682, 262347, 1049007, 4195647, 16782207, 67128447)


class Bands(unittest.TestCase):
    def test_band_totals_match_frozen_table_and_vectors(self):
        self.assertEqual(V.band_totals(), BANDS_AAD0)
        j = json.load(open(os.path.join(ROOT, 'vectors', 'rsxc.json')))
        self.assertEqual(tuple(b['total_size_aad0'] for b in j['bands']), BANDS_AAD0)

    def test_rejects_non_band_lengths(self):
        for n in (0, 1, 382, 384, 1000, 1150, 1152, 4222, 4224):
            with self.subTest(n=n), self.assertRaises(ValueError):
                V.encode_image(os.urandom(n), require_band=True)

    def test_accepts_band_totals_and_autosizes_smallest(self):
        for band in range(3):
            n = V.band_total_size(band)
            blob = os.urandom(n)
            png = V.encode_image(blob, require_band=True)
            self.assertEqual(V.decode_image(png), blob)
            w, h = Image.open(io.BytesIO(png)).size
            p = V.plan(n)
            self.assertEqual((w, h), (p.width, p.height))
            # smallest: one module less per side would not fit this band
            self.assertLess(V.max_payload(w - V.DEFAULT_MODULE), n)

    def test_rsxd_sized_random_blob_is_opaque(self):
        """A duress/nested blob has no magic (salt, slots, random bytes): any band-total
        length must round-trip unchanged with require_band=True, no format sniffing."""
        for band in (0, 1):
            blob = os.urandom(V.band_total_size(band))
            self.assertNotEqual(blob[:4], b'RSXC')
            self.assertEqual(V.decode_image(V.encode_image(blob, require_band=True)), blob)
            self.assertEqual(V.decode_image(V.encode_image(blob)), blob)


if __name__ == '__main__':
    unittest.main()
