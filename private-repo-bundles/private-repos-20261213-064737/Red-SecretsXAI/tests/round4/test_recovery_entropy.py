"""Recovery key must be machine-generated, >=128 bits, never user-chosen."""
import os, sys, shutil, tempfile, unittest
ROOT=os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
sys.path.insert(0, ROOT)
import rsx_crypto as C, rsx_keymap as KM

class RecoveryEntropy(unittest.TestCase):
    def setUp(self):
        self._m=C.MIN_ITERS; pass
        self.d=tempfile.mkdtemp(); KM.clear_setup_artifacts_list()
    def tearDown(self):
        C.MIN_ITERS=self._m; shutil.rmtree(self.d, ignore_errors=True)
    def _mk(self, name, **kw):
        return KM.create_port(os.path.join(self.d, name), b'pw', iters=200_000,
                              on_backup_prompt=lambda h: None, **kw)
    def test_user_chosen_rejected(self):
        with self.assertRaises(ValueError):
            self._mk('a', recovery_key=b'1'*32)
    def test_generated_256_bit_and_unique(self):
        a=self._mk('b')['recovery_hex']; b=self._mk('c')['recovery_hex']
        self.assertEqual(len(bytes.fromhex(a))*8, 256)
        self.assertNotEqual(a, b)
        self.assertGreater(len(set(a)), 8)

if __name__=='__main__':
    unittest.main()
