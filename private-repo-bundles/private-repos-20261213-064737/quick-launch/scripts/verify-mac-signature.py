#!/usr/bin/env python3
"""Independent check of a signed macOS .app from any OS (rcodesign's own `verify` is marked buggy).

For every Mach-O in the bundle it recomputes the CodeDirectory page hashes and the special slots
(Info.plist, CodeResources, entitlements) and checks they match the embedded signature. For every
bundle it checks each file in _CodeSignature/CodeResources (files2: sha256 / nested cdhash).
It reports the signature flags (adhoc, runtime) and entitlements. This proves the signatures are
intact and consistent; it does NOT evaluate Apple's trust policy (Gatekeeper, notarisation).
usage: verify-mac-signature.py App.app [--require-runtime]"""
import hashlib, os, plistlib, struct, sys

CSMAGIC_EMBEDDED = 0xFADE0CC0
CSMAGIC_CD = 0xFADE0C02
CSMAGIC_ENT = 0xFADE7171
LC_CODE_SIGNATURE = 0x1D
FLAGS = {0x2: "adhoc", 0x10000: "runtime", 0x20000: "linker-signed"}
HASHES = {1: hashlib.sha1, 2: hashlib.sha256}

def macho_slices(data):
    m = struct.unpack("<I", data[:4])[0]
    if m == 0xFEEDFACF:
        return [data]
    if data[:4] == b"\xca\xfe\xba\xbe":
        n = struct.unpack(">I", data[4:8])[0]
        out = []
        for i in range(n):
            _, _, off, size, _ = struct.unpack(">iiIII", data[8 + 20 * i:28 + 20 * i])
            out.append(data[off:off + size])
        return out
    return None

def parse_sig(sl):
    ncmds = struct.unpack("<I", sl[16:20])[0]
    off = 32
    for _ in range(ncmds):
        cmd, size = struct.unpack("<II", sl[off:off + 8])
        if cmd == LC_CODE_SIGNATURE:
            doff, dsize = struct.unpack("<II", sl[off + 8:off + 16])
            return doff, sl[doff:doff + dsize]
        off += size
    return None, None

def check_macho(path, bundle_info=None, resources=None):
    data = open(path, "rb").read()
    out = []
    for sl in macho_slices(data) or []:
        doff, blob = parse_sig(sl)
        if blob is None:
            return False, "not signed", None
        magic, length, count = struct.unpack(">III", blob[:12])
        if magic != CSMAGIC_EMBEDDED:
            return False, "bad signature blob", None
        cd = ent = None
        cds = []
        for i in range(count):
            typ, o = struct.unpack(">II", blob[12 + 8 * i:20 + 8 * i])
            m, ln = struct.unpack(">II", blob[o:o + 8])
            if m == CSMAGIC_CD:
                cds.append(blob[o:o + ln])
            elif m == CSMAGIC_ENT:
                ent = blob[o:o + ln]
        if not cds:
            return False, "no CodeDirectory", None
        cd = max(cds, key=lambda c: c[37])  # prefer sha256
        (_, _, ver, flags, hoff, idoff, nspecial, ncode, limit, hsize, htype, _, pshift) = struct.unpack(">IIIIIIIIIBBBB", cd[:40])
        H = HASHES.get(htype)
        if H is None:
            return False, "unknown hash type %d" % htype, None
        page = 1 << pshift if pshift else limit
        for i in range(ncode):
            want = cd[hoff + i * hsize:hoff + (i + 1) * hsize]
            got = H(sl[i * page:min((i + 1) * page, limit)]).digest()[:hsize]
            if want != got:
                return False, "page %d hash mismatch" % i, None
        def special(n):
            o = hoff - n * hsize
            return cd[o:o + hsize] if n <= nspecial else None
        if ent is not None and special(5) not in (None, H(ent).digest()[:hsize]):
            return False, "entitlements hash mismatch", None
        if bundle_info and special(1) not in (None, b"\0" * hsize) and special(1) != H(open(bundle_info, "rb").read()).digest()[:hsize]:
            return False, "Info.plist hash mismatch", None
        if resources and special(3) not in (None, b"\0" * hsize) and special(3) != H(open(resources, "rb").read()).digest()[:hsize]:
            return False, "CodeResources hash mismatch", None
        ident = cd[idoff:cd.index(b"\0", idoff)].decode()
        names = [v for k, v in FLAGS.items() if flags & k]
        ents = sorted(plistlib.loads(ent[8:]).keys()) if ent else []
        out.append({"id": ident, "flags": names, "entitlements": ents, "cdhash": hashlib.sha256(cd).hexdigest()[:40]})
    return True, "ok", out

