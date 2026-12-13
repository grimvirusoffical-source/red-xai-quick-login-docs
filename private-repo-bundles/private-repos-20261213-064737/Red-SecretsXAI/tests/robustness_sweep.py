#!/usr/bin/env python3
"""Robustness sweep for the visual carrier, PUBLIC API ONLY:
    encode_image(blob, path=None, ...) -> png bytes ; decode_image(png bytes) -> bytes
Random ciphertext-like blobs are encoded, perturbed losslessly (PNG, no JPEG) and decoded.
Usage: python3 tests/robustness_sweep.py [--trials N] [--sizes 64,1024,16384] [--out FILE]
"""
from __future__ import annotations
import argparse, importlib, io, os, sys, time, types
import numpy as np
from PIL import Image, ImageFilter

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
__all__ = ["load_api", "PERTS", "SCREENSHOT", "PRINT", "PERT_SETS", "run_sweep", "to_markdown",
           "p_noise", "p_blur", "p_crop", "p_pad", "p_shift", "p_resize", "p_chain", "p_rotate", "p_gamma"]


def load_api():
    """(encode_image, decode_image, source) from the current package; no work at import time."""
    if ROOT not in sys.path:
        sys.path.insert(0, ROOT)
    try:
        from redsecretsxai import encode_image, decode_image
        return encode_image, decode_image, "redsecretsxai"
    except ImportError as e:  # package __init__ broken by an unrelated module: load image layer alone
        pkg = types.ModuleType("redsecretsxai")
        pkg.__path__ = [os.path.join(ROOT, "redsecretsxai")]
        sys.modules["redsecretsxai"] = pkg
        m = importlib.import_module("redsecretsxai._image")
        return m.encode_image, m.decode_image, "redsecretsxai._image (package import failed: %s)" % e


def to_arr(png):
    return np.asarray(Image.open(io.BytesIO(png)).convert("RGB"))


def to_png(a):
    b = io.BytesIO()
    Image.fromarray(np.clip(np.rint(a), 0, 255).astype(np.uint8), "RGB").save(b, "PNG")
    return b.getvalue()


def p_noise(s):
    def f(a, rng):
        return a.astype(np.float32) + rng.normal(0, s, a.shape)
    return f


def p_blur(s):
    def f(a, rng):
        return np.asarray(Image.fromarray(a).filter(ImageFilter.GaussianBlur(s)))
    return f


def p_crop(k):  # remove k px from right+bottom
    return lambda a, rng: a[:-k, :-k]


def p_pad(k):   # add k px (edge replicate) right+bottom
    return lambda a, rng: np.pad(a, ((0, k), (0, k), (0, 0)), mode="edge")


def p_shift(dy, dx):  # translate content by 1px keeping size (edge replicate)
    def f(a, rng):
        p = np.pad(a, ((1, 1), (1, 1), (0, 0)), mode="edge")
        return p[1 - dy:1 - dy + a.shape[0], 1 - dx:1 - dx + a.shape[1]]
    return f


PERTS = [("none", "-", lambda a, r: a)]
PERTS += [("gauss noise", "sigma=%g" % s, p_noise(s)) for s in (0.5, 1, 2, 3, 5, 8)]
PERTS += [("gauss blur", "radius=%g" % s, p_blur(s)) for s in (0.3, 0.5, 0.8, 1.0, 1.5)]
PERTS += [("crop", "-%dpx r+b" % k, p_crop(k)) for k in (1, 2)]
PERTS += [("pad", "+%dpx r+b" % k, p_pad(k)) for k in (1, 2)]
PERTS += [("shift", "dx=1", p_shift(0, 1)), ("shift", "dy=1", p_shift(1, 0)),
          ("shift", "dx=dy=1", p_shift(1, 1))]


def p_resize(f, resample):
    def g(a, rng):
        im = Image.fromarray(a); w, h = im.size
        return np.asarray(im.resize((max(1, round(w * f)), max(1, round(h * f))), resample))
    return g


def p_chain(*fs):
    def g(a, rng):
        for f in fs:
            a = np.clip(np.rint(np.asarray(f(a, rng), np.float32)), 0, 255).astype(np.uint8)
        return a
    return g


def p_rotate(deg):
    return lambda a, rng: np.asarray(Image.fromarray(a).rotate(deg, Image.BICUBIC, expand=False, fillcolor=(0, 0, 0)))


def p_gamma(gm):
    return lambda a, rng: 255.0 * (a.astype(np.float32) / 255.0) ** gm


SCREENSHOT = [("none", "-", lambda a, r: a),
              ("resize nearest", "x2 (HiDPI)", p_resize(2, Image.NEAREST)),
              ("resize bilinear", "x2", p_resize(2, Image.BILINEAR)),
              ("resize bicubic", "x1.25", p_resize(1.25, Image.BICUBIC)),
              ("resize bicubic", "x0.8", p_resize(0.8, Image.BICUBIC)),
              ("gamma", "0.9 (colour mgmt)", p_gamma(0.9)),
              ("gamma+noise", "1.1, sigma=1", p_chain(p_gamma(1.1), p_noise(1)))]
