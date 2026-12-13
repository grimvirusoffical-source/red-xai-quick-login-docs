/* B10: forward-secure visual key ratchet (internal key state, not an image region).
 * K_0 = HKDF(master, salt, "RSX ratchet root")
 * K_{i+1} = HKDF(K_i, be64(i), "RSX ratchet step")
 * After sealing step i, K_i is wiped; only K_{i+1} remains. Compromise of the current
 * tip does not reveal prior message keys. */
#include "rsx.h"
#include "../mac/hmac.hpp"
#include "../cipher/chacha20.hpp"
#include "../util/wipe.hpp"
#include <cstdlib>
#include <cstring>
#include <new>

struct rsx_ratchet {
    uint8_t tip[32];
    uint8_t hdr[32];     /* v2: header key hides the series index */
    uint64_t index;      /* next step to use */
    bool open;
};

namespace {
void be64(uint8_t *o, uint64_t v){ for(int i=7;i>=0;i--){ o[i]=(uint8_t)v; v>>=8; } }
}

extern "C" {

rsx_ratchet *rsx_ratchet_create(const uint8_t master[32], const uint8_t salt[16], int *err){
    if(!master){ if(err)*err=RSX_E_PARAM; return nullptr; }
    auto *r = new (std::nothrow) rsx_ratchet();
    if(!r){ if(err)*err=RSX_E_NOMEM; return nullptr; }
    rsx::protect_secret(r, sizeof *r);
    uint8_t s[16]={}; if(salt) memcpy(s,salt,16);
    rsx::hkdf_sha256(master,32, s,16, (const uint8_t*)"RSX ratchet root",16, r->tip,32);
    rsx::hkdf_sha256(master,32, s,16, (const uint8_t*)"RSX ratchet hdr",15, r->hdr,32);
    r->index=0; r->open=true;
    if(err)*err=RSX_OK;
    return r;
}

void rsx_ratchet_close(rsx_ratchet *r){
    if(!r) return;
    rsx::wipe(r, sizeof *r);
    rsx::unprotect_secret(r, sizeof *r);
    delete r;
}

int rsx_ratchet_index(const rsx_ratchet *r, uint64_t *index){
    if(!r||!r->open||!index) return RSX_E_PARAM;
    *index=r->index; return RSX_OK;
}

/* Emit the current message key into mk[32], then advance the tip (forward secrecy). */
int rsx_ratchet_next(rsx_ratchet *r, uint8_t mk[32]){
    if(!r||!r->open||!mk) return RSX_E_PARAM;
    if(r->index == UINT64_MAX) return RSX_E_RANGE;
    /* message key from tip */
    uint8_t ctr[8]; be64(ctr, r->index);
    rsx::hkdf_sha256(r->tip,32, ctr,8, (const uint8_t*)"RSX ratchet msg",15, mk,32);
    /* advance tip */
    uint8_t next[32];
    rsx::hkdf_sha256(r->tip,32, ctr,8, (const uint8_t*)"RSX ratchet step",16, next,32);
    rsx::wipe(r->tip,32); memcpy(r->tip,next,32); rsx::wipe(next,32);
    r->index++;
    return RSX_OK;
}

/* v2 blob (X5): ver=0x02 || nonce(12) || enc_index(8) || ct || tag(16)
 *   enc_index = be64(i) XOR ChaCha20(K_hdr, nonce, ctr=0)[0..8]   (index hidden)
 *   AEAD under msg_key_i, same nonce, AAD = "RSXR2" || ver || nonce || enc_index || user_aad
 * Seal and open both step a COPY of the state and commit only on success, so a
 * failed seal never burns a step and a forged blob never desyncs the receiver. */
namespace {
constexpr size_t HDR = 1 + 12 + 8;
void idx_mask(const uint8_t hdr[32], const uint8_t nonce[12], uint8_t m[8]){
    uint8_t z[8]={}; rsx::chacha20_xor(hdr, nonce, 0, z, m, 8);
}
int build_aad(const uint8_t *h, const uint8_t *aad, size_t aad_len, uint8_t **o, size_t *ol){
    *ol = 5 + HDR + aad_len; *o = (uint8_t*)malloc(*ol); if(!*o) return RSX_E_NOMEM;
    memcpy(*o,"RSXR2",5); memcpy(*o+5,h,HDR); if(aad_len) memcpy(*o+5+HDR,aad,aad_len); return RSX_OK;
}
}

int rsx_ratchet_seal(rsx_ratchet *r, const uint8_t *aad, size_t aad_len,
                     const uint8_t *pt, size_t pt_len, uint8_t **out, size_t *out_len){
    if(out) *out=nullptr;
    if(out_len) *out_len=0;
    if(!r||!r->open||!out||!out_len||(pt_len&&!pt)||(aad_len&&!aad)) return RSX_E_PARAM;
    rsx_ratchet tmp = *r;
    uint8_t mk[32]; uint64_t idx=tmp.index;
    int rc = rsx_ratchet_next(&tmp, mk); if(rc){ rsx::wipe(&tmp,sizeof tmp); return rc; }
    uint8_t *o=(uint8_t*)malloc(HDR+pt_len+16);
    auto bail=[&](int e){ rsx::wipe(mk,32); rsx::wipe(&tmp,sizeof tmp); free(o); return e; };
    if(!o) return bail(RSX_E_NOMEM);
#ifdef RSX_TEST_HOOKS
    if(getenv("RSX_TEST_FAIL_RNG")) return bail(RSX_E_RNG);
#endif
    o[0]=0x02;
    if(rsx::random_bytes(o+1,12)!=0) return bail(RSX_E_RNG);
    uint8_t m[8], be[8]; idx_mask(tmp.hdr, o+1, m); be64(be, idx);
    for(int i=0;i<8;i++) o[13+i]=be[i]^m[i];
    uint8_t *a=nullptr; size_t al=0;
    if(build_aad(o, aad, aad_len, &a, &al)) return bail(RSX_E_NOMEM);
    uint8_t tag[16];
    rsx::aead_chacha20_poly1305_encrypt(mk, o+1, a, al, pt, pt_len, o+HDR, tag);
    memcpy(o+HDR+pt_len, tag, 16);
    free(a); rsx::wipe(mk,32); rsx::wipe(tag,16);
    *r = tmp; rsx::wipe(&tmp,sizeof tmp);               /* commit only on success */
    *out=o; *out_len=HDR+pt_len+16;
    return RSX_OK;
}

int rsx_ratchet_open(rsx_ratchet *r, const uint8_t *aad, size_t aad_len,
                     const uint8_t *blob, size_t blob_len, uint8_t **out, size_t *out_len){
    if(out) *out=nullptr;
    if(out_len) *out_len=0;
    if(!r||!r->open||!blob||!out||!out_len||blob_len<HDR+16||(aad_len&&!aad)) return RSX_E_PARAM;
    if(blob[0]!=0x02) return RSX_E_FORMAT;
    uint8_t m[8]; idx_mask(r->hdr, blob+1, m);
    uint64_t idx=0; for(int i=0;i<8;i++) idx=(idx<<8)|(uint8_t)(blob[13+i]^m[i]);
    if(idx != r->index) return RSX_E_FORMAT;          /* must be next in sequence */
    rsx_ratchet tmp = *r;
    uint8_t mk[32];
    int rc = rsx_ratchet_next(&tmp, mk); if(rc){ rsx::wipe(&tmp,sizeof tmp); return rc; }
    size_t pt_len = blob_len - HDR - 16;
    uint8_t *a=nullptr; size_t al=0;
    uint8_t *pt=(uint8_t*)malloc(pt_len?pt_len:1);
    if(!pt || build_aad(blob, aad, aad_len, &a, &al)){ free(pt); rsx::wipe(mk,32); rsx::wipe(&tmp,sizeof tmp); return RSX_E_NOMEM; }
    if(rsx::aead_chacha20_poly1305_decrypt(mk, blob+1, a, al, blob+HDR, pt_len, blob+HDR+pt_len, pt)!=0){
        free(a); rsx::wipe(mk,32); rsx::wipe(&tmp,sizeof tmp); free(pt); return RSX_E_AUTH;
    }
    free(a); rsx::wipe(mk,32);
    *r = tmp; rsx::wipe(&tmp,sizeof tmp);
    *out=pt; *out_len=pt_len; return RSX_OK;
}

}
