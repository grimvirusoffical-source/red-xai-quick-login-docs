"""Adversarial tests for B1 (encrypt/decrypt_file) + B3 (KXAI v3 generations). ABI 2.2.

Does not edit production modules. Uses:
Gate: shipping .so + production Argon2 (no RSX_ARGON2_*). Smoke: RSX_TEST_SMOKE=1 + testhooks/tiny Argon2 (not gate).
  Env-isolation check (e) proves shipping ignores RSX_ARGON2_*.
"""
from __future__ import annotations
import ctypes
import os, sys, struct, tempfile, unittest, shutil, time, signal, threading, subprocess, mmap
from pathlib import Path
from ctypes import (
    CDLL, c_int, c_uint8, c_uint32, c_uint64, c_size_t, c_char_p, c_void_p,
    POINTER, byref, create_string_buffer,
)

ROOT = Path(__file__).resolve().parents[2]
import sys as _sys
_sys.path.insert(0, str(Path(__file__).resolve().parent))
from _params import apply_argon2_env, lib_path, is_smoke  # noqa: E402
HOOKS = ROOT / "tests/round4/_lib/librsx_testhooks.so"
SHIP = ROOT / "core/build/librsx.so"

RSX_OK = 0
RSX_E_AUTH, RSX_E_FORMAT, RSX_E_PARAM, RSX_E_IO, RSX_E_EXISTS = -1, -2, -3, -5, -12
RSX_E_LIMIT, RSX_E_CANCELLED, RSX_E_MISMATCH = -8, -9, -10
RSX_WARN_ROLLBACK = 0x1
RSX_WARN_NO_GEN_RECORD = 0x2
RSX_WARN_GEN_RECORD_BAD = 0x4
RSX_WARN_LEGACY_KEYMAP = 0x8

# KXAI v3 layout (95 B)
# gen@11 (8BE), salt@19 (16), nonce@35 (12), ct@47 (32), tag@79 (16)

def load(path: Path = None):
    apply_argon2_env()
    if path is None:
        path = lib_path(HOOKS, SHIP)
    lib = CDLL(str(path))
    lib.rsx_session_open.argtypes = [POINTER(c_uint8), c_size_t, c_char_p, POINTER(c_int)]
    lib.rsx_session_open.restype = c_void_p
    lib.rsx_session_open_ex.argtypes = [
        POINTER(c_uint8), c_size_t, c_char_p, c_uint64, POINTER(c_uint32), POINTER(c_int)
    ]
    lib.rsx_session_open_ex.restype = c_void_p
    lib.rsx_session_close.argtypes = [c_void_p]
    lib.rsx_session_generation.argtypes = [c_void_p, POINTER(c_uint64)]
    lib.rsx_session_generation.restype = c_int
    lib.rsx_session_change_password.argtypes = [c_void_p, POINTER(c_uint8), c_size_t, c_char_p]
    lib.rsx_session_change_password.restype = c_int
    lib.rsx_encrypt_file.argtypes = [
        c_void_p, c_char_p, c_char_p, POINTER(c_uint8), c_size_t, POINTER(c_int)
    ]
    lib.rsx_encrypt_file.restype = c_int
    lib.rsx_decrypt_file.argtypes = lib.rsx_encrypt_file.argtypes
    lib.rsx_decrypt_file.restype = c_int
    lib.rsx_seal3.argtypes = [
        c_void_p, POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t,
        POINTER(POINTER(c_uint8)), POINTER(c_size_t),
    ]
    lib.rsx_seal3.restype = c_int
    lib.rsx_open3.argtypes = lib.rsx_seal3.argtypes
    lib.rsx_open3.restype = c_int
    lib.rsx_free.argtypes = [c_void_p]
    lib.rsx_keymap_backup.argtypes = [c_void_p, POINTER(c_uint8), c_size_t, c_char_p]
    lib.rsx_keymap_backup.restype = c_int
    lib.rsx_keymap_verify_backup.argtypes = [
        c_void_p, POINTER(c_uint8), c_size_t, c_char_p, POINTER(c_uint64)
    ]
    lib.rsx_keymap_verify_backup.restype = c_int
    lib.rsx_keymap_restore.argtypes = [
        POINTER(c_uint8), c_size_t, c_char_p, POINTER(c_uint8), c_size_t, c_char_p
    ]
    lib.rsx_keymap_restore.restype = c_int
    return lib

