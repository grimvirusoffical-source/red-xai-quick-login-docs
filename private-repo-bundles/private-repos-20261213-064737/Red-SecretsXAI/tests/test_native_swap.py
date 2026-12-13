"""Replacing librsx while another process has it mapped must not crash that process."""
import os, shutil, subprocess, sys, tempfile, unittest
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, os.path.join(ROOT, "scripts"))
from install_native import install

SRC = os.path.join(ROOT, "natives", "linux-x86_64", "librsx.so")
CHILD = r"""
import ctypes, sys, time
L = ctypes.CDLL(sys.argv[1])
L.rsx_abi_version.restype = ctypes.c_uint32
print("ready", flush=True)
sys.stdin.readline()
for _ in range(2000):
    L.rsx_abi_version()
    buf = (ctypes.c_uint8 * 32)()
    L.rsx_sha256(b"abc", 3, buf)
print("alive", flush=True)
"""

@unittest.skipUnless(sys.platform.startswith("linux") and os.path.exists(SRC), "NOT RUN: needs linux and natives/linux-x86_64/librsx.so")
class NativeSwap(unittest.TestCase):
    def test_replace_while_mapped(self):
        d = tempfile.mkdtemp()
        lib = os.path.join(d, "librsx.so")
        shutil.copy2(SRC, lib)
        ino = os.stat(lib).st_ino
        p = subprocess.Popen([sys.executable, "-c", CHILD, lib], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)
        self.assertEqual(p.stdout.readline().strip(), "ready")
        for _ in range(3):
            install(SRC, lib)
        self.assertNotEqual(os.stat(lib).st_ino, ino, "install must create a new inode")
        out, _ = p.communicate("go\n", timeout=60)
        self.assertEqual(p.returncode, 0, "process crashed after swap (rc %s)" % p.returncode)
        self.assertIn("alive", out)
        self.assertFalse([f for f in os.listdir(d) if f.startswith(".tmp-")])

if __name__ == "__main__":
    unittest.main()
