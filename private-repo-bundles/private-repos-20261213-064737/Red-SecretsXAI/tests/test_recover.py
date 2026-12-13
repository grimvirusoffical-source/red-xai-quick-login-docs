"""B6: rsx-recover read-only recovery decoder, driven by the published vectors."""
import hashlib, json, os, subprocess, sys, tempfile, unittest
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
TOOL = os.environ.get("RSX_RECOVER") or (sys.argv.pop(1) if __name__ == "__main__" and len(sys.argv) > 1 else os.path.join(ROOT, "core", "build", "rsx-recover"))
V = lambda n: json.load(open(os.path.join(ROOT, "vectors", n)))

def run(args, pw):
    r = subprocess.run([TOOL] + args, input=pw + b"\n", capture_output=True, timeout=300)
    return r.returncode, r.stdout, r.stderr

class Recover(unittest.TestCase):
    def setUp(self):
        self.assertTrue(os.access(TOOL, os.X_OK), "rsx-recover binary missing at %s: build core/tools/rsx_recover.cpp" % TOOL)
        self.d = tempfile.mkdtemp()
        j = V("rsx3.json"); self.j3 = j
        self.km = os.path.join(self.d, "keymap.kxai")
        open(self.km, "wb").write(bytes.fromhex(j["session"]["kxai_hex"]))
        self.kmhash = hashlib.sha256(open(self.km, "rb").read()).hexdigest()
    def f(self, name, data):
        p = os.path.join(self.d, name); open(p, "wb").write(data); return p
    def untouched(self):
        self.assertEqual(hashlib.sha256(open(self.km, "rb").read()).hexdigest(), self.kmhash)
        self.assertFalse(os.path.exists(self.km + ".gen"), "read-only tool wrote a gen record")
    def test_rsx3_all_vectors(self):
        aad = self.j3["user_aad"]
        for v in self.j3["vectors"]:
            src = self.f(v["name"] + ".rsx", bytes.fromhex(v["blob_hex"])); out = src + ".out"
            rc, _, _ = run(["--keymap", self.km, "--aad", aad, src, out], b"vector-password")
            if v["expect"] == "OK":
                n = v["plaintext_len"]
                self.assertEqual(rc, 0, v["name"])
                self.assertEqual(open(out, "rb").read(), bytes(((i*31+7) & 255) for i in range(n)))
            else:
                self.assertNotEqual(rc, 0, v["name"]); self.assertFalse(os.path.exists(out), v["name"])
                self.assertFalse(os.path.exists(out + ".partial"))
        self.untouched()
    def test_rsxc_vectors(self):
        j = V("rsxc.json")
        for v in j["vectors"]:
            src = self.f(v["name"], bytes.fromhex(v["blob_hex"]))
            args = ["--keymap", self.km, "--aad", j["user_aad"]] + (["--require-padded"] if v["required_caps"] else []) + [src, "-"]
            rc, out, _ = run(args, b"vector-password")
            if v["expect"] == "OK":
                self.assertEqual((rc, out), (0, bytes.fromhex(v["data_hex"])), v["name"])
            else:
                self.assertNotEqual(rc, 0, v["name"]); self.assertEqual(out, b"", v["name"])
        self.untouched()
    def test_rsx1_rsx2(self):
        for name in ("rsx1.json", "rsx2.json"):
            j = V(name)
            for v in j["vectors"]:
                src = self.f(name + v["name"], bytes.fromhex(v["blob_hex"]))
                pw = v.get("password", j["vectors"][0]["password"]).encode()
                args = ["--server-key", v["server_key_hex"]] if "server_key_hex" in v else []
                rc, out, _ = run(args + [src, "-"], pw)
                if v["expect"] == "OK":
                    self.assertEqual((rc, out), (0, bytes.fromhex(v["plaintext_hex"])), name + v["name"])
                else:
                    self.assertNotEqual(rc, 0, name + v["name"]); self.assertEqual(out, b"")
    def test_wrong_password_exit2_and_no_create(self):
        v = self.j3["vectors"][1]
        src = self.f("a.rsx", bytes.fromhex(v["blob_hex"]))
        rc, _, _ = run(["--keymap", self.km, "--aad", self.j3["user_aad"], src, "-"], b"wrong")
        self.assertEqual(rc, 2); self.untouched()
        missing = os.path.join(self.d, "nope.kxai")
        rc, _, _ = run(["--keymap", missing, src, "-"], b"pw")
        self.assertEqual(rc, 4); self.assertFalse(os.path.exists(missing), "recover must never create a keymap")
    def test_never_overwrites(self):
        v = self.j3["vectors"][1]
        src = self.f("b.rsx", bytes.fromhex(v["blob_hex"])); out = self.f("exists.txt", b"keep")
        rc, _, _ = run(["--keymap", self.km, "--aad", self.j3["user_aad"], src, out], b"vector-password")
        self.assertEqual(rc, 4); self.assertEqual(open(out, "rb").read(), b"keep")
    def test_garbage(self):
        rc, _, _ = run([self.f("g", b"hello world")], b"x")
        self.assertEqual(rc, 1)  # usage: missing OUT
        rc, _, _ = run([self.f("g2", b"hello world"), "-"], b"x")
        self.assertEqual(rc, 3)

if __name__ == "__main__":
    unittest.main()
