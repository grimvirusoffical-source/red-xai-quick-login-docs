"""(d)(f) RSX3 attacks — primary coverage in core/tests/test_rsx3_attacks.cpp."""
import os, sys, unittest, subprocess, re
ROOT=os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
for cand in ("core/build/test_rsx3_attacks", "core/build-nosan/test_rsx3_attacks"):
    BIN=os.path.join(ROOT, cand)
    if os.path.exists(BIN): break

class RSX3ViaNative(unittest.TestCase):
    def test_native_attack_suite(self):
        if not os.path.exists(BIN):
            self.skipTest("test_rsx3_attacks binary missing")
        r=subprocess.run([BIN], capture_output=True, text=True, timeout=120, env=os.environ.copy())
        print(r.stdout)
        m=re.search(r"(\d+) passed, (\d+) failed", r.stdout)
        self.assertIsNotNone(m, r.stdout)
        passed, failed = int(m.group(1)), int(m.group(2))
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertEqual(failed, 0, r.stdout)
        self.assertGreaterEqual(passed, 15, r.stdout)
        self.assertIn("trailing duplication rejected", r.stdout)

if __name__ == "__main__":
    unittest.main()
