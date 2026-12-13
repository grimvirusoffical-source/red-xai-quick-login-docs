/* B9: duress / decoy multi-slot container. No cleartext magic.
 * Total size is exactly one RSXC size-band total (aad=0). Slots and salt look random.
 *
 * Layout (all random-looking):
 *   salt(16) || slot[0] || ... || slot[7] || rem_random
 *   N is FIXED at 8 (RSXD_N) so a decoy holder cannot learn the slot count.
 *   slot_len = (T - 16) / 8; rem = (T - 16) % 8; T = rsx_band_total_size(band, 0)
 *   The n_slots API argument is validated (2..8) for compatibility and ignored.
 *
 * K = Argon2id(password, salt, t, m, p)
 * idx = HMAC-SHA256(K, "RSXD idx")[0] % N
 * K_slot = HKDF-SHA256(K, be32(idx), "RSXD slot", 32)
 * slot = AEAD_ChaCha20Poly1305(K_slot, nonce=0^12, aad="RSXD1", pt)
 *   pt = 0x01 | flags | plen(4 BE) | data | zero pad  (len = slot_len - 16)
 *   flags bit0 FILLED: data was an RSXD-band-sized (nested) blob, extended with
 *   random fill to the full slot capacity so it is not recognisable by size.
 *
 * Wrong password: AUTH (same as opening a decoy slot's AEAD with the wrong key).
 * Nested: data may itself be a duress blob of a smaller or equal band. */
#include "rsx.h"
#include "../kdf/argon2id.hpp"
#include "../mac/hmac.hpp"
#include "../cipher/chacha20.hpp"
#include "../util/wipe.hpp"
#include <cstdlib>
#include <cstring>
#include <vector>

#define RSXD_N 8u
#define RSXD_FILLED 0x01u

namespace {
void be32(uint8_t *o, uint32_t v){ o[0]=v>>24; o[1]=v>>16; o[2]=v>>8; o[3]=(uint8_t)v; }
uint32_t rd32(const uint8_t *p){ return ((uint32_t)p[0]<<24)|((uint32_t)p[1]<<16)|((uint32_t)p[2]<<8)|p[3]; }
void params(uint32_t *t, uint32_t *m, uint32_t *p){
    *t = RSX_ARGON2_T_DEFAULT; *m = RSX_ARGON2_M_DEFAULT; *p = RSX_ARGON2_P_DEFAULT;
#ifdef RSX_TEST_HOOKS
    if(const char *e = getenv("RSX_ARGON2_M_KIB")) *m = (uint32_t)strtoul(e,nullptr,10);
    if(const char *e = getenv("RSX_ARGON2_T")) *t = (uint32_t)strtoul(e,nullptr,10);
    if(const char *e = getenv("RSX_ARGON2_P")) *p = (uint32_t)strtoul(e,nullptr,10);
#endif
}
int derive(const uint8_t *pw, size_t pw_len, const uint8_t salt[16], uint8_t K[32]){
    uint32_t t,m,p; params(&t,&m,&p);
    int rc = rsx::argon2id(pw, pw_len, salt, 16, t, m, p, K, 32);
    return rc ? (rc==-6?RSX_E_RANGE:RSX_E_PARAM) : RSX_OK;
}
uint32_t slot_index(const uint8_t K[32], uint32_t N){
    uint8_t h[32]; rsx::hmac_sha256(K,32,(const uint8_t*)"RSXD idx",8,h);
    uint32_t idx = h[0] % N; rsx::wipe(h,32); return idx;
}
void slot_key(const uint8_t K[32], uint32_t idx, uint8_t out[32]){
    uint8_t info[4]; be32(info, idx);
    rsx::hkdf_sha256(K,32, info,4, (const uint8_t*)"RSXD slot",9, out,32);
}
}

