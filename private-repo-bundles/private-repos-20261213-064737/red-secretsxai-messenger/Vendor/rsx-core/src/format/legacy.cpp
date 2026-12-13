/* RSX1 / RSX2 whole-blob open — matches rsx_crypto.py formats. */
#include "rsx.h"
#include "../mac/hmac.hpp"
#include "../cipher/chacha20.hpp"
#include "../hash/sha256.hpp"
#include "../util/wipe.hpp"
#include "../util/check.hpp"
#include <cstring>
#include <cstdlib>
#include <vector>

namespace {

constexpr uint32_t MIN_ITERS = 200000;
constexpr uint32_t MAX_ITERS = 1000000;

uint32_t be32(const uint8_t *p){
    return ((uint32_t)p[0]<<24)|((uint32_t)p[1]<<16)|((uint32_t)p[2]<<8)|p[3];
}

int open_rsx1(const uint8_t *password, size_t pw_len,
              const uint8_t *blob, size_t blob_len,
              uint8_t **out, size_t *out_len){
    /* MAGIC(4)|ver(1)|iters(4)|salt(16)|nonce(12)|len(4)|ct|tag(32) = 41 + n + 32 */
    if(blob_len < 41+32) return RSX_E_FORMAT;
    if(memcmp(blob,"RSX1",4)!=0) return RSX_E_FORMAT;
    if(blob[4]!=1) return RSX_E_FORMAT;
    uint32_t iters = be32(blob+5);
    if(iters < MIN_ITERS || iters > MAX_ITERS) return RSX_E_RANGE;
    const uint8_t *salt = blob+9;
    const uint8_t *nonce = blob+25;
    uint32_t n = be32(blob+37);
    size_t need=0;
    if(!rsx::add3_ok(41u, (size_t)n, 32u, &need)) return RSX_E_FORMAT;
    if(need > RSX_MAX_BLOB || blob_len > RSX_MAX_BLOB) return RSX_E_LIMIT;
    if(blob_len != need) return RSX_E_FORMAT;
    const uint8_t *ct = blob+41;
    const uint8_t *tag = blob+41+n;
    uint8_t master[32], ek[32], mk[32], expect[32];
    if(rsx::pbkdf2_sha256(password, pw_len, salt, 16, iters, master, 32)!=0) return RSX_E_INTERNAL;
    rsx::hmac_sha256(master, 32, (const uint8_t*)"RSX1 enc", 8, ek);
    rsx::hmac_sha256(master, 32, (const uint8_t*)"RSX1 mac", 8, mk);
    rsx::wipe(master,32);
    rsx::hmac_sha256(mk, 32, blob, 41+n, expect);
    if(!rsx::ct_eq(expect, tag, 32)){
        rsx::wipe(ek,32); rsx::wipe(mk,32); rsx::wipe(expect,32); return RSX_E_AUTH;
    }
    rsx::wipe(mk,32); rsx::wipe(expect,32);
    uint8_t *pt = (uint8_t*)malloc(n ? n : 1);
    if(!pt){ rsx::wipe(ek,32); return RSX_E_NOMEM; }
    if(n) rsx::chacha20_xor(ek, nonce, 1, ct, pt, n);
    rsx::wipe(ek,32);
    *out = pt; *out_len = n;
    return RSX_OK;
}

int open_rsx2(const uint8_t *password, size_t pw_len, const uint8_t *server_key,
              const uint8_t *blob, size_t blob_len,
              uint8_t **out, size_t *out_len){
    /* RSX2|ver|iters|key_id|fp(8)|salt(16)|nonce(12)|len(4)|ct|tag(32) = 53 + n + 32 */
    if(!server_key) return RSX_E_PARAM;
    if(blob_len < 53+32) return RSX_E_FORMAT;
    if(memcmp(blob,"RSX2",4)!=0) return RSX_E_FORMAT;
    if(blob[4]!=2) return RSX_E_FORMAT;
    uint32_t iters = be32(blob+5);
    if(iters < MIN_ITERS || iters > MAX_ITERS) return RSX_E_RANGE;
    /* key_id at 9..12 unused for open once key provided */
    const uint8_t *fp = blob+13;
    const uint8_t *salt = blob+21;
    const uint8_t *nonce = blob+37;
    uint32_t n = be32(blob+49);
    size_t need=0;
    if(!rsx::add3_ok(53u, (size_t)n, 32u, &need)) return RSX_E_FORMAT;
    if(need > RSX_MAX_BLOB || blob_len > RSX_MAX_BLOB) return RSX_E_LIMIT;
    if(blob_len != need) return RSX_E_FORMAT;
    /* fingerprint check before PBKDF2 */
    std::vector<uint8_t> fmsg; fmsg.insert(fmsg.end(), (const uint8_t*)"RSX2 fp", (const uint8_t*)"RSX2 fp"+7);
    fmsg.insert(fmsg.end(), server_key, server_key+32);
    uint8_t fh[32]; rsx::sha256(fmsg.data(), fmsg.size(), fh);
    if(!rsx::ct_eq(fh, fp, 8)){ rsx::wipe(fh,32); return RSX_E_AUTH; }
    rsx::wipe(fh,32);

    uint8_t P[32], okm[64], expect[32];
    if(rsx::pbkdf2_sha256(password, pw_len, salt, 16, iters, P, 32)!=0) return RSX_E_INTERNAL;
    uint8_t ikm[64]; memcpy(ikm,P,32); memcpy(ikm+32,server_key,32);
    if(rsx::hkdf_sha256(ikm, 64, salt, 16, (const uint8_t*)"RSX2", 4, okm, 64)!=0){
        rsx::wipe(P,32); rsx::wipe(ikm,64); return RSX_E_INTERNAL;
    }
    rsx::wipe(P,32); rsx::wipe(ikm,64);
    const uint8_t *ek=okm, *mk=okm+32;
    const uint8_t *ct = blob+53;
    const uint8_t *tag = blob+53+n;
    rsx::hmac_sha256(mk, 32, blob, 53+n, expect);
    if(!rsx::ct_eq(expect, tag, 32)){
        rsx::wipe(okm,64); rsx::wipe(expect,32); return RSX_E_AUTH;
    }
    rsx::wipe(expect,32);
    uint8_t *pt = (uint8_t*)malloc(n ? n : 1);
    if(!pt){ rsx::wipe(okm,64); return RSX_E_NOMEM; }
    if(n) rsx::chacha20_xor(ek, nonce, 1, ct, pt, n);
    rsx::wipe(okm,64);
    *out = pt; *out_len = n;
    return RSX_OK;
}

} // anon

extern "C" {

int rsx_open1(const uint8_t *password, size_t pw_len,
              const uint8_t *blob, size_t blob_len,
              uint8_t **out, size_t *out_len){
    if(!password||!blob||!out||!out_len) return RSX_E_PARAM;
    return open_rsx1(password, pw_len, blob, blob_len, out, out_len);
}

int rsx_open2(const uint8_t *password, size_t pw_len,
              const uint8_t *server_key,
              const uint8_t *blob, size_t blob_len,
              uint8_t **out, size_t *out_len){
    if(!password||!blob||!out||!out_len) return RSX_E_PARAM;
    return open_rsx2(password, pw_len, server_key, blob, blob_len, out, out_len);
}

void rsx_free(void *p){ free(p); }

}
