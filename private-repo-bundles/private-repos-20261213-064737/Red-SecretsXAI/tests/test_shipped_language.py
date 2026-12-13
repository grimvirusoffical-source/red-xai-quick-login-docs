"""CI gate: published package sources must not contain banned branding language
or references to the internal image-team tree.
"""
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]

def _run(script):
    r = subprocess.run([sys.executable, str(ROOT / "scripts" / script)],
                       cwd=str(ROOT), capture_output=True, text=True)
    if r.returncode != 0:
        raise AssertionError(r.stdout + "\n" + r.stderr)

def test_shipped_language_clean():
    _run("check_shipped_language.py")

def test_no_image_team_refs():
    _run("check_public_tree.py")
