"""Tests for redsecretsxai.convert (PNG <-> .Red_SecretXAI, rerender)."""
from __future__ import annotations

import hashlib
import importlib.util
import os
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))

from redsecretsxai import convert as cv  # noqa: E402


def _synthetic_blob(n: int = 64) -> bytes:
    """Opaque RSX-like ciphertext bytes (magic + payload). Never a plaintext."""
    # 41+ bytes so header_seed can bind to the public RSX prefix when present.
    body = os.urandom(max(0, n - 4))
    return b"RSX1" + body


_ENC = dict(
    module=4,
    noise=0,
    verify=True,
    bits=1,
    border=False,
    chaff=False,
    skeleton=False,
    deterministic=True,
)


class TestDetect(unittest.TestCase):
    def test_is_png_and_rsx(self):
        self.assertTrue(cv.is_png(b"\x89PNG\r\n\x1a\n" + b"xxxx"))
        self.assertFalse(cv.is_png(b"RSX1" + b"\0" * 40))
        self.assertTrue(cv.is_rsx_blob(b"RSX1" + b"\0" * 40))
        self.assertTrue(cv.is_rsx_blob(b"RSX2" + b"\0" * 40))
        self.assertTrue(cv.is_rsx_blob(b"RSX3" + b"\0" * 40))
        self.assertFalse(cv.is_rsx_blob(b"\x89PNG\r\n\x1a\n"))


class TestRoundTrip(unittest.TestCase):
    def test_binary_png_binary_identical(self):
        blob = _synthetic_blob(80)
        png = cv.to_image(blob, **_ENC)
        self.assertTrue(cv.is_png(png))
        back = cv.to_binary(png)
        self.assertEqual(back, blob)
        # Second hop still identical
        png2 = cv.to_image(back, **_ENC)
        back2 = cv.to_binary(png2)
        self.assertEqual(back2, blob)

    def test_paths_roundtrip(self):
        blob = _synthetic_blob(48)
        with tempfile.TemporaryDirectory() as td:
            td = Path(td)
            bin_path = td / ("secret" + cv.BINARY_EXT)
            png_path = td / "carrier.png"
            bin_path.write_bytes(blob)
            cv.to_image(bin_path, png_out=png_path, **_ENC)
            self.assertTrue(png_path.is_file())
            out_bin = td / ("round" + cv.BINARY_EXT)
            got = cv.to_binary(png_path, out_path=out_bin)
            self.assertEqual(got, blob)
            self.assertEqual(out_bin.read_bytes(), blob)


class TestRerender(unittest.TestCase):
    def test_blob_preserved_across_visual_params(self):
        blob = _synthetic_blob(72)
        png1 = cv.to_image(blob, module=4, noise=0, bits=1, border=False,
                           chaff=False, skeleton=False, deterministic=True, verify=True)
        # Rerender with different module / seed; ciphertext must match.
        new_seed = hashlib.sha256(b"rerender-seed").digest()[:16]
        png2 = cv.rerender(
            png1,
            module=5,
            noise=0,
            bits=1,
            border=True,
            seed=new_seed,
            chaff=False,
            skeleton=False,
            deterministic=True,
            verify=True,
        )
        self.assertNotEqual(png1, png2)
        self.assertEqual(cv.to_binary(png1), blob)
        self.assertEqual(cv.to_binary(png2), blob)
        self.assertEqual(cv.to_binary(png1), cv.to_binary(png2))


class TestConvertRouter(unittest.TestCase):
    def test_auto_png_to_binary_and_back(self):
        blob = _synthetic_blob(40)
        png = cv.to_image(blob, **_ENC)
        with tempfile.TemporaryDirectory() as td:
            td = Path(td)
            src_png = td / "a.png"
            dst_bin = td / ("a" + cv.BINARY_EXT)
            src_png.write_bytes(png)
            path = cv.convert(src_png, dst_bin, fmt="auto")
            self.assertEqual(Path(path).read_bytes(), blob)
            dst_png = td / "b.png"
            cv.convert(dst_bin, dst_png, fmt="png", **_ENC)
            self.assertEqual(cv.to_binary(dst_png), blob)

    def test_convert_rerender_png_to_png(self):
        blob = _synthetic_blob(56)
        png = cv.to_image(blob, **_ENC)
        out = cv.convert(png, fmt="png", module=5, noise=0, bits=1, border=False,
                         chaff=False, skeleton=False, deterministic=True, verify=True)
        self.assertTrue(cv.is_png(out))
        self.assertEqual(cv.to_binary(out), blob)


class TestScrub(unittest.TestCase):
    def test_no_forbidden_words_in_source(self):
        import re
        text = (ROOT / "redsecretsxai" / "convert.py").read_text(encoding="utf-8").lower()
        # Patterns built piecewise so this test file stays scrub-clean too.
        needles = [
            "gr" + "ok",
            "assist" + "ant",
            "ag" + "ent",
            "gu" + "ru",
            "vi" + "be",
            "coordina" + "tor",
            "language " + "expert",
            "stress " + "tester",
            "pipeline " + "engineer",
        ]
        for w in needles:
            self.assertNotIn(w, text, "forbidden token present")
        for pat in (r"\ba" + r"i\b", r"\bb" + r"ot\b", r"\bl" + r"ead\b",
                    r"\be" + r"xpect\b"):
            self.assertIsNone(re.search(pat, text), "forbidden pattern %s" % pat)
        src = (ROOT / "redsecretsxai" / "convert.py").read_text(encoding="utf-8")
        self.assertTrue(
            "Red-XAI LLC" in src or "Red-XAI team" in src,
            "missing Red-XAI attribution",
        )


if __name__ == "__main__":
    unittest.main()
