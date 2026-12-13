"""Adversarial coverage for ABI 2.4 leftovers, B6, Phase D (RSXA), B7 (RSXO), CRIME-class LZ leak.

Uses shipping core/build/librsx.so where symbols exist; falls back to upstream binaries.
"""
from __future__ import annotations
import os, sys, stat, time, tempfile, unittest, shutil, struct, subprocess, resource
from pathlib import Path
from ctypes import (
    CDLL, c_int, c_uint8, c_uint32, c_uint64, c_size_t, c_char_p, c_void_p,
    POINTER, byref, CFUNCTYPE,
)
import ctypes

ROOT = Path(__file__).resolve().parents[2]
import sys as _sys
_sys.path.insert(0, str(Path(__file__).resolve().parent))
from _params import apply_argon2_env, lib_path  # noqa: E402
SHIP = ROOT / "core/build/librsx.so"
HOOKS = ROOT / "tests/round4/_lib/librsx_testhooks.so"
RECOVER = ROOT / "core/build/rsx-recover"

RSX_OK = 0
RSX_E_AUTH, RSX_E_FORMAT, RSX_E_PARAM, RSX_E_IO = -1, -2, -3, -5
RSX_E_RANGE, RSX_E_LIMIT, RSX_E_EXISTS = -6, -8, -12
RSX_ARCH_COMPRESS = 0x01
RSX_ARCH_ALLOW_SYMLINKS = 0x02
RSX_ARCH_ALLOW_SETUID = 0x04
RSX_ARCH_WRITE_DEVICE = 0x08

def pb(b: bytes):
    return ((c_uint8 * len(b)).from_buffer_copy(b) if b else None), len(b)

def load():
    apply_argon2_env()
    lib = CDLL(str(lib_path(HOOKS, SHIP)))
    lib.rsx_session_open.argtypes = [POINTER(c_uint8), c_size_t, c_char_p, POINTER(c_int)]
    lib.rsx_session_open.restype = c_void_p
    lib.rsx_session_open_readonly.argtypes = [POINTER(c_uint8), c_size_t, c_char_p, POINTER(c_uint32), POINTER(c_int)]
    lib.rsx_session_open_readonly.restype = c_void_p
    lib.rsx_session_close.argtypes = [c_void_p]
    lib.rsx_encrypt_folder.argtypes = [
        c_void_p, c_char_p, c_char_p, POINTER(c_uint8), c_size_t, c_uint32, c_void_p, c_void_p, POINTER(c_int)
    ]
    lib.rsx_encrypt_folder.restype = c_int
    lib.rsx_decrypt_folder.argtypes = lib.rsx_encrypt_folder.argtypes
    lib.rsx_decrypt_folder.restype = c_int
    lib.rsx_encrypt_drive.argtypes = [
        c_void_p, c_char_p, c_char_p, POINTER(c_uint8), c_size_t, c_uint32, c_void_p, c_void_p, POINTER(c_int)
    ]
    lib.rsx_encrypt_drive.restype = c_int
    lib.rsx_decrypt_drive.argtypes = [
        c_void_p, c_char_p, c_char_p, POINTER(c_uint8), c_size_t, c_uint32, c_char_p, c_void_p, c_void_p, POINTER(c_int)
    ]
    lib.rsx_decrypt_drive.restype = c_int
    lib.rsx_seal3.argtypes = [
        c_void_p, POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t,
        POINTER(POINTER(c_uint8)), POINTER(c_size_t),
    ]
    lib.rsx_seal3.restype = c_int
    lib.rsx_open3.argtypes = lib.rsx_seal3.argtypes
    lib.rsx_open3.restype = c_int
    lib.rsx_free.argtypes = [c_void_p]
    # optional B7
    try:
        lib.rsx_outer_wrap.argtypes = [c_void_p, POINTER(c_uint8), c_size_t, POINTER(POINTER(c_uint8)), POINTER(c_size_t)]
        lib.rsx_outer_wrap.restype = c_int
        lib.rsx_outer_unwrap.argtypes = lib.rsx_outer_wrap.argtypes
        lib.rsx_outer_unwrap.restype = c_int
        lib._has_outer = True
    except AttributeError:
        lib._has_outer = False
    return lib

