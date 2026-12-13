#!/usr/bin/env python3
"""App Store listing for Red-SecretsXAI via the App Store Connect API. Never prints secrets or contact details.
Usage: asc-appstore.py metadata | screenshots <dir> | attach <buildNumber> | submit | status"""
import sys, os, json, hashlib, pathlib, requests
sys.path.insert(0, os.path.dirname(__file__))
from asc import call
ROOT = pathlib.Path(__file__).resolve().parent.parent
M = json.loads((ROOT / "AppStore/metadata.json").read_text())
APP = "6845204878"

def err(s, d): e = (d.get("errors") or [{}])[0]; return f"{s} {e.get('code')} {e.get('detail','')[:300]}"
def ok(label, s, d, want=(200, 201, 204)):
    print(("OK  " if s in want else "FAIL") + " " + label + ("" if s in want else " -> " + err(s, d))); return s in want
def one(path, **p):
    s, d = call("GET", path, params=p or None); data = d.get("data")
    return data[0] if isinstance(data, list) and data else (data if isinstance(data, dict) else None)

def ids():
    info = [x for x in call("GET", f"/v1/apps/{APP}/appInfos")[1]["data"] if x["attributes"]["state"] != "READY_FOR_DISTRIBUTION"][0]
    ver = [x for x in call("GET", f"/v1/apps/{APP}/appStoreVersions", params={"filter[platform]": "IOS"})[1]["data"]
           if x["attributes"]["appVersionState"] in ("PREPARE_FOR_SUBMISSION", "DEVELOPER_REJECTED", "REJECTED", "METADATA_REJECTED")][0]
    return info["id"], ver["id"]

def metadata():
    I, V = ids()
    loc = one(f"/v1/appInfos/{I}/appInfoLocalizations", **{"filter[locale]": "en-US"})
    ok("app info en-US (name, subtitle, privacy URL)", *call("PATCH", f"/v1/appInfoLocalizations/{loc['id']}", {"data": {"type": "appInfoLocalizations", "id": loc["id"],
        "attributes": {"name": M["name"], "subtitle": M["subtitle"], "privacyPolicyUrl": M["privacyPolicyUrl"]}}}))
    ok("categories Utilities / Social Networking", *call("PATCH", f"/v1/appInfos/{I}", {"data": {"type": "appInfos", "id": I, "relationships": {
        "primaryCategory": {"data": {"type": "appCategories", "id": "UTILITIES"}},
        "secondaryCategory": {"data": {"type": "appCategories", "id": "SOCIAL_NETWORKING"}}}}}))
    ok("content rights: no third-party content", *call("PATCH", f"/v1/apps/{APP}", {"data": {"type": "apps", "id": APP,
        "attributes": {"contentRightsDeclaration": "DOES_NOT_USE_THIRD_PARTY_CONTENT"}}}))
    vl = one(f"/v1/appStoreVersions/{V}/appStoreVersionLocalizations", **{"filter[locale]": "en-US"})
    ok("version en-US (description, keywords, promo, support/marketing URL)", *call("PATCH", f"/v1/appStoreVersionLocalizations/{vl['id']}", {"data": {
        "type": "appStoreVersionLocalizations", "id": vl["id"], "attributes": {k: M[k] for k in ("description", "keywords", "promotionalText", "supportUrl", "marketingUrl")}}}))
    ok("version copyright + release after approval", *call("PATCH", f"/v1/appStoreVersions/{V}", {"data": {"type": "appStoreVersions", "id": V,
        "attributes": {"copyright": M["copyright"], "releaseType": "AFTER_APPROVAL"}}}))
    age()
    review(V)
    pricing()

def age():
    I, _ = ids()
    a = one(f"/v1/appInfos/{I}/ageRatingDeclaration")
    none = ["alcoholTobaccoOrDrugUseOrReferences", "contests", "gamblingSimulated", "gunsOrOtherWeapons", "horrorOrFearThemes", "matureOrSuggestiveThemes",
            "medicalOrTreatmentInformation", "profanityOrCrudeHumor", "sexualContentGraphicAndNudity", "sexualContentOrNudity", "violenceCartoonOrFantasy",
            "violenceRealistic", "violenceRealisticProlongedGraphicOrSadistic"]
    attrs = {k: "NONE" for k in none}
    attrs.update({"gambling": False, "lootBox": False, "unrestrictedWebAccess": False, "advertising": False, "ageAssurance": False,
                  "parentalControls": False, "healthOrWellnessTopics": False, "userGeneratedContent": False, "messagingAndChat": True,
                  "socialMedia": False, "sharedLocation": False, "datingAndRelationships": False})
    for _ in range(6):
        s, d = call("PATCH", f"/v1/ageRatingDeclarations/{a['id']}", {"data": {"type": "ageRatingDeclarations", "id": a["id"], "attributes": attrs}})
        if s == 200: break
        e = (d.get("errors") or [{}])[0]; ptr = (e.get("source") or {}).get("pointer", ""); key = ptr.rsplit("/", 1)[-1]
        if key in attrs:   # wrong type for this field: flip bool <-> enum, or drop unknown
            v = attrs.pop(key)
            if "not a valid" in e.get("detail", "") or "type" in e.get("detail", "").lower():
                attrs[key] = (v == "NONE") and False or ("NONE" if v is False else v)
            print("  adjust", key, e.get("detail", "")[:120]); continue
        break
    ok("age rating questionnaire", s, d)
    s, d = call("GET", f"/v1/appInfos/{I}"); print("  rating now:", d["data"]["attributes"].get("appStoreAgeRating"))

