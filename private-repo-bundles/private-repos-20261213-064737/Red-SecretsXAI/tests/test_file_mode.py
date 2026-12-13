import os as _o, sys as _s; _s.path.insert(0, _o.path.dirname(_o.path.abspath(__file__)))
import os, struct, tempfile, subprocess, sys, unittest, random
from _common import load, need, ROOT
C = load('rsx_crypto')
PW = b'file-mode password'
FAST = 200_000  # documented minimum (no weakened KDF)

def payload(name_bytes, data):
    return struct.pack('>H', len(name_bytes)) + name_bytes + struct.pack('>Q', len(data)) + data

class Base(unittest.TestCase):
    def setUp(self):
        need(C, 'rsx_crypto', 'seal', 'open_', 'seal_file', 'open_file', 'encrypt_file', 'decrypt_file')
        self._min = C.MIN_ITERS; pass
        self.d = tempfile.mkdtemp(prefix='rsx-file-')
    def tearDown(self): C.MIN_ITERS = self._min
    def w(self, name, data):
        p = os.path.join(self.d, name)
        with open(p, 'wb') as f: f.write(data)
        return p
    def snapshot(self, root):
        out = set()
        for dp, dn, fn in os.walk(root): out |= {os.path.join(dp, f) for f in fn + dn}
        return out

class RoundTrip(Base):
    def test_sizes(self):
        for n in (0, 1, 63, 64, 65, 4096, 65536, 300000):
            data = os.urandom(n); src = self.w('f%d.bin' % n, data)
            enc = C.encrypt_file(PW, src, iters=FAST)
            self.assertTrue(enc.endswith('.Red_SecretXAI'))
            with open(enc, 'rb') as f: blob = f.read()
            self.assertEqual(blob[:4], b'RSX1'); self.assertNotIn(b'f%d.bin' % n, blob, 'filename leaks in clear')
            out = os.path.join(self.d, 'out'); os.makedirs(out, exist_ok=True)
            got = C.decrypt_file(PW, enc, out_dir=out)
            self.assertEqual(os.path.dirname(got), out); self.assertEqual(os.path.basename(got), 'f%d.bin' % n)
            with open(got, 'rb') as f: self.assertEqual(f.read(), data)
    def test_default_iters_is_highest(self):
        self.assertGreaterEqual(C.FILE_ITERS, 1_000_000)
    def test_unicode_name(self):
        src = self.w('résumé ✓.txt', b'hi'); enc = C.encrypt_file(PW, src, iters=FAST)
        os.remove(src); self.assertEqual(os.path.basename(C.decrypt_file(PW, enc)), 'résumé ✓.txt')

class Reject(Base):
    def blob(self):
        return C.seal_file(PW, 'secret.txt', b'top secret contents', iters=FAST)
    def bad(self, pw, blob, msg):
        before = self.snapshot(self.d)
        p = self.w('x.Red_SecretXAI', blob)
        try: C.decrypt_file(pw, p, out_dir=self.d)
        except ValueError: pass
        except Exception as e: self.fail('%s: non-ValueError %r' % (msg, e))
        else: self.fail('%s: accepted' % msg)
        os.remove(p)
        self.assertEqual(self.snapshot(self.d), before, '%s: wrote a file on failure' % msg)
    def test_wrong_password(self):
        b = self.blob()
        for pw in (b'', PW[:-1], PW.upper(), b'x'): self.bad(pw, b, 'wrong pw %r' % pw)
    def test_every_bit_flip(self):
        b = self.blob()
        for i in range(len(b)):
            for bit in (0, 7):  # fewer cases, real 200k KDF
                t = bytearray(b); t[i] ^= 1 << bit
                with self.subTest(byte=i, bit=bit):
                    try: C.open_file(PW, bytes(t))
                    except ValueError: continue
                    self.fail('flip accepted')
    def test_truncate(self):
        b = self.blob()
        for n in range(0, len(b), 3):
            with self.subTest(n=n): self.assertRaises(ValueError, C.open_file, PW, b[:n])