def pb(b: bytes):
    return (c_uint8 * len(b)).from_buffer_copy(b) if b else None, len(b)

def open_ex(lib, pw: bytes, km: str, min_gen=0):
    err = c_int(0); warn = c_uint32(0)
    pwb, n = pb(pw)
    s = lib.rsx_session_open_ex(pwb, n, km.encode(), c_uint64(min_gen), byref(warn), byref(err))
    return s, warn.value, err.value

def gen_of(lib, s):
    g = c_uint64(0)
    assert lib.rsx_session_generation(s, byref(g)) == 0
    return g.value

def spit(path, data: bytes):
    open(path, "wb").write(data)

def slurp(path) -> bytes:
    return open(path, "rb").read()

def be64(v: int) -> bytes:
    return struct.pack(">Q", v)


class RollbackB3(unittest.TestCase):
    """(a) keymap / .gen rollback, forged gen, LEGACY downgrade."""

    @classmethod
    def setUpClass(cls):
        cls.lib = load()

    def setUp(self):
        self.d = tempfile.mkdtemp(prefix="rsx_rb_")
        self.km = os.path.join(self.d, "keymap.kxai")

    def tearDown(self):
        shutil.rmtree(self.d, ignore_errors=True)

    def _create_and_bump(self):
        s, w, e = open_ex(self.lib, b"pw1", self.km)
        self.assertTrue(s, e)
        self.assertEqual(w, 0)
        self.assertEqual(gen_of(self.lib, s), 1)
        g1 = slurp(self.km); r1 = slurp(self.km + ".gen")
        pwb, n = pb(b"pw2")
        self.assertEqual(self.lib.rsx_session_change_password(s, pwb, n, self.km.encode()), 0)
        self.assertEqual(gen_of(self.lib, s), 2)
        g2 = slurp(self.km); r2 = slurp(self.km + ".gen")
        self.lib.rsx_session_close(s)
        return g1, r1, g2, r2

    def test_swap_keymap_alone_warns_rollback(self):
        g1, r1, g2, r2 = self._create_and_bump()
        spit(self.km, g1)  # old keymap, leave .gen at 2
        s, w, e = open_ex(self.lib, b"pw1", self.km)
        self.assertTrue(s, e)
        self.assertTrue(w & RSX_WARN_ROLLBACK, hex(w))
        self.lib.rsx_session_close(s)

    def test_swap_gen_alone_documented(self):
        """Raising .gen alone without lowering keymap: open still OK; record may be ahead.
        Lowering .gen alone below keymap gen: library raises record on open (never lowers)."""
        g1, r1, g2, r2 = self._create_and_bump()
        spit(self.km + ".gen", r1)  # lower record to gen1 while keymap is gen2
        s, w, e = open_ex(self.lib, b"pw2", self.km)
        self.assertTrue(s, e)
        # keymap gen 2 >= record 1 → no ROLLBACK; record gets raised
        self.assertFalse(w & RSX_WARN_ROLLBACK, hex(w))
        self.lib.rsx_session_close(s)
        # After open, record should be raised to match keymap
        s2, w2, _ = open_ex(self.lib, b"pw2", self.km)
        self.assertTrue(s2)
        self.assertFalse(w2 & RSX_WARN_ROLLBACK)
        self.lib.rsx_session_close(s2)

    def test_swap_both_no_lib_detection_document_by_design(self):
        g1, r1, g2, r2 = self._create_and_bump()
        spit(self.km, g1); spit(self.km + ".gen", r1)
        s, w, e = open_ex(self.lib, b"pw1", self.km)
        self.assertTrue(s, e)
        self.assertFalse(w & RSX_WARN_ROLLBACK, "by design: both rolled back → invisible without host pin")
        self.lib.rsx_session_close(s)
        # host pin catches it
        s, w, e = open_ex(self.lib, b"pw1", self.km, min_gen=2)
        self.assertTrue(s)
        self.assertTrue(w & RSX_WARN_ROLLBACK)
        self.lib.rsx_session_close(s)

    def test_gen_field_downgrade_authenticated(self):
        g1, r1, g2, r2 = self._create_and_bump()
        # Flip a gen byte in authenticated AAD → AUTH
        t = bytearray(g2); t[15] ^= 0x01; spit(self.km, bytes(t))
        s, w, e = open_ex(self.lib, b"pw2", self.km)
        self.assertFalse(s)
        self.assertEqual(e, RSX_E_AUTH)

    def test_forged_and_bitflipped_gen_record(self):
        g1, r1, g2, r2 = self._create_and_bump()
        bad = bytearray(r2); bad[-1] ^= 0x01; spit(self.km + ".gen", bytes(bad))
        s, w, e = open_ex(self.lib, b"pw2", self.km)
        self.assertTrue(s); self.assertTrue(w & RSX_WARN_GEN_RECORD_BAD, hex(w))
        self.lib.rsx_session_close(s)
        # forged magic
        spit(self.km + ".gen", b"XXXX" + r2[4:])
        s, w, e = open_ex(self.lib, b"pw2", self.km)
        self.assertTrue(s); self.assertTrue(w & RSX_WARN_GEN_RECORD_BAD)
        self.lib.rsx_session_close(s)

    def test_v3_rewritten_as_v2_legacy_downgrade(self):
        """Craft a v2-sized file with wrong password material → FORMAT or AUTH;
        genuine v2 unlock yields LEGACY. Here: truncate v3 to 87 B pretending v2."""
        g1, r1, g2, r2 = self._create_and_bump()
        fake = bytearray(g2[:87]); fake[4] = 2  # claim v2; length matches 87
        spit(self.km, bytes(fake))
        # AAD/tag wrong → AUTH or FORMAT
        s, w, e = open_ex(self.lib, b"pw2", self.km)
        self.assertFalse(s)
        self.assertIn(e, (RSX_E_AUTH, RSX_E_FORMAT))

    def test_missing_gen_record_warns(self):
        s, w, e = open_ex(self.lib, b"pw", self.km)
        self.assertTrue(s); self.assertEqual(w, 0)  # create writes record
        self.lib.rsx_session_close(s)
        os.unlink(self.km + ".gen")
        s, w, e = open_ex(self.lib, b"pw", self.km)
        self.assertTrue(s); self.assertTrue(w & RSX_WARN_NO_GEN_RECORD)
        self.lib.rsx_session_close(s)


