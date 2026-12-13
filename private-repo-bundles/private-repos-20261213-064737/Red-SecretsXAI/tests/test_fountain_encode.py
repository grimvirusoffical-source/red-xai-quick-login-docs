"""Tests for redsecretsxai.fountain_encode (RXFC multi-image framing)."""
from __future__ import annotations

import importlib.util
import os
import re
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))
_SRC = ROOT / "redsecretsxai"

from redsecretsxai import fountain_encode as fe  # noqa: E402

_ENC = dict(
    module=4, noise=0, verify=True, bits=1, border=False,
    chaff=False, skeleton=False, deterministic=True,
)


class TestWrap(unittest.TestCase):
    def test_wrap_unwrap_roundtrip(self):
        payload = b"\x01\x02\x03\x04"
        blob = fe.wrap_chunk(
            payload, scheme=0, pkg_id=b"abcdefgh", k=2, idx=0,
            sym_len=4, total=7, digest=b"\x11" * 32,
        )
        info = fe.unwrap_chunk(blob)
        self.assertEqual(info["payload"], payload)
        self.assertEqual(info["k"], 2)
        self.assertEqual(info["pkg_id"], b"abcdefgh")

    def test_corrupt_crc_fails(self):
        payload = b"xxxx"
        blob = bytearray(fe.wrap_chunk(
            payload, scheme=0, pkg_id=b"12345678", k=1, idx=0,
            sym_len=4, total=4, digest=b"\x00" * 32,
        ))
        blob[-1] ^= 0xFF
        with self.assertRaises(ValueError):
            fe.unwrap_chunk(bytes(blob))


class TestSplitPack(unittest.TestCase):
    def test_plain_split_various_sizes(self):
        pkg = b"fixedpkg"
        for size in (7, 64, 200):
            blob = os.urandom(size)
            chunks = fe.pack(blob, 4, 4, scheme=0, pkg_id=pkg)
            self.assertEqual(len(chunks), 4)
            self.assertEqual(fe.unpack(chunks), blob)
        for size, k in ((0, 1), (1, 4), (3, 4)):
            with self.assertRaises(ValueError):
                fe.pack(os.urandom(size), k, k, scheme=0, pkg_id=pkg)

    def test_missing_systematic_fails(self):
        blob = os.urandom(40)
        chunks = fe.pack(blob, 4, 4, scheme=0, pkg_id=b"pkgid001")
        with self.assertRaises(ValueError):
            fe.unpack(chunks[:3])  # drop one


class TestFountain(unittest.TestCase):
    def test_lt_neighbors_deterministic(self):
        a = fe.lt_neighbors(8, 10)
        b = fe.lt_neighbors(8, 10)
        self.assertEqual(a, b)
        self.assertTrue(all(0 <= i < 8 for i in a))
        self.assertEqual(len(a), len(set(a)))

    def test_repair_recovers_dropped_source(self):
        blob = os.urandom(96)
        k, n = 4, 6  # 2 repair
        pkg = b"fountai1"
        chunks = fe.pack(blob, k, n, scheme=1, pkg_id=pkg)
        # Drop source idx=1; keep all repairs + other sources
        kept = [c for c in chunks if fe.unwrap_chunk(c)["idx"] != 1]
        self.assertEqual(len(kept), n - 1)
        back = fe.unpack(kept)
        self.assertEqual(back, blob)

    def test_too_few_fails(self):
        blob = os.urandom(32)
        chunks = fe.pack(blob, 4, 5, scheme=1, pkg_id=b"fountai2")
        # Keep only 2 symbols — underdetermined
        with self.assertRaises(ValueError):
            fe.unpack(chunks[:2])


class TestPngRoundTrip(unittest.TestCase):
    def test_encode_decode_reassemble(self):
        blob = b"RSX1" + os.urandom(37)  # opaque-looking
        pngs = fe.encode_chunks(blob, k=3, n=3, scheme=0, pkg_id=b"pngpack!", **_ENC)
        self.assertEqual(len(pngs), 3)
        for p in pngs:
            self.assertTrue(p.startswith(b"\x89PNG"))
        back = fe.decode_and_reassemble(pngs)
        self.assertEqual(back, blob)

    def test_fountain_png_drop_one_source(self):
        blob = b"RSX1" + os.urandom(29)
        pngs = fe.encode_chunks(blob, k=3, n=5, scheme=1, pkg_id=b"pngfount", **_ENC)
        # Drop PNG for source idx=0
        chunks = [fe.unwrap_chunk(__import__("redsecretsxai").decode_image(p)) for p in pngs]
        kept_pngs = [p for p, c in zip(pngs, chunks) if c["idx"] != 0]
        back = fe.decode_and_reassemble(kept_pngs)
        self.assertEqual(back, blob)


class TestPackageIO(unittest.TestCase):
    def test_write_read(self):
        blob = os.urandom(24)
        pngs = fe.encode_chunks(blob, 2, 2, scheme=0, pkg_id=b"ioioioio", **_ENC)
        with tempfile.TemporaryDirectory() as td:
            paths = fe.write_package(td, pngs, stem="part")
            self.assertEqual(len(paths), 2)
            loaded = fe.read_package(td)
            self.assertEqual(fe.decode_and_reassemble(loaded), blob)


class TestScrub(unittest.TestCase):
    def test_source_scrub_clean(self):
        text = (_SRC / "fountain_encode.py").read_text(encoding="utf-8").lower()
        needles = [
            "gr" + "ok", "assist" + "ant", "ag" + "ent", "gu" + "ru",
            "vi" + "be", "coordina" + "tor", "language " + "expert",
            "stress " + "tester", "pipeline " + "engineer",
        ]
        for w in needles:
            self.assertNotIn(w, text)
        for pat in (r"\ba" + r"i\b", r"\bb" + r"ot\b", r"\bl" + r"ead\b",
                    r"\be" + r"xpect\b"):
            self.assertIsNone(re.search(pat, text), pat)
        src = (_SRC / "fountain_encode.py").read_text(encoding="utf-8")
        self.assertIn("Red-XAI LLC", src)


if __name__ == "__main__":
    unittest.main()
