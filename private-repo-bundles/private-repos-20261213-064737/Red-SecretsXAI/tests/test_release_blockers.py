"""Release-blocker regressions (2026-10-19): native .so swap, binding argtypes,
tripwire fail-closed / full shred, recovery counter, durable port setup,
server install script, hw-strength + Argon2 cap API, fixed-N duress."""
import errno, json, os, resource, shutil, signal, subprocess, sys, tempfile, unittest
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)
from redsecretsxai import rsx_crypto as C
from redsecretsxai import rsx_keymap as KM
from redsecretsxai import _librsx as N

PW = b"correct-password"


def _mkport(d, tripwire=True, limit=3):
    port = os.path.join(d, ".red-xai-port")
    info = KM.create_port(port, PW, iters=200_000, tripwire_enabled=tripwire,
                          on_backup_prompt=lambda h: None)
    man = KM._read_manifest(port); man["tripwire_limit"] = limit; KM._write_manifest(port, man)
    return port, info


class Base(unittest.TestCase):
    def setUp(self):
        self._min = C.MIN_ITERS; pass
        self.d = tempfile.mkdtemp(prefix="rsx-rb-")
        KM.clear_setup_artifacts_list(); KM.close_cached_sessions()
    def tearDown(self):
        C.MIN_ITERS = self._min
        KM.close_cached_sessions()
        for root, dirs, _ in os.walk(self.d):
            for x in dirs:
                try: os.chmod(os.path.join(root, x), 0o700)
                except OSError: pass
        shutil.rmtree(self.d, ignore_errors=True)


class NativeSwap(unittest.TestCase):
    """Root cause of the full-suite SIGSEGV: the bundled .so was overwritten IN PLACE
    (cp -f / shutil.copy2) while other test processes had it mmapped."""
    def test_atomic_copy_keeps_loaded_lib_alive(self):
        sys.path.insert(0, os.path.join(ROOT, "scripts"))
        import ci_layout_natives as CL
        d = tempfile.mkdtemp()
        so = os.path.join(d, "librsx.so")
        shutil.copy(os.path.join(ROOT, "redxai", "_native", "librsx.so"), so)
        code = ("import ctypes,sys;sys.path.insert(0,%r);import ci_layout_natives as CL;"
                "L=ctypes.CDLL(%r);L.rsx_abi_version();"
                "CL._atomic_copy(%r,%r);print(L.rsx_abi_version())") % (
            os.path.join(ROOT, "scripts"), so, so + ".src", so)
        shutil.copy(so, so + ".src")
        r = subprocess.run([sys.executable, "-c", code], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout.strip(), "2")
        shutil.rmtree(d)
    def test_ci_package_has_no_inplace_copy_of_bundled_so(self):
        src = open(os.path.join(ROOT, "scripts", "ci_package.sh")).read()
        self.assertNotIn("cp -f natives/linux-x86_64/librsx.so redxai/_native/librsx.so\n", src)


@unittest.skipUnless(N.available(), "librsx not loaded")
class BindingSignatures(unittest.TestCase):
    def test_stream_open_argtypes_match_header(self):
        L = N._get_lib()
        for fn in ("rsx_stream_encrypt_open", "rsx_stream_decrypt_open"):
            a = getattr(L, fn).argtypes
            self.assertEqual(len(a), 5, fn)
            self.assertIs(a[1], N.c_char_p if hasattr(N, "c_char_p") else __import__("ctypes").c_char_p)
    def test_hw_strength_and_argon2_cap(self):
        N.hw_token_ex()
        self.assertIn(N.hw_provider_strength(), (1, 2, 3, 4))
        self.assertEqual(N.argon2_mem_cap(), N.RSX_ARGON2_M_ACCEPT)
        with self.assertRaises(N.LibrsxError):
            N.argon2_set_mem_cap(N.RSX_ARGON2_M_MAX + 1)
    def test_duress_fixed_n(self):
        blob = N.duress_seal([b"alpha-pass", b"bravo-pass"], [b"real", b"decoy"], n_slots=4, band=0)
        # N is fixed at 8: the n_slots argument no longer has to match (count not leaked)
        self.assertEqual(N.duress_open(b"bravo-pass", blob, n_slots=2), b"decoy")
        self.assertEqual(N.duress_open(b"alpha-pass", blob, n_slots=8), b"real")