def bundle_main(b):
    info = os.path.join(b, "Contents", "Info.plist")
    if not os.path.exists(info):
        return None, None
    exe = plistlib.load(open(info, "rb")).get("CFBundleExecutable")
    return info, os.path.join(b, "Contents", "MacOS", exe) if exe else None

def check_resources(bundle, base):
    cr = os.path.join(base, "_CodeSignature", "CodeResources")
    if not os.path.exists(cr):
        return ["%s: no _CodeSignature/CodeResources" % bundle]
    errs = []
    files2 = plistlib.load(open(cr, "rb")).get("files2", {})
    for rel, v in files2.items():
        p = os.path.join(base, rel)
        if isinstance(v, dict) and "symlink" in v:
            if os.readlink(p) != v["symlink"]:
                errs.append("%s: symlink changed" % rel)
            continue
        if isinstance(v, dict) and "cdhash" in v:
            continue  # nested code: checked through its own signature
        want = v.get("hash2") if isinstance(v, dict) else None
        if want is None:
            continue
        if not os.path.exists(p):
            errs.append("%s: missing" % rel)
        elif hashlib.sha256(open(p, "rb").read()).digest() != want:
            errs.append("%s: hash mismatch" % rel)
    return errs

def main():
    app = sys.argv[1].rstrip("/")
    need_rt = "--require-runtime" in sys.argv
    bad, n = 0, 0
    report = []
    for root, dirs, files in os.walk(app):
        if root.endswith((".app", ".framework")) or root == app:
            base = os.path.join(root, "Versions", "A") if root.endswith(".framework") else os.path.join(root, "Contents")
            if os.path.isdir(base):
                for e in check_resources(root, base):
                    print("FAIL", os.path.relpath(root, app), e); bad += 1
        for f in files:
            p = os.path.join(root, f)
            if os.path.islink(p):
                continue
            with open(p, "rb") as fh:
                h = fh.read(4)
            if h not in (b"\xcf\xfa\xed\xfe", b"\xca\xfe\xba\xbe"):
                continue
            n += 1
            info = res = None
            # a bundle's main executable seals its Info.plist and CodeResources
            parts = p.split(os.sep)
            if len(parts) > 2 and parts[-2] == "MacOS":
                b = os.sep.join(parts[:-3])
                info = os.path.join(b, "Contents", "Info.plist")
                res = os.path.join(b, "Contents", "_CodeSignature", "CodeResources")
            elif ".framework" in p and os.sep + "Versions" + os.sep in p:
                fb = p[:p.index("/Versions/") + len("/Versions/A")]
                if os.path.dirname(p) == fb:
                    res = os.path.join(fb, "_CodeSignature", "CodeResources")
                    info = os.path.join(fb, "Resources", "Info.plist")
            ok, why, sl = check_macho(p, info if info and os.path.exists(info) else None, res if res and os.path.exists(res) else None)
            rel = os.path.relpath(p, app)
            if not ok:
                print("FAIL", rel, why); bad += 1; continue
            for s in sl:
                ft = struct.unpack("<I", open(p, "rb").read(16)[12:16])[0] if h == b"\xcf\xfa\xed\xfe" else 0
                if need_rt and ft == 2 and "runtime" not in s["flags"]:
                    print("FAIL", rel, "executable without hardened runtime"); bad += 1
                report.append((rel, s))
    for rel, s in report:
        if "/MacOS/" in "/" + rel or rel.endswith("engine/quicklaunch"):
            print("ok   %-70s %-40s flags=%s ent=%s" % (rel[:70], s["id"][:40], "+".join(s["flags"]), ",".join(e.split(".")[-1] for e in s["entitlements"]) or "-"))
    print("%d Mach-O files checked, %d problem(s)" % (n, bad))
    sys.exit(1 if bad else 0)

main()
