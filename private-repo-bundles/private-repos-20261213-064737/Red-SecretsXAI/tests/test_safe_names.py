import os, tempfile, unittest
from redsecretsxai.safe_names import safe_output_name, resolve_output, UnsafeNameError, OutputExistsError

BAD = [
    ("../x", "path separator"),
    ("/etc/passwd", "path separator"),
    ("C:x", "drive"),
    ("a\\b", "path separator"),
    ("a/b", "path separator"),
    ("a\x00b", "NUL"),
    ("CON", "reserved"),
    ("nul.txt", "reserved"),
    ("com1.log", "reserved"),
    ("...", "dot-only"),
    ("..", "dot"),
    (".", "dot"),
    ("x.", "trailing"),
    ("notes..txt", "dotdot"),
]

class SafeNames(unittest.TestCase):
    def test_rejects(self):
        for name, _ in BAD:
            with self.assertRaises(UnsafeNameError):
                safe_output_name(name)

    def test_ok(self):
        self.assertEqual(safe_output_name("notes.txt"), "notes.txt")
        self.assertEqual(safe_output_name(".env"), ".env")  # dotfiles allowed both ways
        self.assertEqual(safe_output_name("résumé v2.pdf"), "résumé v2.pdf")

    def test_resolve_no_overwrite(self):
        d = tempfile.mkdtemp()
        open(os.path.join(d, "notes.txt"), "w").write("x")
        with self.assertRaises(OutputExistsError):
            resolve_output(d, "notes.txt", overwrite=False)
        p = resolve_output(d, "notes.txt", overwrite=True)
        self.assertTrue(p.endswith("notes.txt"))

if __name__ == "__main__":
    unittest.main()
