#!/usr/bin/env python3
"""Per-stage timing dashboard (Argon2 / seal3 / open3 / image encode-decode)."""
from __future__ import annotations
import json, os, sys, time, tempfile, ctypes
from pathlib import Path
from ctypes import c_int, c_uint8, c_size_t, c_char_p, POINTER, byref

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
sys.path.insert(0, str(ROOT / "tests" / "round4"))
import rsx_ctypes as R
from redsecretsxai import _image as img

OUT = Path(__file__).parent / "dashboard.json"

def timed(fn):
    t0 = time.perf_counter()
    r = fn()
    return r, (time.perf_counter() - t0) * 1000.0

def main():
    os.environ.setdefault("RSX_ARGON2_M_KIB", "32")
    os.environ.setdefault("RSX_ARGON2_T", "1")
    os.environ.setdefault("RSX_ARGON2_P", "1")
    lib = R.lib
    lib.rsx_session_open.argtypes = [POINTER(c_uint8), c_size_t, c_char_p, POINTER(c_int)]
    lib.rsx_session_open.restype = ctypes.c_void_p
    lib.rsx_session_close.argtypes = [ctypes.c_void_p]
    lib.rsx_seal3.argtypes = [ctypes.c_void_p, POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t,
                              POINTER(POINTER(c_uint8)), POINTER(c_size_t)]
    lib.rsx_seal3.restype = c_int
    lib.rsx_open3.argtypes = lib.rsx_seal3.argtypes
    lib.rsx_open3.restype = c_int

    d = tempfile.mkdtemp(); km = os.path.join(d, "k.kxai").encode()
    err = c_int(0); pw = b"perf"; pwb = (c_uint8 * 4).from_buffer_copy(pw)
    stages = {}
    s, ms = timed(lambda: lib.rsx_session_open(pwb, 4, km, byref(err)))
    stages["session_open_argon2_ms"] = round(ms, 3)
    assert s, err.value
    sizes = [0, 1024, 65536, 200000]
    for n in sizes:
        pt = os.urandom(n) if n else b""
        def seal():
            out = POINTER(c_uint8)(); ol = c_size_t()
            pt_b = (c_uint8 * max(n, 1)).from_buffer_copy(pt if pt else b"\x00")
            rc = lib.rsx_seal3(s, None, 0, pt_b, n, byref(out), byref(ol))
            assert rc == 0
            blob = ctypes.string_at(out, ol.value); lib.rsx_free(out)
            return blob
        blob, ms = timed(seal)
        stages["seal3_%d_ms" % n] = round(ms, 3)
        def open_():
            o2 = POINTER(c_uint8)(); o2l = c_size_t()
            rc = lib.rsx_open3(s, None, 0, (c_uint8 * len(blob)).from_buffer_copy(blob), len(blob), byref(o2), byref(o2l))
            assert rc == 0 and o2l.value == n
            if o2: lib.rsx_free(o2)
        _, ms = timed(open_)
        stages["open3_%d_ms" % n] = round(ms, 3)
    lib.rsx_session_close(s)

    payload = b"perf-diag-" + os.urandom(32)
    def enc():
        return img.encode_image(payload, None, module=6, noise=10, verify=True)
    png, ms = timed(enc)
    stages["image_encode_ms"] = round(ms, 3)
    def dec():
        return img.decode_image(png)
    got, ms = timed(dec)
    stages["image_decode_ms"] = round(ms, 3)
    assert got == payload

    OUT.write_text(json.dumps({"stages_ms": stages, "note": "low Argon2 for lab; not production cost"}, indent=2))
    print(json.dumps(stages, indent=2))
    print("wrote", OUT)

if __name__ == "__main__":
    main()
