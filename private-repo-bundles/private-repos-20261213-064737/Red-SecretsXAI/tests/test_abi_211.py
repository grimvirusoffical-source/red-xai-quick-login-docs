"""ABI 2.9–2.11: HW-bound, duress (RSXD), ratchet, archive preview."""
import os, tempfile, unittest
from pathlib import Path
from redsecretsxai import _librsx as N


class Abi211(unittest.TestCase):
    def test_hw_token_ex_and_provider(self):
        tok, fl = N.hw_token_ex()
        self.assertEqual(len(tok), 32)
        self.assertEqual(tok, N.hw_token())
        self.assertEqual(N.RSX_WARN_HW_WEAK, 0x40)
        self.assertIsInstance(N.hw_provider_name(), str)
        self.assertTrue(N.hw_provider_name())
        self.assertIsInstance(fl, int)
        st = N.hw_provider_strength()
        self.assertIn(st, range(1, 5))
        self.assertEqual(bool(fl & N.RSX_HW_FLAG_WEAK), st == N.RSX_HW_STRENGTH_WEAK)
    def test_hw_token_and_session(self):
        tok = N.hw_token()
        self.assertEqual(len(tok), 32)
        td = tempfile.mkdtemp()
        km = str(Path(td) / "hw.kxai")
        s, w = N.session_create_hw(b"pw-hw-bound-ok", km, tok)
        s.close()
        s2, w2 = N.session_open_hw(b"pw-hw-bound-ok", km, tok)
        self.assertTrue(w2 & N.RSX_WARN_HW_BOUND)
        s2.close()
        with self.assertRaises(N.LibrsxError):
            N.session_open_hw(b"pw-hw-bound-ok", km, b"\x00" * 32)

    def test_duress_slots(self):
        self.assertEqual(N.RSX_E_HW, -14)
        blob = N.duress_seal(
            [b"alpha-pass", b"bravo-pass"],
            [b"real", b"decoy"],
            n_slots=8,
            band=0,
        )
        self.assertEqual(len(blob), N.duress_size(0, 8))
        self.assertEqual(N.duress_open(b"alpha-pass", blob, n_slots=8), b"real")
        self.assertEqual(N.duress_open(b"bravo-pass", blob, n_slots=8), b"decoy")
        with self.assertRaises(N.AuthError):
            N.duress_open(b"wrong-pass", blob, n_slots=8)

    def test_ratchet_seal_open(self):
        master = os.urandom(32)
        with N.Ratchet.create(master) as r:
            b1 = r.seal(b"one")
            b2 = r.seal(b"two")
        with N.Ratchet.create(master) as r2:
            self.assertEqual(r2.open(b1), b"one")
            self.assertEqual(r2.open(b2), b"two")

    def test_archive_preview(self):
        td = tempfile.mkdtemp()
        port = Path(td) / "port"
        port.mkdir()
        km = str(port / "session.kxai")
        sess = N.session_open(b"preview-pw-ok", km)
        src = Path(td) / "src"
        src.mkdir()
        (src / "note.txt").write_text("hi")
        arch = str(Path(td) / "x.Red_SecretXAI")
        N.encrypt_folder(sess, str(src), arch)
        ents, diag = N.archive_preview(sess, arch)
        self.assertTrue(any(e["path"] == "note.txt" for e in ents))
        self.assertEqual(diag["files"], 1)
        sess.close()


if __name__ == "__main__":
    unittest.main()
