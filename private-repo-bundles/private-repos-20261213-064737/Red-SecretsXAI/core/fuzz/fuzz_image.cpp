/* libFuzzer target for the experimental image layer (rsx_image_exp.h).
 * One input exercises: PNG reader (inflate + unfilter), RS decode with erasures,
 * symbol unpacking, keyed layout and the Pillow-compatible resamplers. */
#include "rsx_image_exp.h"
#include <cstdint>
#include <cstring>
#include <vector>

extern "C" int LLVMFuzzerTestOneInput(const uint8_t *d, size_t n) {
    if (n < 8) return 0;
    uint32_t w = 0, h = 0; uint8_t *rgb = nullptr;
    if (rsxi_png_read_rgb(d, n, &w, &h, &rgb) == 0) rsxi_free(rgb);
    /* RS: params from the first bytes, rest is the codeword stream */
    int nsym = 1 + d[0] % 254; size_t length = ((size_t)d[1] << 8 | d[2]) % 4096;
    std::vector<size_t> er; for (size_t i = 3; i < 8; i++) er.push_back(((size_t)d[i] * 131) % (n + 7));
    uint8_t *out = nullptr; size_t fixed = 0;
    if (rsxi_rs_decode(d + 8, n - 8, length, nsym, er.data(), er.size(), &out, &fixed) == 0) rsxi_free(out);
    /* symbols */
    int bits = 1 + d[3] % 3; int32_t *syms = nullptr; size_t ns = 0;
    if (rsxi_bytes_to_syms(d, n, bits, &syms, &ns) == 0) {
        std::vector<uint8_t> back(n);
        rsxi_syms_to_bytes(syms, ns, bits, n, back.data());
        if (memcmp(back.data(), d, n) != 0) __builtin_trap();   /* round trip must hold */
        rsxi_free(syms);
    }
    /* layout with small, input-chosen geometry */
    uint8_t key[32] = {0}; memcpy(key, d, n < 32 ? n : 32);
    rsxi_layout L; int S = 23 + d[4] % 20;
    if (rsxi_layout_make(key, S, 3 + d[5] % 10, bits, (size_t)d[6] * 3, 512, 160.0f, &L) == 0) rsxi_layout_free(&L);
    /* v2.2 layout (flags: chaff / skeleton / polarity) and chroma parity layout */
    {
        rsxi_layout3 L3; int S3 = 23 + d[7] % 24, fl = d[3] & 127;
        if (rsxi_layout3_make(key, S3, 3 + d[2] % 10, bits, (size_t)d[1] * 2, 512, 160.0f, fl, &L3) == 0) {
            for (size_t i = 0; i < L3.nskel; i++)
                if (L3.skel[i] < 512 || L3.skel[i] >= (int64_t)S3 * S3) __builtin_trap();
            rsxi_layout3_free(&L3);
        }
        std::vector<int64_t> ex; for (size_t i = 0; i < n && i < 64; i++) ex.push_back((int64_t)d[i] * 7 - 3);
        int32_t *ci = nullptr, *cn = nullptr; float *cp = nullptr; size_t K = 0;
        size_t N = 2 + ((size_t)d[0] << 4 | d[1] >> 4) % 6000;
        if (rsxi_chroma_layout(key, N, ex.data(), ex.size(), &ci, &cn, &cp, &K) == 0) {
            for (size_t k = 0; k < K; k++) { if ((size_t)ci[k] >= N) __builtin_trap();
                for (int t = 0; t < 4; t++) if (cn[k*4+t] >= (int32_t)N) __builtin_trap(); }
            rsxi_free(ci); rsxi_free(cn); rsxi_free(cp);
        }
    }
    /* resamplers on a tiny float field */
    int iw = 1 + d[5] % 24, ih = 1 + d[6] % 24, ow = 1 + d[7] % 12, oh = 1 + d[4] % 12;
    std::vector<float> f((size_t)iw * ih); for (size_t i = 0; i < f.size(); i++) f[i] = d[i % n] / 255.0f;
    std::vector<float> o((size_t)ow * oh);
    rsxi_resize_lanczos_f(f.data(), iw, ih, ow, oh, o.data());
    std::vector<uint8_t> u8((size_t)iw * ih), uo((size_t)ow * oh);
    for (size_t i = 0; i < u8.size(); i++) u8[i] = d[i % n];
    rsxi_resize_nearest_u8(u8.data(), iw, ih, ow, oh, uo.data());
    if (iw >= 2 && ih >= 2) { std::vector<float> b(f.size()); rsxi_blur(f.data(), ih, iw, 0.3 + d[2] / 128.0, b.data()); }
    return 0;
}
