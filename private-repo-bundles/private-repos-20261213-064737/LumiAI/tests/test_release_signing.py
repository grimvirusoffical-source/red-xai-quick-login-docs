"""0.5.0 release fixes: the Mac app is signed as ai.lumi.desktop and uv is pinned with a checksum."""
import json
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
WF = (ROOT / ".github/workflows/release.yml").read_text()


def test_package_has_no_identity_null_and_is_050():
    pkg = json.loads((ROOT / "desktop/package.json").read_text())
    assert "identity" not in pkg["build"]["mac"]
    assert pkg["version"] == "0.5.1" and pkg["build"]["appId"] == "ai.lumi.desktop"
    from toxicai import __version__
    assert __version__ == "0.5.1"


def test_release_ad_hoc_signs_inside_out_when_no_developer_id():
    assert "MAC_CSC_LINK" in WF or "CSC_LINK" in WF
    sign = (ROOT / "scripts/sign_mac_adhoc.sh").read_text()
    assert '--identifier "$ID"' in sign and 'ID="${2:-ai.lumi.desktop}"' in sign
    assert "sign_mac_adhoc.sh desktop/release/mac-arm64/LumiAI.app ai.lumi.desktop" in WF
    assert "Identifier=ai.lumi.desktop" in WF
    assert re.search(r"codesign[^\n]*--force[^\n]*--sign -", sign)
    assert "sort -r" in sign or "inside-out" in sign
    assert "codesign --verify --deep --strict" in sign
    assert "sign_mac_adhoc.sh" in WF
    assert "codesign --verify --deep --strict" in WF
    assert "runs-on: macos-14" in WF


def test_uv_is_pinned_with_sha256():
    for text in (WF, (ROOT / "scripts/fetch_uv_mac.sh").read_text()):
        assert "releases/latest" not in text
        assert re.search(r"UV_VERSION[=:]\s*\"?0\.13\.1", text)
        assert "cfe454573412ff7380d15fc7dae5997ab53ffce72fce0a78e91ddbc84001acd2" in text
        assert "shasum -a 256 -c" in text or "sha256sum -c" in text


def test_pr_runs_never_publish():
    publish = WF.split("\n  publish:", 1)[1]
    assert "startsWith(github.ref, 'refs/tags/v')" in publish
