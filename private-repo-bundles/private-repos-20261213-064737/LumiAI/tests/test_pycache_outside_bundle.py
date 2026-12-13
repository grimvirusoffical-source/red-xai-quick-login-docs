"""0.5.1: Python never writes .pyc files into the signed app bundle (that broke the macOS code seal)."""
import json
import os
import re
import shutil
import subprocess
import sys
from pathlib import Path

import pytest

DESKTOP = Path(__file__).resolve().parents[1] / "desktop"
node = shutil.which("node")


def js(expr: str):
    out = subprocess.run([node, "-e", f"const p=require({json.dumps(str(DESKTOP / 'platform.js'))});"
                                      f"process.stdout.write(JSON.stringify({expr}))"],
                         capture_output=True, text=True, check=True)
    return json.loads(out.stdout)


@pytest.mark.skipif(not node, reason="node not installed")
def test_pycache_prefix_is_outside_the_bundle():
    mac = js('p.pythonEnv({platform:"darwin",home:"/Users/g",userData:"/Users/g/Library/Application Support/LumiAI"})')
    assert mac == {"PYTHONPYCACHEPREFIX": "/Users/g/Library/Caches/LumiAI/pycache"}
    linux = js('p.pythonEnv({platform:"linux",home:"/home/g",userData:"/home/g/.config/LumiAI"})')
    assert linux["PYTHONPYCACHEPREFIX"] == "/home/g/.config/LumiAI/pycache"
    bundle = "/Applications/LumiAI.app"
    assert not mac["PYTHONPYCACHEPREFIX"].startswith(bundle)


def test_main_sets_python_env_before_any_spawn():
    src = (DESKTOP / "main.js").read_text()
    applied = src.index("Object.assign(process.env, plat.pythonEnv(")
    first_spawn = min(m.start() for m in re.finditer(r"\bspawn\(", src))
    assert applied < first_spawn
    assert applied < src.index("createConnectBridge(")      # Lumi Connect reads process.env too


def test_python_with_prefix_leaves_the_bundle_untouched(tmp_path):
    """Real interpreter check: importing bundle code with the prefix set writes no __pycache__ in the bundle."""
    backend = tmp_path / "LumiAI.app" / "Contents" / "Resources" / "backend"
    (backend / "pkg").mkdir(parents=True)
    (backend / "pkg" / "__init__.py").write_text("X = 1\n")
    (backend / "pkg" / "mod.py").write_text("Y = 2\n")
    cache = tmp_path / "Caches" / "LumiAI" / "pycache"
    env = {k: v for k, v in os.environ.items() if k not in ("PYTHONDONTWRITEBYTECODE", "PYTHONPYCACHEPREFIX")}
    env.update(PYTHONPATH=str(backend), PYTHONPYCACHEPREFIX=str(cache))
    subprocess.run([sys.executable, "-c", "import pkg.mod"], env=env, check=True)
    assert not list(backend.rglob("__pycache__")) and not list(backend.rglob("*.pyc"))
    assert list(cache.rglob("*.pyc"))                         # still cached, just outside the bundle
