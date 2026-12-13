#!/usr/bin/env python3
"""Failure-injection lab: corrupt RSX3 / PNG / KXAI; expect fail-closed."""
from __future__ import annotations
import argparse, json, os, sys, tempfile, ctypes, struct
from pathlib import Path
from ctypes import c_int, c_uint8, c_size_t, c_char_p, POINTER, byref

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
sys.path.insert(0, str(ROOT / "tests" / "round4"))
import rsx_ctypes as R

OUT = Path(__file__).parent / "results"
OUT.mkdir(exist_ok=True)

def setup(lib):
    lib.rsx_session_open.argtypes = [POINTER(c_uint8), c_size_t, c_char_p, POINTER(c_int)]
    lib.rsx_session_open.restype = ctypes.c_void_p
    lib.rsx_session_close.argtypes = [ctypes.c_void_p]
    lib.rsx_seal3.argtypes = [ctypes.c_void_p, POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t,
                              POINTER(POINTER(c_uint8)), POINTER(c_size_t)]
    lib.rsx_seal3.restype = c_int
    lib.rsx_open3.argtypes = lib.rsx_seal3.argtypes
    lib.rsx_open3.restype = c_int

def seal_blob(lib, s, pt: bytes) -> bytes:
    out = POINTER(c_uint8)(); ol = c_size_t()
    pt_b = (c_uint8 * max(len(pt), 1)).from_buffer_copy(pt if pt else b"\x00")
    rc = lib.rsx_seal3(s, None, 0, pt_b, len(pt), byref(out), byref(ol))
    assert rc == 0, rc
    blob = ctypes.string_at(out, ol.value)
    lib.rsx_free(out)
    return blob

def try_open(lib, s, blob: bytes):
    o2 = POINTER(c_uint8)(); o2l = c_size_t()
    rc = lib.rsx_open3(s, None, 0, (c_uint8 * len(blob)).from_buffer_copy(blob), len(blob), byref(o2), byref(o2l))
    if o2 and rc == 0:
        lib.rsx_free(o2)
    return rc

def run():
    os.environ["RSX_ARGON2_M_KIB"] = "32"
    os.environ["RSX_ARGON2_T"] = "1"
    os.environ["RSX_ARGON2_P"] = "1"
    setup(R.lib)
    lib = R.lib
    d = tempfile.mkdtemp(); km = os.path.join(d, "k.kxai").encode()
    err = c_int(0); pw = b"fail-lab"; pwb = (c_uint8 * len(pw)).from_buffer_copy(pw)
    s = lib.rsx_session_open(pwb, len(pw), km, byref(err))
    assert s, err.value
    pt = os.urandom(4000)
    clean = seal_blob(lib, s, pt)
    cases = []
    # bit flip mid
    b = bytearray(clean); mid = len(b) // 2; b[mid] ^= 0x01
    cases.append(("bitflip_mid", try_open(lib, s, bytes(b)) != 0))
    # truncate
    cases.append(("truncate_16", try_open(lib, s, clean[:-16]) != 0))
    # trailing garbage
    cases.append(("trailing_byte", try_open(lib, s, clean + b"\x00") != 0))
    # ver downgrade
    b = bytearray(clean); b[4] = 3
    cases.append(("ver3_downgrade", try_open(lib, s, bytes(b)) != 0))
    # magic smash
    b = bytearray(clean); b[0:4] = b"RSX2"
    cases.append(("bad_magic", try_open(lib, s, bytes(b)) != 0))
    # empty
    cases.append(("empty", try_open(lib, s, b"") != 0))
    lib.rsx_session_close(s)
    rows = [{"case": n, "rejected": ok} for n, ok in cases]
    path = OUT / "failure_summary.json"
    path.write_text(json.dumps({"results": rows, "all_rejected": all(c[1] for c in cases)}, indent=2))
    for n, ok in cases:
        print("%s\t%s" % (n, "REJECT" if ok else "LEAK"))
    print("all_rejected", all(c[1] for c in cases))
    return all(c[1] for c in cases)

if __name__ == "__main__":
    sys.exit(0 if run() else 1)
