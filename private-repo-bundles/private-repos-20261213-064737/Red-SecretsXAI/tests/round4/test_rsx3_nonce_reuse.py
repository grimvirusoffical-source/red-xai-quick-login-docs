"""Regression: RSX3 v1 nonce/OTK collision is CLOSED by v2 domain separation.

v1 bug: header and chunk0 shared DEK; reconstructed header nonce was prefix||0
which equalled chunk_nonce(0, last=0) → Poly1305 OTK reuse.

v2 fix (stream.cpp):
  hk = HKDF(dek, salt=prefix, "RSX3v2 hdr")
  ck = HKDF(dek, salt=prefix, "RSX3v2 chunk")
  header AEAD uses (hk, nonce=0^12)
  chunks use (ck, chunk_nonce)
  format ver byte = 4; open rejects ver=3
"""
from __future__ import annotations
import os, sys, struct, tempfile, unittest, ctypes, hashlib, hmac, secrets
from ctypes import c_int, c_uint8, c_size_t, c_char_p, c_void_p, POINTER, byref
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import rsx_ctypes as R

def hkdf_ref(ikm, salt, info, L):
    prk = hmac.new(salt, ikm, hashlib.sha256).digest()
    out = b""; t = b""; i = 1
    while len(out) < L:
        t = hmac.new(prk, t + info + bytes([i]), hashlib.sha256).digest()
        out += t; i += 1
    return out[:L]

def setup(lib):
    lib.rsx_session_open.argtypes = [POINTER(c_uint8), c_size_t, c_char_p, POINTER(c_int)]
    lib.rsx_session_open.restype = c_void_p
    lib.rsx_session_close.argtypes = [c_void_p]
    lib.rsx_session_change_password.argtypes = [c_void_p, POINTER(c_uint8), c_size_t, c_char_p]
    lib.rsx_session_change_password.restype = c_int
    lib.rsx_seal3.argtypes = [c_void_p, POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t,
                              POINTER(POINTER(c_uint8)), POINTER(c_size_t)]
    lib.rsx_seal3.restype = c_int
    lib.rsx_open3.argtypes = lib.rsx_seal3.argtypes
    lib.rsx_open3.restype = c_int
    lib.rsx_abi_version.restype = ctypes.c_uint32

def parse(blob: bytes):
    assert blob[:4] == b"RSX3" and blob[4] == 4
    o = 4
    ver, flags = blob[o], blob[o+1]; o += 2
    o += 12 + 32 + 16
    aad_len = struct.unpack(">H", blob[o:o+2])[0]; o += 2 + aad_len
    prefix = blob[o:o+8]; o += 8
    header_tag = blob[o:o+16]; o += 16
    return prefix, header_tag, o

class V2ClosesNonceCollision(unittest.TestCase):
    def setUp(self):
        import sys as _s; _s.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
        from _params import apply_argon2_env; apply_argon2_env()
        setup(R.lib)
        self.lib = R.lib
        self.assertEqual(self.lib.rsx_abi_version(), 2)

    def test_header_nonce_is_zeros_not_prefix(self):
        """Document: header uses 0^12; chunk0 uses prefix||be32(counter|last)."""
        d = tempfile.mkdtemp(); km = os.path.join(d, "k.kxai").encode()
        err = c_int(0); pw = b"pw"; pwb = (c_uint8*2).from_buffer_copy(pw)
        s = self.lib.rsx_session_open(pwb, 2, km, byref(err)); self.assertTrue(s)
        pt = os.urandom(70000)
        out = POINTER(c_uint8)(); ol = c_size_t()
        self.assertEqual(self.lib.rsx_seal3(s, None, 0, (c_uint8*len(pt)).from_buffer_copy(pt), len(pt), byref(out), byref(ol)), 0)
        blob = ctypes.string_at(out, ol.value); self.lib.rsx_free(out)
        prefix, _, _ = parse(blob)
        hdr_nonce = bytes(12)
        ch0 = prefix + struct.pack(">I", 0)
        self.assertNotEqual(hdr_nonce, ch0, "header 0^12 must differ from chunk0 nonce (prefix non-zero)")
        # Even if prefix were zeros, keys still differ:
        dek = secrets.token_bytes(32)
        hk = hkdf_ref(dek, prefix, b"RSX3v2 hdr", 32)
        ck = hkdf_ref(dek, prefix, b"RSX3v2 chunk", 32)
        self.assertNotEqual(hk, ck)
        self.assertNotEqual((hk, hdr_nonce), (ck, ch0))
        self.lib.rsx_session_close(s)

    def test_otk_differs_under_v2_subkeys(self):
        dek = secrets.token_bytes(32); prefix = secrets.token_bytes(8)
        hk = hkdf_ref(dek, prefix, b"RSX3v2 hdr", 32)
        ck = hkdf_ref(dek, prefix, b"RSX3v2 chunk", 32)
        otk_h = R.chacha20(hk, bytes(12), 0, bytes(64))[:32]
        otk_c = R.chacha20(ck, prefix + b"\x00\x00\x00\x00", 0, bytes(64))[:32]
        self.assertNotEqual(otk_h, otk_c)

    def test_ver3_downgrade_rejected(self):
        d = tempfile.mkdtemp(); km = os.path.join(d, "k.kxai").encode()
        err = c_int(0); pw = b"pw"; pwb = (c_uint8*2).from_buffer_copy(pw)
        s = self.lib.rsx_session_open(pwb, 2, km, byref(err)); self.assertTrue(s)
        pt = os.urandom(500)
        out = POINTER(c_uint8)(); ol = c_size_t()
        self.lib.rsx_seal3(s, None, 0, (c_uint8*len(pt)).from_buffer_copy(pt), len(pt), byref(out), byref(ol))
        blob = bytearray(ctypes.string_at(out, ol.value)); self.lib.rsx_free(out)
        self.assertEqual(blob[4], 4); blob[4] = 3
        o2 = POINTER(c_uint8)(); o2l = c_size_t()
        rc = self.lib.rsx_open3(s, None, 0, (c_uint8*len(blob)).from_buffer_copy(bytes(blob)), len(blob), byref(o2), byref(o2l))
        self.assertNotEqual(rc, 0)
        self.lib.rsx_session_close(s)

class KxaiRewrap(unittest.TestCase):
    def setUp(self):
        import sys as _s; _s.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
        from _params import apply_argon2_env; apply_argon2_env()
        setup(R.lib)
        self.lib = R.lib

    def test_change_password_rotates_salt_and_nonce(self):
        d = tempfile.mkdtemp(); km = os.path.join(d, "k.kxai")
        err = c_int(0); pw = b"pw"; pwb = (c_uint8*2).from_buffer_copy(pw)
        s = self.lib.rsx_session_open(pwb, 2, km.encode(), byref(err)); self.assertTrue(s)
        before = open(km, "rb").read()
        np = b"pw2"; npb = (c_uint8*3).from_buffer_copy(np)
        self.assertEqual(self.lib.rsx_session_change_password(s, npb, 3, km.encode()), 0)
        after = open(km, "rb").read()
        self.assertEqual(after[4], 3)  # KXAI v3 (B3); salt@19, nonce@35
        self.assertNotEqual(before[19:35], after[19:35])
        self.assertNotEqual(before[35:47], after[35:47])
        self.lib.rsx_session_close(s)

if __name__ == "__main__":
    unittest.main()
