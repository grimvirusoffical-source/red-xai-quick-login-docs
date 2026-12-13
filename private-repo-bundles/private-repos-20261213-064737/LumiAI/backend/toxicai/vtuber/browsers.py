"""Find the browsers installed on this Mac.

Sign-in does not use the picked browser's normal profile. It opens a private
window of the macOS default browser (see toxicai.private_browser). Lumi never
reads a browser's cookies, history or password store.
"""
from __future__ import annotations

import json
import os
import platform
import plistlib
from pathlib import Path

KNOWN = {
    "com.operasoftware.Opera": "Opera", "com.operasoftware.OperaGX": "Opera GX", "com.operasoftware.OperaAir": "Opera Air",
    "com.google.Chrome": "Google Chrome", "com.google.Chrome.beta": "Chrome Beta", "com.google.Chrome.canary": "Chrome Canary",
    "com.apple.Safari": "Safari", "com.apple.SafariTechnologyPreview": "Safari Technology Preview",
    "org.mozilla.firefox": "Firefox", "org.mozilla.firefoxdeveloperedition": "Firefox Developer Edition",
    "com.brave.Browser": "Brave", "com.microsoft.edgemac": "Microsoft Edge", "company.thebrowser.Browser": "Arc",
    "com.vivaldi.Vivaldi": "Vivaldi", "org.chromium.Chromium": "Chromium", "com.duckduckgo.macos.browser": "DuckDuckGo",
    "app.zen-browser.zen": "Zen", "org.torproject.torbrowser": "Tor Browser", "com.kagi.kagimacOS": "Orion",
    "ru.yandex.desktop.yandex-browser": "Yandex", "com.sigmaos.sigmaos.macos": "SigmaOS",
}
DEFAULT = "com.operasoftware.Opera"
PRIVATE = "lumi.private"           # Lumi's own Playwright profile (old Manual login behaviour)
NOT_BROWSERS = ("com.apple.mail", "com.apple.Notes", "com.microsoft.Outlook")


def _app_dirs() -> list[Path]:
    return [Path("/Applications"), Path.home() / "Applications", Path("/Applications/Setapp"),
            Path("/System/Volumes/Preboot/Cryptexes/App/System/Applications"), Path("/System/Applications")]


def _handles_http(info: dict) -> bool:
    """A real browser registers http(s) links AND opens HTML documents (apps like chat clients only do the first)."""
    http = any({"http", "https"} & {str(s).lower() for s in t.get("CFBundleURLSchemes") or []}
               for t in info.get("CFBundleURLTypes") or [])
    html = any("public.html" in (t.get("LSItemContentTypes") or []) or "html" in (t.get("CFBundleTypeExtensions") or [])
               for t in info.get("CFBundleDocumentTypes") or [])
    return http and html


def scan(dirs: list[Path] | None = None) -> list[dict]:
    """Installed browsers: known bundle ids + any app that registers itself for http/https links."""
    out, seen = [], set()
    for d in dirs or _app_dirs():
        try:
            apps = sorted(d.glob("*.app"))
        except OSError:
            continue
        for app in apps:
            try:
                info = plistlib.loads((app / "Contents" / "Info.plist").read_bytes())
            except Exception:
                continue
            bid = info.get("CFBundleIdentifier") or ""
            if not bid or bid in seen or bid in NOT_BROWSERS:
                continue
            if bid in KNOWN or _handles_http(info):
                seen.add(bid)
                out.append({"id": bid, "name": KNOWN.get(bid) or info.get("CFBundleDisplayName") or info.get("CFBundleName")
                            or app.stem, "path": str(app), "version": info.get("CFBundleShortVersionString", "")})
    out.sort(key=lambda b: (b["id"] != DEFAULT, b["id"] not in KNOWN, b["name"].lower()))
    return out


class Browsers:
    def __init__(self, root: Path, scanner=scan, opener=None):
        self.file = Path(root) / "browser.json"
        self.scanner, self.opener = scanner, opener

    def installed(self) -> list[dict]:
        return self.scanner() if platform.system() == "Darwin" or self.scanner is not scan else []

    def settings(self) -> dict:
        try:
            d = json.loads(self.file.read_text("utf-8"))
        except (OSError, ValueError):
            d = {}
        inst = self.installed()
        ids = {b["id"] for b in inst}
        cur = d.get("browser")
        if cur not in ids and cur != PRIVATE:
            cur = DEFAULT if DEFAULT in ids else (inst[0]["id"] if inst else "")
        return {"browser": cur, "saved": bool(d.get("browser")), "installed": inst,
                "private_option": {"id": PRIVATE, "name": "Lumi's private browser (separate profile)"}}

    def choose(self, bid: str) -> dict:
        ids = {b["id"] for b in self.installed()} | {PRIVATE}
        if bid not in ids:
            raise ValueError("that browser isn't installed on this Mac")
        self.file.parent.mkdir(parents=True, exist_ok=True)
        self.file.write_text(json.dumps({"browser": bid}), "utf-8")
        return self.settings()

    def current(self) -> str:
        return self.settings()["browser"]

    def open(self, url: str, bid: str | None = None) -> dict:
        """Open a sign-in URL in a private window of the default browser.

        An injected opener is for tests. It is not the production path.
        """
        if not url.startswith(("https://", "http://127.0.0.1", "http://localhost")):
            raise ValueError("only https sign-in URLs are opened")
        if self.opener:
            bid = bid or self.current()
            self.opener(bid, url)
            return {"opened": True, "browser": bid, "mode": "test"}
        from ..private_browser import open_login
        opened = open_login(url)
        return {"opened": bool(opened.get("opened")), "browser": opened.get("browser") or "", "mode": opened.get("mode") or ""}

    @staticmethod
    def env_ok() -> bool:
        return platform.system() == "Darwin" or bool(os.environ.get("DISPLAY"))
