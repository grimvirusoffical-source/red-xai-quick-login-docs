#pragma once
#include <cstddef>
#include <cstdint>
namespace rsx {
/* B7: keyed ARX Feistel over AEAD ciphertext. Constant-time, no tables.
 * Even length only; odd length leaves the last byte untouched (still covered by AEAD).
 * 16 rounds. Round key schedule from a 32-byte key. Invertible: apply == invert with
 * reverse schedule (we expose both). */
void feistel_encrypt(const uint8_t key[32], uint8_t *buf, size_t len);
void feistel_decrypt(const uint8_t key[32], uint8_t *buf, size_t len);
}