class Tripwire(Base):
    @unittest.skipUnless(N.available(), "librsx not loaded")
    def test_tripwire_shreds_every_password_wrap(self):
        port, info = _mkport(self.d, limit=2)
        kx = os.path.join(port, KM.PORT_SESSION_KXAI)
        self.assertTrue(os.path.isfile(kx), "create_port should make session.kxai")
        for extra in ("session.kxai.bak", "keymap.rsx.bak", "session.kxai.gen"):
            shutil.copy(kx, os.path.join(port, extra))
        for i in range(2):
            with self.assertRaises(ValueError):
                KM.unlock_port(port, password=b"wrong%d" % i)
        left = sorted(os.listdir(port))
        self.assertIn(KM.PORT_RECOVERY, left)
        for n in left:
            self.assertFalse(n.startswith(("keymap", "session")) or n.endswith((".kxai", ".gen", ".bak")),
                             "password wrap survived tripwire: %s" % n)
        # no password path opens
        with self.assertRaises((FileNotFoundError, ValueError, OSError)):
            KM.unlock_port(port, password=PW)
        with self.assertRaises((FileNotFoundError, N.LibrsxError, OSError)):
            KM.open_session(port, PW, use_cache=False)
        for n in os.listdir(port):
            if n == KM.PORT_RECOVERY: continue
            p = os.path.join(port, n)
            if os.path.isfile(p) and os.path.getsize(p) > 0 and n.endswith("kxai"):
                with self.assertRaises(N.LibrsxError):
                    N.session_open(PW, p)
        self.assertEqual(KM.unlock_port(port, recovery_key=info["recovery_hex"]), info["master_key"])

    def test_counter_fail_closed_when_unwritable(self):
        port, _ = _mkport(self.d, limit=3)
        def boom(*a, **k): raise OSError(errno.ENOSPC, "No space left")
        orig = KM._write_manifest; KM._write_manifest = boom
        try:
            for i in range(10):
                with self.assertRaises(KM.CounterPersistError):
                    KM.unlock_port(port, password=b"bad%d" % i)
            with self.assertRaises(KM.CounterPersistError):   # even the right password
                KM.unlock_port(port, password=PW)
        finally:
            KM._write_manifest = orig

    @unittest.skipIf(os.geteuid() == 0, "root ignores chmod")
    def test_readonly_port_refuses(self):
        port, _ = _mkport(self.d)
        os.chmod(port, 0o500)
        try:
            with self.assertRaises(KM.CounterPersistError):
                KM.unlock_port(port, password=PW)
        finally:
            os.chmod(port, 0o700)

    def test_zero_length_manifest_fails_closed(self):
        port, _ = _mkport(self.d)
        open(os.path.join(port, "manifest.json"), "w").close()
        with self.assertRaises(KM.CounterPersistError):
            KM.unlock_port(port, password=PW)

    def test_kill_mid_attempt_still_counted(self):
        port, _ = _mkport(self.d, tripwire=False)
        code = ("import os,sys,signal;sys.path.insert(0,%r);"
                "from redsecretsxai import rsx_crypto as C, rsx_keymap as KM;"
                "C.open_=lambda *a,**k: os.kill(os.getpid(),signal.SIGKILL);"
                "KM.unlock_port(%r,password=b'w')") % (ROOT, port)
        for _ in range(5):
            subprocess.run([sys.executable, "-c", code])
        self.assertGreaterEqual(KM._read_manifest(port)["failed_unlocks"], 5)

    def test_concurrent_guesses_all_counted(self):
        port, _ = _mkport(self.d, tripwire=False)
        code = ("import sys;sys.path.insert(0,%r);"
                "from redsecretsxai import rsx_crypto as C, rsx_keymap as KM\n"
                "for i in range(5):\n"
                "  try: KM.unlock_port(%r,password=b'w')\n"
                "  except Exception: pass") % (ROOT, port)
        ps = [subprocess.Popen([sys.executable, "-c", code]) for _ in range(6)]
        [p.wait() for p in ps]
        self.assertEqual(KM._read_manifest(port)["failed_unlocks"], 30)