extern "C" {

uint64_t rsx_duress_size(uint32_t band, uint32_t n_slots){
    if(band>=RSX_BAND_COUNT || n_slots<2 || n_slots>8) return 0;
    if(rsx_band_total_size(band,0) < 16 + RSXD_N*(16+6+1)) return 0;
    return rsx_band_total_size(band, 0);
}

int rsx_duress_seal(const uint8_t *const *passwords, const size_t *pw_lens,
                    const uint8_t *const *plains, const size_t *plain_lens,
                    uint32_t n_keys, uint32_t n_slots, uint32_t band,
                    uint8_t **out, size_t *out_len){
    if(out) *out=nullptr;
    if(out_len) *out_len=0;
    if(!passwords||!pw_lens||!plains||!plain_lens||!out||!out_len) return RSX_E_PARAM;
    if(n_keys<1 || n_keys>n_slots || n_slots<2 || n_slots>8 || band>=RSX_BAND_COUNT) return RSX_E_PARAM;
    n_slots = RSXD_N;   /* S3: fixed N; argument kept for ABI compatibility */
    uint64_t T = rsx_band_total_size(band, 0);
    if(T < 16 + n_slots * 32) return RSX_E_RANGE;
    size_t usable = (size_t)T - 16;
    size_t slot_len = usable / n_slots;
    size_t rem = usable % n_slots;
    size_t pt_len = slot_len - 16;                     /* tag is 16; nonce is zero, not stored */
    if(pt_len < 6) return RSX_E_RANGE;

    for(uint32_t i=0;i<n_keys;i++){
        if(!passwords[i]) return RSX_E_PARAM;
        if(plain_lens[i] > pt_len - 6) return RSX_E_RANGE;
        for(uint32_t j=0;j<i;j++)   /* identical passwords can never get distinct slots */
            if(pw_lens[i]==pw_lens[j] && rsx_ct_eq(passwords[i],passwords[j],pw_lens[i])) return RSX_E_PARAM;
    }
    uint8_t *blob = (uint8_t*)malloc((size_t)T);
    if(!blob) return RSX_E_NOMEM;
    uint8_t *salt = blob;

    /* Slot index depends on the random salt, so distinct passwords collide with
     * probability ~n_keys^2/(2*n_slots). Draw a fresh salt until all slots are
     * distinct (previously this returned PARAM at random: flaky seal). */
    uint8_t Ks_all[8][32]; uint32_t idx_all[8];
    bool placed=false;
    for(int attempt=0; attempt<64 && !placed; attempt++){
        if(rsx::random_bytes(blob, (size_t)T)!=0){ rsx::wipe(Ks_all,sizeof Ks_all); free(blob); return RSX_E_RNG; }
        uint8_t used[8]={}; bool coll=false;
        for(uint32_t i=0;i<n_keys && !coll;i++){
            uint8_t K[32];
            int rc = derive(passwords[i], pw_lens[i], salt, K);
            if(rc){ rsx::wipe(Ks_all,sizeof Ks_all); free(blob); return rc; }
            uint32_t idx = slot_index(K, n_slots);
            if(used[idx]) coll=true;
            else { used[idx]=1; idx_all[i]=idx; slot_key(K, idx, Ks_all[i]); }
            rsx::wipe(K,32);
        }
        placed = !coll;
    }
    if(!placed){ rsx::wipe(Ks_all,sizeof Ks_all); free(blob); return RSX_E_PARAM; }
    for(uint32_t i=0;i<n_keys;i++){
        uint32_t idx = idx_all[i];
        std::vector<uint8_t> pt(pt_len, 0);
        bool nested=false;
        for(uint32_t b2=0;b2<RSX_BAND_COUNT;b2++) if(rsx_band_total_size(b2,0)==plain_lens[i]) nested=true;
        size_t cap = pt_len - 6;
        pt[0]=1; pt[1]= nested ? RSXD_FILLED : 0;
        be32(pt.data()+2, (uint32_t)(nested ? cap : plain_lens[i]));
        if(plain_lens[i]) memcpy(pt.data()+6, plains[i], plain_lens[i]);
        if(nested && cap > plain_lens[i] &&
           rsx::random_bytes(pt.data()+6+plain_lens[i], cap-plain_lens[i])!=0){
            rsx::wipe(pt.data(),pt.size()); rsx::wipe(Ks_all,sizeof Ks_all); free(blob); return RSX_E_RNG; }
        uint8_t nonce[12]={}, tag[16];
        uint8_t *slot = blob + 16 + idx * slot_len;
        rsx::aead_chacha20_poly1305_encrypt(Ks_all[i], nonce, (const uint8_t*)"RSXD1", 5,
                                            pt.data(), pt_len, slot, tag);
        memcpy(slot + pt_len, tag, 16);
        rsx::wipe(pt.data(),pt.size()); rsx::wipe(tag,16);
    }
    rsx::wipe(Ks_all,sizeof Ks_all);
    (void)rem;
    *out = blob; *out_len = (size_t)T;
    return RSX_OK;
}

int rsx_duress_open(const uint8_t *password, size_t pw_len,
                    const uint8_t *blob, size_t blob_len, uint32_t n_slots,
                    uint8_t **out, size_t *out_len){
    if(out) *out=nullptr;
    if(out_len) *out_len=0;
    if(!password||!blob||!out||!out_len||n_slots<2||n_slots>8) return RSX_E_PARAM;
    const uint32_t N = RSXD_N;
    /* Band = largest band total <= blob_len. Trailing bytes are random fill
     * from a FILLED nested slot and are ignored. */
    uint64_t T=0;
    for(uint32_t b=0;b<RSX_BAND_COUNT;b++){ uint64_t tb=rsx_band_total_size(b,0); if(tb<=blob_len && tb>T) T=tb; }
    if(!T || T < 16 + N*(16+6+1)) return RSX_E_FORMAT;
    size_t slot_len = ((size_t)T - 16) / N;
    size_t pt_len = slot_len - 16;

    uint8_t K[32];
    int rc = derive(password, pw_len, blob, K); if(rc) return rc;
    uint32_t idx = slot_index(K, N);
    uint8_t Ks[32]; slot_key(K, idx, Ks); rsx::wipe(K,32);
    const uint8_t *slot = blob + 16 + idx * slot_len;
    std::vector<uint8_t> pt(pt_len);
    uint8_t nonce[12]={};
    if(rsx::aead_chacha20_poly1305_decrypt(Ks, nonce, (const uint8_t*)"RSXD1", 5,
                                           slot, pt_len, slot+pt_len, pt.data())!=0){
        rsx::wipe(Ks,32); return RSX_E_AUTH;
    }
    rsx::wipe(Ks,32);
    if(pt[0]!=1 || (pt[1] & ~RSXD_FILLED)){ rsx::wipe(pt.data(),pt_len); return RSX_E_FORMAT; }
    uint32_t plen = rd32(pt.data()+2);
    if(plen > pt_len - 6){ rsx::wipe(pt.data(),pt_len); return RSX_E_FORMAT; }
    uint8_t acc=0; for(size_t i=6+plen;i<pt_len;i++) acc|=pt[i];
    if(acc){ rsx::wipe(pt.data(),pt_len); return RSX_E_FORMAT; }
    uint8_t *o=(uint8_t*)malloc(plen?plen:1); if(!o){ rsx::wipe(pt.data(),pt_len); return RSX_E_NOMEM; }
    if(plen) memcpy(o, pt.data()+6, plen);
    rsx::wipe(pt.data(),pt_len);
    *out=o; *out_len=plen; return RSX_OK;
}

}
