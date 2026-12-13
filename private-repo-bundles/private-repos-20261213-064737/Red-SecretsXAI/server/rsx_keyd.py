#!/usr/bin/env python3
"""rsx-keyd: rotating server-key store for Red-SecretsXAI RSX2.
Store: $RSX_KEYDIR (default /opt/rsx-keyd/keys), 0700 dir, files vNNNNNNNN.key = 32 raw bytes, 0600.
Usage (root):  rsx_keyd.py rotate | list | revoke N | wipe --yes
Forced-command entry (SSH): rsx_keyd.py serve   (reads $SSH_ORIGINAL_COMMAND: "get" | "get N")
Response: "RSX-KEY 1 <N> <64 hex>\n" on stdout, or "ERR <reason>\n" + exit 1.
"""
import os, sys, re, time, fcntl

KEYDIR = os.environ.get("RSX_KEYDIR", "/opt/rsx-keyd/keys")
STATEDIR = os.environ.get("RSX_STATEDIR", "/opt/rsx-keyd/state")
LOGFILE = os.environ.get("RSX_LOGFILE", "/var/log/rsx-keyd/audit.log")
RATE_MAX = int(os.environ.get("RSX_RATE_MAX", "30"))
RATE_WINDOW = int(os.environ.get("RSX_RATE_WINDOW", "60"))
_NAME = re.compile(r"^v(\d{8})\.key$")

def _path(d, n): return os.path.join(d, "v%08d.key" % n)

def versions(d=None):
    d = d or KEYDIR
    if not os.path.isdir(d): return []
    return sorted(int(m.group(1)) for m in map(_NAME.match, os.listdir(d)) if m)

def _ensure_dir(d):
    os.makedirs(d, mode=0o700, exist_ok=True)
    os.chmod(d, 0o700)

def rotate(d=None):
    d = d or KEYDIR; _ensure_dir(d)
    with open(os.path.join(d, ".lock"), "w") as lk:
        fcntl.flock(lk, fcntl.LOCK_EX)
        vs = versions(d); n = (vs[-1] + 1) if vs else 1
        fd = os.open(_path(d, n), os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        try: os.write(fd, os.urandom(32)); os.fsync(fd)
        finally: os.close(fd)
    return n

def _shred(p):
    try:
        with open(p, "r+b") as f: f.write(os.urandom(32)); f.flush(); os.fsync(f.fileno())
    except OSError: pass
    os.unlink(p)

def revoke(n, d=None):
    d = d or KEYDIR; p = _path(d, n)
    if not os.path.exists(p): raise KeyError("no such version")
    _shred(p)

def wipe(d=None):
    d = d or KEYDIR
    for n in versions(d): _shred(_path(d, n))

def read_key(n, d=None):
    with open(_path(d or KEYDIR, n), "rb") as k: b = k.read()
    if len(b) != 32: raise ValueError("corrupt key file")
    return b

def handle(cmd, d=None):
    """Pure request logic. Returns (exit_code, response_line)."""
    d = d or KEYDIR
    parts = (cmd or "").split()
    if not parts or parts[0] != "get" or len(parts) > 2:
        return 1, "ERR bad command"
    vs = versions(d)
    if not vs: return 1, "ERR no keys"
    if len(parts) == 1:
        n = vs[-1]
    else:
        if not parts[1].isdigit(): return 1, "ERR bad key_id"
        n = int(parts[1])
        if n not in vs: return 1, "ERR unknown or revoked"
    return 0, "RSX-KEY 1 %d %s" % (n, read_key(n, d).hex())

def _log(msg):
    try:
        with open(LOGFILE, "a") as f:
            f.write("%d %s %s\n" % (int(time.time()), os.environ.get("SSH_CLIENT", "-"), msg))
    except OSError:
        pass

def _rate_ok(client):
    _ensure_dir(STATEDIR)
    path = os.path.join(STATEDIR, "rate.%s" % client.replace(" ", "_").replace("/", "_")[:64])
    now = time.time()
    try:
        with open(path, "a+") as f:
            fcntl.flock(f, fcntl.LOCK_EX)
            f.seek(0)
            stamps = [float(x) for x in f.read().split() if x]
            stamps = [t for t in stamps if now - t < RATE_WINDOW]
            if len(stamps) >= RATE_MAX: return False
            stamps.append(now)
            f.seek(0); f.truncate(); f.write(" ".join("%.3f" % t for t in stamps))
    except OSError:
        return False  # fail closed (review M3)
    return True

def serve():
    cmd = os.environ.get("SSH_ORIGINAL_COMMAND", "")
    client = (os.environ.get("SSH_CLIENT") or "local").split()[0]
    if not _rate_ok(client):
        _log("RATE %r" % cmd); print("ERR rate limited"); return 1
    code, line = handle(cmd)
    _log("%s -> %s" % (cmd, line.split()[0] if line else "?"))
    print(line); return code

def main(argv=None):
    argv = list(argv or sys.argv[1:])
    if not argv: print(__doc__); return 2
    a = argv[0]
    if a == "rotate":
        n = rotate(); print("rotated to v%d" % n); return 0
    if a == "list":
        print(" ".join(str(v) for v in versions()) or "(empty)"); return 0
    if a == "revoke" and len(argv) == 2 and argv[1].isdigit():
        revoke(int(argv[1])); print("revoked v%s" % argv[1]); return 0
    if a == "wipe" and argv[1:] == ["--yes"]:
        wipe(); print("wiped"); return 0
    if a == "serve":
        return serve()
    if a == "get" or (a == "get" ):
        # allow local testing: rsx_keyd.py get [N]
        code, line = handle(" ".join(argv)); print(line); return code
    # also accept bare "get N" as argv for convenience
    if a.isdigit() or a == "get":
        code, line = handle(" ".join(["get"] + ([a] if a.isdigit() else argv[1:]))); print(line); return code
    print(__doc__); return 2

if __name__ == "__main__":
    sys.exit(main())
