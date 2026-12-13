#pragma once
#include <cstddef>
#include <cstdint>
namespace rsx {
struct Sha256 {
    uint32_t h[8];
    uint64_t nbits;
    uint8_t  buf[64];
    size_t   blen;
    Sha256();
    void update(const uint8_t *p, size_t n);
    void final(uint8_t out[32]);
};
void sha256(const uint8_t *msg, size_t len, uint8_t out[32]);
}