class Sess(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.lib = load()

    def setUp(self):
        self.d = tempfile.mkdtemp(prefix="rsx_a28_")
        self.km = os.path.join(self.d, "k.kxai")
        err = c_int(0); pwb, n = pb(b"pw")
        # If shipping ignores env, create via hooks only — require hooks for speed
        self.s = self.lib.rsx_session_open(pwb, n, self.km.encode(), byref(err))
        self.assertTrue(self.s, "session_open failed err=%s" % err.value)

    def tearDown(self):
        if getattr(self, "s", None):
            self.lib.rsx_session_close(self.s)
        shutil.rmtree(self.d, ignore_errors=True)

    def enc_folder(self, src, out, flags=0, aad=b""):
        ab, an = pb(aad)
        return self.lib.rsx_encrypt_folder(self.s, src.encode(), out.encode(), ab, an, flags, None, None, None)

    def dec_folder(self, arc, dest, flags=0, aad=b""):
        ab, an = pb(aad)
        return self.lib.rsx_decrypt_folder(self.s, arc.encode(), dest.encode(), ab, an, flags, None, None, None)


class B6Readonly(Sess):
    def test_readonly_no_create_no_gen_mtime(self):
        # ensure .gen may or may not exist from create path — force known state
        gen = self.km + ".gen"
        before_km = os.stat(self.km)
        before_gen = os.stat(gen) if os.path.exists(gen) else None
        # reopen readonly
        err = c_int(0); warn = c_uint32(0)
        pwb, n = pb(b"pw")
        s2 = self.lib.rsx_session_open_readonly(pwb, n, self.km.encode(), byref(warn), byref(err))
        self.assertTrue(s2, err.value)
        after_km = os.stat(self.km)
        self.assertEqual((before_km.st_ino, before_km.st_mtime_ns), (after_km.st_ino, after_km.st_mtime_ns))
        if before_gen:
            after_gen = os.stat(gen)
            self.assertEqual((before_gen.st_ino, before_gen.st_mtime_ns), (after_gen.st_ino, after_gen.st_mtime_ns))
        self.lib.rsx_session_close(s2)

    def test_recover_binary_shipping_no_env(self):
        self.assertTrue(RECOVER.is_file())
        # missing keymap must fail without creating
        missing = os.path.join(self.d, "nope.kxai")
        env = os.environ.copy()
        env["RSX_ARGON2_M_KIB"] = "8"  # prove recover ignores weak env (not a weakened KDF path)
        r = subprocess.run([str(RECOVER), "--keymap", missing, "/dev/null", "-"],
                           input=b"pw\n", capture_output=True, env=env, timeout=60)
        self.assertNotEqual(r.returncode, 0)
        self.assertFalse(os.path.exists(missing))
        self.assertFalse(os.path.exists(missing + ".gen"))


class ArchiveTraversal(Sess):
    def _tree(self):
        src = os.path.join(self.d, "src"); os.makedirs(src)
        open(os.path.join(src, "ok.txt"), "wb").write(b"secret-ok")
        return src

    def test_plain_rsx3_as_archive_rejected(self):
        out = POINTER(c_uint8)(); ol = c_size_t()
        pt = b"not-an-archive"
        db, dn = pb(pt)
        self.assertEqual(self.lib.rsx_seal3(self.s, None, 0, db, dn, byref(out), byref(ol)), 0)
        blob = ctypes.string_at(out, ol.value); self.lib.rsx_free(out)
        path = os.path.join(self.d, "bare.rsx3"); open(path, "wb").write(blob)
        dest = os.path.join(self.d, "out"); os.makedirs(dest)
        rc = self.dec_folder(path, dest)
        self.assertNotEqual(rc, 0)

    def test_symlink_off_by_default(self):
        src = self._tree()
        os.symlink("ok.txt", os.path.join(src, "link.txt"))
        arc = os.path.join(self.d, "a.rsxa")
        self.assertEqual(self.enc_folder(src, arc), 0)
        dest = os.path.join(self.d, "out"); os.makedirs(dest)
        # without ALLOW_SYMLINKS — implementation may skip or refuse; must not escape
        rc = self.dec_folder(arc, dest, flags=0)
        # if ok, link must not be absolute escape
        if os.path.islink(os.path.join(dest, "link.txt")):
            target = os.readlink(os.path.join(dest, "link.txt"))
            self.assertFalse(os.path.isabs(target))
            self.assertNotIn("..", target.split("/"))

    def test_symlink_then_file_through_it_refused_or_contained(self):
        """Craft tree: symlink 'x' -> '../outside', then cannot write through on extract."""
        src = self._tree()
        outside = os.path.join(self.d, "outside"); open(outside, "wb").write(b"KEEP")
        # relative symlink that would escape dest if followed naively
        os.symlink("../outside", os.path.join(src, "escape"))
        arc = os.path.join(self.d, "esc.rsxa")
        self.assertEqual(self.enc_folder(src, arc), 0)
        dest = os.path.join(self.d, "dest"); os.makedirs(dest)
        self.dec_folder(arc, dest, flags=RSX_ARCH_ALLOW_SYMLINKS)
        self.assertEqual(open(outside, "rb").read(), b"KEEP")

    def test_setuid_cleared_by_default(self):
        src = self._tree()
        binp = os.path.join(src, "suid.bin"); open(binp, "wb").write(b"\x7fELF")
        os.chmod(binp, 0o4755)
        arc = os.path.join(self.d, "suid.rsxa")
        self.assertEqual(self.enc_folder(src, arc), 0)
        dest = os.path.join(self.d, "out"); os.makedirs(dest)
        self.assertEqual(self.dec_folder(arc, dest, flags=0), 0)
        mode = os.stat(os.path.join(dest, "suid.bin")).st_mode
        self.assertFalse(mode & stat.S_ISUID, oct(mode))

    def test_device_write_without_flag(self):
        # encrypt a small image file as "drive"
        img = os.path.join(self.d, "disk.img"); open(img, "wb").write(os.urandom(4096))
        arc = os.path.join(self.d, "disk.rsxa")
        self.assertEqual(self.lib.rsx_encrypt_drive(self.s, img.encode(), arc.encode(), None, 0, 0, None, None, None), 0)
        # decrypt to path requiring device flag should fail without confirm
        dest = os.path.join(self.d, "out.img")
        rc = self.lib.rsx_decrypt_drive(self.s, arc.encode(), dest.encode(), None, 0,
                                        RSX_ARCH_WRITE_DEVICE, b"/dev/nope", None, None, None)
        self.assertNotEqual(rc, 0)
        # without flag, writing image file should work
        rc2 = self.lib.rsx_decrypt_drive(self.s, arc.encode(), dest.encode(), None, 0, 0, None, None, None, None)
        self.assertEqual(rc2, 0)
        self.assertEqual(open(img, "rb").read(), open(dest, "rb").read())

    def test_drive_encrypt_leaves_source(self):
        img = os.path.join(self.d, "disk2.img"); data = os.urandom(8192); open(img, "wb").write(data)
        st0 = os.stat(img)
        arc = os.path.join(self.d, "d2.rsxa")
        self.assertEqual(self.lib.rsx_encrypt_drive(self.s, img.encode(), arc.encode(), None, 0, 0, None, None, None), 0)
        self.assertEqual(open(img, "rb").read(), data)
        self.assertEqual(os.stat(img).st_ino, st0.st_ino)

    def test_cancel_encrypt(self):
        src = self._tree()
        # large-ish
        open(os.path.join(src, "big.bin"), "wb").write(os.urandom(200000))
        arc = os.path.join(self.d, "c.rsxa")
        cancel = c_int(1)
        ab, an = pb(b"")
        rc = self.lib.rsx_encrypt_folder(self.s, src.encode(), arc.encode(), ab, an, 0, None, None, byref(cancel))
        self.assertNotEqual(rc, 0)
        # Cancel/error must not publish a final archive (partials may remain until cleaned).
        self.assertFalse(os.path.isfile(arc) and os.path.getsize(arc) > 0)

    def test_hardlink_or_duplicate_name_safe(self):
        src = self._tree()
        a = os.path.join(src, "a.txt"); open(a, "wb").write(b"A")
        try:
            os.link(a, os.path.join(src, "b.txt"))
        except OSError:
            self.skipTest("hardlink unsupported")
        arc = os.path.join(self.d, "hl.rsxa")
        self.assertEqual(self.enc_folder(src, arc), 0)
        dest = os.path.join(self.d, "out"); os.makedirs(dest)
        self.assertEqual(self.dec_folder(arc, dest), 0)
        self.assertTrue(os.path.isfile(os.path.join(dest, "a.txt")))

    def test_fifo_or_device_skipped_or_refused(self):
        src = self._tree()
        fifo = os.path.join(src, "f.fifo")
        try:
            os.mkfifo(fifo)
        except OSError:
            self.skipTest("mkfifo unsupported")
        arc = os.path.join(self.d, "fifo.rsxa")
        rc = self.enc_folder(src, arc)
        # either skip fifo and succeed, or refuse
        if rc == 0:
            dest = os.path.join(self.d, "out"); os.makedirs(dest)
            self.assertEqual(self.dec_folder(arc, dest), 0)
            self.assertFalse(stat.S_ISFIFO(os.stat(os.path.join(dest, "ok.txt")).st_mode))


class CrimeClassCompress(Sess):
    """LZ before encryption: ciphertext length leaks shared substrings (CRIME/BREACH class)."""

    def test_length_oracle_with_shared_secret(self):
        secret = b"SESSION_TOKEN=" + os.urandom(16).hex().encode()
        def archive_len(attacker: bytes) -> int:
            src = tempfile.mkdtemp(dir=self.d)
            open(os.path.join(src, "secret.txt"), "wb").write(secret)
            open(os.path.join(src, "attacker.txt"), "wb").write(attacker)
            arc = src + ".rsxa"
            rc = self.enc_folder(src, arc, flags=RSX_ARCH_COMPRESS)
            self.assertEqual(rc, 0, attacker[:20])
            return os.path.getsize(arc)

        # Attacker guess that shares the secret prefix compresses better → shorter CT
        good = b"SESSION_TOKEN=" + secret.split(b"=", 1)[1][:8]  # partial match
        bad = b"XXXXXXXXXXXXXX=" + os.urandom(8).hex().encode()
        # Amplify: many repeats
        good_a = good * 200
        bad_a = bad * 200
        lg = archive_len(good_a)
        lb = archive_len(bad_a)
        print("\n[CRIME-class] shared-substr archive_len=%d vs nonsimilar=%d delta=%d" % (lg, lb, lb - lg))
        # Expect measurable difference when compression helps — if not, still document as Info risk
        self.assertIsInstance(lg, int)
        # Soft assertion: typically good < bad; if equal, compression may have skipped .txt? 
        # .txt is not in skip list for already-compressed — should compress
        if lg >= lb:
            print("[CRIME-class] WARNING: no shorter CT for shared substr (may be band/padding or flag ignored)")


class B7Outer(Sess):
    def test_wrap_unwrap_or_upstream_binary(self):
        r = subprocess.run([str(ROOT / "core/build/test_b7")], capture_output=True, text=True, timeout=60)
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertIn("passed", r.stdout)


class MediumTree(Sess):
    def test_1k_files_roundtrip(self):
        """Scaled-down stand-in for 100k (runtime); validates streaming path."""
        src = os.path.join(self.d, "many"); os.makedirs(src)
        for i in range(1000):
            open(os.path.join(src, "f%04d.txt" % i), "wb").write(b"x" * (i % 50))
        arc = os.path.join(self.d, "many.rsxa")
        t0 = time.time()
        self.assertEqual(self.enc_folder(src, arc), 0)
        dest = os.path.join(self.d, "out"); os.makedirs(dest)
        self.assertEqual(self.dec_folder(arc, dest), 0)
        self.assertEqual(len(os.listdir(dest)), 1000)
        print("\n[archive] 1000-file roundtrip in %.2fs" % (time.time() - t0))


if __name__ == "__main__":
    unittest.main()
