#!/usr/bin/env python3
"""Registers the bundle IDs + capabilities with the App Store Connect API and checks the app record.
Idempotent. Never prints secrets. App Groups: the public API can only ENABLE the APP_GROUPS capability;
creating group.com.redxai.secretsxai and assigning it is done by Xcode automatic signing
(-allowProvisioningUpdates) or in the developer website."""
import sys
sys.path.insert(0, __import__("os").path.dirname(__file__))
from asc import call

IDS = [("com.redxai.secretsxai", "Red-SecretsXAI", ["APP_GROUPS", "ASSOCIATED_DOMAINS"]),
       ("com.redxai.secretsxai.messages", "Red-SecretsXAI Messages", ["APP_GROUPS"])]

def fail(s, d):
    errs = d.get("errors") or [{}]
    print("  ->", s, errs[0].get("code"), errs[0].get("detail", "")[:200]); return None

def bundle(identifier, name):
    s, d = call("GET", "/v1/bundleIds", params={"filter[identifier]": identifier, "limit": 5})
    if s != 200: return fail(s, d)
    for b in d.get("data", []):
        if b["attributes"]["identifier"] == identifier:
            print("bundle id exists:", identifier); return b["id"]
    s, d = call("POST", "/v1/bundleIds", {"data": {"type": "bundleIds", "attributes":
             {"identifier": identifier, "name": name, "platform": "IOS"}}})
    if s != 201: return fail(s, d)
    print("bundle id registered:", identifier); return d["data"]["id"]

def capability(bid, cap):
    s, d = call("GET", f"/v1/bundleIds/{bid}/bundleIdCapabilities")
    if s == 200 and any(c["attributes"]["capabilityType"] == cap for c in d.get("data", [])):
        print("  capability on:", cap); return
    s, d = call("POST", "/v1/bundleIdCapabilities", {"data": {"type": "bundleIdCapabilities",
             "attributes": {"capabilityType": cap},
             "relationships": {"bundleId": {"data": {"type": "bundleIds", "id": bid}}}}})
    print("  capability enabled:" if s == 201 else "  capability FAILED:", cap, "" if s == 201 else s)

ok = True
for ident, name, caps in IDS:
    bid = bundle(ident, name)
    if not bid: ok = False; continue
    for c in caps: capability(bid, c)
s, d = call("GET", "/v1/apps", params={"filter[bundleId]": "com.redxai.secretsxai"})
if s == 200:
    apps = d.get("data", [])
    print("app record:", ("exists, id " + apps[0]["id"] + ", name " + apps[0]["attributes"]["name"]) if apps else "MISSING (create it in App Store Connect)")
else:
    fail(s, d); ok = False
sys.exit(0 if ok else 1)
