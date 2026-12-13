"""(g) Tripwire + recovery-key flows for .red-xai-port."""
import os, sys, json, tempfile, shutil, unittest
ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
sys.path.insert(0, ROOT)
import rsx_crypto as C
import rsx_keymap as KM

class PortTripwire(unittest.TestCase):
    def setUp(self):
        self._min = C.MIN_ITERS; pass
        self.d = tempfile.mkdtemp(prefix='rsx-port-')
        self.port = os.path.join(self.d, '.red-xai-port')
        KM.clear_setup_artifacts_list()
    def tearDown(self):
        C.MIN_ITERS = self._min
        shutil.rmtree(self.d, ignore_errors=True)
    def _create(self, tripwire=True, limit=3):
        info = KM.create_port(
            self.port, b'correct-password',
            iters=200_000, tripwire_enabled=tripwire,
            on_backup_prompt=lambda h: None,
        )
        # set limit
        man = json.load(open(os.path.join(self.port, 'manifest.json')))
        man['tripwire_limit'] = limit
        open(os.path.join(self.port, 'manifest.json'),'w').write(json.dumps(man, indent=2)+'\n')
        return info
    def test_create_and_unlock(self):
        info = self._create(tripwire=False)
        self.assertEqual(len(info['recovery_hex']), 64)
        m = KM.unlock_port(self.port, password=b'correct-password')
        self.assertEqual(m, info['master_key'])
        m2 = KM.unlock_port(self.port, recovery_key=info['recovery_hex'])
        self.assertEqual(m2, info['master_key'])
    def test_wrong_password_bumps_counter(self):
        self._create(tripwire=False)
        for i in range(3):
            with self.assertRaises(ValueError):
                KM.unlock_port(self.port, password=b'wrong')
        man = json.load(open(os.path.join(self.port,'manifest.json')))
        self.assertEqual(man['failed_unlocks'], 3)
        # success resets
        KM.unlock_port(self.port, password=b'correct-password')
        man = json.load(open(os.path.join(self.port,'manifest.json')))
        self.assertEqual(man['failed_unlocks'], 0)
    def test_tripwire_erases_after_limit(self):
        info = self._create(tripwire=True, limit=3)
        for i in range(3):
            with self.assertRaises(ValueError):
                KM.unlock_port(self.port, password=b'wrong-%d'%i)
        self.assertFalse(os.path.exists(os.path.join(self.port, KM.PORT_KEYMAP)),
                         'keymap.rsx should be erased by tripwire')
        # Password unlock must fail hard
        with self.assertRaises((ValueError, FileNotFoundError, OSError)):
            KM.unlock_port(self.port, password=b'correct-password')
    def test_recovery_after_tripwire(self):
        """Redesign: recovery key unlocks after tripwire; recovery.rsx must survive."""
        info = self._create(tripwire=True, limit=2)
        for i in range(2):
            with self.assertRaises(ValueError):
                KM.unlock_port(self.port, password=b'wrong')
        rec_path = os.path.join(self.port, KM.PORT_RECOVERY)
        self.assertTrue(os.path.exists(rec_path), 'recovery.rsx must survive tripwire')
        self.assertFalse(os.path.exists(os.path.join(self.port, KM.PORT_KEYMAP)))
        m = KM.unlock_port(self.port, recovery_key=info['recovery_hex'])
        self.assertEqual(m, info['master_key'])
    def test_decline_cleans_only_artifacts(self):
        # Simulate declined setup via cleanup of tracked artifacts
        KM.clear_setup_artifacts_list()
        # create incomplete: mkdir only
        os.mkdir(self.port, 0o700)
        KM._track(self.port)
        sentinel = os.path.join(self.d, 'my-document.txt')
        open(sentinel,'w').write('keep me')
        enc = os.path.join(self.d, 'x.Red_SecretXAI'); open(enc,'wb').write(b'RSX1fake')
        KM.cleanup_setup_artifacts(self.port)
        self.assertTrue(os.path.exists(sentinel))
        self.assertTrue(os.path.exists(enc))
    def test_offline_copy_bypasses_tripwire(self):
        """Documented honesty: copy the port first, tripwire never fires on the copy."""
        info = self._create(tripwire=True, limit=2)
        clone = self.port + '.clone'
        shutil.copytree(self.port, clone)
        for i in range(2):
            with self.assertRaises(ValueError):
                KM.unlock_port(self.port, password=b'x')
        # clone still unlocks
        m = KM.unlock_port(clone, password=b'correct-password')
        self.assertEqual(m, info['master_key'])

if __name__ == '__main__':
    unittest.main()
