#!/usr/bin/env python3
# env-set.py FILE: reads KEY=VALUE lines on stdin, replaces/adds them in FILE (root 0600, atomic). Prints key names only.
import os, sys, tempfile, re
path = sys.argv[1]
new = {}
for line in sys.stdin.read().splitlines():
    if not line.strip(): continue
    k, sep, v = line.partition("=")
    if not sep or not re.fullmatch(r"[A-Z][A-Z0-9_]*", k) or not v or "\n" in v:
        sys.exit("bad line for key %r" % k)
    new[k] = v
old = open(path).read().splitlines() if os.path.exists(path) else []
out = [l for l in old if l.partition("=")[0] not in new]
out += ["%s=%s" % kv for kv in new.items()]
fd, tmp = tempfile.mkstemp(dir=os.path.dirname(path)); os.fchmod(fd, 0o600)
with os.fdopen(fd, "w") as f: f.write("\n".join(out) + "\n")
os.chown(tmp, 0, 0); os.replace(tmp, path)
print("set:", " ".join(sorted(new)))