def review(V):
    b = call("GET", f"/v1/apps/{APP}/betaAppReviewDetail")[1]["data"]["attributes"]
    attrs = {k: b[k] for k in ("contactFirstName", "contactLastName", "contactPhone", "contactEmail")}
    attrs.update({"demoAccountRequired": False, "notes": M["reviewNotes"]})
    s, d = call("GET", f"/v1/appStoreVersions/{V}/appStoreReviewDetail")
    if s == 200 and d.get("data"):
        rid = d["data"]["id"]; s, d = call("PATCH", f"/v1/appStoreReviewDetails/{rid}", {"data": {"type": "appStoreReviewDetails", "id": rid, "attributes": attrs}})
    else:
        s, d = call("POST", "/v1/appStoreReviewDetails", {"data": {"type": "appStoreReviewDetails", "attributes": attrs,
               "relationships": {"appStoreVersion": {"data": {"type": "appStoreVersions", "id": V}}}}})
    ok("App Review contact (copied from beta review) + notes, no demo account", s, d)

def pricing():
    s, d = call("GET", f"/v1/apps/{APP}/appPricePoints", params={"filter[territory]": "USA", "limit": 200})
    free = [p for p in d.get("data", []) if float(p["attributes"]["customerPrice"]) == 0.0]
    if not free: print("FAIL free price point not found", err(s, d)); return
    s, d = call("POST", "/v1/appPriceSchedules", {"data": {"type": "appPriceSchedules", "relationships": {
        "app": {"data": {"type": "apps", "id": APP}}, "baseTerritory": {"data": {"type": "territories", "id": "USA"}},
        "manualPrices": {"data": [{"type": "appPrices", "id": "${p0}"}]}}},
        "included": [{"type": "appPrices", "id": "${p0}", "attributes": {"startDate": None}, "relationships": {
            "appPricePoint": {"data": {"type": "appPricePoints", "id": free[0]["id"]}}}}]})
    ok("price: Free (base USA)", s, d)
    s, d = call("GET", "/v1/territories", params={"limit": 200}); terr = [t["id"] for t in d.get("data", [])]
    inc = [{"type": "territoryAvailabilities", "id": f"${{t{i}}}", "attributes": {"available": True},
            "relationships": {"territory": {"data": {"type": "territories", "id": t}}}} for i, t in enumerate(terr)]
    s, d = call("POST", "/v2/appAvailabilities", {"data": {"type": "appAvailabilities", "attributes": {"availableInNewTerritories": True},
        "relationships": {"app": {"data": {"type": "apps", "id": APP}},
                          "territoryAvailabilities": {"data": [{"type": "territoryAvailabilities", "id": x["id"]} for x in inc]}}}, "included": inc})
    if s == 409: print("OK   availability already set"); return
    ok(f"availability: all {len(terr)} territories + new ones", s, d)

def attach(num):
    _, V = ids()
    b = one("/v1/builds", **{"filter[app]": APP, "filter[version]": str(num), "filter[processingState]": "VALID"})
    if not b: print("FAIL build", num, "not VALID"); return
    print("  build", num, "usesNonExemptEncryption =", b["attributes"].get("usesNonExemptEncryption"))
    ok(f"attach build {num}", *call("PATCH", f"/v1/appStoreVersions/{V}/relationships/build", {"data": {"type": "builds", "id": b["id"]}}))

TYPES = {"iphone69": "APP_IPHONE_67", "ipad13": "APP_IPAD_PRO_3GEN_129",
         "imessage/iphone69": "IMESSAGE_APP_IPHONE_67", "imessage/ipad13": "IMESSAGE_APP_IPAD_PRO_3GEN_129"}
