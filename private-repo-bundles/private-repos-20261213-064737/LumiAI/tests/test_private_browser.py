"""Private sign-in: default-browser detection and the launch command."""
import inspect
import json
import plistlib
import webbrowser

from toxicai.private_browser import (
    asweb_source,
    detect_default_browser,
    hide_system_open,
    ls_copy_default_application_url,
    open_login,
    private_argv,
    _nsworkspace_script,
)


URL = "https://accounts.google.com/o/oauth2/v2/auth?client_id=test"


def _browser(bundle, name, path):
    return {"bundle_id": bundle, "name": name, "path": path}


def test_detection_uses_launch_services_then_nsworkspace():
    assert inspect.signature(detect_default_browser).parameters["copy_url"].default is ls_copy_default_application_url
    source = open(ls_copy_default_application_url.__code__.co_filename, encoding="utf-8").read()
    assert "LSCopyDefaultApplicationURLForURL" in source
    argv, script = _nsworkspace_script("https://example.com")
    assert argv[0] == "swift"
    assert "urlForApplication(toOpen:" in script


def test_detects_the_bundle_id_of_the_default_app(tmp_path):
    app = tmp_path / "Google Chrome.app"
    contents = app / "Contents"
    contents.mkdir(parents=True)
    with (contents / "Info.plist").open("wb") as handle:
        plistlib.dump({"CFBundleIdentifier": "com.google.Chrome", "CFBundleName": "Google Chrome"}, handle)
    found = detect_default_browser(lambda url: str(app))
    assert url_was_https(found, app)
    argv = private_argv(found, URL)
    assert argv == ["open", "-na", str(app), "--args", "--incognito", URL]


def url_was_https(found, app):
    assert found["bundle_id"] == "com.google.Chrome"
    assert found["path"] == str(app)
    return True


def test_private_flags_for_each_browser():
    cases = {
        "com.brave.Browser": "--incognito",
        "company.thebrowser.Browser": "--incognito",
        "com.microsoft.edgemac": "--inprivate",
        "com.operasoftware.Opera": "--private",
        "org.mozilla.firefox": "-private-window",
    }
    for bundle, flag in cases.items():
        argv = private_argv(_browser(bundle, bundle, f"/Applications/{bundle}.app"), URL)
        assert argv[0:2] == ["open", "-na"]
        assert argv[3:5] == ["--args", flag]
        assert argv[-1] == URL
        assert "-b" not in argv
        assert "--user-data-dir" not in argv
    assert private_argv(_browser("com.apple.Safari", "Safari", "/Applications/Safari.app"), URL) is None


def test_chrome_launch_is_incognito(monkeypatch):
    calls = []
    monkeypatch.delenv("LUMIAI_ELECTRON", raising=False)
    result = open_login(URL, browser=_browser("com.google.Chrome", "Google Chrome", "/Applications/Google Chrome.app"),
                        spawn=lambda args, **kwargs: calls.append(args))
    assert result["opened"] is True
    assert result["mode"] == "private"
    assert calls == [["open", "-na", "/Applications/Google Chrome.app", "--args", "--incognito", URL]]
    assert "argv" not in {k for k in result if k == "opened"} or "--incognito" in result["argv"]


def test_safari_in_the_app_asks_for_an_ephemeral_window(tmp_path, monkeypatch):
    monkeypatch.setenv("LUMIAI_ELECTRON", "1")
    monkeypatch.setenv("LUMIAI_ROOT", str(tmp_path))
    launched = []
    result = open_login(
        "https://id.twitch.tv/oauth2/authorize?state=abc",
        browser=_browser("com.apple.Safari", "Safari", "/Applications/Safari.app"),
        spawn=lambda args, **kwargs: launched.append(args),
    )
    assert launched == []
    assert result["mode"] == "ephemeral" and result["opened"] is True and result["via"] == "electron"
    assert "argv" not in result
    body = json.loads((tmp_path / "runtime" / "private-login.json").read_text())
    assert body["url"].startswith("https://id.twitch.tv/oauth2/authorize")
    script = asweb_source("https://example.com/oauth")
    assert "prefersEphemeralWebBrowserSession = true" in script
    assert "lumisignin" in script


def test_safari_outside_the_app_uses_an_ephemeral_session(monkeypatch):
    monkeypatch.delenv("LUMIAI_ELECTRON", raising=False)
    seen = {}

    def swift(source, url):
        seen["source"] = source
        seen["url"] = url

    result = open_login(URL, browser=_browser("com.apple.Safari", "Safari", "/Applications/Safari.app"), swift=swift)
    assert result["via"] == "asweb"
    assert "prefersEphemeralWebBrowserSession = true" in seen["source"]
    assert seen["url"] == URL


def test_refuses_files_and_plain_http():
    for bad in ("file:///etc/passwd", "http://example.com/login", "javascript:alert(1)", ""):
        try:
            open_login(bad)
        except Exception as exc:
            assert type(exc).__name__ == "PrivateBrowserError"
        else:
            raise AssertionError(bad)
    assert webbrowser.open("file:///etc/passwd") is False


def test_webbrowser_open_goes_through_the_private_opener(monkeypatch):
    seen = []

    def fake(url, **kwargs):
        seen.append(url)
        return {"opened": True, "mode": "private", "browser": "Firefox"}

    monkeypatch.setattr("toxicai.private_browser.open_login", fake)
    assert webbrowser.open("https://auth.openai.com/oauth/authorize") is True
    assert webbrowser.open_new_tab("https://id.twitch.tv/oauth2/authorize") is True
    assert seen == ["https://auth.openai.com/oauth/authorize", "https://id.twitch.tv/oauth2/authorize"]


def test_cloudflared_open_shim_does_not_launch_the_real_browser(tmp_path):
    bindir = hide_system_open(tmp_path / "bin")
    script = (tmp_path / "bin" / "open").read_text()
    assert bindir.endswith("/bin")
    assert script.startswith("#!/bin/sh")
    assert "exit 0" in script
    assert "/usr/bin/open" not in script


def test_electron_login_window_is_not_the_shared_session():
    from pathlib import Path
    desktop = Path(__file__).resolve().parents[1] / "desktop"
    helper = (desktop / "private-browser.js").read_text()
    main = (desktop / "main.js").read_text()
    assert "lumi-login-" in helper
    assert "defaultSession" not in helper
    assert "shell.openExternal" not in helper
    assert "persist:" in helper
    assert "openSignIn" in main
    assert "isSignIn" in main
    assert "auth.openai.com" in helper
    assert "LUMIAI_ELECTRON" in main
    assert "LUMIAI_CONNECT_NATIVE_CAPABILITY" in main
    assert "private-browser.js" in (desktop / "package.json").read_text()


def test_chatgpt_sign_in_uses_the_private_opener(monkeypatch):
    import toxicai.lumi_connect as connect
    source = inspect.getsource(connect)
    assert "webbrowser" not in source
    seen = []

    def fake(url, **kwargs):
        seen.append(url)
        return {"opened": True, "mode": "private", "browser": "Google Chrome"}

    monkeypatch.setattr("toxicai.private_browser.open_login", fake)
    assert connect._open_sign_in("https://auth.openai.com/api/accounts/authorize?state=abc") is True
    assert seen == ["https://auth.openai.com/api/accounts/authorize?state=abc"]
