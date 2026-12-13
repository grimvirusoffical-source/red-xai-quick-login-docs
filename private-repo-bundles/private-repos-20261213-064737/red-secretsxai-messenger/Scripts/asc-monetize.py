#!/usr/bin/env python3
"""Red-SecretsXAI 1.1 monetization in App Store Connect. Idempotent; never prints secrets.
Usage: asc-monetize.py subscription | review-shot <png> | app-price | version | status"""
import sys, os, json, hashlib, pathlib, requests
sys.path.insert(0, os.path.dirname(__file__))
from asc import call
APP = "6845204878"
PRODUCT = "com.redxai.secretsxai.plus.monthly"
GROUP = "Red Secrets Plus"
EXCLUDE = {"CHN", "FRA"}   # same as the app's availability
REVIEW_NOTE = ("Red Secrets Plus removes the home-screen ad banner and unlocks two alternate app icons (Stealth, Gold). "
               "All encryption features are free for everyone. To find it: open the app, tap 'Red Secrets Plus' on the home screen "
               "(or 'Remove ads' on the banner). Restore Purchases and the subscription terms are on the same screen.")

def err(s, d): e = (d.get("errors") or [{}])[0]; return f"{s} {e.get('code')} {e.get('title','')}: {e.get('detail','')[:400]}"
def ok(label, s, d, want=(200, 201, 204)):
    print(("OK  " if s in want else "FAIL") + " " + label + ("" if s in want else " -> " + err(s, d))); return s in want
def rel(t, i): return {"data": {"type": t, "id": i}}

def group():
    s, d = call("GET", f"/v1/apps/{APP}/subscriptionGroups", params={"limit": 50})
    g = next((x for x in d.get("data", []) if x["attributes"]["referenceName"] == GROUP), None)
    if not g:
        s, d = call("POST", "/v1/subscriptionGroups", {"data": {"type": "subscriptionGroups", "attributes": {"referenceName": GROUP},
                                                              "relationships": {"app": rel("apps", APP)}}})
        if not ok("create subscription group", s, d): return None
        g = d["data"]
    else: print("OK   subscription group exists", g["id"])
    s, d = call("GET", f"/v1/subscriptionGroups/{g['id']}/subscriptionGroupLocalizations")
    if not any(x["attributes"]["locale"] == "en-US" for x in d.get("data", [])):
        ok("group localization en-US", *call("POST", "/v1/subscriptionGroupLocalizations", {"data": {"type": "subscriptionGroupLocalizations",
            "attributes": {"locale": "en-US", "name": GROUP, "customAppName": "Red-SecretsXAI"},
            "relationships": {"subscriptionGroup": rel("subscriptionGroups", g["id"])}}}))
    return g["id"]

def sub(gid):
    s, d = call("GET", f"/v1/subscriptionGroups/{gid}/subscriptions")
    x = next((x for x in d.get("data", []) if x["attributes"]["productId"] == PRODUCT), None)
    if x: print("OK   subscription exists", x["id"], x["attributes"].get("state")); return x["id"]
    s, d = call("POST", "/v1/subscriptions", {"data": {"type": "subscriptions", "attributes": {
        "name": "Red Secrets Plus Monthly", "productId": PRODUCT, "subscriptionPeriod": "ONE_MONTH", "familySharable": False,
        "groupLevel": 1, "reviewNote": REVIEW_NOTE}, "relationships": {"group": rel("subscriptionGroups", gid)}}})
    return d["data"]["id"] if ok("create subscription " + PRODUCT, s, d) else None

def subscription():
    gid = group()
    if not gid: return
    sid = sub(gid)
    if not sid: return
    s, d = call("GET", f"/v1/subscriptions/{sid}/subscriptionLocalizations")
    if not any(x["attributes"]["locale"] == "en-US" for x in d.get("data", [])):
        ok("subscription localization en-US", *call("POST", "/v1/subscriptionLocalizations", {"data": {"type": "subscriptionLocalizations",
            "attributes": {"locale": "en-US", "name": "Red Secrets Plus", "description": "No ads, plus Stealth and Gold app icons"},
            "relationships": {"subscription": rel("subscriptions", sid)}}}))
    # availability
    s, d = call("GET", "/v1/territories", params={"limit": 200}); terr = [t["id"] for t in d.get("data", []) if t["id"] not in EXCLUDE]
    s, d = call("POST", "/v1/subscriptionAvailabilities", {"data": {"type": "subscriptionAvailabilities", "attributes": {"availableInNewTerritories": True},
        "relationships": {"subscription": rel("subscriptions", sid), "availableTerritories": {"data": [{"type": "territories", "id": t} for t in terr]}}}})
    if s != 409: ok(f"subscription availability ({len(terr)} territories)", s, d)
    prices(sid)

