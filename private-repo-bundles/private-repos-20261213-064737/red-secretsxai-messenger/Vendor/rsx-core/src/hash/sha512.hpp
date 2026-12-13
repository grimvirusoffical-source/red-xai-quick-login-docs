#pragma once
#include <cstdint>
#include <cstddef>
namespace rsx {
struct Sha512 { uint64_t h[8]; uint8_t buf[128]; size_t n; uint64_t len;
    void init(); void update(const uint8_t*,size_t); void final(uint8_t out[64]); void block(const uint8_t*); };
struct Sha1 { uint32_t h[5]; uint8_t buf[64]; size_t n; uint64_t len;
    void init(); void update(const uint8_t*,size_t); void final(uint8_t out[20]); void block(const uint8_t*); };
void sha512(const uint8_t *msg, size_t len, uint8_t out[64]);
void sha1(const uint8_t *msg, size_t len, uint8_t out[20]);
void hmac_sha1(const uint8_t *key, size_t klen, const uint8_t *msg, size_t mlen, uint8_t out[20]);
}
