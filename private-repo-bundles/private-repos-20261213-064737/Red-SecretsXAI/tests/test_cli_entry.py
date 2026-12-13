"""The CLI ships in the wheel: python -m redsecretsxai and the console script both work."""
import os, subprocess, sys, tempfile, unittest
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)

class CliEntry(unittest.TestCase):
    def test_python_m(self):
        r = subprocess.run([sys.executable, "-m", "redsecretsxai", "--help"], capture_output=True, text=True,
                           cwd=ROOT, env=dict(os.environ, PYTHONPATH=ROOT), timeout=60)
        self.assertEqual(r.returncode, 0, r.stderr); self.assertIn("encrypt-folder", r.stdout)
    def test_console_script_declared(self):
        self.assertIn('redsecretsxai = "redsecretsxai.cli:main"', open(os.path.join(ROOT, "pyproject.toml")).read())
    def test_image_folder_output(self):
        """encrypt_folder(output='image') used to fail with RSX_E_EXISTS (-12) from a pre-created temp file."""
        from redxai import encrypt_folder, decrypt_folder
        d = tempfile.mkdtemp(); src = os.path.join(d, "src"); os.makedirs(src)
        open(os.path.join(src, "a.txt"), "w").write("A")
        os.environ["RSX_PORT_PATH"] = os.path.join(d, ".red-xai-port")
        out = os.path.join(d, "src.Red_SecretXAI")
        encrypt_folder(src, "password", out, output="image", on_setup_prompt=lambda: True)
        self.assertTrue(open(out, "rb").read(8).startswith(b"\x89PNG"))
        decrypt_folder(out, "password", os.path.join(d, "restored"))
        self.assertEqual(open(os.path.join(d, "restored", "a.txt")).read(), "A")
    def test_cli_encrypt_file(self):
        d = tempfile.mkdtemp(); f = os.path.join(d, "n.txt"); open(f, "w").write("hi")
        r = subprocess.run([sys.executable, "-m", "redsecretsxai", "encrypt-file", "-i", f, "-p", "pw-for-cli"],
                           capture_output=True, text=True, cwd=d, env=dict(os.environ, PYTHONPATH=ROOT), timeout=600)
        self.assertEqual(r.returncode, 0, r.stderr[-800:])

if __name__ == "__main__":
    unittest.main()
