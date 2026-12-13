"""Open sign-in in a private window of the Mac's default browser.

Chrome, Brave, Edge, Opera and Arc are launched with ``open -na`` and that
browser's private-window flag. Firefox uses ``-private-window``. Safari has
no such flag, so the desktop app uses a non-persistent Electron session, or
ASWebAuthenticationSession with ``prefersEphemeralWebBrowserSession`` when
Lumi is not running inside Electron. The shared browser profile is never used.
"""
from __future__ import annotations

import argparse
import json
import os
import platform
import plistlib
import shutil
import subprocess
import sys
import urllib.parse
import uuid
from pathlib import Path

# Flags match the browser's private mode. The app path comes from Launch Services.
INCOGNITO = {
    "com.google.Chrome", "com.google.Chrome.beta", "com.google.Chrome.canary",
    "com.brave.Browser", "company.thebrowser.Browser", "org.chromium.Chromium",
    "com.vivaldi.Vivaldi",
}
INPRIVATE = {"com.microsoft.edgemac"}
OPERA_PRIVATE = {"com.operasoftware.Opera", "com.operasoftware.OperaGX", "com.operasoftware.OperaAir"}
FIREFOX = {"org.mozilla.firefox", "org.mozilla.firefoxdeveloperedition", "org.mozilla.nightly"}
SAFARI = {"com.apple.Safari", "com.apple.SafariTechnologyPreview"}

# A scheme the OAuth redirect will not use, so the http://127.0.0.1 callback
# still reaches Lumi's listener instead of being swallowed as the session callback.
_ASWEB_CALLBACK = "lumisignin"


class PrivateBrowserError(RuntimeError):
    pass


def assert_login_url(url: str) -> str:
    parts = urllib.parse.urlsplit(url or "")
    host = (parts.hostname or "").lower()
    if parts.scheme == "https" and host and host not in {"localhost"}:
        return url
    if parts.scheme == "http" and host in {"127.0.0.1", "localhost", "::1"}:
        return url
    raise PrivateBrowserError("only https sign-in URLs are opened")


def browser_from_app(path: str) -> dict:
    app = Path(path)
    info_path = app / "Contents" / "Info.plist"
    try:
        info = plistlib.loads(info_path.read_bytes())
    except (OSError, plistlib.InvalidFileException) as exc:
        raise PrivateBrowserError("the default browser could not be read") from exc
    bundle = str(info.get("CFBundleIdentifier") or "")
    name = str(info.get("CFBundleDisplayName") or info.get("CFBundleName") or app.stem)
    if not bundle:
        raise PrivateBrowserError("the default browser has no bundle id")
    return {"bundle_id": bundle, "name": name, "path": str(app)}


def _launch_services_copy(url: str) -> str:
    """LSCopyDefaultApplicationURLForURL. macOS only."""
    import ctypes
    core = ctypes.CDLL("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")
    launch = ctypes.CDLL(
        "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/LaunchServices"
    )
    core.CFURLCreateWithBytes.argtypes = [
        ctypes.c_void_p, ctypes.c_char_p, ctypes.c_long, ctypes.c_uint32, ctypes.c_void_p,
    ]
    core.CFURLCreateWithBytes.restype = ctypes.c_void_p
    core.CFURLGetFileSystemRepresentation.argtypes = [ctypes.c_void_p, ctypes.c_bool, ctypes.c_char_p, ctypes.c_long]
    core.CFURLGetFileSystemRepresentation.restype = ctypes.c_bool
    core.CFRelease.argtypes = [ctypes.c_void_p]
    launch.LSCopyDefaultApplicationURLForURL.argtypes = [ctypes.c_void_p, ctypes.c_uint32, ctypes.POINTER(ctypes.c_void_p)]
    launch.LSCopyDefaultApplicationURLForURL.restype = ctypes.c_void_p
    raw = url.encode("utf-8")
    made = core.CFURLCreateWithBytes(None, raw, len(raw), 0x08000100, None)
    if not made:
        raise PrivateBrowserError("could not ask Launch Services for the default browser")
    error = ctypes.c_void_p()
    try:
        app = launch.LSCopyDefaultApplicationURLForURL(made, ctypes.c_uint32(0xFFFFFFFF), ctypes.byref(error))
    finally:
        core.CFRelease(made)
    if not app:
        raise PrivateBrowserError("Launch Services has no default browser")
    buf = ctypes.create_string_buffer(2048)
    try:
        ok = core.CFURLGetFileSystemRepresentation(app, True, buf, len(buf))
    finally:
        core.CFRelease(app)
    if not ok or not buf.value:
        raise PrivateBrowserError("Launch Services did not return a browser path")
    return buf.value.decode("utf-8")


