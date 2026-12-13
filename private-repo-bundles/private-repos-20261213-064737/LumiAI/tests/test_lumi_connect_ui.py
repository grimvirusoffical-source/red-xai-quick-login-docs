"""Static layout and pure native-bridge checks. No OAuth or inference is performed."""
import json
from pathlib import Path
import shutil
import subprocess

import pytest

ROOT = Path(__file__).resolve().parents[1]
WEB = ROOT / 'backend/toxicai/web'


def test_connect_native_bridge_security_suite():
    node = shutil.which('node')
    if not node:
        pytest.skip('node not installed')
    subprocess.run([node, '--test', str(ROOT / 'tests/test_lumi_connect_desktop.cjs'),
                    str(ROOT / 'tests/test_lumi_connect_renderer.cjs')], check=True, cwd=ROOT)


def test_connect_script_and_assets_are_packaged():
    config = json.loads((ROOT / 'desktop/package.json').read_text())
    assert 'lumi-connect.js' in config['build']['files']
    html = (WEB / 'index.html').read_text()
    for path in ['brand/lumi-connect/icon.svg', 'brand/lumi-connect/chatgpt-logo-white.svg', 'lumi-connect.js']:
        assert (WEB / path).is_file()
        assert path in html
    assert 'https://chatgpt.com/settings/usage' in html
    assert '<input type="checkbox" id="chatConnect" disabled>' in html
    for control in ['lcCloudConsent', 'lcPlanConsent', 'lcShareHistory', 'lcShareMemory']:
        assert f'<input type="checkbox" id="{control}">' in html
    assert 'value="local_only">Local only' in html
    assert 'value="local_first">Prefer local, use backup if unavailable' in html
    assert 'value="backup">Use backup now' in html


def test_renderer_uses_native_bridge_and_never_receives_capability_or_oauth_tokens():
    renderer = (WEB / 'lumi-connect.js').read_text()
    preload = (ROOT / 'desktop/preload.js').read_text()
    for source in (renderer, preload):
        for secret in ['LUMIAI_CONNECT_NATIVE_CAPABILITY', 'X-Lumi-Connect-Native', 'refresh_token', 'access_token', 'code_verifier']:
            assert secret not in source
    assert 'window.toxic?.lumiConnect' in renderer
    assert 'fetch(' not in renderer
    assert 'catalogAccount !== current.active_account' in renderer
    assert 'connect_account_id:' in renderer
    assert 'Backup replies are not used to teach or train Lumi' in (WEB / 'index.html').read_text()