class Overwrite(Base):
    def test_encrypt_refuses_existing(self):
        src = self.w('a.txt', b'data'); self.w('a.txt.Red_SecretXAI', b'EXISTING')
        with self.assertRaises(FileExistsError): C.encrypt_file(PW, src, iters=FAST)
        with open(src + '.Red_SecretXAI', 'rb') as f: self.assertEqual(f.read(), b'EXISTING')
    def test_decrypt_refuses_existing(self):
        src = self.w('b.txt', b'new'); enc = C.encrypt_file(PW, src, iters=FAST)
        with open(src, 'wb') as f: f.write(b'ORIGINAL')
        with self.assertRaises(FileExistsError): C.decrypt_file(PW, enc)
        with open(src, 'rb') as f: self.assertEqual(f.read(), b'ORIGINAL')
    def test_decrypt_refuses_symlink_target(self):
        victim = os.path.join(tempfile.mkdtemp(), 'victim'); open(victim, 'wb').write(b'V')
        out = os.path.join(self.d, 'out'); os.makedirs(out)
        os.symlink(victim, os.path.join(out, 'secret.txt'))
        p = self.w('s.Red_SecretXAI', C.seal_file(PW, 'secret.txt', b'EVIL', iters=FAST))
        with self.assertRaises(FileExistsError): C.decrypt_file(PW, p, out_dir=out)
        self.assertEqual(open(victim, 'rb').read(), b'V')
    def test_decrypt_refuses_dangling_symlink(self):
        target = os.path.join(tempfile.mkdtemp(), 'created_by_attack')
        out = os.path.join(self.d, 'out2'); os.makedirs(out)
        os.symlink(target, os.path.join(out, 'secret.txt'))
        p = self.w('s2.Red_SecretXAI', C.seal_file(PW, 'secret.txt', b'EVIL', iters=FAST))
        with self.assertRaises(FileExistsError): C.decrypt_file(PW, p, out_dir=out)
        self.assertFalse(os.path.exists(target), 'followed dangling symlink')

class Traversal(Base):
    """Malicious payloads sealed directly (attacker knows the password / is the sender)."""
    NAMES = [b'../evil.txt', b'../../evil.txt', b'/tmp/rsx_abs_evil.txt', b'..\\..\\evil.txt', b'C:\\Windows\\evil.txt',
             b'sub/../../evil.txt', b'..', b'.', b'', b'a\x00b', b'evil.txt\x00.png', b'\xff\xfe', b'dir/', b'/',
             b'\\\\server\\share\\x', b'....//....//evil.txt', b'~/.bashrc', b'x' * 300]
    def test_names(self):
        sandbox = tempfile.mkdtemp(prefix='rsx-sbx-'); out = os.path.join(sandbox, 'out'); os.makedirs(out)
        parent_before = self.snapshot(sandbox)
        if os.path.exists('/tmp/rsx_abs_evil.txt'): os.remove('/tmp/rsx_abs_evil.txt')
        results = {}
        for nm in self.NAMES:
            p = os.path.join(sandbox, 'm.Red_SecretXAI')
            with open(p, 'wb') as f: f.write(C.seal(PW, payload(nm, b'EVIL'), iters=FAST))
            try:
                got = C.decrypt_file(PW, p, out_dir=out); results[nm] = 'wrote ' + os.path.relpath(got, out)
                with self.subTest(name=nm):
                    self.assertEqual(os.path.dirname(os.path.realpath(got)), os.path.realpath(out), 'escaped out_dir')
                    self.assertNotIn('\x00', got)
                os.remove(got)
            except ValueError as e: results[nm] = 'ValueError'
            except OSError as e: results[nm] = 'OSError:%s' % type(e).__name__
            except Exception as e:
                results[nm] = 'CRASH %r' % e
                with self.subTest(name=nm): self.fail('unexpected exception %r' % e)
            os.remove(p)
        print('\n[traversal]', results)
        self.assertEqual(self.snapshot(sandbox) - {os.path.join(sandbox, 'out')}, parent_before - {os.path.join(sandbox, 'out')},
                         'file written outside out_dir')
        self.assertFalse(os.path.exists('/tmp/rsx_abs_evil.txt'))
    def test_hidden_dotfile_name(self):
        """Dotfiles round-trip (encrypt_file accepts .env, so decrypt_file must too), confined to out_dir,
        never replacing an existing file; traversal forms stay refused."""
        src_dir = tempfile.mkdtemp(); src = os.path.join(src_dir, '.env')
        with open(src, 'wb') as f: f.write(b'KEY=1')
        enc = C.encrypt_file(PW, src, iters=FAST)
        out = tempfile.mkdtemp()
        got = C.decrypt_file(PW, enc, out_dir=out)
        self.assertEqual(os.path.basename(got), '.env'); self.assertEqual(os.path.dirname(os.path.abspath(got)), os.path.abspath(out))
        with open(got, 'rb') as f: self.assertEqual(f.read(), b'KEY=1')
        self.assertRaises(Exception, C.decrypt_file, PW, enc, out_dir=out)   # existing file never replaced
        p = self.w('dot.Red_SecretXAI', C.seal(PW, payload(b'..', b'EVIL'), iters=FAST))
        self.assertRaises(Exception, C.decrypt_file, PW, p, out_dir=tempfile.mkdtemp())
        # traversal forms are confined to out_dir (basename only), never written outside it
        sb = tempfile.mkdtemp(); o2 = os.path.join(sb, 'out'); os.makedirs(o2)
        p = self.w('dot2.Red_SecretXAI', C.seal(PW, payload(b'../.env', b'EVIL'), iters=FAST))
        try: g = C.decrypt_file(PW, p, out_dir=o2)
        except Exception: g = None
        self.assertFalse(os.path.exists(os.path.join(sb, '.env')), 'escaped out_dir')
        if g: self.assertEqual(os.path.dirname(os.path.abspath(g)), os.path.abspath(o2))
    def test_size_field_lies(self):
        for sz in (0, 3, 5, 2**64 - 1):
            pl = struct.pack('>H', 3) + b'a.b' + struct.pack('>Q', sz) + b'EVIL'
            with self.subTest(size=sz): self.assertRaises(ValueError, C.open_file, PW, C.seal(PW, pl, iters=FAST))
    def test_name_len_overflow(self):
        pl = struct.pack('>H', 0xFFFF) + b'a.b' + struct.pack('>Q', 4) + b'EVIL'
        self.assertRaises(ValueError, C.open_file, PW, C.seal(PW, pl, iters=FAST))