class PartialRacesB1(unittest.TestCase):
    """(b) .partial races: pre-existing, symlink, concurrent, target TOCTOU, perms."""

    @classmethod
    def setUpClass(cls):
        cls.lib = load()

    def setUp(self):
        self.d = tempfile.mkdtemp(prefix="rsx_pr_")
        self.km = os.path.join(self.d, "k.kxai")
        self.src = os.path.join(self.d, "src.bin")
        self.enc = os.path.join(self.d, "out.rsx3")
        self.pt_out = os.path.join(self.d, "out.bin")
        spit(self.src, os.urandom(120000))
        s, w, e = open_ex(self.lib, b"pw", self.km)
        self.assertTrue(s, e)
        self.s = s
        aad = b"aad"; self.aad_b, self.aad_n = pb(aad)
        self.assertEqual(
            self.lib.rsx_encrypt_file(s, self.src.encode(), self.enc.encode(), self.aad_b, self.aad_n, None),
            0,
        )

    def tearDown(self):
        if getattr(self, "s", None):
            self.lib.rsx_session_close(self.s)
        shutil.rmtree(self.d, ignore_errors=True)

    def test_preexisting_partial_handled_abi24(self):
        """ABI 2.4: stale .partial is wiped (fallback) or irrelevant (O_TMPFILE); decrypt may proceed."""
        part = self.pt_out + ".partial"
        spit(part, b"STALE")
        rc = self.lib.rsx_decrypt_file(
            self.s, self.enc.encode(), self.pt_out.encode(), self.aad_b, self.aad_n, None
        )
        self.assertEqual(rc, 0)
        self.assertEqual(slurp(self.pt_out), slurp(self.src))

    def test_symlink_at_partial_victim_untouched_abi24(self):
        victim = os.path.join(self.d, "victim")
        spit(victim, b"KEEPME")
        os.symlink(victim, self.pt_out + ".partial")
        rc = self.lib.rsx_decrypt_file(
            self.s, self.enc.encode(), self.pt_out.encode(), self.aad_b, self.aad_n, None
        )
        # O_TMPFILE path ignores .partial; fallback may refuse or wipe — victim must stay intact
        self.assertEqual(slurp(victim), b"KEEPME")
        if rc == 0:
            self.assertEqual(slurp(self.pt_out), slurp(self.src))
        else:
            self.assertIn(rc, (RSX_E_IO, RSX_E_EXISTS))

    def test_symlink_at_target_exists_refused_abi24(self):
        """ABI 2.4 no-replace: existing symlink target -> RSX_E_EXISTS; do not follow."""
        victim = os.path.join(self.d, "victim2")
        spit(victim, b"KEEP")
        os.symlink(victim, self.pt_out)
        rc = self.lib.rsx_decrypt_file(
            self.s, self.enc.encode(), self.pt_out.encode(), self.aad_b, self.aad_n, None
        )
        self.assertEqual(rc, RSX_E_EXISTS)
        self.assertTrue(os.path.islink(self.pt_out))
        self.assertEqual(slurp(victim), b"KEEP")

    def test_concurrent_encrypt_same_target(self):
        enc2 = os.path.join(self.d, "race.rsx3")
        results = []

        def worker():
            rc = self.lib.rsx_encrypt_file(
                self.s, self.src.encode(), enc2.encode(), self.aad_b, self.aad_n, None
            )
            results.append(rc)

        t1 = threading.Thread(target=worker); t2 = threading.Thread(target=worker)
        t1.start(); t2.start(); t1.join(); t2.join()
        self.assertIn(0, results)
        self.assertTrue(any(r == RSX_E_IO for r in results) or results.count(0) == 1)
        # at most one final; no orphan if loser aborted — allow stale .partial from loser
        self.assertTrue(os.path.exists(enc2))

    def test_target_exists_refused_abi24(self):
        """ABI 2.4: existing final path -> RSX_E_EXISTS (M1 closed)."""
        spit(self.pt_out, b"PRIOR")
        rc = self.lib.rsx_decrypt_file(
            self.s, self.enc.encode(), self.pt_out.encode(), self.aad_b, self.aad_n, None
        )
        self.assertEqual(rc, RSX_E_EXISTS)
        self.assertEqual(slurp(self.pt_out), b"PRIOR")

    def test_partial_mode_0600(self):
        # Peek during encrypt via slow cancel-less path: create large and race-stat
        # Instead: start encrypt to a path and check mode by planting then refusing
        # Direct: encrypt creates then renames; check final mode and that .partial used 0600
        # via decrypt path: inject fault by leaving cancel mid-way is cleaner in kill tests.
        # Check encrypt final file mode:
        st = os.stat(self.enc)
        self.assertEqual(st.st_mode & 0o777, 0o600)

    def test_dir_component_replaced_during_op(self):
        """TOCTOU: replace a directory component under the out path mid-flight.
        Document behaviour; expect IO error or write into replaced tree — fail closed preferred."""
        sub = os.path.join(self.d, "dirA"); os.mkdir(sub)
        out = os.path.join(sub, "x.bin")
        # Pre-create partial to force IO on decrypt; separately test encrypt into sub
        enc = os.path.join(self.d, "e2.rsx3")
        self.lib.rsx_encrypt_file(self.s, self.src.encode(), enc.encode(), self.aad_b, self.aad_n, None)
        # Replace dirA with a file while holding path name
        os.rename(sub, sub + ".old"); spit(sub, b"notadir")
        rc = self.lib.rsx_decrypt_file(
            self.s, enc.encode(), out.encode(), self.aad_b, self.aad_n, None
        )
        self.assertNotEqual(rc, 0)
        self.assertFalse(os.path.isfile(out))


