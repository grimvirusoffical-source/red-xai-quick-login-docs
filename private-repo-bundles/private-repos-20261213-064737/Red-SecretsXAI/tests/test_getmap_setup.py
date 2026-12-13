"""GetMap / .red-xai-port first-time setup flow."""
import os
import shutil
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import rsx_crypto as r
import rsx_keymap as km


class GetMapSetup(unittest.TestCase):
    def setUp(self):
        self._saved_min = r.MIN_ITERS
        pass
        self.td = tempfile.mkdtemp(prefix="rsx_port_test_")
        self.port = os.path.join(self.td, km.PORT_DIR_NAME)
        self.pw = b"test-password-not-secret"
        km.clear_cache()
        km.clear_setup_artifacts_list()
        self._shown = []

    def tearDown(self):
        r.MIN_ITERS = self._saved_min
        km.clear_cache()
        km.clear_setup_artifacts_list()
        shutil.rmtree(self.td, ignore_errors=True)

    def _accept(self):
        return "accept"

    def _decline(self):
        return "decline"

    def _backup(self, hx):
        self._shown.append(hx)

    def test_yes_creates_port(self):
        kind, key = km.get_map(
            port_path=self.port,
            password=self.pw,
            on_setup_prompt=self._accept,
            on_backup_prompt=self._backup,
            iters=200_000,
            mode="port",
        )
        self.assertEqual(kind, "port")
        self.assertEqual(len(key), 32)
        self.assertTrue(km.port_exists(self.port))
        self.assertTrue(os.path.isfile(os.path.join(self.port, km.PORT_KEYMAP)))
        self.assertTrue(os.path.isfile(os.path.join(self.port, km.PORT_RECOVERY)))
        self.assertTrue(os.path.isfile(os.path.join(self.port, km.PORT_MANIFEST)))
        self.assertEqual(len(self._shown), 1)
        self.assertEqual(len(self._shown[0]), 64)  # 32 bytes hex
        # Unlock again yields same key
        km.clear_cache()
        kind2, key2 = km.get_map(
            port_path=self.port,
            password=self.pw,
            on_setup_prompt=lambda: (_ for _ in ()).throw(AssertionError("dialog")),
            mode="port",
        )

    def test_no_leaves_no_orphan_temps_and_never_touches_redsecretxai(self):
        # Plant a fixture .Red_SecretXAI that must survive
        fixture = os.path.join(self.td, "important.Red_SecretXAI")
        payload = b"RSX1-FAKE-FIXTURE-DO-NOT-DELETE" + os.urandom(16)
        with open(fixture, "wb") as f:
            f.write(payload)
        other = os.path.join(self.td, "notes.txt")
        with open(other, "w", encoding="utf-8") as f:
            f.write("keep me\n")

        with self.assertRaises(km.SetupDeclined):
            km.get_map(
                port_path=self.port,
                password=self.pw,
                on_setup_prompt=self._decline,
                on_backup_prompt=self._backup,
                iters=200_000,
                mode="port",
            )

        self.assertFalse(km.port_exists(self.port))
        self.assertFalse(os.path.isdir(self.port))
        # No leftover rsx_setup_ temps in td
        leftovers = [
            n for n in os.listdir(self.td)
            if n.startswith("rsx_setup_") or n == km.PORT_DIR_NAME
        ]
        self.assertEqual(leftovers, [])
        with open(fixture, "rb") as f:
            self.assertEqual(f.read(), payload)
        with open(other, encoding="utf-8") as f:
            self.assertEqual(f.read(), "keep me\n")
        self.assertEqual(self._shown, [])

    def test_existing_port_skips_dialog(self):
        km.create_port(
            self.port,
            self.pw,
            iters=200_000,
            on_backup_prompt=self._backup,
        )
        km.clear_cache()
        calls = []

        def boom():
            calls.append(1)
            raise AssertionError("setup dialog must not run for existing port")

        kind, key = km.get_map(
            port_path=self.port,
            password=self.pw,
            on_setup_prompt=boom,
            mode="port",
        )
        self.assertEqual(kind, "port")
        self.assertEqual(len(key), 32)
        self.assertEqual(calls, [])

    def test_recovery_key_unlocks(self):
        info = km.create_port(
            self.port,
            self.pw,
            iters=200_000,
            on_backup_prompt=self._backup,
        )
        km.clear_cache()
        kind, key = km.get_map(
            port_path=self.port,
            recovery_key=info["recovery_hex"],
            on_setup_prompt=lambda: (_ for _ in ()).throw(AssertionError("dialog")),
            mode="port",
        )
        self.assertEqual(key, info["master_key"])

    def test_cleanup_refuses_redsecretxai_even_if_tracked(self):
        fixture = os.path.join(self.td, "vault.Red_SecretXAI")
        with open(fixture, "wb") as f:
            f.write(b"secret-fixture")
        km._track(fixture)
        removed = km.cleanup_setup_artifacts()
        self.assertNotIn(os.path.abspath(fixture), removed)
        self.assertTrue(os.path.isfile(fixture))

    def test_ssh_transport_still_works(self):
        # Regression: legacy GetMap(transport=) path, served by the real keyd handler
        import importlib.util
        kp = os.path.join(os.path.dirname(__file__), "..", "server", "rsx_keyd.py")
        spec = importlib.util.spec_from_file_location("rsx_keyd", kp)
        keyd = importlib.util.module_from_spec(spec); spec.loader.exec_module(keyd)
        td, sd = tempfile.mkdtemp(), tempfile.mkdtemp()
        keyd.KEYDIR, keyd.STATEDIR = td, sd
        os.environ.update(RSX_KEYDIR=td, RSX_STATEDIR=sd, RSX_LOGFILE=os.path.join(td, "log"))
        kid0 = keyd.rotate(td); km.clear_cache()
        seen = []
        import subprocess
        def transport(cmd):
            seen.append(cmd)
            env = dict(os.environ, SSH_ORIGINAL_COMMAND=cmd, SSH_CLIENT="127.0.0.1 1 22", RSX_KEYDIR=td, RSX_STATEDIR=sd)
            r = subprocess.run([sys.executable, kp, "serve"], env=env, capture_output=True, text=True, timeout=30)
            return r.stdout.strip().splitlines()[-1]
        kid, key = km.GetMap(kid0, transport=transport)
        self.assertTrue(seen and seen[0].startswith("get"))
        self.assertEqual(kid, kid0)
        self.assertEqual(len(key), 32)


if __name__ == "__main__":
    unittest.main()
