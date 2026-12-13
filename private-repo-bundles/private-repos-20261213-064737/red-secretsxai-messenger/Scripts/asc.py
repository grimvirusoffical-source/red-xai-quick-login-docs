#!/usr/bin/env python3
"""Tiny App Store Connect API client. Reads .secrets/asc.env + AuthKey_<id>.p8 (or ASC_* env). Never prints secrets."""
import json, os, sys, time, pathlib
import jwt, requests
ROOT = pathlib.Path(__file__).resolve().parent.parent
def env():
    e = dict(os.environ)
    f = ROOT / ".secrets/asc.env"
    if f.exists():
        for line in f.read_text().splitlines():
            if "=" in line and not line.startswith("#"):
                k, v = line.split("=", 1); e.setdefault(k.strip(), v.strip().strip('"\''))
    return e
E = env()
KID, ISS = E["ASC_KEY_ID"], E["ASC_ISSUER_ID"]
KEY = pathlib.Path(E.get("ASC_KEY_PATH") or ROOT / f".secrets/AuthKey_{KID}.p8").read_text()
def token():
    now = int(time.time())
    return jwt.encode({"iss": ISS, "iat": now, "exp": now + 1100, "aud": "appstoreconnect-v1"}, KEY,
                      algorithm="ES256", headers={"kid": KID, "typ": "JWT"})
BASE = "https://api.appstoreconnect.apple.com"
def call(method, path, body=None, params=None):
    for attempt in range(5):
        try:
            r = requests.request(method, BASE + path, headers={"Authorization": "Bearer " + token(), "Content-Type": "application/json"},
                                 json=body, params=params, timeout=60)
            break
        except requests.exceptions.RequestException:
            if attempt == 4: raise
            time.sleep(2 * (attempt + 1))
    try: data = r.json()
    except Exception: data = {}
    return r.status_code, data
if __name__ == "__main__":
    m, p = sys.argv[1], sys.argv[2]
    body = json.loads(sys.argv[3]) if len(sys.argv) > 3 and sys.argv[3] else None
    s, d = call(m, p, body)
    print(s); print(json.dumps(d, indent=1)[:6000])
