"""Tests for the redsecrets.py convert / split / join subcommands (Red-XAI LLC)."""
from __future__ import annotations

import importlib.util
import io
import os
import sys
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))
_spec = importlib.util.spec_from_file_location("rsx_cli_main", ROOT / "redsecrets.py")
cli = importlib.util.module_from_spec(_spec)
sys.modules["rsx_cli_main"] = cli
_spec.loader.exec_module(cli)


def _blob(n=300):
    return b"RSX3" + os.urandom(n)


def run(*argv):
    out, err = io.StringIO(), io.StringIO()
    with redirect_stdout(out), redirect_stderr(err):
        try:
            rc = cli.main(list(argv))
        except SystemExit as e:
            rc = e.code if e.code is not None else 0
    if rc is None:
        rc = 0
    return int(rc), out.getvalue()


class TestCliCarrier(unittest.TestCase):
    def setUp(self):
        self.td = tempfile.TemporaryDirectory()
        self.d = Path(self.td.name)
        self.data = _blob()
        self.src = self.d / "in.Red_SecretXAI"
        self.src.write_bytes(self.data)

    def tearDown(self):
        self.td.cleanup()

    def _split(self, k, n, scheme=None):
        args = [
            "split", str(self.src), str(self.d / "parts"),
            "--k", str(k), "--n", str(n),
        ]
        if scheme is not None:
            args += ["--scheme", str(scheme)]
        rc, out = run(*args)
        self.assertEqual(rc, 0, out)
        return out.split()

    def test_split_join_default_scheme(self):
        parts = self._split(3, 5)
        self.assertEqual(len(parts), 5)
        self.assertEqual(run("join", str(self.d / "o"), *parts)[0], 0)
        self.assertEqual((self.d / "o").read_bytes(), self.data)

    def test_split_join_drop_one_scheme1(self):
        parts = self._split(4, 8, 1)
        kept = parts[1:]  # drop one source PNG
        self.assertEqual(run("join", str(self.d / "o"), *kept)[0], 0)
        self.assertEqual((self.d / "o").read_bytes(), self.data)

    def test_split_join_scheme0(self):
        parts = self._split(3, 3, 0)
        self.assertEqual(run("join", str(self.d / "o"), *parts)[0], 0)
        self.assertEqual((self.d / "o").read_bytes(), self.data)

    def test_scheme0_missing_part_fails(self):
        parts = self._split(3, 3, 0)
        self.assertNotEqual(run("join", str(self.d / "o"), *parts[1:])[0], 0)

    def test_convert_both_directions(self):
        png = self.d / "c.png"
        self.assertEqual(run("convert", str(self.src), str(png))[0], 0)
        self.assertEqual(png.read_bytes()[:4], b"\x89PNG")
        back = self.d / "back.Red_SecretXAI"
        self.assertEqual(run("convert", str(png), str(back), "--fmt", "bin")[0], 0)
        self.assertEqual(back.read_bytes(), self.data)

    def test_exit_codes(self):
        self.assertEqual(run("join", str(self.d / "o"), str(self.src))[0], 1)   # library error
        self.assertEqual(run("convert", "a", "b", "--fmt", "jpg")[0], 2)        # usage error

    def test_bad_args_nonzero(self):
        self.assertNotEqual(run()[0], 0)
        self.assertNotEqual(run("convert", "a", "b", "--fmt", "jpg")[0], 0)
        self.assertNotEqual(run("split", str(self.src), str(self.d))[0], 0)
        self.assertNotEqual(
            run("split", str(self.src), str(self.d), "--k", "4", "--n", "2")[0], 0
        )
        self.assertNotEqual(run("join", str(self.d / "o"))[0], 0)


if __name__ == "__main__":
    unittest.main()