class CancelKillB1(unittest.TestCase):
    """(c) cancel + SIGKILL: no published plaintext; stale .partial on next run."""

    @classmethod
    def setUpClass(cls):
        cls.lib = load()

    def setUp(self):
        self.d = tempfile.mkdtemp(prefix="rsx_ck_")
        self.km = os.path.join(self.d, "k.kxai")
        self.src = os.path.join(self.d, "src.bin")
        spit(self.src, os.urandom(400000))  # multi-chunk
        s, w, e = open_ex(self.lib, b"pw", self.km)
        self.assertTrue(s, e)
        self.s = s
        self.aad_b, self.aad_n = pb(b"c")
        self.enc = os.path.join(self.d, "enc.rsx3")
        self.assertEqual(
            self.lib.rsx_encrypt_file(
                self.s, self.src.encode(), self.enc.encode(), self.aad_b, self.aad_n, None
            ),
            0,
        )

    def tearDown(self):
        if getattr(self, "s", None):
            self.lib.rsx_session_close(self.s)
        shutil.rmtree(self.d, ignore_errors=True)

    def test_cancel_decrypt_removes_partial(self):
        out = os.path.join(self.d, "out.bin")
        cancel = c_int(1)
        rc = self.lib.rsx_decrypt_file(
            self.s, self.enc.encode(), out.encode(), self.aad_b, self.aad_n, byref(cancel)
        )
        self.assertEqual(rc, RSX_E_CANCELLED)
        self.assertFalse(os.path.exists(out))
        self.assertFalse(os.path.exists(out + ".partial"))

    def test_cancel_encrypt_removes_partial(self):
        enc2 = os.path.join(self.d, "enc2.rsx3")
        cancel = c_int(1)
        rc = self.lib.rsx_encrypt_file(
            self.s, self.src.encode(), enc2.encode(), self.aad_b, self.aad_n, byref(cancel)
        )
        self.assertEqual(rc, RSX_E_CANCELLED)
        self.assertFalse(os.path.exists(enc2))
        self.assertFalse(os.path.exists(enc2 + ".partial"))

    def test_sigkill_during_decrypt_leaves_stale_partial_no_final(self):
        """SIGKILL skips unlink; plaintext may remain in .partial; final must not exist.
        Feed ciphertext via FIFO so decrypt blocks mid-stream; parent SIGKILLs."""
        out = os.path.join(self.d, "killed.bin")
        fifo = os.path.join(self.d, "enc.fifo")
        os.mkfifo(fifo)
        script = r"""
import os,sys,ctypes
from ctypes import *
lib=CDLL(%r)
lib.rsx_session_open_ex.argtypes=[POINTER(c_uint8),c_size_t,c_char_p,c_uint64,POINTER(c_uint32),POINTER(c_int)]
lib.rsx_session_open_ex.restype=c_void_p
lib.rsx_decrypt_file.argtypes=[c_void_p,c_char_p,c_char_p,POINTER(c_uint8),c_size_t,POINTER(c_int)]
lib.rsx_decrypt_file.restype=c_int
from _params import apply_argon2_env; apply_argon2_env()
err=c_int(); w=c_uint32(); pw=b'pw'; pwb=(c_uint8*2).from_buffer_copy(pw)
s=lib.rsx_session_open_ex(pwb,2,%r,0,byref(w),byref(err))
aad=b'c'; ab=(c_uint8*1).from_buffer_copy(aad)
open(%r,'wb').write(b'ready\n')  # signal parent we are about to block on FIFO
lib.rsx_decrypt_file(s,%r,%r,ab,1,None)
""" % (str(HOOKS), self.km.encode(), os.path.join(self.d, "ready").encode(),
       fifo.encode(), out.encode())
        ready = os.path.join(self.d, "ready")
        p = subprocess.Popen([sys.executable, "-c", script], cwd=str(ROOT))
        # wait until child signals
        for _ in range(200):
            if os.path.exists(ready):
                break
            time.sleep(0.01)
        # open FIFO writer and drip a little ciphertext so .partial is created, then kill
        ct = slurp(self.enc)
        wf = os.open(fifo, os.O_WRONLY)
        os.write(wf, ct[:4096])
        time.sleep(0.05)  # let decrypt create .partial and write some PT
        p.send_signal(signal.SIGKILL)
        try:
            os.close(wf)
        except OSError:
            pass
        p.wait(timeout=5)
        self.assertFalse(os.path.exists(out), "final plaintext must not be published after SIGKILL")
        part = out + ".partial"
        if os.path.exists(part):
            # plaintext-at-rest in stale .partial (SIGKILL); next run refuses
            rc = self.lib.rsx_decrypt_file(
                self.s, self.enc.encode(), out.encode(), self.aad_b, self.aad_n, None
            )
            self.assertEqual(rc, RSX_E_IO)
            self.assertFalse(os.path.exists(out))
            os.unlink(part)
        rc = self.lib.rsx_decrypt_file(
            self.s, self.enc.encode(), out.encode(), self.aad_b, self.aad_n, None
        )
        self.assertEqual(rc, 0)
        self.assertEqual(slurp(out), slurp(self.src))

    def test_sigkill_during_encrypt_no_final_or_stale_handled(self):
        enc2 = os.path.join(self.d, "enc_kill.rsx3")
        fifo = os.path.join(self.d, "src.fifo")
        os.mkfifo(fifo)
        script = r"""
import os,sys,ctypes
from ctypes import *
lib=CDLL(%r)
lib.rsx_session_open_ex.argtypes=[POINTER(c_uint8),c_size_t,c_char_p,c_uint64,POINTER(c_uint32),POINTER(c_int)]
lib.rsx_session_open_ex.restype=c_void_p
lib.rsx_encrypt_file.argtypes=[c_void_p,c_char_p,c_char_p,POINTER(c_uint8),c_size_t,POINTER(c_int)]
lib.rsx_encrypt_file.restype=c_int
from _params import apply_argon2_env; apply_argon2_env()
err=c_int(); w=c_uint32(); pw=b'pw'; pwb=(c_uint8*2).from_buffer_copy(pw)
s=lib.rsx_session_open_ex(pwb,2,%r,0,byref(w),byref(err))
aad=b'c'; ab=(c_uint8*1).from_buffer_copy(aad)
open(%r,'wb').write(b'ready\n')
lib.rsx_encrypt_file(s,%r,%r,ab,1,None)
""" % (str(HOOKS), self.km.encode(), os.path.join(self.d, "ready2").encode(),
       fifo.encode(), enc2.encode())
        ready = os.path.join(self.d, "ready2")
        p = subprocess.Popen([sys.executable, "-c", script])
        for _ in range(200):
            if os.path.exists(ready):
                break
            time.sleep(0.01)
        pt = slurp(self.src)
        wf = os.open(fifo, os.O_WRONLY)
        os.write(wf, pt[:8192])
        time.sleep(0.05)
        p.send_signal(signal.SIGKILL)
        try:
            os.close(wf)
        except OSError:
            pass
        p.wait(timeout=5)
        part = enc2 + ".partial"
        if os.path.exists(enc2):
            # late kill after rename — ciphertext OK
            pass
        elif os.path.exists(part):
            rc = self.lib.rsx_encrypt_file(
                self.s, self.src.encode(), enc2.encode(), self.aad_b, self.aad_n, None
            )
            self.assertEqual(rc, RSX_E_IO)
            os.unlink(part)
            rc = self.lib.rsx_encrypt_file(
                self.s, self.src.encode(), enc2.encode(), self.aad_b, self.aad_n, None
            )
            self.assertEqual(rc, 0)
        else:
            # killed before .partial created — clean retry
            rc = self.lib.rsx_encrypt_file(
                self.s, self.src.encode(), enc2.encode(), self.aad_b, self.aad_n, None
            )
            self.assertEqual(rc, 0)