def _nsworkspace_script(url: str) -> list[str]:
    """NSWorkspace.urlForApplication(toOpen:). Used when Launch Services is unavailable."""
    source = (
        "import AppKit\n"
        "guard let url = URL(string: CommandLine.arguments[1]) else { exit(1) }\n"
        "guard let app = NSWorkspace.shared.urlForApplication(toOpen: url) else { exit(1) }\n"
        "print(app.path)\n"
    )
    return ["swift", "-", url], source


def _nsworkspace_copy(url: str) -> str:
    argv, source = _nsworkspace_script(url)
    if not shutil.which(argv[0]):
        raise PrivateBrowserError("NSWorkspace could not identify the default browser")
    proc = subprocess.run(argv, input=source, text=True, capture_output=True, timeout=60)
    path = (proc.stdout or "").strip()
    if proc.returncode != 0 or not path:
        raise PrivateBrowserError("NSWorkspace could not identify the default browser")
    return path


def ls_copy_default_application_url(url: str = "https://example.com") -> str:
    """Default https handler. Launch Services first, then NSWorkspace urlForApplication(toOpen:)."""
    if platform.system() != "Darwin":
        raise PrivateBrowserError("default browser detection is macOS only")
    try:
        return _launch_services_copy(url)
    except (PrivateBrowserError, OSError):
        return _nsworkspace_copy(url)


def detect_default_browser(copy_url=ls_copy_default_application_url) -> dict:
    return browser_from_app(copy_url("https://example.com"))


def private_argv(browser: dict, url: str) -> list[str] | None:
    """``open -na <app> --args <private flag> <url>``. None means Safari or an unknown browser."""
    url = assert_login_url(url)
    bundle = browser.get("bundle_id") or ""
    app = browser.get("path") or browser.get("name") or ""
    if not app or bundle in SAFARI:
        return None
    if bundle in FIREFOX:
        flag = "-private-window"
    elif bundle in INPRIVATE:
        flag = "--inprivate"
    elif bundle in OPERA_PRIVATE:
        flag = "--private"
    elif bundle in INCOGNITO:
        flag = "--incognito"
    else:
        return None
    return ["open", "-na", app, "--args", flag, url]


def plan(url: str, browser: dict | None = None, *, copy_url=None) -> dict:
    url = assert_login_url(url)
    found = browser
    if found is None:
        try:
            found = detect_default_browser() if copy_url is None else detect_default_browser(copy_url)
        except (PrivateBrowserError, OSError):
            found = None
    if not found:
        return {"mode": "ephemeral", "browser": "", "bundle_id": "", "argv": None, "url": url}
    argv = private_argv(found, url)
    if argv is None:
        return {
            "mode": "ephemeral", "browser": found.get("name") or "",
            "bundle_id": found.get("bundle_id") or "", "argv": None, "url": url,
        }
    return {
        "mode": "private", "browser": found.get("name") or "",
        "bundle_id": found.get("bundle_id") or "", "argv": argv, "url": url,
    }


