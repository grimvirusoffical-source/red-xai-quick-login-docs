import os as _o, sys as _s; _s.path.insert(0, _o.path.dirname(_o.path.abspath(__file__)))
import ast, os, unittest
from _common import ROOT
# Policy (JF / Round-4 update): only crypto libraries are banned.
# Non-crypto (numpy, Pillow/PIL, zlib, hashlib for non-secret image work, etc.) are allowed.
BANNED = {
    'hmac', 'secrets', 'cryptography', 'Crypto', 'Cryptodome', 'nacl',
    'Crypto.Cipher', 'Cryptodome.Cipher', 'OpenSSL', 'pyopenssl',
    'pycryptodome', 'pycrypto', 'libsodium', 'sodium',
}
# hashlib remains banned in crypto/CLI modules (from-scratch rule) but allowed in image path.
HASHLIB_BANNED_IN = {'rsx_crypto.py', 'redsecrets.py', 'rsx_keymap.py', 'server/rsx_keyd.py'}

class NoBannedImports(unittest.TestCase):
    def check(self, fn):
        p = os.path.join(ROOT, fn)
        if not os.path.exists(p): self.skipTest(fn + ' not present')
        banned = set(BANNED)
        if fn in HASHLIB_BANNED_IN or fn.startswith('core/'):
            banned |= {'hashlib'}  # core is C++; python modules that own crypto stay from-scratch
        # Actually core has no .py. Keep hashlib banned only for rsx_crypto / keymap / CLI crypto path.
        if fn.replace('\\','/') in ('rsx_crypto.py', 'rsx_keymap.py') or fn.endswith('rsx_crypto.py'):
            banned |= {'hashlib', 'hmac', 'secrets'}
        with open(p, encoding='utf-8') as fh: tree = ast.parse(fh.read(), p)
        bad = []
        for n in ast.walk(tree):
            if isinstance(n, ast.Import):
                bad += [a.name for a in n.names if a.name.split('.')[0] in banned]
            elif isinstance(n, ast.ImportFrom) and n.module and n.module.split('.')[0] in banned:
                bad.append(n.module)
        self.assertEqual(bad, [], '%s imports banned crypto modules %s' % (fn, bad))
    def test_crypto(self): self.check('rsx_crypto.py')
    def test_image_allows_numpy(self):
        # Must NOT fail on numpy/PIL/zlib in image modules
        for fn in ('rsx_image.py', 'redsecretsxai/_image.py', 'redsecretsxai/rs.py'):
            p = os.path.join(ROOT, fn)
            if not os.path.exists(p): continue
            with open(p, encoding='utf-8') as fh: src = fh.read()
            # presence of numpy is fine
            self.check(fn)
    def test_cli(self): self.check('redsecrets.py')
    def test_every_package_py(self):
        n = 0
        for dp, dn, fn in os.walk(ROOT):
            dn[:] = [x for x in dn if x not in ('tests', '__pycache__', '.git', 'assets', 'assoc', 'core')
                     and not x.startswith('.venv') and not x.startswith('build')]
            for f in fn:
                if f.endswith('.py'):
                    rel = os.path.relpath(os.path.join(dp, f), ROOT); n += 1
                    with self.subTest(file=rel): self.check(rel)
        print('\n[static] checked %d .py files (crypto-only ban)' % n)
        self.assertGreaterEqual(n, 3)
    def test_no_weak_rng_in_crypto(self):
        # rsx_crypto.py at the root is now a shim; check the real module in the package.
        p = os.path.join(ROOT, 'redsecretsxai', 'rsx_crypto.py')
        if not os.path.exists(p): p = os.path.join(ROOT, 'rsx_crypto.py')
        if not os.path.exists(p): self.skipTest('missing')
        src = open(p, encoding='utf-8').read()
        self.assertNotIn('import random\n', src)
        self.assertTrue('os.urandom' in src or 'from os import urandom' in src)

if __name__ == '__main__':
    unittest.main()
