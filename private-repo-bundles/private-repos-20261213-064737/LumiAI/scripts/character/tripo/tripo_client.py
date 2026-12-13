"""Minimal Tripo v2 openapi client. Key from env TRIPO_API_KEY (never printed)."""
import json, os, sys, time, urllib.request
API = "https://api.tripo3d.ai/v2/openapi"
H = {"Authorization": "Bearer " + os.environ["TRIPO_API_KEY"], "Content-Type": "application/json"}

def call(method, path, body=None):
    req = urllib.request.Request(API + path, method=method, headers=H, data=json.dumps(body).encode() if body else None)
    try:
        return json.load(urllib.request.urlopen(req, timeout=60))
    except urllib.error.HTTPError as e:
        return {"http": e.code, "body": e.read().decode()[:800]}

def submit(body):
    r = call("POST", "/task", body)
    print("submit", body.get("type"), r.get("code"), r.get("data", r))
    return r.get("data", {}).get("task_id")

def wait(tid, every=10, limit=1800):
    t0 = time.time()
    while time.time() - t0 < limit:
        d = call("GET", f"/task/{tid}").get("data", {})
        st = d.get("status")
        if st in ("success", "failed", "banned", "expired", "cancelled", "unknown"):
            return d
        time.sleep(every)
    return {"status": "timeout"}

def download(d, prefix):
    out = d.get("output", {})
    files = []
    for k, v in out.items():
        if isinstance(v, str) and v.startswith("http"):
            ext = v.split("?")[0].rsplit(".", 1)[-1][:5]
            fn = f"{prefix}_{k}.{ext}"
            urllib.request.urlretrieve(v, fn)
            files.append(fn)
    return files

def balance():
    return call("GET", "/user/balance").get("data")

if __name__ == "__main__":
    body = json.load(open(sys.argv[1])); prefix = sys.argv[2]
    b0 = balance(); tid = submit(body)
    if not tid: sys.exit(1)
    open(prefix + ".task", "w").write(tid)
    d = wait(tid)
    print("status", d.get("status"), "files", download(d, prefix) if d.get("status") == "success" else d)
    print("balance", b0, "->", balance())
