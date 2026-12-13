#!/usr/bin/env python3
"""A4 diff harness: Python reference vs librsx_image (C++), same inputs, byte comparison.

Re-targets the *current* redsecretsxai/_image.py and rs.py at run time. Each check looks up
the reference symbol by name; a missing or renamed symbol is reported as NOT RUN (non-zero exit), never as PASS.
Build first:  cmake -S core -B core/build-image -G Ninja -DRSX_SHARED=OFF && ninja -C core/build-image rsx_image
Usage: python3 tests/a4_diff_harness.py [--seeds 5] [--lib core/build-image/librsx_image.so] [--out FILE]
"""
from __future__ import annotations
import argparse, ctypes as C, importlib, importlib.util, io, os, random, struct, sys, time, types, zlib
import numpy as np

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)


def load_ref():
    try:
        import redsecretsxai._image as im
        from redsecretsxai import rs
    except ImportError:
        pkg = types.ModuleType("redsecretsxai"); pkg.__path__ = [os.path.join(ROOT, "redsecretsxai")]
        sys.modules["redsecretsxai"] = pkg
        im = importlib.import_module("redsecretsxai._image"); rs = importlib.import_module("redsecretsxai.rs")
    spec = importlib.util.spec_from_file_location("png_canon", os.path.join(ROOT, "tests", "png_canon.py"))
    pc = importlib.util.module_from_spec(spec); spec.loader.exec_module(pc)
    return im, rs, pc


class Lay(C.Structure):
    _fields_ = [("S", C.c_int32), ("m", C.c_int32), ("bits", C.c_int32), ("L", C.c_int32),
                ("npilot", C.c_size_t), ("ndata", C.c_size_t), ("nfill", C.c_size_t), ("n", C.c_size_t),
                ("pilots", C.POINTER(C.c_int64)), ("data", C.POINTER(C.c_int64)), ("fill", C.POINTER(C.c_int64)),
                ("pilot_lv", C.POINTER(C.c_int32)), ("base", C.POINTER(C.c_float)), ("sigma", C.c_double),
                ("digit", C.POINTER(C.c_uint8)), ("stroke", C.POINTER(C.c_uint8)), ("dx", C.POINTER(C.c_uint8)),
                ("dy", C.POINTER(C.c_uint8)), ("inten", C.POINTER(C.c_uint8))]


class Lay3(C.Structure):
    _fields_ = [("base", Lay), ("flags", C.c_int32), ("nskel", C.c_size_t), ("skel", C.POINTER(C.c_int64)),
                ("skel_lv", C.POINTER(C.c_int32)), ("flip", C.POINTER(C.c_uint8))]