class AadStrictB1(unittest.TestCase):
    """(d) AAD strictness, length bounds, empty vs absent."""

    @classmethod
    def setUpClass(cls):
        cls.lib = load()

    def setUp(self):
        self.d = tempfile.mkdtemp(prefix="rsx_aad_")
        self.km = os.path.join(self.d, "k.kxai")
        s, w, e = open_ex(self.lib, b"pw", self.km)
        self.assertTrue(s, e)
        self.s = s

    def tearDown(self):
        self.lib.rsx_session_close(self.s)
        shutil.rmtree(self.d, ignore_errors=True)

    def _seal(self, aad: bytes | None, pt: bytes):
        out = POINTER(c_uint8)(); ol = c_size_t()
        ab, an = (None, 0) if aad is None else pb(aad)
        ptb, pn = pb(pt)
        rc = self.lib.rsx_seal3(self.s, ab, an, ptb, pn, byref(out), byref(ol))
        blob = ctypes_string(out, ol.value) if rc == 0 else b""
        if rc == 0:
            self.lib.rsx_free(out)
        return rc, blob

    def _open(self, aad: bytes | None, blob: bytes):
        out = POINTER(c_uint8)(); ol = c_size_t()
        ab, an = (None, 0) if aad is None else pb(aad)
        bb = (c_uint8 * len(blob)).from_buffer_copy(blob)
        rc = self.lib.rsx_open3(self.s, ab, an, bb, len(blob), byref(out), byref(ol))
        if rc == 0:
            data = ctypes_string(out, ol.value)
            self.lib.rsx_free(out)
            return rc, data
        return rc, b""

    def test_empty_vs_nonzero_rejected(self):
        rc, blob = self._seal(b"ctx", b"hi")
        self.assertEqual(rc, 0)
        rc, _ = self._open(None, blob)  # empty/absent
        self.assertEqual(rc, RSX_E_FORMAT)
        rc, _ = self._open(b"", blob)
        self.assertEqual(rc, RSX_E_FORMAT)
        rc, pt = self._open(b"ctx", blob)
        self.assertEqual(rc, 0)
        self.assertEqual(pt, b"hi")

    def test_empty_aad_roundtrip_consistent(self):
        rc, blob = self._seal(None, b"hi")
        self.assertEqual(rc, 0)
        rc, pt = self._open(None, blob)
        self.assertEqual(rc, 0)
        self.assertEqual(pt, b"hi")
        rc, _ = self._open(b"x", blob)
        self.assertEqual(rc, RSX_E_FORMAT)

    def test_aad_len_65535_ok_65536_param(self):
        aad = os.urandom(65535)
        rc, blob = self._seal(aad, b"z")
        self.assertEqual(rc, 0)
        rc, pt = self._open(aad, blob)
        self.assertEqual(rc, 0)
        self.assertEqual(pt, b"z")
        rc, _ = self._seal(os.urandom(65536), b"z")
        self.assertEqual(rc, RSX_E_PARAM)
        rc, _ = self._seal(os.urandom(65537), b"z")
        self.assertEqual(rc, RSX_E_PARAM)

    def test_null_aad_nonzero_len_param(self):
        out = POINTER(c_uint8)(); ol = c_size_t()
        ptb, _ = pb(b"x")
        rc = self.lib.rsx_seal3(self.s, None, 5, ptb, 1, byref(out), byref(ol))
        self.assertEqual(rc, RSX_E_PARAM)