PRINT = [("none", "-", lambda a, r: a),
         ("blur+noise", "r=1.5, sigma=5", p_chain(p_blur(1.5), p_noise(5))),
         ("rotate", "0.5 deg", p_rotate(0.5)),
         ("scale+blur", "x1.1 bicubic, r=1", p_chain(p_resize(1.1, Image.BICUBIC), p_blur(1.0))),
         ("print-scan sim", "rot 0.3, r=1.2, sigma=4, gamma 1.2", p_chain(p_rotate(0.3), p_blur(1.2), p_noise(4), p_gamma(1.2)))]


PERT_SETS = {"default": PERTS, "screenshot": SCREENSHOT, "print": PRINT}


def run_sweep(sizes=(64, 1024, 16384), trials=3, perts="default", encode_kwargs=None,
              api=None, seed=2026, progress=None):
    """Run the sweep and return a results dict (no printing, no files).

    perts: name in PERT_SETS or a list of (name, param, fn(arr_uint8, rng) -> arr).
    api: optional (encode_image, decode_image) pair; defaults to load_api().
    Returns {"source", "sizes", "trials", "encode_kwargs", "perts": [(name, param)],
             "timing": {size: (h, w, png_bytes, enc_s_median, dec_s_median)},
             "results": {(name, param, size): ["ok"|"fail"|"WRONG", ...]}}.
    """
    if api is None:
        enc0, dec, src = load_api()
    else:
        (enc0, dec), src = api, "caller-supplied"
    kw = dict(encode_kwargs or {})
    plist = PERT_SETS[perts] if isinstance(perts, str) else list(perts)
    rng = np.random.default_rng(seed)
    timing, res = {}, {}
    for n in sizes:
        te, td, dims, plen = [], [], None, 0
        for _ in range(trials):
            blob = b"RSX2" + os.urandom(n - 4) if n > 4 else os.urandom(n)
            t0 = time.perf_counter(); png = enc0(blob, **kw); te.append(time.perf_counter() - t0)
            arr = to_arr(png); dims = arr.shape[:2]; plen = len(png)
            t0 = time.perf_counter(); ok = dec(png) == blob; td.append(time.perf_counter() - t0)
            if not ok:
                raise AssertionError("clean round-trip failed")
            for name, par, f in plist:
                try:
                    r = "ok" if dec(to_png(f(arr, rng))) == blob else "WRONG"
                except ValueError:
                    r = "fail"
                res.setdefault((name, par, n), []).append(r)
        timing[n] = (dims[0], dims[1], plen, float(np.median(te)), float(np.median(td)))
        if progress:
            progress(n)
    return {"source": src, "sizes": list(sizes), "trials": trials, "encode_kwargs": kw,
            "perts": [(a, b) for a, b, _ in plist], "timing": timing, "results": res}


def to_markdown(r, title="Robustness sweep results (Red-XAI team)", cmd=None):
    sizes = r["sizes"]
    L = ["# " + title, "",
         "Generated %s%s. Encode kwargs: %s." % (time.strftime("%Y-%m-%d %H:%M %Z"),
                                                (" by `%s`" % cmd) if cmd else "", r["encode_kwargs"] or "defaults"),
         "API: %s. Blobs: random bytes. Pass = exact bytes back; 'WRONG' = silent wrong output (should never happen)." % r["source"], "",
         "## Timing (median of %d, encode includes self-verify)" % r["trials"], "",
         "| payload | image px | PNG bytes | encode s | decode s |", "|---|---|---|---|---|"]
    for n, (h, w, pl, e, d) in r["timing"].items():
        L.append("| %d B | %dx%d | %d | %.3f | %.3f |" % (n, w, h, pl, e, d))
    L += ["", "## Pass rate (ok/trials)", "",
          "| perturbation | param | " + " | ".join("%d B" % n for n in sizes) + " |", "|---|---|" + "---|" * len(sizes)]
    for name, par in r["perts"]:
        cells = []
        for n in sizes:
            v = r["results"][(name, par, n)]
            c = "%d/%d" % (v.count("ok"), len(v))
            if "WRONG" in v:
                c += " (%d WRONG)" % v.count("WRONG")
            cells.append(c)
        L.append("| %s | %s | %s |" % (name, par, " | ".join(cells)))
    return "\n".join(L) + "\n"


def main(argv=None):
    ap = argparse.ArgumentParser()
    ap.add_argument("--trials", type=int, default=3)
    ap.add_argument("--sizes", default="64,1024,16384")
    ap.add_argument("--out", default=None)
    ap.add_argument("--module", type=int, default=None)
    ap.add_argument("--bits", type=int, default=None)
    ap.add_argument("--perts", choices=sorted(PERT_SETS), default="default")
    a = ap.parse_args(argv)
    kw = {k: v for k, v in (("module", a.module), ("bits", a.bits)) if v is not None}
    r = run_sweep([int(x) for x in a.sizes.split(",")], a.trials, a.perts, kw,
                  progress=lambda n: print("size %d done" % n, file=sys.stderr))
    txt = to_markdown(r, cmd="python3 tests/robustness_sweep.py --trials %d --sizes %s --perts %s" % (a.trials, a.sizes, a.perts))
    print(txt)
    if a.out:
        with open(a.out, "w") as f:
            f.write(txt)


if __name__ == "__main__":
    main()
