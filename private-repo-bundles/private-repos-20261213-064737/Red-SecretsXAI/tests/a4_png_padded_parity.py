"""Fixed-size PNG writer parity: C++ rsxi_png_write_padded vs reference _image._to_png.
Checks per case: decoded RGB identical (Pillow), IDAT length identical (== ceiling), file length identical,
single IDAT, and identical rejections (over-ceiling content). Deflate bytes are NOT compared (zlib builds differ).
Usage: PYTHONPATH=. python3 tests/a4_png_padded_parity.py [--bands 0,1,2,3] [--lib core/build-image/librsx_image.so]
"""
import argparse, ctypes, io, struct, sys, time
import numpy as np
from PIL import Image
from redsecretsxai import _image as I


def chunks(png):
    out, i = [], 8
    while i < len(png):
        n = struct.unpack(">I", png[i:i + 4])[0]; out.append((png[i + 4:i + 8], n)); i += 12 + n
    return out


def cpp_write(L, a, carrier=True):
    p, n = ctypes.c_void_p(), ctypes.c_size_t()
    rc = L.rsxi_png_write_padded(np.ascontiguousarray(a).tobytes(), a.shape[1], a.shape[0], int(carrier), ctypes.byref(p), ctypes.byref(n))
    if rc: return None, rc
    b = ctypes.string_at(p, n.value); L.rsxi_free(p); return b, 0


def main():
    ap = argparse.ArgumentParser(); ap.add_argument("--bands", default="0,1,2,3"); ap.add_argument("--lib", default="core/build-image/librsx_image.so")
    a = ap.parse_args(); L = ctypes.CDLL(a.lib)
    L.rsxi_png_write_padded.argtypes = [ctypes.c_char_p, ctypes.c_uint32, ctypes.c_uint32, ctypes.c_int, ctypes.POINTER(ctypes.c_void_p), ctypes.POINTER(ctypes.c_size_t)]
    L.rsxi_free.argtypes = [ctypes.c_void_p]
    L.rsxi_idat_ceiling.restype = ctypes.c_uint64
    zl = L.rsxi_png_zlib_enabled(); print("C++ build: RSX_IMAGE_ZLIB=%s" % ("ON" if zl else "OFF"))
    bad = 0; rng = np.random.default_rng(9)
    def case(name, arr, carrier=True):
        nonlocal bad
        try: py = I._to_png(arr, carrier); pye = None
        except ValueError as e: py, pye = None, str(e)
        t = time.perf_counter(); cb, rc = cpp_write(L, arr, carrier); tc = time.perf_counter() - t
        if not zl and py is not None and cb is None and rc == -102 and carrier and arr.shape[0] == arr.shape[1] and arr.shape[0] in I.IDAT_CEILING:
            # stored mode: raw + block overhead always exceeds a compressed-size band ceiling (checked arithmetically)
            ok = 2 + arr.shape[0] * (arr.shape[1] * 3 + 1) > L.rsxi_idat_ceiling(arr.shape[1], arr.shape[0], 1)
            print("%-34s %s  stored mode: band carrier -> RSXI_E_NEEDS_ZLIB (expected)" % (name, "PASS" if ok else "FAIL")); bad += not ok; return
        if py is None or cb is None:
            ok = py is None and cb is None and (rc == -101 or (not zl and rc == -102))
            print("%-34s %s  py=%s  cpp_rc=%d" % (name, "PASS" if ok else "FAIL", "reject" if py is None else "ok", rc)); bad += not ok; return
        pc, cc = chunks(py), chunks(cb)
        pix = np.array_equal(np.asarray(Image.open(io.BytesIO(cb)).convert("RGB")), arr) and np.array_equal(np.asarray(Image.open(io.BytesIO(py)).convert("RGB")), arr)
        ok = pix and [c[0] for c in cc] == [b"IHDR", b"IDAT", b"IEND"] and pc == cc and len(py) == len(cb) and cc[1][1] == L.rsxi_idat_ceiling(arr.shape[1], arr.shape[0], int(carrier)) and (py == cb or not zl)
        print("%-34s %s  file=%d B  IDAT=%d B  pixels=%s  same_bytes=%s  c++ write %.3fs" % (name, "PASS" if ok else "FAIL", len(cb), cc[1][1], pix, py == cb, tc)); bad += not ok
    for band in map(int, a.bands.split(",")):
        n = I.band_total_size(band); png = I.encode_image(rng.integers(0, 256, n, dtype=np.uint8).tobytes(), deterministic=True, require_band=True)
        arr = I._load(png); case("band%d carrier %dx%d" % (band, arr.shape[1], arr.shape[0]), arr)
        case("band%d random pixels (over ceiling)" % band, rng.integers(0, 256, arr.shape, dtype=np.uint8))
    case("non-band 300x200 random", rng.integers(0, 256, (200, 300, 3), dtype=np.uint8))
    case("non-band 265x265 carrier=False", rng.integers(0, 256, (265, 265, 3), dtype=np.uint8), carrier=False)
    case("flat 415x415", np.full((415, 415, 3), 150, np.uint8))
    print("failures:", bad); return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