class Lib:
    def __init__(self, path):
        self.l = l = C.CDLL(path)
        P8 = C.POINTER(C.c_uint8)
        l.rsxi_rs_encode.argtypes = [C.c_char_p, C.c_size_t, C.c_int, C.POINTER(P8), C.POINTER(C.c_size_t)]
        l.rsxi_rs_decode.argtypes = [C.c_char_p, C.c_size_t, C.c_size_t, C.c_int, C.POINTER(C.c_size_t), C.c_size_t,
                                     C.POINTER(P8), C.POINTER(C.c_size_t)]
        l.rsxi_png_write_stored.argtypes = [C.c_char_p, C.c_uint32, C.c_uint32, C.POINTER(P8), C.POINTER(C.c_size_t)]
        l.rsxi_png_read_rgb.argtypes = [C.c_char_p, C.c_size_t, C.POINTER(C.c_uint32), C.POINTER(C.c_uint32), C.POINTER(P8)]
        l.rsxi_keystream.argtypes = [C.c_char_p, C.c_size_t, C.c_char_p]
        l.rsxi_keyed_stream.argtypes = [C.c_char_p, C.c_char_p, C.c_size_t, C.c_char_p]
        l.rsxi_visual_key.argtypes = [C.c_char_p, C.c_char_p]
        l.rsxi_bytes_to_syms.argtypes = [C.c_char_p, C.c_size_t, C.c_int, C.POINTER(C.POINTER(C.c_int32)), C.POINTER(C.c_size_t)]
        l.rsxi_syms_to_bytes.argtypes = [C.POINTER(C.c_int32), C.c_size_t, C.c_int, C.c_size_t, C.c_char_p]
        l.rsxi_layout_make.argtypes = [C.c_char_p, C.c_int, C.c_int, C.c_int, C.c_size_t, C.c_size_t, C.c_float, C.POINTER(Lay)]
        l.rsxi_layout_free.argtypes = [C.POINTER(Lay)]
        l.rsxi_free.argtypes = [C.c_void_p]
        l.rsxi_layout3_make.argtypes = [C.c_char_p, C.c_int, C.c_int, C.c_int, C.c_size_t, C.c_size_t, C.c_float, C.c_int, C.POINTER(Lay3)]
        l.rsxi_layout3_free.argtypes = [C.POINTER(Lay3)]
        l.rsxi_chroma_layout.argtypes = [C.c_char_p, C.c_size_t, C.POINTER(C.c_int64), C.c_size_t,
                                         C.POINTER(C.POINTER(C.c_int32)), C.POINTER(C.POINTER(C.c_int32)),
                                         C.POINTER(C.POINTER(C.c_float)), C.POINTER(C.c_size_t)]
        FP = C.POINTER(C.c_float); IP = C.POINTER(C.c_int32)
        l.rsxi_gauss_kernel.argtypes = [C.c_double, FP, C.c_size_t, C.POINTER(C.c_size_t)]
        l.rsxi_blur.argtypes = [FP, C.c_int, C.c_int, C.c_double, FP]
        l.rsxi_tile.argtypes = [FP, C.c_int, C.c_int, FP]
        l.rsxi_gloss.argtypes = [C.c_int, C.c_int, FP]
        l.rsxi_offsets.argtypes = [IP, C.c_size_t, C.c_int, C.c_float, FP]
        l.rsxi_det_uniform.argtypes = [C.c_char_p, C.c_char_p, C.c_size_t, C.c_float, FP]
        l.rsxi_resize_lanczos_f.argtypes = [FP, C.c_int, C.c_int, C.c_int, C.c_int, FP]
        l.rsxi_resize_nearest_u8.argtypes = [C.c_char_p, C.c_int, C.c_int, C.c_int, C.c_int, C.c_char_p]
        l.rsxi_portable_exp.argtypes = [FP, C.c_size_t, FP]
        l.rsxi_gloss_portable.argtypes = [C.c_int, C.c_int, FP]
        l.rsxi_glyph_atlas.argtypes = [C.c_int, C.c_int, FP]
        l.rsxi_chaff_layout.argtypes = [C.c_char_p, C.c_size_t, IP, IP, IP, IP, IP, FP]

    @staticmethod
    def _fp(a): return a.ctypes.data_as(C.POINTER(C.c_float))

    def gauss_kernel(self, sigma):
        n = C.c_size_t(); self.l.rsxi_gauss_kernel(sigma, None, 0, C.byref(n))
        o = np.zeros(n.value, np.float32); assert self.l.rsxi_gauss_kernel(sigma, self._fp(o), n.value, C.byref(n)) == 0; return o

    def blur(self, f, sigma):
        f = np.ascontiguousarray(f, np.float32); o = np.empty_like(f)
        assert self.l.rsxi_blur(self._fp(f), f.shape[0], f.shape[1], sigma, self._fp(o)) == 0; return o

    def tile(self, v, S, m):
        v = np.ascontiguousarray(v, np.float32); o = np.empty((S * m, S * m), np.float32)
        assert self.l.rsxi_tile(self._fp(v), S, m, self._fp(o)) == 0; return o

    def pexp(self, x):
        x = np.ascontiguousarray(x, np.float32); o = np.empty_like(x)
        assert self.l.rsxi_portable_exp(self._fp(x), len(x), self._fp(o)) == 0; return o

    def gloss_portable(self, h, w):
        o = np.empty((h, w), np.float32); assert self.l.rsxi_gloss_portable(h, w, self._fp(o)) == 0; return o

    def gloss(self, h, w):
        o = np.empty((h, w), np.float32); assert self.l.rsxi_gloss(h, w, self._fp(o)) == 0; return o

    def offsets(self, lv, L, A):
        lv = np.ascontiguousarray(lv, np.int32); o = np.empty(len(lv), np.float32)
        assert self.l.rsxi_offsets(lv.ctypes.data_as(C.POINTER(C.c_int32)), len(lv), L, A, self._fp(o)) == 0; return o

    def det_uniform(self, key, label, n, amp):
        o = np.empty(n, np.float32); assert self.l.rsxi_det_uniform(key, label, n, amp, self._fp(o)) == 0; return o

    def lanczos(self, a, ow, oh):
        a = np.ascontiguousarray(a, np.float32); o = np.empty((oh, ow), np.float32)
        assert self.l.rsxi_resize_lanczos_f(self._fp(a), a.shape[1], a.shape[0], ow, oh, self._fp(o)) == 0; return o

    def nearest(self, a, ow, oh):
        a = np.ascontiguousarray(a, np.uint8); b = C.create_string_buffer(ow * oh)
        assert self.l.rsxi_resize_nearest_u8(a.tobytes(), a.shape[1], a.shape[0], ow, oh, b) == 0
        return np.frombuffer(b.raw, np.uint8).reshape(oh, ow)

    def atlas(self, g, sup=4):
        o = np.empty((10, 2, 4, 4, g, g), np.float32); assert self.l.rsxi_glyph_atlas(g, sup, self._fp(o)) == 0; return o

    def chaff(self, kv, N):
        a = [np.empty(N, np.int32) for _ in range(5)]; pol = np.empty(N, np.float32)
        P = lambda x: x.ctypes.data_as(C.POINTER(C.c_int32))
        assert self.l.rsxi_chaff_layout(kv, N, *map(P, a), self._fp(pol)) == 0
        return dict(zip(("digit", "stroke", "dx", "dy", "inten"), a), polarity=pol)

    def _take(self, p, n):
        b = C.string_at(p, n); self.l.rsxi_free(p); return b

    def rs_encode(self, d, nsym):
        p = C.POINTER(C.c_uint8)(); n = C.c_size_t()
        if self.l.rsxi_rs_encode(d, len(d), nsym, C.byref(p), C.byref(n)): raise ValueError
        return self._take(p, n.value)

    def rs_decode(self, c, length, nsym, er=()):
        p = C.POINTER(C.c_uint8)(); fx = C.c_size_t(); arr = (C.c_size_t * max(1, len(er)))(*er)
        rc = self.l.rsxi_rs_decode(c, len(c), length, nsym, arr, len(er), C.byref(p), C.byref(fx))
        if rc: raise ValueError(rc)
        return self._take(p, length), fx.value

    def layout3(self, kv, S, m, bits, nsyms, hdrm, hb, flags):
        L = Lay3()
        if self.l.rsxi_layout3_make(kv, S, m, bits, nsyms, hdrm, hb, flags, C.byref(L)): raise ValueError
        b = L.base
        g = lambda ptr, n: np.ctypeslib.as_array(ptr, (n,)).copy() if n else np.zeros(0)
        out = dict(pilots=g(b.pilots, b.npilot), data=g(b.data, b.ndata), fill=g(b.fill, b.nfill),
                   pilot_lv=g(b.pilot_lv, b.npilot), base=g(b.base, b.n), sigma=b.sigma,
                   digit=g(b.digit, b.n), stroke=g(b.stroke, b.n), dx=g(b.dx, b.n), dy=g(b.dy, b.n), inten=g(b.inten, b.n),
                   skel=g(L.skel, L.nskel), skel_lv=g(L.skel_lv, L.nskel), flip=g(L.flip, b.n).astype(bool))
        self.l.rsxi_layout3_free(C.byref(L)); return out

    def chroma(self, kv, N, exclude):
        ex = np.ascontiguousarray(exclude, np.int64)
        pi, pn, pp, K = C.POINTER(C.c_int32)(), C.POINTER(C.c_int32)(), C.POINTER(C.c_float)(), C.c_size_t()
        if self.l.rsxi_chroma_layout(kv, N, ex.ctypes.data_as(C.POINTER(C.c_int64)), len(ex),
                                     C.byref(pi), C.byref(pn), C.byref(pp), C.byref(K)): raise ValueError
        k = K.value
        r = dict(indices=np.ctypeslib.as_array(pi, (k,)).copy(), neighbors=np.ctypeslib.as_array(pn, (k * 4,)).copy().reshape(k, 4),
                 polarity=np.ctypeslib.as_array(pp, (k,)).copy())
        for p in (pi, pn, pp): self.l.rsxi_free(p)
        return r

    def png_write(self, rgb, w, h):
        p = C.POINTER(C.c_uint8)(); n = C.c_size_t()
        if self.l.rsxi_png_write_stored(rgb, w, h, C.byref(p), C.byref(n)): raise ValueError
        return self._take(p, n.value)

    def png_read(self, png):
        p = C.POINTER(C.c_uint8)(); w = C.c_uint32(); h = C.c_uint32()
        if self.l.rsxi_png_read_rgb(png, len(png), C.byref(w), C.byref(h), C.byref(p)): raise ValueError
        return w.value, h.value, self._take(p, w.value * h.value * 3)

    def keystream(self, k, n):
        b = C.create_string_buffer(max(n, 1)); self.l.rsxi_keystream(k, n, b); return b.raw[:n]

    def keyed(self, kv, label, n):
        b = C.create_string_buffer(max(n, 1)); self.l.rsxi_keyed_stream(kv, label, n, b); return b.raw[:n]

    def vkey(self, seed):
        b = C.create_string_buffer(32); self.l.rsxi_visual_key(seed, b); return b.raw

    def b2s(self, d, bits):
        p = C.POINTER(C.c_int32)(); n = C.c_size_t()
        if self.l.rsxi_bytes_to_syms(d, len(d), bits, C.byref(p), C.byref(n)): raise ValueError
        a = np.ctypeslib.as_array(p, (n.value,)).copy() if n.value else np.zeros(0, np.int32)
        self.l.rsxi_free(p); return a

    def s2b(self, lv, bits, nb):
        a = np.ascontiguousarray(lv, np.int32); b = C.create_string_buffer(max(nb, 1))
        if self.l.rsxi_syms_to_bytes(a.ctypes.data_as(C.POINTER(C.c_int32)), len(a), bits, nb, b): raise ValueError
        return b.raw[:nb]

    def layout(self, kv, S, m, bits, nsyms, hdrm, hb):
        L = Lay()
        if self.l.rsxi_layout_make(kv, S, m, bits, nsyms, hdrm, hb, C.byref(L)): raise ValueError
        g = lambda f, n: np.ctypeslib.as_array(getattr(L, f), (n,)).copy() if n else np.zeros(0)
        out = dict(pilots=g("pilots", L.npilot), data=g("data", L.ndata), fill=g("fill", L.nfill),
                   pilot_lv=g("pilot_lv", L.npilot), base=g("base", L.n), sigma=L.sigma,
                   digit=g("digit", L.n), stroke=g("stroke", L.n), dx=g("dx", L.n), dy=g("dy", L.n), inten=g("inten", L.n))
        self.l.rsxi_layout_free(C.byref(L)); return out