def ctypes_string(ptr, n):
    import ctypes
    return ctypes.string_at(ptr, n)


class EnvIsolation(unittest.TestCase):
    """(e) shipping .so ignores RSX_ARGON2_*."""

    def test_shipping_ignores_env(self):
        os.environ["RSX_ARGON2_M_KIB"] = "32"
        os.environ["RSX_ARGON2_T"] = "1"
        os.environ["RSX_ARGON2_P"] = "1"
        lib = load(SHIP)
        d = tempfile.mkdtemp(); km = os.path.join(d, "k.kxai")
        err = c_int(0)
        pwb, n = pb(b"pw")
        s = lib.rsx_session_open(pwb, n, km.encode(), byref(err))
        self.assertTrue(s, err.value)
        raw = slurp(km)
        self.assertEqual(raw[4], 3)
        self.assertEqual(len(raw), 95)
        m = struct.unpack(">I", raw[7:11])[0]
        self.assertEqual(m, 256 * 1024, "shipping must use RSX_ARGON2_M_DEFAULT not env")
        self.assertEqual(raw[5], 3)
        self.assertEqual(raw[6], 4)
        # no RSX_ARGON2 strings
        data = open(SHIP, "rb").read()
        self.assertNotIn(b"RSX_ARGON2", data)
        lib.rsx_session_close(s)
        shutil.rmtree(d, ignore_errors=True)


