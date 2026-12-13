#!/usr/bin/env python3
"""Byte-reproducible archives for dist/ (QA L2).

usage: repro-archive.py zip|tgz OUT DIR [DIR...]
Entries are named relative to each DIR's parent, written in sorted order, with every timestamp set
to SOURCE_DATE_EPOCH (make-dist.sh sets it to the commit time; not earlier than 1980 for zip), uid/gid
0 and no user names, symlinks kept as links, and permission bits as on disk. gzip carries no name
and mtime 0. The same input tree therefore gives the same bytes on every run and machine.
"""
import gzip, os, stat, sys, tarfile, time, zipfile

def walk(top):
    base = os.path.dirname(os.path.abspath(top))
    out = []
    for r, ds, fs in os.walk(top):
        ds.sort()
        for n in sorted(ds + fs):
            p = os.path.join(r, n)
            out.append((p, os.path.relpath(p, base).replace(os.sep, "/")))
    return out

def main():
    kind, dest, tops = sys.argv[1], sys.argv[2], sys.argv[3:]
    epoch = int(os.environ.get("SOURCE_DATE_EPOCH") or 0)
    items = [x for t in tops for x in walk(t)]
    if kind == "zip":
        dt = time.gmtime(max(epoch, 315532800))[:6]  # zip cannot store dates before 1980
        with zipfile.ZipFile(dest, "w", zipfile.ZIP_DEFLATED) as z:
            for p, a in items:
                st = os.lstat(p)
                if stat.S_ISLNK(st.st_mode):
                    i = zipfile.ZipInfo(a, dt); i.create_system = 3
                    i.external_attr = (stat.S_IFLNK | 0o755) << 16
                    z.writestr(i, os.readlink(p))
                elif stat.S_ISREG(st.st_mode):
                    i = zipfile.ZipInfo(a, dt); i.create_system = 3
                    i.external_attr = (stat.S_IFREG | stat.S_IMODE(st.st_mode)) << 16
                    i.compress_type = zipfile.ZIP_DEFLATED
                    with open(p, "rb") as f:
                        z.writestr(i, f.read())
    elif kind == "tgz":
        with open(dest, "wb") as raw, gzip.GzipFile(filename="", mode="wb", fileobj=raw, mtime=0) as gz, \
                tarfile.open(fileobj=gz, mode="w", format=tarfile.GNU_FORMAT) as t:
            for top in tops:  # the top folder itself, as tar -c would
                base = os.path.dirname(os.path.abspath(top))
                items.insert(0, (top, os.path.relpath(os.path.abspath(top), base)))
            seen = set()
            for p, a in items:
                if a in seen:
                    continue
                seen.add(a)
                ti = t.gettarinfo(p, a)
                ti.mtime, ti.uid, ti.gid, ti.uname, ti.gname = epoch, 0, 0, "", ""
                if ti.isreg():
                    with open(p, "rb") as f:
                        t.addfile(ti, f)
                else:
                    t.addfile(ti)
    else:
        sys.exit("kind must be zip or tgz")

if __name__ == "__main__":
    main()
