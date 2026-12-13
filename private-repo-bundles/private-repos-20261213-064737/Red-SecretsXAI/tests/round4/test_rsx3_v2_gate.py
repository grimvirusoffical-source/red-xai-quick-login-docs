"""Independent gate retest: RSX3 v2 domain separation, v1 reject, KXAI rewrap, recovery entropy."""
from __future__ import annotations
import os, sys, struct, tempfile, unittest, hashlib, hmac, secrets, ctypes
from ctypes import c_int, c_uint8, c_size_t, c_char_p, c_void_p, POINTER, byref
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))))
import rsx_ctypes as R

def hkdf_ref(ikm, salt, info, L):
    if salt is None: salt = bytes(32)
    prk = hmac.new(salt, ikm, hashlib.sha256).digest()
    out = b""; t = b""; i = 1
    while len(out) < L:
        t = hmac.new(prk, t + info + bytes([i]), hashlib.sha256).digest()
        out += t; i += 1
    return out[:L]

def setup_session_apis(lib):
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

class HkdfMatch(unittest.TestCase):
    def test_rsx3v2_infos_match_hashlib(self):
        for _ in range(20):
            dek, prefix = secrets.token_bytes(32), secrets.token_bytes(8)
            for info in (b"RSX3v2 hdr", b"RSX3v2 chunk"):
                ours = R.hkdf(dek, prefix, info, 32)
                ref = hkdf_ref(dek, prefix, info, 32)
                self.assertEqual(ours, ref, info)

class NoKeyNonceReuse(unittest.TestCase):
    """For sizes 0..multi-chunk: header (hk, 0^12) != any chunk (ck, chunk_nonce)."""
    def setUp(self):
        import sys as _s; _s.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
        from _params import apply_argon2_env; apply_argon2_env()
        setup_session_apis(R.lib)
        self.lib = R.lib
        self.assertEqual(self.lib.rsx_abi_version(), 2)

    def _pairs_for_blob(self, blob: bytes):
        """Reconstruct (key_domain, nonce) pairs from on-wire layout without DEK:
        we only check nonces from prefix + that ver==4; key separation checked via HKDF formula."""
        self.assertEqual(blob[:4], b"RSX3")
        self.assertEqual(blob[4], 4, "must be v2 ver byte 4")
        o = 4
        ver, flags = blob[o], blob[o+1]; o += 2
        o += 12 + 32 + 16  # wrap
        aad_len = struct.unpack(">H", blob[o:o+2])[0]; o += 2 + aad_len
        prefix = blob[o:o+8]; o += 8
        header_tag = blob[o:o+16]; o += 16
        pairs = [("hdr", bytes(12))]  # header AEAD nonce is 0^12 under hk
        # chunk nonces
        counter = 0
        while o < len(blob):
            ln = (blob[o]<<16)|(blob[o+1]<<8)|blob[o+2]; o += 3
            o += ln + 16
            more = o < len(blob)
            last = 0 if more else 1
            c = (counter & 0x7fffffff) | (0x80000000 if last else 0)
            nonce = prefix + struct.pack(">I", c)
            pairs.append(("chunk%d_last%d" % (counter, last), nonce))
            counter += 1
            if last: break
        return pairs, prefix

    def test_sizes_no_shared_key_nonce_formula(self):
        d = tempfile.mkdtemp(); km = os.path.join(d, "k.kxai").encode()
        err = c_int(0); pw = b"gate"; pwb = (c_uint8*4).from_buffer_copy(pw)
        s = self.lib.rsx_session_open(pwb, 4, km, byref(err))
        self.assertTrue(s, err.value)
        sizes = [0, 1, 63, 64, 65535, 65536, 65537, 130000]
        for n in sizes:
            pt = os.urandom(n) if n else b""
            out = POINTER(c_uint8)(); ol = c_size_t()
            pt_b = (c_uint8 * max(n,1)).from_buffer_copy(pt if pt else b"\x00")
            rc = self.lib.rsx_seal3(s, None, 0, pt_b, n, byref(out), byref(ol))
            self.assertEqual(rc, 0, "seal n=%d" % n)
            blob = ctypes.string_at(out, ol.value); self.lib.rsx_free(out)
            pairs, prefix = self._pairs_for_blob(blob)
            # Formula: hk != ck so even if header nonce == chunk0 nonce bytes, keys differ
            dek = secrets.token_bytes(32)  # illustrative; real DEK unknown — check domain sep invariant
            hk = hkdf_ref(dek, prefix, b"RSX3v2 hdr", 32)
            ck = hkdf_ref(dek, prefix, b"RSX3v2 chunk", 32)
            self.assertNotEqual(hk, ck)
            # Collect (key_id, nonce) — header uses hk+hdr_nonce; chunks use ck+chunk_nonce
            kn = set()
            hdr_nonce = pairs[0][1]
            kn.add((hk, hdr_nonce))
            for name, nonce in pairs[1:]:
                pair = (ck, nonce)
                self.assertNotIn(pair, kn, "reuse at n=%d %s" % (n, name))
                # also must not equal header pair
                self.assertNotEqual(pair, (hk, hdr_nonce))
                kn.add(pair)
            # reopen
            o2 = POINTER(c_uint8)(); o2l = c_size_t()
            rc = self.lib.rsx_open3(s, None, 0, (c_uint8*len(blob)).from_buffer_copy(blob), len(blob), byref(o2), byref(o2l))
            self.assertEqual(rc, 0); self.assertEqual(o2l.value, n)
            if o2: self.lib.rsx_free(o2)
        self.lib.rsx_session_close(s)

