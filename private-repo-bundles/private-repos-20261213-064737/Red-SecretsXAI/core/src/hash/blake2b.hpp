#pragma once
#include <cstddef>
#include <cstdint>
namespace rsx {
int blake2b(const uint8_t *msg, size_t len, const uint8_t *key, size_t key_len,
            uint8_t *out, size_t out_len);
/* Variable-output helper used by Argon2 (H' function). */
void blake2b_long(const uint8_t *in, size_t in_len, uint8_t *out, size_t out_len);
}
