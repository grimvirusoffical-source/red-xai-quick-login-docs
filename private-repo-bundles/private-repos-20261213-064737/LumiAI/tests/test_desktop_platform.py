"""desktop/platform.js (uv path + torch plan per OS/arch) and the macOS packaging config."""
import json
import shutil
import subprocess
from pathlib import Path

import pytest

DESKTOP = Path(__file__).resolve().parents[1] / "desktop"
node = shutil.which("node")


def js(expr: str):
    out = subprocess.run([node, "-e", f"const p=require({json.dumps(str(DESKTOP / 'platform.js'))});"
                                      f"process.stdout.write(JSON.stringify({expr}))"],
                         capture_output=True, text=True, check=True)
    return json.loads(out.stdout)


T = '{version:"2.7.1",vision:"0.22.1"}'


@pytest.mark.skipif(not node, reason="node not installed")
def test_torch_plan_per_platform():
    arm = js(f'p.torchPlan({{platform:"darwin",arch:"arm64",gpu:null,torch:{T}}})')
    assert arm["index"] is None and arm["label"] == "mps" and arm["version"] == "2.7.1"
    intel = js(f'p.torchPlan({{platform:"darwin",arch:"x64",gpu:null,torch:{T}}})')
    assert intel["version"] == "2.2.2" and "numpy<2" in intel["extra"]
    win = js(f'p.torchPlan({{platform:"win32",arch:"x64",gpu:{{computeCap:12}},torch:{T}}})')
    assert win["index"] == "cu128"
    assert js(f'p.torchPlan({{platform:"linux",arch:"x64",gpu:null,torch:{T}}})')["index"] == "cpu"
    assert js('p.backendEnv({platform:"darwin"})')["PYTORCH_ENABLE_MPS_FALLBACK"] == "1"
    assert js('p.backendEnv({platform:"win32"})') == {}
    assert "metal" in " ".join(js('p.reqsExtraArgs({platform:"darwin",arch:"arm64"})'))


@pytest.mark.skipif(not node, reason="node not installed")
def test_uv_paths():
    assert js('p.uvPath({platform:"darwin",arch:"arm64",packaged:true,resources:"/R",dir:"/D"})') == "/R/uv/uv"
    assert js('p.uvPath({platform:"darwin",arch:"arm64",packaged:false,resources:"/R",dir:"/D"})') == "/D/vendor/mac/arm64/uv"
    assert js('p.uvPath({platform:"darwin",arch:"x64",packaged:false,resources:"/R",dir:"/D"})') == "/D/vendor/mac/x64/uv"
    assert js('p.uvPath({platform:"win32",arch:"x64",packaged:false,resources:"/R",dir:"/D"})').endswith("vendor/win/uv.exe")


def test_mac_build_config():
    b = json.loads((DESKTOP / "package.json").read_text())["build"]
    mac = b["mac"]
    assert "identity" not in mac          # 0.5.0: Developer ID if present, else ad-hoc signed in CI
    assert mac["target"][0]["target"] == "zip" and set(mac["target"][0]["arch"]) == {"arm64", "x64"}
    assert mac["extraResources"][0]["from"] == "vendor/mac/${arch}"
    assert "platform.js" in b["files"]
    assert "NSMicrophoneUsageDescription" in mac["extendInfo"]
    for arch in ("arm64", "x64"):
        uv = DESKTOP / "vendor" / "mac" / arch / "uv"
        if uv.exists():
            assert uv.read_bytes()[:4] == b"\xcf\xfa\xed\xfe"            # 64-bit Mach-O


def test_hardware_torch_device_cpu_without_torch(monkeypatch):
    import builtins
    from toxicai import hardware
    real = builtins.__import__
    monkeypatch.setattr(builtins, "__import__", lambda n, *a, **k: (_ for _ in ()).throw(ImportError()) if n == "torch" else real(n, *a, **k))
    assert hardware.torch_device() == "cpu"
