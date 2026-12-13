"""Adversarial tests for B5 RSXC v1 (ABI 2.5): downgrade, bands, pad, timing."""
from __future__ import annotations
import os, sys, struct, tempfile, unittest, time, statistics, shutil
from pathlib import Path
from ctypes import (
    CDLL, c_int, c_uint8, c_uint32, c_uint64, c_size_t, c_char_p, c_void_p,
    POINTER, byref,
)
import ctypes

ROOT = Path(__file__).resolve().parents[2]
import sys as _sys
_sys.path.insert(0, str(Path(__file__).resolve().parent))
from _params import apply_argon2_env, lib_path  # noqa: E402
HOOKS = ROOT / "tests/round4/_lib/librsx_testhooks.so"
SHIP = ROOT / "core/build/librsx.so"

RSX_OK = 0
RSX_E_AUTH, RSX_E_FORMAT, RSX_E_PARAM, RSX_E_RANGE = -1, -2, -3, -6
RSX_E_DOWNGRADE = -13
RSX_CAP_PADDED, RSX_CAP_RSX3V2 = 0x0001, 0x0002
RSX_BAND_AUTO, RSX_BAND_NONE = -1, -2

def pb(b: bytes):
    return ((c_uint8 * len(b)).from_buffer_copy(b) if b else None), len(b)

def load():
    apply_argon2_env()
    lib = CDLL(str(lib_path(HOOKS, SHIP)))
    lib.rsx_session_open.argtypes = [POINTER(c_uint8), c_size_t, c_char_p, POINTER(c_int)]
    lib.rsx_session_open.restype = c_void_p
    lib.rsx_session_close.argtypes = [c_void_p]
    lib.rsx_sealc.argtypes = [
        c_void_p, POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t, c_int,
        POINTER(POINTER(c_uint8)), POINTER(c_size_t),
    ]
    lib.rsx_sealc.restype = c_int
    lib.rsx_openc.argtypes = [
        c_void_p, POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t, c_uint32,
        POINTER(POINTER(c_uint8)), POINTER(c_size_t), POINTER(c_uint32),
    ]
    lib.rsx_openc.restype = c_int
    lib.rsx_seal3.argtypes = [
        c_void_p, POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t,
        POINTER(POINTER(c_uint8)), POINTER(c_size_t),
    ]
    lib.rsx_seal3.restype = c_int
    lib.rsx_open3.argtypes = lib.rsx_seal3.argtypes
    lib.rsx_open3.restype = c_int
    lib.rsx_band_capacity.argtypes = [c_uint32]
    lib.rsx_band_capacity.restype = c_uint64
    lib.rsx_band_plaintext.argtypes = [c_uint32]
    lib.rsx_band_plaintext.restype = c_uint64
    lib.rsx_band_total_size.argtypes = [c_uint32, c_size_t]
    lib.rsx_band_total_size.restype = c_uint64
    lib.rsx_band_for_len.argtypes = [c_size_t]
    lib.rsx_band_for_len.restype = c_int
    lib.rsx_free.argtypes = [c_void_p]
    lib.rsx_peekc.argtypes = [POINTER(c_uint8), c_size_t, POINTER(c_uint32), POINTER(c_uint32), POINTER(c_uint32)]
    lib.rsx_peekc.restype = c_int
    return lib