def asweb_source(url: str) -> str:
    """Ephemeral ASWebAuthenticationSession. The callback scheme is not http, so loopback still hits Lumi."""
    assert_login_url(url)
    return f'''import AuthenticationServices
import AppKit

final class Anchor: NSObject, ASWebAuthenticationPresentationContextProviding {{
    func presentationAnchor(for session: ASWebAuthenticationSession) -> ASPresentationAnchor {{
        NSApplication.shared.windows.first ?? ASPresentationAnchor()
    }}
}}

let app = NSApplication.shared
app.setActivationPolicy(.accessory)
guard let url = URL(string: CommandLine.arguments[1]) else {{ exit(1) }}
let anchor = Anchor()
let session = ASWebAuthenticationSession(url: url, callbackURLScheme: "{_ASWEB_CALLBACK}") {{ _, _ in
    exit(0)
}}
session.presentationContextProvider = anchor
session.prefersEphemeralWebBrowserSession = true
if !session.start() {{ exit(1) }}
dispatchMain()
'''


def runtime_dir() -> Path:
    root = Path(os.environ.get("LUMIAI_ROOT") or (Path.home() / "LumiAI"))
    path = root / "runtime"
    path.mkdir(parents=True, exist_ok=True)
    return path


def request_ephemeral(url: str) -> Path:
    """Ask the Electron shell for a non-persistent sign-in window."""
    assert_login_url(url)
    path = runtime_dir() / "private-login.json"
    path.write_text(json.dumps({"id": uuid.uuid4().hex, "url": url}), encoding="utf-8")
    os.chmod(path, 0o600)
    return path


def hide_system_open(directory: Path) -> str:
    """A PATH `open` that does nothing, so cloudflared cannot use the normal profile."""
    directory.mkdir(parents=True, exist_ok=True)
    script = directory / "open"
    script.write_text("#!/bin/sh\n# Lumi opens the private window itself.\nexit 0\n", encoding="utf-8")
    os.chmod(script, 0o755)
    return str(directory)


def _public(result: dict) -> dict:
    return {
        "opened": bool(result.get("opened")),
        "mode": result.get("mode") or "",
        "browser": result.get("browser") or "",
    }


def open_login(url: str, *, browser: dict | None = None, copy_url=None, spawn=None, swift=None) -> dict:
    """Launch the private window. Never falls back to the default shared profile."""
    chosen = plan(url, browser, copy_url=copy_url)
    if chosen["mode"] == "ephemeral":
        if os.environ.get("LUMIAI_ELECTRON") == "1":
            request_ephemeral(chosen["url"])
            chosen["opened"] = True
            chosen["via"] = "electron"
            return _public(chosen) | {"via": "electron"}
        if platform.system() == "Darwin" or swift is not None:
            runner = swift or _swift
            runner(asweb_source(chosen["url"]), chosen["url"])
            chosen["opened"] = True
            chosen["via"] = "asweb"
            return _public(chosen) | {"via": "asweb"}
        chosen["opened"] = False
        chosen["via"] = ""
        return _public(chosen)
    launcher = spawn or subprocess.Popen
    if platform.system() == "Darwin" or spawn is not None:
        launcher(chosen["argv"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        chosen["opened"] = True
    else:
        chosen["opened"] = False
    public = _public(chosen)
    public["argv"] = list(chosen["argv"])
    return public


def _swift(source: str, url: str) -> None:
    if not shutil.which("swift"):
        raise PrivateBrowserError("Safari sign-in needs the Lumi app or the Swift tools.")
    proc = subprocess.Popen(["swift", "-", url], stdin=subprocess.PIPE, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    assert proc.stdin is not None
    proc.stdin.write(source.encode("utf-8"))
    proc.stdin.close()


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Open a sign-in URL in a private window")
    parser.add_argument("--plan", action="store_true")
    parser.add_argument("--open", action="store_true")
    parser.add_argument("url")
    args = parser.parse_args(argv)
    try:
        if args.open:
            result = open_login(args.url)
        else:
            result = plan(args.url)
            result.pop("url", None)
        json.dump({k: v for k, v in result.items() if k != "url"}, sys.stdout)
        sys.stdout.write("\n")
        return 0
    except PrivateBrowserError as exc:
        json.dump({"mode": "ephemeral", "opened": False, "error": str(exc)}, sys.stdout)
        sys.stdout.write("\n")
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
