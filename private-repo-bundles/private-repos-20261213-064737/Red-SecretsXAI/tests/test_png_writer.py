"""PNG writer: fixed-size padded IDAT, pixel identity, early geometry check (Red-XAI team)."""
from __future__ import annotations

import io
import os
import struct
import time
import unittest
import zlib

import numpy as np
from PIL import Image

import redsecretsxai._image as im
from redsecretsxai import decode_image, encode_image
from redsecretsxai._image import band_total_size


def _chunks(png: bytes):
    o, out = 8, []
    while o < len(png):
        (ln,) = struct.unpack(">I", png[o:o + 4])
        out.append((png[o + 4:o + 8], png[o + 8:o + 8 + ln]))
        o += 12 + ln
    return out


class TestPngWriter(unittest.TestCase):
    def test_pixels_identical_and_core_chunks(self):
        rng = np.random.default_rng(1)
        for shape in ((1, 1), (37, 41), (265, 265)):
            a = rng.integers(0, 256, shape + (3,), dtype=np.uint8)
            png = im._to_png(a, carrier=False)
            self.assertTrue(np.array_equal(np.asarray(Image.open(io.BytesIO(png)).convert("RGB")), a))
            self.assertEqual([t for t, _ in _chunks(png)], [b"IHDR", b"IDAT", b"IEND"])

    def test_zlib_stream_decodes_to_filtered_rows(self):
        a = np.random.default_rng(2).integers(0, 256, (20, 30, 3), dtype=np.uint8)
        idat = dict(_chunks(im._to_png(a, carrier=False)))[b"IDAT"]
        raw = zlib.decompress(idat)
        self.assertEqual(len(raw), 20 * (30 * 3 + 1))

    def test_equal_size_per_band_across_seeds(self):
        for band in (0, 1, 2):
            t = band_total_size(band)
            sizes = set()
            for _ in range(4):
                blob = b"RSX3" + os.urandom(t - 4)
                png = encode_image(blob, seed=os.urandom(16))
                sizes.add(len(png))
            self.assertEqual(len(sizes), 1, "band %d sizes %s" % (band, sizes))
            self.assertEqual(decode_image(png), blob)

    def test_over_ceiling_raises_clearly(self):
        a = np.random.default_rng(3).integers(0, 256, (265, 265, 3), dtype=np.uint8)
        with self.assertRaisesRegex(ValueError, "IDAT ceiling"):
            im._to_png(a)            # random noise is not a carrier; band ceiling must refuse

    def test_band9_fails_fast_with_clear_error(self):
        blob = b"RSX3" + bytes(band_total_size(9) - 4)
        t0 = time.perf_counter()
        with self.assertRaisesRegex(ValueError, r"largest band that fits at module=5 is band 5"):
            encode_image(blob)
        self.assertLess(time.perf_counter() - t0, 2.0)

    def test_band6_fails_fast(self):
        blob = b"RSX3" + bytes(band_total_size(6) - 4)
        t0 = time.perf_counter()
        with self.assertRaisesRegex(ValueError, "band 5"):
            encode_image(blob)
        self.assertLess(time.perf_counter() - t0, 2.0)


if __name__ == "__main__":
    unittest.main()
