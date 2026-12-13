#!/usr/bin/env python3
"""Atomically install a native library: copy to a temp file in the target's
directory, then os.replace() it into place. The new file gets a new inode, so
processes that already have the old library mapped keep their pages intact.

usage: install_native.py SRC DST [SRC DST ...]
"""
import os, shutil, sys, tempfile

def install(src, dst):
    d = os.path.dirname(os.path.abspath(dst))
    os.makedirs(d, exist_ok=True)
    fd, tmp = tempfile.mkstemp(prefix=".tmp-", dir=d)
    os.close(fd)
    try:
        shutil.copy2(src, tmp)
        os.replace(tmp, dst)
    except BaseException:
        try: os.unlink(tmp)
        except OSError: pass
        raise

if __name__ == "__main__":
    a = sys.argv[1:]
    if not a or len(a) % 2:
        sys.exit(__doc__)
    for s, d in zip(a[::2], a[1::2]):
        install(s, d)