def screenshots(folder):
    _, V = ids()
    vl = one(f"/v1/appStoreVersions/{V}/appStoreVersionLocalizations", **{"filter[locale]": "en-US"})
    sets = {x["attributes"]["screenshotDisplayType"]: x["id"] for x in call("GET", f"/v1/appStoreVersionLocalizations/{vl['id']}/appScreenshotSets")[1].get("data", [])}
    for prefix, typ in TYPES.items():
        files = sorted(pathlib.Path(folder).glob(prefix + "-[0-9]-*.png"))
        if not files: continue
        if typ in sets:   # replace what's there
            for sc in call("GET", f"/v1/appScreenshotSets/{sets[typ]}/appScreenshots")[1].get("data", []): call("DELETE", f"/v1/appScreenshots/{sc['id']}")
            sid = sets[typ]
        else:
            s, d = call("POST", "/v1/appScreenshotSets", {"data": {"type": "appScreenshotSets", "attributes": {"screenshotDisplayType": typ},
                   "relationships": {"appStoreVersionLocalization": {"data": {"type": "appStoreVersionLocalizations", "id": vl["id"]}}}}})
            if not ok("screenshot set " + typ, s, d): continue
            sid = d["data"]["id"]
        for f in files:
            data = f.read_bytes()
            s, d = call("POST", "/v1/appScreenshots", {"data": {"type": "appScreenshots", "attributes": {"fileName": f.name, "fileSize": len(data)},
                   "relationships": {"appScreenshotSet": {"data": {"type": "appScreenshotSets", "id": sid}}}}})
            if not ok("reserve " + f.name, s, d): continue
            sc = d["data"]
            for op in sc["attributes"]["uploadOperations"]:
                h = {x["name"]: x["value"] for x in op["requestHeaders"]}
                r = requests.request(op["method"], op["url"], headers=h, data=data[op["offset"]:op["offset"] + op["length"]], timeout=120); r.raise_for_status()
            ok("upload " + f.name, *call("PATCH", f"/v1/appScreenshots/{sc['id']}", {"data": {"type": "appScreenshots", "id": sc["id"],
               "attributes": {"uploaded": True, "sourceFileChecksum": hashlib.md5(data).hexdigest()}}}))

def submit():
    _, V = ids()
    s, d = call("GET", f"/v1/apps/{APP}/reviewSubmissions", params={"filter[state]": "READY_FOR_REVIEW,WAITING_FOR_REVIEW,IN_REVIEW,UNRESOLVED_ISSUES"})
    sub = (d.get("data") or [None])[0]
    if not sub:
        s, d = call("POST", "/v1/reviewSubmissions", {"data": {"type": "reviewSubmissions", "attributes": {"platform": "IOS"},
               "relationships": {"app": {"data": {"type": "apps", "id": APP}}}}})
        if not ok("create review submission", s, d): return
        sub = d["data"]
    items = call("GET", f"/v1/reviewSubmissions/{sub['id']}/items")[1].get("data", [])
    if not items:
        s, d = call("POST", "/v1/reviewSubmissionItems", {"data": {"type": "reviewSubmissionItems", "relationships": {
            "reviewSubmission": {"data": {"type": "reviewSubmissions", "id": sub["id"]}},
            "appStoreVersion": {"data": {"type": "appStoreVersions", "id": V}}}}})
        if not ok("add version 1.0 to submission", s, d):
            for e in d.get("errors", []): print("   -", e.get("code"), e.get("detail", "")[:400]);
            for e in d.get("errors", []):
                for x in (e.get("meta") or {}).get("associatedErrors", {}).values():
                    for y in x: print("     *", y.get("code"), y.get("detail", "")[:300])
            return
    s, d = call("PATCH", f"/v1/reviewSubmissions/{sub['id']}", {"data": {"type": "reviewSubmissions", "id": sub["id"], "attributes": {"submitted": True}}})
    ok("submit for App Review", s, d)
    if s not in (200, 201):
        for e in d.get("errors", []): print("   -", e.get("code"), e.get("detail", "")[:400])

def status():
    _, V = ids()
    print("version:", call("GET", f"/v1/appStoreVersions/{V}")[1]["data"]["attributes"]["appVersionState"])
    for x in call("GET", f"/v1/apps/{APP}/reviewSubmissions")[1].get("data", []): print("submission", x["id"], x["attributes"].get("state"))

if __name__ == "__main__":
    c = sys.argv[1]
    {"metadata": metadata, "age": age, "pricing": pricing, "status": status, "submit": submit}.get(c, lambda: None)() if c not in ("attach", "screenshots") else \
        (attach(sys.argv[2]) if c == "attach" else screenshots(sys.argv[2]))
