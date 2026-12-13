// Renderer primitives, glyph atlas and chaff PRNG (C++ port of the Python reference).
// Float semantics follow numpy float32: no FMA contraction (built with -ffp-contract=off).
#pragma once
#include <cstddef>
#include <cstdint>
#include <vector>
namespace rsx { namespace img {

std::vector<float> gauss_kernel(double sigma);                         // _gauss_kernel
void blur(const float *f, int H, int W, double sigma, std::vector<float> &out);   // _blur (reflect)
void tile(const float *vals, int S, int m, std::vector<float> &out);  // _tile
void gloss(int H, int W, std::vector<float> &out);
void gloss_rows(int H, int W, int rows, std::vector<float> &out);   // first rows of gloss(H,W)                     // _gloss (numpy SIMD exp twin)
float portable_expf(float x);                                          // tests/portable_exp.py (reference)
void gloss_portable(int H, int W, std::vector<float> &out);            // portable_exp.gloss_portable
void offsets(const int32_t *lv, size_t n, int L, float A, std::vector<float> &out); // _offsets
void det_uniform(const uint8_t key[32], const char *label, size_t n, float amp, std::vector<float> &out); // _det_uniform

// Pillow-compatible resizes (single channel)
void pil_resize_nearest_u8(const uint8_t *in, int w, int h, int ow, int oh, std::vector<uint8_t> &out);
void pil_resize_lanczos_f(const float *in, int w, int h, int ow, int oh, std::vector<float> &out);

// glyph_atlas_with_offsets(g, supersample): (10, 2, 4, 4, g, g) float32
bool glyph_atlas_offsets(int g, int supersample, std::vector<float> &out);

// chaff_layout(kvis, N)
struct Chaff { std::vector<int32_t> digit, stroke, dx, dy, inten; std::vector<float> polarity; };
bool chaff_layout(const uint8_t kvis[32], size_t N, Chaff &out);
}}
