/* Standalone mutation driver for fuzz_image.cpp (no libFuzzer needed).
 * Seeds: valid PNGs + RS streams; mutations: byte flips, truncation, chunk-length edits. */
#include "rsx_image_exp.h"
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <vector>
extern "C" int LLVMFuzzerTestOneInput(const uint8_t *d, size_t n);
static uint64_t st = 0x9E3779B97F4A7C15ull;
static uint64_t rnd() { st ^= st << 13; st ^= st >> 7; st ^= st << 17; return st; }
int main(int argc, char **argv) {
    long iters = argc > 1 ? atol(argv[1]) : 100000;
    std::vector<std::vector<uint8_t>> seeds;
    for (int k = 0; k < 4; k++) {
        uint32_t w = 3 + k * 7, h = 2 + k * 5; std::vector<uint8_t> px(w * h * 3);
        for (auto &x : px) x = (uint8_t)rnd();
        uint8_t *p = nullptr; size_t pl = 0; rsxi_png_write_stored(px.data(), w, h, &p, &pl);
        seeds.emplace_back(p, p + pl); rsxi_free(p);
        std::vector<uint8_t> blob(50 + k * 300); for (auto &x : blob) x = (uint8_t)rnd();
        uint8_t *c = nullptr; size_t cl = 0; rsxi_rs_encode(blob.data(), blob.size(), 8 + 8 * k, &c, &cl);
        std::vector<uint8_t> s(8, 0); s[0] = (uint8_t)(8 + 8 * k - 1); s[1] = (uint8_t)(blob.size() >> 8); s[2] = (uint8_t)blob.size();
        s.insert(s.end(), c, c + cl); seeds.push_back(s); rsxi_free(c);
    }
    for (long i = 0; i < iters; i++) {
        std::vector<uint8_t> b = seeds[rnd() % seeds.size()];
        int m = 1 + rnd() % 8;
        for (int j = 0; j < m && !b.empty(); j++) {
            switch (rnd() % 4) {
            case 0: b[rnd() % b.size()] ^= (uint8_t)(1 + rnd() % 255); break;
            case 1: b.resize(rnd() % (b.size() + 1)); break;
            case 2: if (b.size() > 12) { size_t p = 8 + rnd() % (b.size() - 11); b[p] = (uint8_t)rnd(); } break;
            case 3: b.insert(b.begin() + rnd() % (b.size() + 1), (uint8_t)rnd()); break;
            }
        }
        LLVMFuzzerTestOneInput(b.data(), b.size());
    }
    printf("fuzz_image_standalone: %ld iterations ok\n", iters);
    return 0;
}
