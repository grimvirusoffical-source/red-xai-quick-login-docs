#include "rsx.h"
#include "util/wipe.hpp"
#include "hash/sha256.hpp"
#include "hash/blake2b.hpp"
#include "mac/hmac.hpp"
#include "cipher/chacha20.hpp"
#include "kdf/argon2id.hpp"

extern "C" {

uint32_t rsx_abi_version(void) { return RSX_ABI_VERSION; }
void rsx_wipe(void *p, size_t n) { rsx::wipe(p, n); }
int  rsx_ct_eq(const void *a, const void *b, size_t n) {
    return rsx::ct_eq((const uint8_t*)a, (const uint8_t*)b, n) ? 1 : 0;
}
int  rsx_random(void *buf, size_t n) { return rsx::random_bytes(buf, n) == 0 ? RSX_OK : RSX_E_RNG; }

void rsx_sha256(const uint8_t *msg, size_t len, uint8_t out[32]) { rsx::sha256(msg, len, out); }
void rsx_hmac_sha256(const uint8_t *key, size_t klen, const uint8_t *msg, size_t mlen, uint8_t out[32]) {
    rsx::hmac_sha256(key, klen, msg, mlen, out);
}
int rsx_hkdf_sha256(const uint8_t *ikm, size_t ikm_len, const uint8_t *salt, size_t salt_len,
                    const uint8_t *info, size_t info_len, uint8_t *out, size_t out_len) {
    int r = rsx::hkdf_sha256(ikm, ikm_len, salt, salt_len, info, info_len, out, out_len);
    return r == 0 ? RSX_OK : (r == -3 ? RSX_E_PARAM : RSX_E_NOMEM);
}
int rsx_pbkdf2_sha256(const uint8_t *pw, size_t pw_len, const uint8_t *salt, size_t salt_len,
                      uint32_t iters, uint8_t *out, size_t out_len) {
    int r = rsx::pbkdf2_sha256(pw, pw_len, salt, salt_len, iters, out, out_len);
    return r == 0 ? RSX_OK : (r == -3 ? RSX_E_PARAM : RSX_E_NOMEM);
}
int rsx_blake2b(const uint8_t *msg, size_t len, const uint8_t *key, size_t key_len,
                uint8_t *out, size_t out_len) {
    return rsx::blake2b(msg, len, key, key_len, out, out_len) == 0 ? RSX_OK : RSX_E_PARAM;
}
int rsx_argon2id(const uint8_t *pw, size_t pw_len, const uint8_t *salt, size_t salt_len,
                 uint32_t t, uint32_t m_kib, uint32_t p, uint8_t *out, size_t out_len) {
    return rsx_argon2id_ext(pw,pw_len,salt,salt_len,nullptr,0,nullptr,0,t,m_kib,p,out,out_len);
}
int rsx_argon2id_ext(const uint8_t *pw, size_t pw_len, const uint8_t *salt, size_t salt_len,
                     const uint8_t *secret, size_t secret_len, const uint8_t *ad, size_t ad_len,
                     uint32_t t, uint32_t m_kib, uint32_t p, uint8_t *out, size_t out_len) {
    int r = rsx::argon2id(pw, pw_len, salt, salt_len, t, m_kib, p, out, out_len,
                          secret, secret_len, ad, ad_len);
    if (r == 0) return RSX_OK;
    if (r == -6) return RSX_E_RANGE;
    if (r == -4) return RSX_E_NOMEM;
    return RSX_E_PARAM;
}
void rsx_chacha20(const uint8_t key[32], const uint8_t nonce[12], uint32_t counter,
                  const uint8_t *in, uint8_t *out, size_t len) {
    rsx::chacha20_xor(key, nonce, counter, in, out, len);
}
int rsx_aead_encrypt(const uint8_t key[32], const uint8_t nonce[12],
                     const uint8_t *aad, size_t aad_len, const uint8_t *pt, size_t pt_len,
                     uint8_t *ct, uint8_t tag[16]) {
    return rsx::aead_chacha20_poly1305_encrypt(key, nonce, aad, aad_len, pt, pt_len, ct, tag) == 0
           ? RSX_OK : RSX_E_INTERNAL;
}
int rsx_aead_decrypt(const uint8_t key[32], const uint8_t nonce[12],
                     const uint8_t *aad, size_t aad_len, const uint8_t *ct, size_t ct_len,
                     const uint8_t tag[16], uint8_t *pt) {
    int r = rsx::aead_chacha20_poly1305_decrypt(key, nonce, aad, aad_len, ct, ct_len, tag, pt);
    if (r == -1) { if (pt && ct_len) rsx::wipe(pt, ct_len); return RSX_E_AUTH; }
    return r == 0 ? RSX_OK : RSX_E_INTERNAL;
}

}