class CLIFile(unittest.TestCase):
    """Real CLI at MIN_ITERS=200000 (~1 min per KDF)."""
    def setUp(self):
        if C is None or not os.path.exists(os.path.join(ROOT, 'redsecrets.py')): self.skipTest('missing')
    def cli(self, *a):
        return subprocess.run([sys.executable, os.path.join(ROOT, 'redsecrets.py')] + list(a),
                              capture_output=True, text=True, timeout=900, stdin=subprocess.DEVNULL)
    def test_cli_roundtrip_overwrite_wrongpw(self):
        d = tempfile.mkdtemp(); src = os.path.join(d, 'doc.txt'); data = b'cli file mode \x00\xff'
        open(src, 'wb').write(data)
        r = self.cli('encrypt-file', '-i', src, '-p', 'pw', '--iters', '200000'); self.assertEqual(r.returncode, 0, r.stderr)
        enc = src + '.Red_SecretXAI'; self.assertTrue(os.path.exists(enc))
        r = self.cli('encrypt-file', '-i', src, '-p', 'pw', '--iters', '200000')
        self.assertNotEqual(r.returncode, 0, 'overwrote existing .Red_SecretXAI')
        r = self.cli('encrypt-file', '-i', src, '-p', 'pw', '--iters', '1', '-o', os.path.join(d, 'weak'))
        self.assertNotEqual(r.returncode, 0, 'CLI accepted --iters 1'); self.assertNotIn('Traceback', r.stderr)
        r = self.cli('decrypt-file', '-i', enc, '-p', 'pw')
        self.assertNotEqual(r.returncode, 0, 'decrypt overwrote existing doc.txt'); self.assertEqual(open(src, 'rb').read(), data)
        os.remove(src)
        r = self.cli('decrypt-file', '-i', enc, '-p', 'WRONG')
        self.assertNotEqual(r.returncode, 0); self.assertFalse(os.path.exists(src)); self.assertNotIn('Traceback', r.stderr)
        r = self.cli('decrypt-file', '-i', enc, '-p', 'pw'); self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(open(src, 'rb').read(), data)

if __name__ == '__main__': unittest.main()
