#!/usr/bin/env python3
"""Manage the Red-SecretsXAI banner ads (signed feed at https://rs.red-xai.com/ads/feed.json).

  Scripts/ads.py list
  Scripts/ads.py add --id acme --title "Acme Coffee" --subtitle "Fresh roasted daily" \
        --image ~/Downloads/acme-960x160.png --link https://acme.example --monthly 100 \
        --start 2027-01-01 --end 2027-01-31
  Scripts/ads.py extend acme --end 2027-02-28        (renewal)
  Scripts/ads.py remove acme
  Scripts/ads.py deploy                              (signs feed.json and publishes the site)

add/extend/remove re-sign Portal/ads/feed.json and deploy right away unless --no-deploy is given.
Images: 960x160 PNG/JPG (6:1); they are resized, copied to Portal/ads/img/ and served from rs.red-xai.com,
so the app never contacts advertiser servers. Weight = monthly USD (pay more, shown more).
Signing key: .secrets/ads-feed-ed25519.pem (never commit or share it). Never prints secrets."""
import argparse, base64, datetime as dt, json, os, pathlib, re, shutil, subprocess, sys
ROOT = pathlib.Path(__file__).resolve().parent.parent
SRC, OUT, IMG = ROOT / "Ads/ads.json", ROOT / "Portal/ads/feed.json", ROOT / "Portal/ads/img"
KEY = ROOT / ".secrets/ads-feed-ed25519.pem"
BASE = "https://rs.red-xai.com/ads/img/"

def load(): return json.loads(SRC.read_text())
def save(d): SRC.write_text(json.dumps(d, indent=2) + "\n")
def day(s): dt.date.fromisoformat(s); return s

def sign(d):
    from cryptography.hazmat.primitives import serialization
    key = serialization.load_pem_private_key(KEY.read_bytes(), None)
    clean = lambda a: {k: v for k, v in a.items() if not k.startswith("_")}
    payload = {"v": 1, "issued": dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
               "ads": [clean(a) for a in d["ads"]], "house": [clean(a) for a in d["house"]]}
    body = json.dumps(payload, separators=(",", ":"), ensure_ascii=False).encode()
    OUT.parent.mkdir(parents=True, exist_ok=True)
    OUT.write_text(json.dumps({"kid": "ads-1", "payload": base64.b64encode(body).decode(),
                               "sig": base64.b64encode(key.sign(body)).decode()}) + "\n")
    print(f"signed {OUT.relative_to(ROOT)} ({len(payload['ads'])} paid, {len(payload['house'])} house)")

def deploy():
    pub = ROOT / "Portal-public"
    if not (pub / "index.html").exists():
        subprocess.run(["bash", str(ROOT / "Portal-build/build-site.sh")], check=True)
    else:   # fast path: refresh only the hand-written pages and the ads folder
        for f in ("advertise.html", "privacy.html", "support.html", "landing.html", "tools.html", "_headers", "_redirects"):
            shutil.copy2(ROOT / "Portal" / f, pub / f)
        shutil.rmtree(pub / "ads", ignore_errors=True); shutil.copytree(ROOT / "Portal/ads", pub / "ads")
    tok = os.environ.get("CF_API_TOKEN")
    if not tok: sys.exit("CF_API_TOKEN is not set")
    import requests
    acct = os.environ.get("CLOUDFLARE_ACCOUNT_ID") or requests.get("https://api.cloudflare.com/client/v4/accounts",
            headers={"Authorization": f"Bearer {tok}"}, timeout=30).json()["result"][0]["id"]
    env = dict(os.environ, CLOUDFLARE_API_TOKEN=tok, CLOUDFLARE_ACCOUNT_ID=acct, WRANGLER_SEND_METRICS="false")
    wr = pathlib.Path("/workspace/portal-deploy/node_modules/.bin/wrangler")
    cmd = [str(wr)] if wr.exists() else ["npx", "-y", "wrangler"]
    r = subprocess.run(cmd + ["pages", "deploy", str(pub), "--project-name", "red-secrets-portal", "--branch", "main",
                              "--commit-dirty=true"], env=env, capture_output=True, text=True,
                       cwd=str(wr.parent.parent.parent) if wr.exists() else None)
    print("\n".join(l for l in (r.stdout + r.stderr).splitlines() if "pages.dev" in l or "Success" in l or "rror" in l) or r.returncode)
    if r.returncode: sys.exit("deploy failed")
    print("live: https://rs.red-xai.com/ads/feed.json")