class Recovery(Base):
    def test_wrong_recovery_separate_counter_never_shreds(self):
        port, info = _mkport(self.d, limit=2)
        bad = "00" * 32
        for i in range(3):
            with self.assertRaises(ValueError):
                KM.unlock_port(port, recovery_key=bad)
        man = KM._read_manifest(port)
        self.assertEqual(man.get("failed_unlocks", 0), 0, "recovery must not use the password counter")
        self.assertEqual(man["failed_recovery"], 3)
        self.assertTrue(os.path.isfile(os.path.join(port, KM.PORT_KEYMAP)), "recovery typos fired tripwire")
        self.assertTrue(os.path.isfile(os.path.join(port, KM.PORT_RECOVERY)))
        with self.assertRaises(ValueError):          # 4th: allowed, then backoff starts
            KM.unlock_port(port, recovery_key=bad)
        with self.assertRaises(KM.RecoveryBackoff):
            KM.unlock_port(port, recovery_key=info["recovery_hex"])
        man = KM._read_manifest(port); man["recovery_not_before"] = 0; KM._write_manifest(port, man)
        self.assertEqual(KM.unlock_port(port, recovery_key=info["recovery_hex"]), info["master_key"])
        self.assertEqual(KM._read_manifest(port)["failed_recovery"], 0)


class PortSetupDurable(Base):
    def _create(self, port):
        return KM.create_port(port, PW, iters=200_000, on_backup_prompt=lambda h: None)
    def test_short_write_never_leaves_broken_port(self):
        port = os.path.join(self.d, ".red-xai-port"); real = os.write
        os.write = lambda fd, b: real(fd, bytes(b)[: max(1, len(b) // 2)])
        try:
            try: self._create(port); created = True
            except OSError: created = False
        finally:
            os.write = real
        if created:
            self.assertEqual(len(KM.unlock_port(port, password=PW)), 32)
        else:
            self.assertFalse(KM.port_exists(port))
    def test_enospc_cleans_up(self):
        for n in range(3):
            port = os.path.join(self.d, "p%d" % n, ".red-xai-port"); real = os.write; cnt = [0]
            def w(fd, b, n=n):
                cnt[0] += 1
                if cnt[0] > n: raise OSError(errno.ENOSPC, "No space left")
                return real(fd, b)
            os.write = w
            try:
                with self.assertRaises(OSError): self._create(port)
            finally:
                os.write = real
            self.assertFalse(os.path.exists(port) and os.listdir(port), os.listdir(port) if os.path.exists(port) else "")
            KM.clear_setup_artifacts_list()
            self._create(port)   # retry works
            self.assertEqual(len(KM.unlock_port(port, password=PW)), 32)
    def test_rlimit_fsize_real_short_write(self):
        port = os.path.join(self.d, ".red-xai-port")
        code = ("import resource,signal,sys;signal.signal(signal.SIGXFSZ,signal.SIG_IGN);"
                "resource.setrlimit(resource.RLIMIT_FSIZE,(60,60));sys.path.insert(0,%r);"
                "from redsecretsxai import rsx_crypto as C, rsx_keymap as KM\n"
                "try:\n KM.create_port(%r,b'pw',iters=200_000,on_backup_prompt=lambda h:None);print('created')\n"
                "except OSError as e: print('err',e.errno)") % (ROOT, port)
        r = subprocess.run([sys.executable, "-c", code], capture_output=True, text=True)
        self.assertIn("err", r.stdout, r.stdout + r.stderr)
        self.assertFalse(KM.port_exists(port), "valid-looking port left after EFBIG")


class ServerInstall(unittest.TestCase):
    S = os.path.join(ROOT, "server", "install.sh")
    def test_bash_n_and_no_stray_quotes(self):
        subprocess.run(["bash", "-n", self.S], check=True)
        for i, line in enumerate(open(self.S), 1):
            self.assertNotEqual(line.strip(), "'", "stray quote at line %d" % i)
    def test_shellcheck(self):
        sc = shutil.which("shellcheck") or os.path.expanduser("~/.local/bin/shellcheck")
        if not os.path.exists(sc): self.skipTest("shellcheck not installed")
        r = subprocess.run([sc, self.S, os.path.join(ROOT, "server", "rotate.sh")], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stdout)
    def test_audit_log_owned_by_service_user(self):
        src = open(self.S).read()
        self.assertNotIn("chown root:root /var/log/rsx-keyd", src)
        self.assertIn('install -d -m 0750 -o "$USER" -g "$USER" "$LOGDIR"', src)
        self.assertIn('chmod 0660 "$LOGFILE"', src)


if __name__ == "__main__":
    unittest.main()