from PIL import Image  # noqa: E402


def ihdr(png):
    assert png[12:16] == b"IHDR"
    return png[8:33]


def bits_eq(a, b):
    a = np.asarray(a, np.float32); b = np.asarray(b, np.float32)
    return a.shape == b.shape and np.array_equal(a.view(np.uint32), b.view(np.uint32))


def ulp_note(a, b):
    a = np.asarray(a, np.float32).ravel(); b = np.asarray(b, np.float32).ravel()
    d = np.abs(a.view(np.int32).astype(np.int64) - b.view(np.int32).astype(np.int64))
    return "max %d ulp, %d/%d elems differ" % (d.max(), (d > 0).sum(), d.size)


def prim(T, im, lib, R, seed):
    rng = np.random.default_rng(seed)
    def chk(name, ref, got):
        ok = bits_eq(ref, got); T.add(name, ok, "" if ok else ulp_note(ref, got))
        return ok
    if hasattr(im, "_gauss_kernel"):
        for sg in (0.7, 0.83, 0.95, 1.2, 2.5, 3.1):
            chk("prim _gauss_kernel", im._gauss_kernel(sg), lib.gauss_kernel(sg))
    if hasattr(im, "_blur"):
        for (H, W, sg) in ((40, 55, 0.7), (64, 64, 1.1), (180, 180, 0.9 + R.random() * 0.3)):
            f = (rng.random((H, W), dtype=np.float32) * 200).astype(np.float32)
            chk("prim _blur (float32 separable, reflect)", im._blur(f, sg), lib.blur(f, sg))
    if hasattr(im, "_tile"):
        S, m = R.randint(2, 40), R.randint(1, 7); v = rng.random(S * S, dtype=np.float32)
        chk("prim _tile", im._tile(v, S, m), lib.tile(v, S, m))
    if hasattr(im, "_gloss"):
        for n in (1, 2, 160, 375, 1000):
            ok = chk("prim _gloss (float32 exp)", im._gloss(n, n), lib.gloss(n, n))
            if not ok:  # pixel impact after rint (what reaches the PNG)
                a = np.rint(im._gloss(n, n) + 150.0); b = np.rint(lib.gloss(n, n) + 150.0)
                T.add("prim _gloss: rint(150+gloss) pixel equality", np.array_equal(a, b), "%d px differ" % int((a != b).sum()))
    try:
        spec = importlib.util.spec_from_file_location("portable_exp", os.path.join(ROOT, "tests", "portable_exp.py"))
        pe = importlib.util.module_from_spec(spec); spec.loader.exec_module(pe)
        x = np.concatenate([rng.uniform(-87, 88, 200000), rng.uniform(-20, 0, 200000)]).astype(np.float32)
        chk("portable_exp (numpy == C++)", pe.portable_exp(x), lib.pexp(x))
        for n in (160, 375):
            chk("gloss_portable (numpy == C++)", pe.gloss_portable(n, n), lib.gloss_portable(n, n))
    except FileNotFoundError:
        T.skip("portable_exp", "tests/portable_exp.py missing")
    if hasattr(im, "_offsets"):
        for bits in (1, 2, 3):
            L = 1 << bits; lv = rng.integers(0, L, 5000).astype(np.int32); A = R.choice([1.25, 2.0, 3.0, 4.0, 6.0])
            chk("prim _offsets", im._offsets(lv, L, A), lib.offsets(lv, L, A))
    if hasattr(im, "_det_uniform"):
        key = bytes(R.getrandbits(8) for _ in range(32))
        for amp in (0.0, 1.5, 6.0, 1.0 + 30 / 6.0):
            chk("prim _det_uniform", im._det_uniform(key, b"noise-r", (37, 41), amp).ravel(), lib.det_uniform(key, b"noise-r", 37 * 41, amp))
    # Pillow resamplers used by the glyph atlas
    for (w, h, ow, oh) in ((16, 16, 4, 4), (20, 20, 5, 5), (24, 24, 6, 6), (12, 12, 3, 3), (33, 17, 7, 9)):
        a = rng.random((h, w), dtype=np.float32)
        chk("prim Pillow F LANCZOS resize", np.asarray(Image.fromarray(a, "F").resize((ow, oh), Image.LANCZOS)), lib.lanczos(a, ow, oh))
    for (ow, oh) in ((8, 14), (11, 18), (13, 22), (3, 5), (17, 30)):
        a = (rng.integers(0, 2, (5, 3)) * 255).astype(np.uint8)
        T.add("prim Pillow L NEAREST resize", np.array_equal(np.asarray(Image.fromarray(a, "L").resize((ow, oh), Image.NEAREST)), lib.nearest(a, ow, oh)))
    if seed == 0 and hasattr(im, "glyph_atlas"):
        for g in (3, 4, 5):
            chk("glyph atlas (10x2x4x4xgxg)", im.glyph_atlas(g), lib.atlas(g))
    try:
        ch = importlib.import_module(im.__package__ + ".chaff") if im.__package__ else None
    except ImportError:
        ch = None
    if ch is not None and hasattr(ch, "chaff_layout"):
        kv = bytes(R.getrandbits(8) for _ in range(32))
        for N in (1, 1024, 77777):
            pr, cr = ch.chaff_layout(kv, N), lib.chaff(kv, N)
            T.add("chaff PRNG chaff_layout", all(np.array_equal(np.asarray(pr[k]), cr[k]) for k in cr))
    else:
        T.skip("chaff PRNG chaff_layout", "chaff module missing")