class B5Base(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.lib = load()

    def setUp(self):
        self.d = tempfile.mkdtemp(prefix="rsx_b5a_")
        self.km = os.path.join(self.d, "k.kxai")
        err = c_int(0)
        pwb, n = pb(b"pw")
        self.s = self.lib.rsx_session_open(pwb, n, self.km.encode(), byref(err))
        self.assertTrue(self.s, err.value)

    def tearDown(self):
        if getattr(self, "s", None):
            self.lib.rsx_session_close(self.s)
        shutil.rmtree(self.d, ignore_errors=True)

    def sealc(self, data: bytes, band: int, aad: bytes = b""):
        out = POINTER(c_uint8)(); ol = c_size_t()
        ab, an = pb(aad); db, dn = pb(data)
        rc = self.lib.rsx_sealc(self.s, ab, an, db, dn, band, byref(out), byref(ol))
        blob = ctypes.string_at(out, ol.value) if rc == 0 else b""
        if rc == 0:
            self.lib.rsx_free(out)
        return rc, blob

    def openc(self, blob: bytes, aad: bytes = b"", req: int = 0):
        out = POINTER(c_uint8)(); ol = c_size_t(); caps = c_uint32(0)
        ab, an = pb(aad)
        bb = (c_uint8 * len(blob)).from_buffer_copy(blob)
        rc = self.lib.rsx_openc(self.s, ab, an, bb, len(blob), req, byref(out), byref(ol), byref(caps))
        data = ctypes.string_at(out, ol.value) if rc == 0 else b""
        if rc == 0:
            self.lib.rsx_free(out)
        return rc, data, caps.value

    def craft_inner(self, header8: bytes, user_aad: bytes, framed_pt: bytes) -> bytes:
        """Seal framed_pt as RSX3 with AAD=header||user_aad, prepend header."""
        aad = header8 + user_aad
        out = POINTER(c_uint8)(); ol = c_size_t()
        ab, an = pb(aad); db, dn = pb(framed_pt)
        rc = self.lib.rsx_seal3(self.s, ab, an, db, dn, byref(out), byref(ol))
        self.assertEqual(rc, 0)
        inner = ctypes.string_at(out, ol.value)
        self.lib.rsx_free(out)
        return header8 + inner


class DowngradeRelabel(B5Base):
    def test_clear_padded_cap_requires_downgrade_code(self):
        rc, blob = self.sealc(b"hi", 0, b"ctx")
        self.assertEqual(rc, 0)
        # unpadded container
        rc, bare, _ = self.openc(blob, b"ctx", req=0)
        self.assertEqual(rc, 0)
        rc2, u = self.sealc(b"hi", RSX_BAND_NONE)
        self.assertEqual(rc2, 0)
        rc3, _, _ = self.openc(u, b"", req=RSX_CAP_PADDED)
        self.assertEqual(rc3, RSX_E_DOWNGRADE)

    def test_relabel_band_rejected(self):
        rc, blob = self.sealc(b"x" * 10, 0)
        self.assertEqual(rc, 0)
        t = bytearray(blob); t[5] = 1
        rc, _, _ = self.openc(bytes(t))
        self.assertNotEqual(rc, 0)

    def test_strip_header_open3_fails(self):
        rc, blob = self.sealc(b"secret", 0, b"aad")
        self.assertEqual(rc, 0)
        out = POINTER(c_uint8)(); ol = c_size_t()
        inner = blob[8:]
        ab, an = pb(b"aad")
        bb = (c_uint8 * len(inner)).from_buffer_copy(inner)
        rc = self.lib.rsx_open3(self.s, ab, an, bb, len(inner), byref(out), byref(ol))
        self.assertNotEqual(rc, 0)

    def test_bare_rsx3_as_rsxc_format(self):
        out = POINTER(c_uint8)(); ol = c_size_t()
        pt = b"bare"
        db, dn = pb(pt)
        self.assertEqual(self.lib.rsx_seal3(self.s, None, 0, db, dn, byref(out), byref(ol)), 0)
        bare = ctypes.string_at(out, ol.value); self.lib.rsx_free(out)
        rc, _, _ = self.openc(bare)
        self.assertEqual(rc, RSX_E_FORMAT)

    def test_wrap_bare_rsx3_with_fake_header(self):
        out = POINTER(c_uint8)(); ol = c_size_t()
        db, dn = pb(b"bare2")
        self.lib.rsx_seal3(self.s, None, 0, db, dn, byref(out), byref(ol))
        bare = ctypes.string_at(out, ol.value); self.lib.rsx_free(out)
        fake = b"RSXC\x01\x00\x00\x03" + bare
        rc, _, _ = self.openc(fake)
        self.assertNotEqual(rc, 0)

    def test_splice_across_bands(self):
        _, a = self.sealc(b"A" * 10, 0)
        _, b = self.sealc(b"B" * 500, 1)
        # splice: band0 header + band1 body
        spliced = a[:8] + b[8:]
        rc, _, _ = self.openc(spliced)
        self.assertNotEqual(rc, 0)

    def test_crafted_len_over_band_and_nonzero_pad(self):
        band = 0
        P = int(self.lib.rsx_band_plaintext(band))
        cap = int(self.lib.rsx_band_capacity(band))
        hdr = bytes([0x52, 0x53, 0x58, 0x43, 1, band, 0, 3])  # PADDED|RSX3V2
        # len = capacity+1 with zero pad truncated wrongly
        bad_len = cap + 1
        framed = struct.pack(">Q", bad_len) + b"\x00" * (P - 8)
        # Actually len > P-8: put len=P (too big for data region of P-8)
        framed = struct.pack(">Q", P) + os.urandom(P - 8)  # len claims P but only P-8 data bytes exist → len > pl-8
        blob = self.craft_inner(hdr, b"", framed)
        # total size must match band for padded path before open3
        # craft_inner size may not equal band total — openc checks size first
        need = int(self.lib.rsx_band_total_size(band, 0))
        if len(blob) != need:
            # pad/truncate not valid for AEAD; instead use exact P framed with len>capacity
            framed = struct.pack(">Q", cap + 1) + b"Z" * (P - 8)
            blob = self.craft_inner(hdr, b"", framed)
            self.assertEqual(len(blob), need)
        rc, _, _ = self.openc(blob)
        self.assertEqual(rc, RSX_E_FORMAT)

        # nonzero pad, valid len
        data = b"ok"
        pad = P - 8 - len(data)
        framed = struct.pack(">Q", len(data)) + data + b"\x00" * (pad - 1) + b"\x01"
        blob = self.craft_inner(hdr, b"", framed)
        self.assertEqual(len(blob), need)
        rc, _, _ = self.openc(blob)
        self.assertEqual(rc, RSX_E_FORMAT)


class BandEdges(B5Base):
    def test_capacity_and_plus_one(self):
        for band in range(0, 5):  # keep runtime modest
            cap = int(self.lib.rsx_band_capacity(band))
            rc, blob = self.sealc(b"\x5a" * cap, band)
            self.assertEqual(rc, 0, "band %d cap" % band)
            self.assertEqual(len(blob), int(self.lib.rsx_band_total_size(band, 0)))
            rc, pt, _ = self.openc(blob, req=RSX_CAP_PADDED)
            self.assertEqual(rc, 0)
            self.assertEqual(pt, b"\x5a" * cap)
            rc2, _ = self.sealc(b"\x5a" * (cap + 1), band)
            self.assertEqual(rc2, RSX_E_RANGE, "band %d cap+1" % band)

    def test_zero_and_chunk_boundary_jump(self):
        # band 4 inner P = 65536 — data capacity 65528; around 64KiB boundary
        rc, blob = self.sealc(b"", 0)
        self.assertEqual(rc, 0)
        rc, pt, _ = self.openc(blob)
        self.assertEqual(rc, 0)
        self.assertEqual(pt, b"")
        # lengths near 65536-8 for band 4
        band = 4
        for L in (65528 - 1, 65528, 65536 - 8):
            if L > int(self.lib.rsx_band_capacity(band)):
                continue
            rc, blob = self.sealc(os.urandom(L), band)
            self.assertEqual(rc, 0, L)
            rc, pt, _ = self.openc(blob)
            self.assertEqual(rc, 0)
            self.assertEqual(len(pt), L)


class LenHighBits(B5Base):
    def test_high_bits_and_overflow_len(self):
        band = 0
        P = int(self.lib.rsx_band_plaintext(band))
        hdr = bytes([0x52, 0x53, 0x58, 0x43, 1, band, 0, 3])
        need = int(self.lib.rsx_band_total_size(band, 0))
        # len with high bit set (huge)
        framed = struct.pack(">Q", 1 << 63) + b"\x00" * (P - 8)
        blob = self.craft_inner(hdr, b"", framed)
        self.assertEqual(len(blob), need)
        rc, _, _ = self.openc(blob)
        self.assertEqual(rc, RSX_E_FORMAT)
        # len == 0xFFFFFFFFFFFFFFFF
        framed = struct.pack(">Q", (1 << 64) - 1) + b"\x00" * (P - 8)
        blob = self.craft_inner(hdr, b"", framed)
        rc, _, _ = self.openc(blob)
        self.assertEqual(rc, RSX_E_FORMAT)


class PadOracleTiming(B5Base):
    """Nonzero pad currently returns FORMAT after AUTH; bad tag returns AUTH.
    Document whether codes match; measure timing similarity on AUTH path vs pad path.
    """

    def test_error_codes_and_rough_timing(self):
        band = 1
        P = int(self.lib.rsx_band_plaintext(band))
        hdr = bytes([0x52, 0x53, 0x58, 0x43, 1, band, 0, 3])
        need = int(self.lib.rsx_band_total_size(band, 0))
        data = b"timing"
        pad = P - 8 - len(data)
        good_frame = struct.pack(">Q", len(data)) + data + b"\x00" * pad
        good = self.craft_inner(hdr, b"", good_frame)
        self.assertEqual(len(good), need)

        bad_pad_frame = struct.pack(">Q", len(data)) + data + b"\x00" * (pad - 1) + b"\x01"
        bad_pad = self.craft_inner(hdr, b"", bad_pad_frame)

        bad_tag = bytearray(good)
        bad_tag[-1] ^= 0x01
        bad_tag = bytes(bad_tag)

        rc_pad, _, _ = self.openc(bad_pad)
        rc_tag, _, _ = self.openc(bad_tag)
        # Record finding: codes differ (FORMAT vs AUTH) — not identical from outside
        self.assertEqual(rc_pad, RSX_E_FORMAT)
        self.assertEqual(rc_tag, RSX_E_AUTH)

        def bench(blob, n=40):
            samples = []
            for _ in range(n):
                t0 = time.perf_counter_ns()
                self.openc(blob)
                samples.append(time.perf_counter_ns() - t0)
            return statistics.median(samples)

        # warmup
        for _ in range(5):
            self.openc(bad_pad); self.openc(bad_tag)
        t_pad = bench(bad_pad)
        t_tag = bench(bad_tag)
        # Informational ratio; do not hard-fail on CI noise — assert both finite
        ratio = max(t_pad, t_tag) / max(1, min(t_pad, t_tag))
        print("\n[b5 timing] nonzero_pad_ns_med=%d bad_tag_ns_med=%d ratio=%.2f codes pad=%d tag=%d" % (
            t_pad, t_tag, ratio, rc_pad, rc_tag))
        # Soft bound: if ratio is wild (>20x) flag as suspicious
        self.assertLess(ratio, 20.0, "timing divergence pad vs bad-tag")


class RsxcFuzz(B5Base):
    def test_short_random_openc_no_crash(self):
        crashes = 0
        for i in range(300):
            n = 1 + (i * 13) % 400
            blob = os.urandom(n)
            if i % 5 == 0 and n >= 8:
                blob = b"RSXC" + bytes([1, i % 10, 0, 3]) + blob[8:]
            try:
                self.openc(blob)
            except Exception:
                crashes += 1
        self.assertEqual(crashes, 0)


if __name__ == "__main__":
    unittest.main()