def add_image(src, ad_id):
    if src.startswith(BASE): return src
    if src.startswith("http"): sys.exit("--image must be a local file (it is re-hosted on rs.red-xai.com) or a rs.red-xai.com/ads/img URL")
    from PIL import Image, ImageOps
    im = ImageOps.fit(Image.open(os.path.expanduser(src)).convert("RGB"), (960, 160), Image.LANCZOS)
    IMG.mkdir(parents=True, exist_ok=True); name = f"{ad_id}-{dt.date.today():%Y%m%d}.png"
    im.save(IMG / name, optimize=True); return BASE + name

def main():
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sp = p.add_subparsers(dest="cmd", required=True)
    sp.add_parser("list"); sp.add_parser("deploy"); sp.add_parser("sign")
    a = sp.add_parser("add")
    for k in ("id", "title", "image", "link", "start", "end"): a.add_argument("--" + k, required=True)
    a.add_argument("--subtitle", default=""); a.add_argument("--monthly", type=float, required=True)
    a.add_argument("--advertiser", default="", help="private note, not published")
    e = sp.add_parser("extend"); e.add_argument("id"); e.add_argument("--end", required=True); e.add_argument("--monthly", type=float)
    r = sp.add_parser("remove"); r.add_argument("id")
    for x in (a, e, r): x.add_argument("--no-deploy", action="store_true")
    o = p.parse_args(); d = load(); today = dt.date.today().isoformat()

    if o.cmd == "list":
        tot = sum(x["monthly"] for x in d["ads"] if x["start"] <= today <= x["end"])
        for x in d["ads"]:
            on = x["start"] <= today <= x["end"]
            share = f"{100 * x['monthly'] / tot:.0f}% of impressions" if on and tot else "inactive"
            print(f"{x['id']:<20} ${x['monthly']:>7.2f}/mo  {x['start']} → {x['end']}  {share}  {x['title']}")
        if not any(x["start"] <= today <= x["end"] for x in d["ads"]): print("(no active paid ads: house ads are showing)")
        print("house:", ", ".join(x["id"] for x in d["house"])); return
    if o.cmd == "sign": sign(d); return
    if o.cmd == "deploy": sign(d); deploy(); return
    if o.cmd == "add":
        if not re.fullmatch(r"[a-z0-9][a-z0-9-]{1,40}", o.id): sys.exit("--id: lowercase letters, digits, dashes")
        if any(x["id"] == o.id for x in d["ads"] + d["house"]): sys.exit("id already exists")
        if o.monthly < 50: sys.exit("minimum is $50/month")
        if not o.link.startswith("https://"): sys.exit("--link must be https://")
        if day(o.end) < day(o.start): sys.exit("--end is before --start")
        ad = {"id": o.id, "title": o.title[:40], "subtitle": o.subtitle[:60], "image": add_image(o.image, o.id), "link": o.link,
              "monthly": o.monthly, "start": o.start, "end": o.end}
        if o.advertiser: ad["_advertiser"] = o.advertiser
        d["ads"].append(ad); print("added", o.id)
    elif o.cmd == "extend":
        x = next((x for x in d["ads"] if x["id"] == o.id), None) or sys.exit("no such ad")
        x["end"] = day(o.end); x.update({"monthly": o.monthly} if o.monthly else {}); print("extended", o.id, "to", o.end)
    elif o.cmd == "remove":
        n = len(d["ads"]); d["ads"] = [x for x in d["ads"] if x["id"] != o.id]
        if len(d["ads"]) == n: sys.exit("no such paid ad (house ads are edited in Ads/ads.json)")
        print("removed", o.id)
    save(d); sign(d)
    if not o.no_deploy: deploy()

if __name__ == "__main__": main()
