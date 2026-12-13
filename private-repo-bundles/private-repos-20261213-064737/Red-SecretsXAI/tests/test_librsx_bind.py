"""ABI v2: ctypes binding + vectors/*.json (no iters:3 hacks, no RSX3 SKIPs)."""
import json
import os
import sys
import tempfile
import unittest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
if ROOT not in sys.path:
    sys.path.insert(0, ROOT)
from redsecretsxai import _librsx as N  # noqa: E402

H = bytes.fromhex
VEC = os.path.join(ROOT, "vectors")


def _load(name):
    with open(os.path.join(VEC, name), encoding="utf-8") as f:
        return json.load(f)


def pt_rule(n):
    return bytes((i * 31 + 7) & 0xFF for i in range(n))


@unittest.skipUnless(N.available(), "librsx.so not loaded")
class Abi(unittest.TestCase):
    def test_version(self):
        self.assertEqual(N.abi_version(), 2)


@unittest.skipUnless(N.available(), "librsx.so not loaded")
class PrimitiveVec(unittest.TestCase):
    def test_sha256(self):
        for v in _load("sha256.json")["vectors"]:
            msg = H(v["msg_hex"]) if "msg_hex" in v else (b"" if v.get("msg") == "" else v["msg"].encode())
            self.assertEqual(N.sha256(msg), H(v["hash"]), v["name"])

    def test_hmac(self):
        for v in _load("hmac_sha256.json")["vectors"]:
            self.assertEqual(N.hmac_sha256(H(v["key_hex"]), H(v["msg_hex"])), H(v["mac"]), v["name"])

    def test_hkdf(self):
        for v in _load("hkdf_sha256.json")["vectors"]:
            got = N.hkdf_sha256(H(v["ikm"]), H(v["salt"]) if v["salt"] else b"", H(v["info"]) if v["info"] else b"", int(v["L"]))
            self.assertEqual(got, H(v["okm"]), v["name"])

    def test_aead(self):
        for v in _load("chacha20_poly1305.json")["vectors"]:
            key, nonce, aad = H(v["key"]), H(v["nonce"]), H(v["aad"])
            pt = v["plaintext_ascii"].encode("ascii") if "plaintext_ascii" in v else H(v["plaintext"])
            ct, tag = N.aead_encrypt(key, nonce, aad, pt)
            self.assertEqual(ct, H(v["ciphertext"]))
            self.assertEqual(tag, H(v["tag"]))

    def test_argon2(self):
        for v in _load("argon2id.json")["vectors"]:
            got = N.argon2id_ext(
                H(v["password_hex"]), H(v["salt_hex"]), int(v["t"]), int(v["m_kib"]), int(v["p"]),
                secret=H(v["secret_hex"]), ad=H(v["ad_hex"]), out_len=len(H(v["tag"])),
            )
            self.assertEqual(got, H(v["tag"]), v["name"])


@unittest.skipUnless(N.available(), "librsx.so not loaded")
class Rsx1Vec(unittest.TestCase):
    def test_all(self):
        for v in _load("rsx1.json")["vectors"]:
            blob, pw = H(v["blob_hex"]), v.get("password", "vector-password").encode()
            if v.get("expect") == "OK":
                self.assertEqual(N.open1(pw, blob), H(v["plaintext_hex"]), v["name"])
            else:
                with self.assertRaises(N.LibrsxError):
                    N.open1(pw, blob)


@unittest.skipUnless(N.available(), "librsx.so not loaded")
class Rsx2Vec(unittest.TestCase):
    def test_all(self):
        for v in _load("rsx2.json")["vectors"]:
            blob = H(v["blob_hex"])
            sk = H(v.get("server_key_hex", "20" * 32))
            pw = v.get("password", "vector-password").encode()
            if v.get("expect") == "OK":
                self.assertEqual(N.open2(pw, sk, blob), H(v["plaintext_hex"]), v["name"])
            else:
                with self.assertRaises(N.LibrsxError):
                    N.open2(pw, sk, blob)


@unittest.skipUnless(N.available(), "librsx.so not loaded")
class Rsx3Vec(unittest.TestCase):
    def setUp(self):
        self.d = tempfile.mkdtemp()
        self.meta = _load("rsx3.json")
        self.km = os.path.join(self.d, "k.kxai")
        with open(self.km, "wb") as f:
            f.write(H(self.meta["session"]["kxai_hex"]))
        self.aad = self.meta["user_aad"].encode()
        self.sess = N.session_open(self.meta["session"]["password"].encode(), self.km)

    def tearDown(self):
        self.sess.close()

    def test_kxai_v2(self):
        with open(self.km, "rb") as f:
            raw = f.read()
        self.assertEqual(len(raw), 87)
        self.assertEqual(raw[:4], b"KXAI")
        self.assertEqual(raw[4], 2)

    def test_all_vectors(self):
        for v in self.meta["vectors"]:
            blob = H(v["blob_hex"])
            if v["expect"] == "OK":
                self.assertEqual(
                    N.open_(self.sess, blob, aad=self.aad),
                    pt_rule(int(v["plaintext_len"])),
                    v["name"],
                )
            else:
                with self.assertRaises(N.LibrsxError, msg=v["name"]):
                    N.open_(self.sess, blob, aad=self.aad)

    def test_seal_roundtrip_and_change_password(self):
        pt = os.urandom(1000)
        blob = N.seal(self.sess, pt, aad=self.aad)
        self.assertEqual(blob[4], 4)  # RSX3 ver byte
        self.assertEqual(N.open_(self.sess, blob, aad=self.aad), pt)
        self.sess.change_password(b"new-password-xyz")
        self.sess.close()
        with self.assertRaises(N.AuthError):
            N.session_open(self.meta["session"]["password"].encode(), self.km)
        s2 = N.session_open(b"new-password-xyz", self.km)
        # DEKs in old blobs still unwrap with same KEK after password change
        self.assertEqual(N.open_(s2, blob, aad=self.aad), pt)
        s2.close()


@unittest.skipUnless(N.available(), "librsx.so not loaded")
class FileStream(unittest.TestCase):
    def test_encrypt_decrypt_file(self):
        d = tempfile.mkdtemp()
        km = os.path.join(d, "k.kxai")
        with N.session_open(b"file-pw", km) as s:
            self.assertEqual(open(km, "rb").read()[4], 3)  # KXAI v3
            src = os.path.join(d, "doc.bin")
            data = os.urandom(200000)
            open(src, "wb").write(data)
            enc = N.encrypt_file(s, src)
            out = os.path.join(d, "out")
            os.mkdir(out)
            got = N.decrypt_file(s, enc, out_dir=out)
            self.assertEqual(open(got, "rb").read(), data)


if __name__ == "__main__":
    unittest.main()
