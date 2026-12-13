// librsx image layer (v0.3 A4). C++ port of the Python reference
// (redsecretsxai/rs.py, redsecretsxai/_image.py). Internal API; the C shim lives in img_capi.cpp.
#pragma once
#include <cstddef>
#include <cstdint>
#include <string>
#include <vector>
namespace rsx { namespace img {

// ---- Reed-Solomon GF(2^8), poly 0x11D, fcr=0, alpha=2 (mirrors rs.py)
struct RSPlan { size_t ncw, k; };
bool rs_plan(size_t length, int nsym, RSPlan *out);            // false = bad params
bool rs_coded_len(size_t length, int nsym, size_t *out);
bool rs_encode_interleaved(const uint8_t *data, size_t len, int nsym, std::vector<uint8_t> &out);
// returns 0 ok, -1 param, -2 uncorrectable. `fixed` = corrected byte count.
int  rs_decode_interleaved(const uint8_t *coded, size_t clen, size_t length, int nsym,
                           const size_t *erasures, size_t nerase,
                           std::vector<uint8_t> &out, size_t *fixed);

// ---- keyed PRNG (mirrors chacha20_keystream / visual_key / _ks)
void chacha20_keystream(const uint8_t key[32], size_t n, std::vector<uint8_t> &out,
                        const uint8_t nonce[12] = nullptr, uint32_t counter = 0);
void visual_key(const uint8_t seed[16], uint8_t out[32]);
void keyed_stream(const uint8_t kvis[32], const char *label, size_t n, std::vector<uint8_t> &out);

// ---- symbols (Gray-coded levels; mirrors _bytes_to_syms/_syms_to_bytes)
bool bytes_to_syms(const uint8_t *d, size_t n, int bits, std::vector<int32_t> &out);
bool syms_to_bytes(const int32_t *lv, size_t nlv, int bits, size_t nbytes, std::vector<uint8_t> &out);

// ---- keyed layout (mirrors _Layout)
struct Layout {
    int S = 0, m = 0, bits = 0, L = 0; size_t npilot = 0;
    std::vector<int64_t> pilots, data, fill;
    std::vector<int32_t> pilot_lv;
    std::vector<float> base;
    double sigma = 0;
    std::vector<uint8_t> digit, stroke, dx, dy, inten;
    // v2.2 (VERSION 3) fields
    int flags = 0;
    std::vector<int64_t> skel; std::vector<int32_t> skel_lv;
    std::vector<uint8_t> flip;       // keyed polarity (1 = transmitted level is L-1-lv)
};
enum { F_CHAFF = 1, F_SKEL = 2, F_BG = 4, F_CHROMA = 8, F_PYR = 16, F_OPS = 32, F_DET = 64 };
// look.skeleton_points(kvis, rows, cols, n_marks) -> row-major module indices (y*cols + x) in pick order
int skeleton_points(const uint8_t kvis[32], int rows, int cols, int n_marks, std::vector<int32_t> &ys, std::vector<int32_t> &xs);
// v2.2 _Layout(kvis, S, m, bits, nsyms, flags); n_skel = look.default_n_marks(S,S) when F_SKEL
int make_layout_v3(const uint8_t kvis[32], int S, int m, int bits, size_t nsyms, size_t hdr_modules, float hb,
                   int flags, Layout &out);
// chromatic.parity_layout(kvis, N, rate=1/16, n_levels, exclude)
struct ChromaLayout { std::vector<int32_t> indices; std::vector<int32_t> neighbors; std::vector<float> polarity; int side = 0; };
int chroma_layout(const uint8_t kvis[32], size_t N, const int64_t *exclude, size_t nex, ChromaLayout &out);
// returns 0, or -1 (does not fit / bad params)
int make_layout(const uint8_t kvis[32], int S, int m, int bits, size_t nsyms, size_t hdr_modules, float hb, Layout &out);

// ---- PNG
uint32_t crc32(const uint8_t *p, size_t n, uint32_t c = 0);
uint32_t adler32(const uint8_t *p, size_t n);
// canonical PNG: 8-bit RGB, filter 0, zlib(0x78,0x01) with stored deflate blocks, single IDAT
bool png_write_rgb_stored(const uint8_t *rgb, uint32_t w, uint32_t h, std::vector<uint8_t> &out);
// full reader: 8-bit gray/RGB/RGBA/GA (non-interlaced), stored/fixed/dynamic inflate, filters 0-4 -> RGB
int  png_read_rgb(const uint8_t *png, size_t n, uint32_t *w, uint32_t *h, std::vector<uint8_t> &rgb,
                  uint64_t max_pixels = 80000000ull);
int  inflate_zlib(const uint8_t *in, size_t n, std::vector<uint8_t> &out, size_t max_out);

}} // namespace
