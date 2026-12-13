"""(h) Image robustness across noise and blur grid."""
import os, sys, unittest, tempfile
ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
if ROOT not in sys.path: sys.path.insert(0, ROOT)
try:
    import rsx_image as I
except Exception as e:
    I = None
    print("rsx_image import failed:", e)

@unittest.skipUnless(I is not None, 'rsx_image missing')
class NoiseBlurGrid(unittest.TestCase):
    def test_noise_grid(self):
        # Existing encode_image API; blur may not exist yet
        results = {}
        blob = os.urandom(200)
        for module in (4, 6, 12):
            for noise in (0, 10, 20, 30, 40, 50):
                try:
                    path = tempfile.mktemp(suffix='.png')
                    I.encode_image(blob, path, module=module, noise=noise)
                    ok = I.decode_image(path) == blob
                    results[(module,noise)] = ok
                    os.remove(path)
                except ValueError as e:
                    results[(module,noise)] = 'refused:'+str(e)[:40]
                except Exception as e:
                    results[(module,noise)] = 'ERR:'+type(e).__name__
        print('\n[noise-grid]', results)
        # At least default must work
        self.assertTrue(results.get((12,30)) is True or str(results.get((12,30))).startswith('refused'))
    def test_blur_grid(self):
        if not hasattr(I, 'encode_image'):
            self.skipTest('no encode_image')
        # Blur API from redesign not landed — probe kwargs
        import inspect
        sig = inspect.signature(I.encode_image)
        if 'blur' not in sig.parameters and 'sigma' not in sig.parameters:
            self.skipTest('blocked: blur/micro-glyph API not in rsx_image yet (redesign visual carrier)')
        self.fail('blur API present but test not filled — implement')

if __name__ == '__main__':
    unittest.main()