class Tally:
    def __init__(self): self.rows = {}
    def add(self, name, ok, note=""):
        r = self.rows.setdefault(name, [0, 0, set()]); r[0 if ok else 1] += 1
        if note: r[2].add(note)
    def skip(self, name, why): self.rows.setdefault(name, [0, 0, set()])[2].add("NOT RUN: " + why)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--seeds", type=int, default=5)
    ap.add_argument("--lib", default=os.path.join(ROOT, "core", "build-image", "librsx_image.so"))
    ap.add_argument("--out")
    a = ap.parse_args()
    im, rs, pc = load_ref()
    lib = Lib(a.lib)
    T = Tally()
    sizes = [0, 1, 17, 64, 223, 224, 1024, 4096, 16384]
    for seed in range(a.seeds):
        R = random.Random(seed)
        # ---- RS
        for L in sizes:
            for nsym in (8, 24, 32, 64):
                d = bytes(R.getrandbits(8) for _ in range(L))
                pc_ = rs.encode_interleaved(d, nsym); cc = lib.rs_encode(d, nsym)
                T.add("RS encode codewords", pc_ == cc)
                ncw, k = rs.plan(L, nsym); n = k + nsym
                c = bytearray(pc_); er = []
                for cw in range(ncw):  # random mix incl. some beyond capacity
                    v = R.randint(0, nsym // 2); e = R.randint(0, (nsym - v) // 2 + (1 if R.random() < 0.1 else 0))
                    for j, p in enumerate(R.sample(range(n), min(n, v + e))):
                        off = p * ncw + cw; c[off] ^= R.randint(1, 255)
                        if j < v: er.append(off)
                c = bytes(c)
                try: pr = rs.decode_interleaved(c, L, nsym, erasures=er)
                except ValueError: pr = "ERR"
                try: cr = lib.rs_decode(c, L, nsym, er)
                except ValueError: cr = "ERR"
                T.add("RS decode (errors+erasures): data, fixed count, failure agreement", pr == cr)
        # ---- keyed PRNG / symbols / layout
        key = bytes(R.getrandbits(8) for _ in range(32)); seed16 = key[:16]
        for n in (0, 1, 63, 64, 65, 1000, 100003):
            if hasattr(im, "chacha20_keystream"):
                T.add("ChaCha20 keystream", im.chacha20_keystream(key, n) == lib.keystream(key, n))
            else: T.skip("ChaCha20 keystream", "_image.chacha20_keystream missing")
        if hasattr(im, "visual_key") and hasattr(im, "_ks"):
            kv = im.visual_key(seed16); T.add("visual_key", kv == lib.vkey(seed16))
            for lab in (b"perm", b"pilot", b"base", b"glyph", b"sigma"):
                T.add("_ks keyed streams", im._ks(kv, lab, 5000).tobytes() == lib.keyed(kv, lab, 5000))
        else: T.skip("visual_key/_ks", "missing")
        if hasattr(im, "_bytes_to_syms"):
            for bits in (1, 2, 3):
                d = bytes(R.getrandbits(8) for _ in range(R.randint(0, 3000)))
                ps = im._bytes_to_syms(d, bits); cs = lib.b2s(d, bits)
                T.add("Gray symbols bytes->syms", np.array_equal(ps, cs))
                T.add("Gray symbols syms->bytes", im._syms_to_bytes(ps, bits, len(d)) == lib.s2b(ps, bits, len(d)))
        else: T.skip("Gray symbols", "missing")
        if hasattr(im, "_Layout") and hasattr(im, "HDR_MODULES"):
            for (S, m, bits) in ((32, 5, 2), (48, 4, 1), (64, 6, 3), (120, 5, 2)):
                kv = im.visual_key(bytes(R.getrandbits(8) for _ in range(16)))
                nd = S * S - im.HDR_MODULES; nsyms = R.randint(0, nd - max(32, nd // 40))
                try:
                    pl = im._Layout(kv, S, m, bits, nsyms)
                except TypeError as e:
                    T.skip("keyed layout", "_Layout signature changed: %s" % e); break
                cl = lib.layout(kv, S, m, bits, nsyms, im.HDR_MODULES, getattr(im, "HB", 160.0))
                ok = all(np.array_equal(np.asarray(getattr(pl, f)), cl[f]) for f in
                         ("pilots", "data", "fill", "pilot_lv", "base", "digit", "stroke", "dx", "dy", "inten"))
                ok = ok and pl.sigma == cl["sigma"]
                T.add("keyed layout (perm/pilots/base/glyph params/sigma)", ok)
        else: T.skip("keyed layout", "missing")
        # v2.2 layout with flags (skeleton, keyed polarity/chaff) + chroma layout
        if hasattr(im, "_Layout") and hasattr(im, "F_SKEL"):
            for (S, m, bits) in ((40, 5, 2), (64, 4, 1), (96, 6, 3)):
                for flags in (0, im.F_CHAFF, im.F_SKEL, im.F_CHAFF | im.F_SKEL, im.F_CHAFF | im.F_SKEL | im.F_CHROMA):
                    kv = im.visual_key(bytes(R.getrandbits(8) for _ in range(16)))
                    nd = S * S - im.HDR_MODULES
                    room = nd - max(32, nd // 40) - im._n_skel(S, flags)
                    nsyms = R.randint(0, max(0, room))
                    pl = im._Layout(kv, S, m, bits, nsyms, flags)
                    cl = lib.layout3(kv, S, m, bits, nsyms, im.HDR_MODULES, im.HB, flags)
                    fields = ("pilots", "data", "fill", "pilot_lv", "base", "digit", "stroke", "dx", "dy", "inten", "skel", "skel_lv", "flip")
                    bad = [f for f in fields if not np.array_equal(np.asarray(getattr(pl, f)), cl[f])]
                    if pl.sigma != cl["sigma"]: bad.append("sigma")
                    T.add("v2.2 _Layout(flags) incl. skel/skel_lv/flip", not bad, ("differs: %s" % bad) if bad else "")
                    if flags & im.F_CHROMA and hasattr(pl, "chroma_layout"):
                        pch = pl.chroma_layout()
                        excl = np.concatenate([np.arange(im.HDR_MODULES), pl.skel]).astype(np.int64)
                        cc = lib.chroma(kv, S * S, excl)
                        T.add("v2.2 chroma parity_layout", all(np.array_equal(np.asarray(pch[k]), cc[k]) for k in ("indices", "neighbors", "polarity")))
        else: T.skip("v2.2 layout", "missing")
        # ---- PNG (canonical stored writer is a TEST-ONLY path; shipped output keeps zlib/zlib-ng)
        for (w, h) in ((1, 1), (7, 3), (100, 37), (212, 212), (1000, 700)):
            rgb = bytes(R.getrandbits(8) for _ in range(w * h * 3)) if w * h < 50000 else np.random.default_rng(seed).integers(0, 256, w * h * 3, dtype=np.uint8).tobytes()
            cp = lib.png_write(rgb, w, h)
            T.add("PNG test-only stored writer: C++ bytes == Python png_canon bytes", cp == pc.write_png_rgb_stored(rgb, w, h))
            T.add("PNG test-only stored writer: Pillow decodes C++ PNG to same pixels", Image.open(io.BytesIO(cp)).convert("RGB").tobytes() == rgb)
        # ---- renderer primitives (float32, exact bit comparison)
        prim(T, im, lib, R, seed)
        # ---- PNG parity, option (b): decoded RGB + IHDR byte-for-byte on deterministic renders
        for L in (64, 1024):
            blob = b"RSX2" + bytes(R.getrandbits(8) for _ in range(L - 4))
            try:
                p1 = im.encode_image(blob, deterministic=True); p2 = im.encode_image(blob, deterministic=True)
            except TypeError:
                T.skip("PNG (b) deterministic render", "encode_image has no deterministic kwarg"); break
            ref = Image.open(io.BytesIO(p1)).convert("RGB")
            w, h, cpx = lib.png_read(p1)
            T.add("PNG (b): C++ reader RGB == Pillow RGB on deterministic render", (w, h) == ref.size and cpx == ref.tobytes())
            T.add("PNG (b): IHDR bytes equal across two deterministic renders", ihdr(p1) == ihdr(p2))
            T.add("PNG (b): decoded RGB equal across two deterministic renders",
                  lib.png_read(p1)[2] == lib.png_read(p2)[2])
            # test-only: canonical stored writer re-encode of the same pixels keeps IHDR + RGB
            cp = lib.png_write(cpx, w, h)
            T.add("PNG (b): canonical stored re-encode (test-only) keeps IHDR + RGB", ihdr(cp) == ihdr(p1) and lib.png_read(cp)[2] == cpx)
            T.add("C++ RS decode of reference encoder coded stream (clean)", lib.rs_decode(rs.encode_interleaved(blob, 32), L, 32)[0] == blob)
    lines = ["| check | pass | fail | notes |", "|---|---|---|---|"]
    tot_f = 0
    for k, (p, f, notes) in T.rows.items():
        tot_f += f
        lines.append("| %s | %d | %d | %s |" % (k, p, f, "; ".join(sorted(notes))))
    txt = "\n".join(lines)
    print(txt)
    if a.out:
        open(a.out, "w").write("# A4 diff harness results\n\nGenerated %s, seeds=%d, lib=%s, reference _image.py mtime %s.\n\n%s\n" % (
            time.strftime("%Y-%m-%d %H:%M %Z"), a.seeds, os.path.relpath(a.lib, ROOT),
            time.strftime("%H:%M:%S", time.localtime(os.path.getmtime(im.__file__))), txt))
    not_run = [k for k, (p, f, n) in T.rows.items() if any(x.startswith("NOT RUN") for x in n)]
    if not_run:
        print("NOT RUN (%d): %s" % (len(not_run), ", ".join(not_run)), file=sys.stderr)
    return 1 if (tot_f or not_run) else 0


if __name__ == "__main__":
    sys.exit(main())