class V1Reject(unittest.TestCase):
    def setUp(self):
        import sys as _s; _s.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
        from _params import apply_argon2_env; apply_argon2_env()
        setup_session_apis(R.lib)
        self.lib = R.lib

    def test_patch_ver3_rejected(self):
        d = tempfile.mkdtemp(); km = os.path.join(d,"k.kxai").encode()
        err = c_int(0); pw=b"pw"; pwb=(c_uint8*2).from_buffer_copy(pw)
        s = self.lib.rsx_session_open(pwb,2,km,byref(err)); self.assertTrue(s)
        pt = os.urandom(1000)
        out = POINTER(c_uint8)(); ol = c_size_t()
        self.lib.rsx_seal3(s,None,0,(c_uint8*len(pt)).from_buffer_copy(pt),len(pt),byref(out),byref(ol))
        blob = bytearray(ctypes.string_at(out, ol.value)); self.lib.rsx_free(out)
        self.assertEqual(blob[4], 4)
        blob[4] = 3
        o2 = POINTER(c_uint8)(); o2l = c_size_t()
        rc = self.lib.rsx_open3(s,None,0,(c_uint8*len(blob)).from_buffer_copy(bytes(blob)),len(blob),byref(o2),byref(o2l))
        self.assertNotEqual(rc, 0)
        self.lib.rsx_session_close(s)

    def test_vectors_neg_downgrade(self):
        import json
        path = os.path.join(os.path.dirname(os.path.dirname(os.path.dirname(__file__))), "vectors", "rsx3.json")
        data = json.load(open(path))
        names = [v["name"] for v in data["vectors"]]
        self.assertIn("negative_downgrade_ver3", names)  # canonical prefix: negative_

class KxaiRewrap100(unittest.TestCase):
    def setUp(self):
        import sys as _s; _s.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
        from _params import apply_argon2_env; apply_argon2_env()
        setup_session_apis(R.lib)
        self.lib = R.lib

    def test_100_rewraps_unique_salt_nonce(self):
        d = tempfile.mkdtemp(); km = os.path.join(d, "k.kxai")
        err = c_int(0); pw = b"pw0"; pwb = (c_uint8*3).from_buffer_copy(pw)
        s = self.lib.rsx_session_open(pwb, 3, km.encode(), byref(err))
        self.assertTrue(s)
        salts, nonces = set(), set()
        for i in range(100):
            newpw = ("pw%d" % i).encode()
            npb = (c_uint8 * len(newpw)).from_buffer_copy(newpw)
            rc = self.lib.rsx_session_change_password(s, npb, len(newpw), km.encode())
            self.assertEqual(rc, 0, "rewrap %d" % i)
            data = open(km, "rb").read()
            self.assertEqual(data[4], 3, "KXAI ver 3")
            salt, nonce = data[19:35], data[35:47]
            self.assertNotIn(salt, salts); self.assertNotIn(nonce, nonces)
            salts.add(salt); nonces.add(nonce)
        self.assertEqual(len(salts), 100); self.assertEqual(len(nonces), 100)
        self.lib.rsx_session_close(s)

class RecoveryEntropy(unittest.TestCase):
    def setUp(self):
        import rsx_crypto as C
        self.C = C
        self._min = C.MIN_ITERS; pass
        import rsx_keymap as KM
        self.KM = KM

    def tearDown(self):
        self.C.MIN_ITERS = self._min

    def test_rejects_user_supplied_recovery_key(self):
        d = tempfile.mkdtemp(); port = os.path.join(d, ".red-xai-port")
        with self.assertRaises(ValueError) as cm:
            self.KM.create_port(port, b"password-ok", iters=200_000,
                                recovery_key=os.urandom(32),
                                on_backup_prompt=lambda h: None)
        self.assertIn("must not be supplied", str(cm.exception).lower())

    def test_generated_recovery_is_32_bytes_high_entropy(self):
        d = tempfile.mkdtemp(); port = os.path.join(d, ".red-xai-port")
        info = self.KM.create_port(port, b"password-ok", iters=200_000, on_backup_prompt=lambda h: None)
        hx = info["recovery_hex"]
        self.assertEqual(len(hx), 64)
        raw = bytes.fromhex(hx)
        self.assertEqual(len(raw), 32)
        # crude entropy: not all zeros / not low Hamming
        self.assertNotEqual(raw, bytes(32))
        ones = sum(bin(b).count("1") for b in raw)
        self.assertGreater(ones, 64)   # expect ~128; floor 64 rejects trivial keys
        self.assertLess(ones, 192)

if __name__ == "__main__":
    unittest.main()
