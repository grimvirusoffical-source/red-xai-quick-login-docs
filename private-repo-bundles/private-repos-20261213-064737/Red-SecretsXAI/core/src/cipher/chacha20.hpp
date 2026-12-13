#pragma once
#include <cstddef>
#include <cstdint>
namespace rsx {
void chacha20_block(const uint8_t key[32], uint32_t counter, const uint8_t nonce[12], uint8_t out[64]);
void chacha20_xor(const uint8_t key[32], const uint8_t nonce[12], uint32_t counter,
                  const uint8_t *in, uint8_t *out, size_t len);
/* B2: scalar reference + AVX2 path (dispatched inside chacha20_xor) */
void chacha20_xor_ref(const uint8_t key[32], const uint8_t nonce[12], uint32_t counter,
                      const uint8_t *in, uint8_t *out, size_t len);
bool chacha20_have_avx2();
size_t chacha20_xor_avx2(const uint8_t key[32], const uint8_t nonce[12], uint32_t counter,
                         const uint8_t *in, uint8_t *out, size_t len);
/* RFC 8439 AEAD_CHACHA20_POLY1305 */
int aead_chacha20_poly1305_encrypt(const uint8_t key[32], const uint8_t nonce[12],
    const uint8_t *aad, size_t aad_len, const uint8_t *pt, size_t pt_len,
    uint8_t *ct, uint8_t tag[16]);
int aead_chacha20_poly1305_decrypt(const uint8_t key[32], const uint8_t nonce[12],
    const uint8_t *aad, size_t aad_len, const uint8_t *ct, size_t ct_len,
    const uint8_t tag[16], uint8_t *pt);
}