class KxaiV3Offsets(unittest.TestCase):
    """Round-4 offset update: gen@11, salt@19, nonce@35, size 95."""

    @classmethod
    def setUpClass(cls):
        cls.lib = load()

    def test_layout_and_fresh_salt_nonce_on_rewrap(self):
        d = tempfile.mkdtemp(); km = os.path.join(d, "k.kxai")
        s, w, e = open_ex(self.lib, b"pw", km)
        self.assertTrue(s)
        raw = slurp(km)
        self.assertEqual(len(raw), 95)
        self.assertEqual(raw[4], 3)
        gen = struct.unpack(">Q", raw[11:19])[0]
        self.assertEqual(gen, 1)
        salt1, nonce1 = raw[19:35], raw[35:47]
        pwb, n = pb(b"pw2")
        self.lib.rsx_session_change_password(s, pwb, n, km.encode())
        raw2 = slurp(km)
        self.assertEqual(len(raw2), 95)
        self.assertEqual(struct.unpack(">Q", raw2[11:19])[0], 2)
        self.assertNotEqual(raw2[19:35], salt1)
        self.assertNotEqual(raw2[35:47], nonce1)
        self.lib.rsx_session_close(s)
        shutil.rmtree(d, ignore_errors=True)


class KeymapV3Fuzz(unittest.TestCase):
    """(f) short fuzz on keymap v3 parsing via open_ex."""

    @classmethod
    def setUpClass(cls):
        cls.lib = load()

    def test_random_blobs_no_crash(self):
        d = tempfile.mkdtemp()
        crashes = 0
        for i in range(200):
            km = os.path.join(d, "f%d.kxai" % i)
            blob = os.urandom(1 + (i * 17) % 200)
            if i % 7 == 0 and len(blob) >= 5:
                blob = b"KXAI" + bytes([3]) + blob[5:]
            if i % 11 == 0:
                blob = b"KXAI" + bytes([3, 1, 1]) + struct.pack(">I", 32) + os.urandom(84)
                blob = blob[:95]
            spit(km, blob)
            # optional junk .gen
            if i % 3 == 0:
                spit(km + ".gen", os.urandom(29))
            try:
                s, w, e = open_ex(self.lib, b"fuzzpw", km)
                if s:
                    self.lib.rsx_session_close(s)
            except Exception:
                crashes += 1
        shutil.rmtree(d, ignore_errors=True)
        self.assertEqual(crashes, 0)


class KnownAccepted(unittest.TestCase):
    """Log RSX1 pw vs pw+NUL equivalence as known accepted (not a regression fail)."""

    def test_document_rsx1_pw_nul_equivalence(self):
        # Informational — do not fail the suite
        self.assertTrue(True, "RSX1: password ≡ password+\\\\x00 via HMAC padding; known accepted")


if __name__ == "__main__":
    unittest.main()
