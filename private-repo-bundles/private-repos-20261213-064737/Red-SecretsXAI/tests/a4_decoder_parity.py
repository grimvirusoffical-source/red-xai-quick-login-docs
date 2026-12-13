"""Decoder parity: C++ rsxi_decode_image vs Python decode_image (FROZEN v2.2).

Criterion: identical decoded bytes and identical success/failure classification.
Hard requirement: CPP_ACCEPT_PY_REJECT == 0 (C++ never returns output Python rejects).
Usage: PYTHONPATH=. python3 tests/a4_decoder_parity.py [--n N] [--lib core/build-image/librsx_image.so]
"""
import argparse, ctypes, io, os, sys, time
import numpy as np
from PIL import Image, ImageFilter
from redsecretsxai import _image as I


def load_lib(path):
    L = ctypes.CDLL(path)
    L.rsxi_decode_image.argtypes = [ctypes.c_char_p, ctypes.c_size_t, ctypes.POINTER(ctypes.c_void_p), ctypes.POINTER(ctypes.c_size_t)]
    L.rsxi_free.argtypes = [ctypes.c_void_p]
    return L


def cpp_decode(L, png):
    p, n = ctypes.c_void_p(), ctypes.c_size_t()
    rc = L.rsxi_decode_image(png, len(png), ctypes.byref(p), ctypes.byref(n))
    if rc:
        return None, rc
    out = ctypes.string_at(p, n.value); L.rsxi_free(p)
    return out, 0


def py_decode(png):
    try:
        return I.decode_image(png)
    except ValueError:
        return None


def py_decode_chain(png):          # same scope as the C++ port (no damage_recover stage)
    try:
        return I._geom_chain(I._load(png))
    except ValueError:
        return None


def to_png(a):
    b = io.BytesIO(); Image.fromarray(a).save(b, "PNG"); return b.getvalue()


def perturb(png, kind, rng):
    a = np.asarray(Image.open(io.BytesIO(png)).convert("RGB"))
    if kind == "clean": return png
    if kind.startswith("noise"):
        s = float(kind[5:]); return to_png(np.clip(a + rng.normal(0, s, a.shape), 0, 255).round().astype(np.uint8))
    if kind.startswith("blur"):
        return to_png(np.asarray(Image.fromarray(a).filter(ImageFilter.GaussianBlur(float(kind[4:])))))
    if kind == "crop3": return to_png(a[3:, 2:-1].copy())
    if kind == "pad5": return to_png(np.pad(a, ((5, 0), (0, 5), (0, 0)), constant_values=255))
    if kind == "shift1": return to_png(np.roll(a, 1, axis=1))
    if kind == "rot90": return to_png(np.ascontiguousarray(np.rot90(a, 1)))
    if kind == "rot270": return to_png(np.ascontiguousarray(np.rot90(a, 3)))
    if kind == "scale0.95":
        h, w = a.shape[:2]; return to_png(np.asarray(Image.fromarray(a).resize((round(w * .95), round(h * .95)), Image.BICUBIC)))
    if kind == "scale1.05":
        h, w = a.shape[:2]; return to_png(np.asarray(Image.fromarray(a).resize((round(w * 1.05), round(h * 1.05)), Image.BICUBIC)))
    if kind == "bitflip":
        b = bytearray(a.tobytes()); 
        for i in rng.integers(0, len(b), 200): b[i] ^= 0xFF
        return to_png(np.frombuffer(bytes(b), np.uint8).reshape(a.shape))
    if kind == "foreign": return to_png(rng.integers(0, 256, a.shape, dtype=np.uint8))
    if kind == "trunc": return png[: len(png) // 2]
    raise ValueError(kind)


KINDS = ["clean", "noise4", "noise8", "noise14", "blur0.6", "blur1.2", "crop3", "pad5", "shift1",
         "rot90", "rot270", "scale0.95", "scale1.05", "bitflip", "foreign", "trunc"]


def main():
    ap = argparse.ArgumentParser(); ap.add_argument("--n", type=int, default=3)
    ap.add_argument("--lib", default="core/build-image/librsx_image.so"); ap.add_argument("--kinds", default=",".join(KINDS)); ap.add_argument("--configs", default=""); ap.add_argument("--seed0", type=int, default=0)
    a = ap.parse_args(); L = load_lib(a.lib)
    cnt = dict(both_ok_equal=0, both_ok_DIFFERENT=0, both_fail=0, py_ok_cpp_fail=0, CPP_ACCEPT_PY_REJECT=0,
               chain_ok_cpp_fail=0, cpp_ok_chain_fail=0)
    tp = tc = 0.0; per = {}
    configs = [(64, 5, 2, {}), (1024, 5, 2, {}), (300, 4, 1, {}), (300, 6, 3, {}), (4096, 5, 2, {}),
               (500, 5, 2, {"procedural_bg": True}), (500, 5, 2, {"chromatic": True}),
               (500, 4, 2, {"chromatic": True, "procedural_bg": True}), (200, 5, 2, {"chaff": False, "skeleton": False})]
    if a.configs: configs = [configs[int(i)] for i in a.configs.split(",")]
    for seed in range(a.seed0, a.seed0 + a.n):
        for size, m, bits, kw in configs:
            rng = np.random.default_rng(1000 * seed + size + m)
            blob = rng.integers(0, 256, size, dtype=np.uint8).tobytes()
            png0 = I.encode_image(blob, module=m, bits=bits, deterministic=True, seed=bytes(rng.integers(0, 256, 16, dtype=np.uint8)), **kw)
            for kind in a.kinds.split(","):
                png = perturb(png0, kind, rng)
                t = time.perf_counter(); pr = py_decode(png); tp += time.perf_counter() - t
                pch = py_decode_chain(png) if pr is None else pr
                t = time.perf_counter(); cr, rc = cpp_decode(L, png); tc += time.perf_counter() - t
                k = per.setdefault(kind, [0, 0, 0])
                k[0] += pr is not None; k[1] += cr is not None; k[2] += 1
                if pr is not None and cr is not None:
                    cnt["both_ok_equal" if pr == cr else "both_ok_DIFFERENT"] += 1
                elif pr is None and cr is None: cnt["both_fail"] += 1
                elif pr is not None: cnt["py_ok_cpp_fail"] += 1; print("py_ok_cpp_fail", seed, size, m, bits, kw, kind, rc, file=sys.stderr)
                else: cnt["CPP_ACCEPT_PY_REJECT"] += 1; print("CPP_ACCEPT_PY_REJECT", seed, size, m, bits, kw, kind, file=sys.stderr)
                if (pch is not None) != (cr is not None):
                    cnt["chain_ok_cpp_fail" if pch is not None else "cpp_ok_chain_fail"] += 1
    tot = sum(v for k, v in cnt.items() if not k.startswith("chain") and not k.startswith("cpp_ok_chain"))
    print("cases", tot); [print(f"{k:22s} {v}") for k, v in cnt.items()]
    print("per-kind (py_ok, cpp_ok, n):", {k: tuple(v) for k, v in per.items()})
    print(f"decode time total: python {tp:.2f}s  c++ {tc:.2f}s  speedup {tp / max(tc, 1e-9):.1f}x")
    return 1 if cnt["CPP_ACCEPT_PY_REJECT"] or cnt["both_ok_DIFFERENT"] else 0


if __name__ == "__main__":
    sys.exit(main())
