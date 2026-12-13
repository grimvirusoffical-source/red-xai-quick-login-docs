#!/usr/bin/env python3
"""Builds the four browser-extension packages from extensions/src.

Chrome, Edge and Opera take the same Manifest V3 package. Firefox gets the same code with
browser_specific_settings.gecko (and without Chrome-only keys). Output: extensions/out/<browser>/
(unpacked, for testing) and extensions/out/quicklaunch-<browser>-<version>.zip (for the stores).
Zips are deterministic (fixed timestamps, sorted entries)."""
import subprocess
import json, os, shutil, sys, zipfile

HERE = os.path.dirname(os.path.abspath(__file__))
SRC = os.path.join(HERE, "..", "src")
OUT = os.path.join(HERE, "..", "out")
GECKO_ID = "quicklaunch@grimvirus.dev"  # change before a public AMO listing if Josh prefers another id
# Public key (no private key exists) that pins the extension ID of the unpacked Chrome/Edge/Opera
# builds to jpfelfjjoioeellhnimbngnojeglaafl, so the local service can allow exactly that origin.
# Store builds (*-store.zip) leave it out: each store assigns its own ID, which Josh adds with
# `quicklaunch config extension-ids add <id>` (docs/SECURITY.md).
CHROMIUM_KEY = open(os.path.join(HERE, "chromium-key.pub.b64")).read().strip()
DEV_EXTENSION_ID = "jpfelfjjoioeellhnimbngnojeglaafl"

def build_number():
    if os.environ.get("QL_BUILD_NUMBER"):
        return os.environ["QL_BUILD_NUMBER"]
    try:
        return subprocess.run(["bash", os.path.join(HERE, "..", "..", "scripts", "build-number.sh")],
                              capture_output=True, text=True, check=True).stdout.strip() or "1"
    except Exception:
        return "1"

BUILD_NUMBER = build_number()

def manifest_for(browser, store=False):
    m = json.load(open(os.path.join(SRC, "manifest.json")))
    if browser != "firefox" and not store:
        m["key"] = CHROMIUM_KEY
    if browser == "firefox":
        m.pop("version_name", None)  # Chrome-only
        m["browser_specific_settings"] = {"gecko": {"id": GECKO_ID, "strict_min_version": "128.0",
                                                     "data_collection_permissions": {"required": ["none"]}}}
    return m

def build(browser, store=False):
    d = os.path.join(OUT, browser + ("-store" if store else ""))
    shutil.rmtree(d, ignore_errors=True)
    shutil.copytree(SRC, d)
    m = manifest_for(browser, store)
    with open(os.path.join(d, "manifest.json"), "w") as f:
        json.dump(m, f, indent=2)
        f.write("\n")
    # version and build number for the popup's About section (build = commit count, scripts/build-number.sh)
    with open(os.path.join(d, "build-info.json"), "w") as f:
        json.dump({"version": json.load(open(os.path.join(SRC, "manifest.json"))).get("version_name", m["version"]),
                   "build": BUILD_NUMBER, "publisher": "Red-XAI LLC"}, f)
        f.write("\n")
    z = os.path.join(OUT, "quicklaunch-%s-%s%s.zip" % (browser, m["version"], "-store" if store else ""))
    files = sorted(os.path.relpath(os.path.join(r, n), d) for r, _, ns in os.walk(d) for n in ns)
    with zipfile.ZipFile(z, "w", zipfile.ZIP_DEFLATED) as zf:
        for rel in files:
            info = zipfile.ZipInfo(rel.replace(os.sep, "/"), date_time=(2026, 1, 1, 0, 0, 0))
            info.external_attr = 0o644 << 16
            info.compress_type = zipfile.ZIP_DEFLATED
            zf.writestr(info, open(os.path.join(d, rel), "rb").read())
    return z

if __name__ == "__main__":
    os.makedirs(OUT, exist_ok=True)
    for b in (sys.argv[1:] or ["chrome", "edge", "opera", "firefox"]):
        print(build(b))
        if b != "firefox":
            print(build(b, store=True))
