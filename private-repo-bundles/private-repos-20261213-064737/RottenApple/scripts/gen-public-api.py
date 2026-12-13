#!/usr/bin/env python3
"""Regenerates the route index in docs/PUBLIC_API.md from racore/*.go (between the GENERATED markers).
--check exits 1 if the file is out of date (scripts/ci.sh runs it)."""
import glob, re, sys, os
root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
AUTH = {"pub": "public", "ses": "session", "key": "API key", "prin": "session or key (scoped)", "opt": "optional sign-in",
        "own": "owner session", "HandleFunc": "see code"}
pat = re.compile(r'\b([a-zA-Z]+)\("((?:GET|POST|PUT|DELETE|PATCH) (/[^"]*))"(?:\s*\+\s*"([^"]*)")?')
rows = {}
for f in sorted(glob.glob(os.path.join(root, "racore", "*.go"))):
    if f.endswith("_test.go"):
        continue
    src = open(f).read()
    base = re.search(r'base := "([^"]+)"', src)
    for m in pat.finditer(src):
        helper, route = m.group(1), m.group(2)
        auth = AUTH.get(helper)
        if auth is None:
            continue
        if helper == "HandleFunc":
            line = src[m.start(): src.find("\n", m.start())]
            auth = "optional sign-in" if "withOptionalPrincipal" in line else ("public" if "healthz" in line else "see code")
        rows[route] = (auth, os.path.basename(f))
    # routes built from a base variable: ses("GET "+base+"/x")
    if base:
        for m in re.finditer(r'\b(ses|pub|prin|key)\("((?:GET|POST|PUT|DELETE|PATCH)) "\+base\+"([^"]*)"', src):
            rows[m.group(2) + " " + base.group(1) + m.group(3)] = (AUTH[m.group(1)], os.path.basename(f))
lines = ["| Route | Auth | Source |", "|---|---|---|"]
for r in sorted(rows, key=lambda x: (x.split(" ", 1)[1], x)):
    a, f = rows[r]
    lines.append(f"| `{r}` | {a} | `racore/{f}` |")
table = "\n".join(lines)
doc = os.path.join(root, "docs", "PUBLIC_API.md")
text = open(doc).read()
start, end = "<!-- GENERATED:routes -->", "<!-- /GENERATED:routes -->"
new = text[: text.index(start) + len(start)] + "\n" + table + "\n" + text[text.index(end):]
if "--check" in sys.argv:
    if new != text:
        print("docs/PUBLIC_API.md is out of date: run scripts/gen-public-api.py")
        sys.exit(1)
    sys.exit(0)
open(doc, "w").write(new)
print(f"{len(rows)} routes")