def prices(sid):
    s, d = call("GET", f"/v1/subscriptions/{sid}/prices", params={"limit": 200, "include": "territory"})
    have = {x["relationships"]["territory"]["data"]["id"] for x in d.get("data", []) if x.get("relationships", {}).get("territory", {}).get("data")}
    s, d = call("GET", f"/v1/subscriptions/{sid}/pricePoints", params={"filter[territory]": "USA", "limit": 200})
    pp = next((p for p in d.get("data", []) if p["attributes"]["customerPrice"] == "4.99"), None)
    if not pp: print("FAIL $4.99 price point not found", err(s, d)); return
    points = {"USA": pp["id"]}
    url, params = f"/v1/subscriptionPricePoints/{pp['id']}/equalizations", {"limit": 200, "include": "territory"}
    while url:
        s, d = call("GET", url, params=params)
        for p in d.get("data", []):
            t = p["relationships"]["territory"]["data"]["id"]
            if t not in EXCLUDE: points[t] = p["id"]
        nxt = d.get("links", {}).get("next"); url = nxt.replace("https://api.appstoreconnect.apple.com", "") if nxt else None; params = None
    done = fail = 0; first = None
    for t, pid in points.items():
        if t in have: continue
        s, d = call("POST", "/v1/subscriptionPrices", {"data": {"type": "subscriptionPrices", "attributes": {"preserveCurrentPrice": False},
            "relationships": {"subscription": rel("subscriptions", sid), "subscriptionPricePoint": rel("subscriptionPricePoints", pid),
                              "territory": rel("territories", t)}}})
        if s in (200, 201): done += 1
        else:
            fail += 1; first = first or (t, err(s, d))
            if fail >= 3 and done == 0: break
    print(f"{'OK  ' if not fail else 'FAIL'} subscription prices: $4.99 US + equalized; set {done}, already {len(have)}, failed {fail}" + (f" (first: {first})" if first else ""))

def review_shot(png):
    gid = group(); sid = sub(gid) if gid else None
    if not sid: return
    data = pathlib.Path(png).read_bytes()
    s, d = call("GET", f"/v1/subscriptions/{sid}/appStoreReviewScreenshot")
    if d.get("data"): call("DELETE", f"/v1/subscriptionAppStoreReviewScreenshots/{d['data']['id']}")
    s, d = call("POST", "/v1/subscriptionAppStoreReviewScreenshots", {"data": {"type": "subscriptionAppStoreReviewScreenshots",
        "attributes": {"fileName": pathlib.Path(png).name, "fileSize": len(data)}, "relationships": {"subscription": rel("subscriptions", sid)}}})
    if not ok("reserve review screenshot", s, d): return
    sc = d["data"]
    for op in sc["attributes"]["uploadOperations"]:
        h = {x["name"]: x["value"] for x in op["requestHeaders"]}
        requests.request(op["method"], op["url"], headers=h, data=data[op["offset"]:op["offset"] + op["length"]], timeout=120).raise_for_status()
    ok("upload review screenshot (paywall)", *call("PATCH", f"/v1/subscriptionAppStoreReviewScreenshots/{sc['id']}", {"data": {
        "type": "subscriptionAppStoreReviewScreenshots", "id": sc["id"], "attributes": {"uploaded": True, "sourceFileChecksum": hashlib.md5(data).hexdigest()}}}))

def app_price():
    s, d = call("GET", f"/v1/apps/{APP}/appPricePoints", params={"filter[territory]": "USA", "limit": 200})
    pts = d.get("data", [])
    url = d.get("links", {}).get("next")
    while url and not any(p["attributes"]["customerPrice"] == "4.99" for p in pts):
        s, d = call("GET", url.replace("https://api.appstoreconnect.apple.com", "")); pts += d.get("data", []); url = d.get("links", {}).get("next")
    pp = next((p for p in pts if p["attributes"]["customerPrice"] == "4.99"), None)
    if not pp: print("FAIL $4.99 app price point not found", err(s, d)); return
    s, d = call("POST", "/v1/appPriceSchedules", {"data": {"type": "appPriceSchedules", "relationships": {
        "app": rel("apps", APP), "baseTerritory": rel("territories", "USA"), "manualPrices": {"data": [{"type": "appPrices", "id": "${p0}"}]}}},
        "included": [{"type": "appPrices", "id": "${p0}", "attributes": {"startDate": None},
                      "relationships": {"appPricePoint": rel("appPricePoints", pp["id"])}}]})
    ok("app price $4.99 (base USA, other territories equalized by Apple)", s, d)

def version():
    s, d = call("GET", f"/v1/apps/{APP}/appStoreVersions", params={"filter[platform]": "IOS"})
    vs = {x["attributes"]["versionString"]: x["attributes"]["appStoreState"] for x in d.get("data", [])}
    print("versions:", vs)
    if "1.1" in vs: print("OK   1.1 exists"); return
    ok("create version 1.1", *call("POST", "/v1/appStoreVersions", {"data": {"type": "appStoreVersions",
        "attributes": {"platform": "IOS", "versionString": "1.1", "releaseType": "AFTER_APPROVAL"}, "relationships": {"app": rel("apps", APP)}}}))

def status():
    s, d = call("GET", f"/v1/apps/{APP}/subscriptionGroups", params={"include": "subscriptions"})
    for x in d.get("included", []) or []:
        a = x["attributes"]; print("subscription", a.get("productId"), a.get("state"), a.get("subscriptionPeriod"))
    s, d = call("GET", f"/v1/apps/{APP}/appPriceSchedule/manualPrices", params={"include": "appPricePoint", "limit": 5})
    for p in d.get("included", []) or []: print("app price point", p["attributes"].get("customerPrice"))
    s, d = call("GET", f"/v1/apps/{APP}/appStoreVersions"); print({x["attributes"]["versionString"]: x["attributes"]["appStoreState"] for x in d.get("data", [])})

if __name__ == "__main__":
    c = sys.argv[1] if len(sys.argv) > 1 else "status"
    {"subscription": subscription, "app-price": app_price, "version": version, "status": status}.get(c, lambda: review_shot(sys.argv[2]) if c == "review-shot" else print(__doc__))()
