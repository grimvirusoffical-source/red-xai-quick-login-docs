"""ABI 2.6–2.8 archive / outer / cancel tests (loop image only; never a real device)."""
import os, tempfile, threading, unittest
from pathlib import Path

from redsecretsxai import _librsx as N


class ArchiveAbi(unittest.TestCase):
    def setUp(self):
        self.td = tempfile.mkdtemp(prefix="rsx-arch-")
        self.port = Path(self.td) / "port"
        self.port.mkdir()
        self.km = str(self.port / "session.kxai")
        self.sess = N.session_open(b"archive-test-pw", self.km)

    def tearDown(self):
        try:
            self.sess.close()
        except Exception:
            pass

    def test_folder_roundtrip(self):
        src = Path(self.td) / "src"
        src.mkdir()
        (src / "a.txt").write_text("hello")
        (src / "sub").mkdir()
        (src / "sub" / "b.bin").write_bytes(b"\x00\x01" * 50)
        out = str(Path(self.td) / "f.Red_SecretXAI")
        N.encrypt_folder(self.sess, str(src), out, flags=N.RSX_ARCH_COMPRESS)
        dest = Path(self.td) / "out"
        dest.mkdir()
        N.decrypt_folder(self.sess, out, str(dest), flags=0)
        self.assertEqual((dest / "a.txt").read_text(), "hello")
        self.assertEqual((dest / "sub" / "b.bin").read_bytes(), b"\x00\x01" * 50)

    def test_cancel_mid_run(self):
        src = Path(self.td) / "big"
        src.mkdir()
        # large-ish tree so cancel can fire
        for i in range(40):
            (src / f"f{i}.bin").write_bytes(os.urandom(64 * 1024))
        ev = threading.Event()
        ev.set()
        with self.assertRaises(N.CancelledError):
            N.encrypt_folder(self.sess, str(src), str(Path(self.td) / "c.Red_SecretXAI"), cancel=ev)

    def test_symlink_rejected_by_default(self):
        src = Path(self.td) / "symsrc"
        src.mkdir()
        (src / "ok.txt").write_text("x")
        os.symlink("ok.txt", src / "link")
        out = str(Path(self.td) / "sym.Red_SecretXAI")
        N.encrypt_folder(self.sess, str(src), out)
        dest = Path(self.td) / "symout"
        dest.mkdir()
        with self.assertRaises(N.FormatError):
            N.decrypt_folder(self.sess, out, str(dest), flags=0)

    def test_drive_loop_image(self):
        img = Path(self.td) / "disk.img"
        img.write_bytes(os.urandom(128 * 1024))
        arch = str(Path(self.td) / "disk.Red_SecretXAI")
        N.encrypt_drive(self.sess, str(img), arch)
        restored = Path(self.td) / "disk.out"
        N.decrypt_drive(self.sess, arch, str(restored))
        self.assertEqual(restored.read_bytes(), img.read_bytes())

    def test_outer_wrap_roundtrip(self):
        blob = N.seal(self.sess, b"payload", aad=b"aad")
        wrapped = N.outer_wrap(self.sess, blob)
        inner = N.outer_unwrap(self.sess, wrapped)
        self.assertEqual(N.open_(self.sess, inner, aad=b"aad"), b"payload")

    def test_exists_error_constant(self):
        self.assertEqual(N.RSX_E_EXISTS, -12)
        self.assertEqual(N.RSX_E_DOWNGRADE, -13)
        self.assertEqual(N.RSX_CAP_OUTER, 0x0004)


if __name__ == "__main__":
    unittest.main()
