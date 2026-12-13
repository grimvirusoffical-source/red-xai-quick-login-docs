#include "hmac.hpp"
#include "../hash/sha256.hpp"
#include "../util/wipe.hpp"
#include <cstring>
#include <vector>
namespace rsx {

void hmac_sha256(const uint8_t *key, size_t klen, const uint8_t *msg, size_t mlen, uint8_t out[32]) {
    uint8_t k[64]{};
    if (klen > 64) { sha256(key, klen, k); }
    else if (klen) memcpy(k, key, klen);
    uint8_t ipad[64], opad[64];
    for (int i=0;i<64;i++){ ipad[i]=k[i]^0x36; opad[i]=k[i]^0x5c; }
    Sha256 inner; inner.update(ipad,64); if (mlen) inner.update(msg,mlen);
    uint8_t ih[32]; inner.final(ih);
    Sha256 outer; outer.update(opad,64); outer.update(ih,32); outer.final(out);
    wipe(k,64); wipe(ipad,64); wipe(opad,64); wipe(ih,32);
}

int hkdf_sha256(const uint8_t *ikm, size_t ikm_len, const uint8_t *salt, size_t salt_len,
                const uint8_t *info, size_t info_len, uint8_t *out, size_t out_len) {
    if (out_len > 255*32) return -3;
    uint8_t zeros[32]{};
    const uint8_t *s = (salt && salt_len) ? salt : zeros;
    size_t sl = (salt && salt_len) ? salt_len : 32;
    uint8_t prk[32];
    hmac_sha256(s, sl, ikm, ikm_len, prk);
    uint8_t t[32]{}, acc[32];
    size_t tlen = 0, produced = 0;
    uint8_t ctr = 1;
    while (produced < out_len) {
        size_t mlen = tlen + info_len + 1;
        std::vector<uint8_t> msg(mlen);
        if (tlen) memcpy(msg.data(), t, tlen);
        if (info_len) memcpy(msg.data()+tlen, info, info_len);
        msg[tlen+info_len] = ctr;
        hmac_sha256(prk, 32, msg.data(), mlen, acc);
        wipe(msg.data(), mlen);
        memcpy(t, acc, 32); tlen = 32;
        size_t take = out_len - produced; if (take > 32) take = 32;
        memcpy(out + produced, acc, take);
        produced += take; ctr++;
    }
    wipe(prk,32); wipe(t,32); wipe(acc,32);
    return 0;
}

int pbkdf2_sha256(const uint8_t *pw, size_t pw_len, const uint8_t *salt, size_t salt_len,
                  uint32_t iters, uint8_t *out, size_t out_len) {
    if (!iters || !out_len) return -3;
    size_t blocks = (out_len + 31) / 32;
    uint8_t u[32], acc[32];
    for (size_t blk = 1; blk <= blocks; blk++) {
        uint8_t be[4] = { (uint8_t)(blk>>24),(uint8_t)(blk>>16),(uint8_t)(blk>>8),(uint8_t)blk };
        std::vector<uint8_t> msg(salt_len + 4);
        if (salt_len) memcpy(msg.data(), salt, salt_len);
        memcpy(msg.data() + salt_len, be, 4);
        hmac_sha256(pw, pw_len, msg.data(), salt_len + 4, u);
        wipe(msg.data(), salt_len+4);
        memcpy(acc, u, 32);
        for (uint32_t j = 1; j < iters; j++) {
            hmac_sha256(pw, pw_len, u, 32, u);
            for (int k=0;k<32;k++) acc[k]^=u[k];
        }
        size_t off = (blk-1)*32;
        size_t take = out_len - off; if (take > 32) take = 32;
        memcpy(out + off, acc, take);
    }
    wipe(u,32); wipe(acc,32);
    return 0;
}
}
