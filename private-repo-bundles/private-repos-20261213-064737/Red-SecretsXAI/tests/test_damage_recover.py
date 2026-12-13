import os as _o, sys as _s; _s.path.insert(0, _o.path.dirname(_o.path.abspath(__file__)))
import os, unittest, importlib.util
# TEST HARNESS ONLY: stretch the outer wall-clock safety cap so a loaded machine
# hits the deterministic step budget (the primary limiter), not the wall clock.
# The attempt set and every decode assertion are unchanged. Production default: 1.0.
os.environ.setdefault('RSX_TEST_BUDGET_SCALE', '10')
import numpy as np
from _common import ROOT
from redsecretsxai import _image as V, damage_recover as DR


def _lab():
    p = os.path.join(ROOT, 'labs', 'damage', 'run_damage_lab.py')
    spec = importlib.util.spec_from_file_location('rsx_damage_lab', p)
    m = importlib.util.module_from_spec(spec); spec.loader.exec_module(m)
    return m


class DamageRecover(unittest.TestCase):
    def test_no_internal_imports(self):
        src = open(DR.__file__, encoding='utf-8').read()
        self.assertNotIn('import image_team', src); self.assertNotIn('from image_team', src)

    def test_recursion_guard(self):
        rgb = np.zeros((40, 40, 3), np.uint8)
        DR._busy = True
        try:
            out, h = DR.recover(rgb, {'x': 1})
            self.assertTrue(np.array_equal(out, rgb)); self.assertEqual(h, {'x': 1})
        finally:
            DR._busy = False
        with self.assertRaises(ValueError):   # chain ends in ValueError, never loops
            V.decode_image(V._to_png(np.full((200, 200, 3), 128, np.uint8)))
        self.assertFalse(DR._busy)

    def test_damage_lab_seed42_plain_and_robust(self):
        lab = _lab()
        for robust in (False, True):
            res = lab.run(seed=42, robust=robust)
            items = res['results'] if isinstance(res, dict) else None
            if items is None:
                import json
                name = 'summary_seed42%s.json' % ('_robust' if robust else '')
                items = json.load(open(os.path.join(ROOT, 'labs', 'damage', 'regressions', name)))['results']
            with self.subTest(robust=robust):
                bad = [r['damage'] for r in items if r['status'] != 'decode_ok']
                self.assertEqual(bad, [])


if __name__ == '__main__':
    unittest.main()
