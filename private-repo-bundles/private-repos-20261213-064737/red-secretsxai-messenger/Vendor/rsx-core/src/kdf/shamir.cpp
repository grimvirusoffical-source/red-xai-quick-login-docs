/* B4: Shamir k-of-n secret sharing over GF(2^8) (AES polynomial 0x11B).
 * Constant-time field arithmetic: no log/exp tables, no secret-dependent branches.
 *
 * Share card (binary, "RSXS" v1), all fields authenticated by `check`:
 *   off len
 *    0   4  "RSXS"
 *    4   1  ver = 0x01
 *    5   1  k (threshold, 2..255)
 *    6   1  n (shares, k..255)
 *    7   1  x (share index, 1..n; never 0)
 *    8   8  set_id (random per split; all shares of one split share it)
 *   16   1  L (secret length, 1..64)
 *   17   L  y (share bytes)
 *  17+L 16  check = HMAC-SHA256(secret, "RSX shamir v1"||bytes[4..16] with x:=0||L)[0..16)
 *  total 33+L  (65 B for a 32-byte port key)
 * `check` lets combine() verify the reconstructed secret (wrong/mixed/forged
 * shares -> RSX_E_AUTH) without revealing anything below brute force of the secret. */
#include "rsx.h"
#include "../util/wipe.hpp"
#include "../mac/hmac.hpp"
#include <cstring>
#include <vector>
namespace {
inline uint8_t gmul(uint8_t a, uint8_t b){
    uint8_t p=0;
    for(int i=0;i<8;i++){
        p ^= (uint8_t)(-(b&1)) & a;
        uint8_t hi = (uint8_t)(-(a>>7));
        a = (uint8_t)((a<<1) ^ (hi & 0x1b));
        b >>= 1;
    }
    return p;
}
inline uint8_t ginv(uint8_t a){ /* a^254, constant time; ginv(0)=0 */
    uint8_t r=1, x=a;
    for(int i=0;i<7;i++){ x=gmul(x,x); r=gmul(r,x); } /* a^2*a^4*...*a^128 = a^254 */
    return r;
}
void check_tag(const uint8_t *secret, size_t L, const uint8_t meta[12], uint8_t out[16]){
    uint8_t msg[13+12+1]; memcpy(msg,"RSX shamir v1",13); memcpy(msg+13,meta,12); msg[25]=(uint8_t)L;
    uint8_t h[32]; rsx::hmac_sha256(secret,L,msg,sizeof msg,h); memcpy(out,h,16); rsx::wipe(h,32);
}
}
extern "C" {
int rsx_shamir_share_len(size_t secret_len){ return (secret_len<1||secret_len>64) ? RSX_E_PARAM : (int)(33+secret_len); }

int rsx_shamir_split(const uint8_t *secret, size_t L, uint32_t k, uint32_t n, uint8_t *shares_out){
    if(!secret||!shares_out||L<1||L>64||k<2||n<k||n>255) return RSX_E_PARAM;
    const size_t SL=33+L;
    uint8_t set_id[8]; if(rsx::random_bytes(set_id,8)!=0) return RSX_E_RNG;
    std::vector<uint8_t> coef((k-1)*L);
    if(rsx::random_bytes(coef.data(),coef.size())!=0) return RSX_E_RNG;
    for(uint32_t i=0;i<n;i++){
        uint8_t *s=shares_out+i*SL; uint8_t x=(uint8_t)(i+1);
        memcpy(s,"RSXS",4); s[4]=1; s[5]=(uint8_t)k; s[6]=(uint8_t)n; s[7]=x; memcpy(s+8,set_id,8); s[16]=(uint8_t)L;
        for(size_t j=0;j<L;j++){ /* Horner: a_{k-1} x^{k-1} + ... + a_1 x + secret */
            uint8_t acc=0;
            for(uint32_t c=k-1;c>=1;c--){ acc=gmul((uint8_t)(acc^coef[(c-1)*L+j]),x); }
            s[17+j]=(uint8_t)(acc^secret[j]);
        }
    }
    /* check covers ver,k,n,set_id (x zeroed so every share carries the same tag) */
    uint8_t meta[12]; memcpy(meta,shares_out+4,12); meta[3]=0;
    uint8_t tag[16]; check_tag(secret,L,meta,tag);
    for(uint32_t i=0;i<n;i++){ uint8_t *s=shares_out+i*SL; memcpy(s+17+L,tag,16); }
    rsx::wipe(coef.data(),coef.size()); rsx::wipe(tag,16);
    return RSX_OK;
}

int rsx_shamir_combine(const uint8_t *const *shares, size_t count, size_t share_len,
                       uint8_t *secret_out, size_t secret_cap, size_t *secret_len){
    if(!shares||!secret_out||!secret_len||count<2||count>255||share_len<34||share_len>97) return RSX_E_PARAM;
    const uint8_t *s0=shares[0];
    if(memcmp(s0,"RSXS",4)!=0 || s0[4]!=1) return RSX_E_FORMAT;
    const size_t L=s0[16]; const uint32_t k=s0[5], n=s0[6];
    if(L<1||L>64||share_len!=33+L||k<2||n<k) return RSX_E_FORMAT;
    if(secret_cap<L) return RSX_E_PARAM;
    if(count<k) return RSX_E_RANGE;               /* not enough shares */
    uint8_t xs[255];
    for(size_t i=0;i<k;i++){
        const uint8_t *s=shares[i];
        if(!s||memcmp(s,"RSXS",4)!=0||s[4]!=1||s[5]!=k||s[6]!=n||s[16]!=L||memcmp(s+8,s0+8,8)!=0) return RSX_E_FORMAT;
        if(s[7]==0||s[7]>n) return RSX_E_FORMAT;
        for(size_t j=0;j<i;j++) if(xs[j]==s[7]) return RSX_E_FORMAT; /* duplicate index */
        xs[i]=s[7];
    }
    /* Lagrange at x=0 using the first k shares */
    std::vector<uint8_t> out(L,0);
    for(size_t i=0;i<k;i++){
        uint8_t num=1, den=1;
        for(size_t j=0;j<k;j++) if(j!=i){ num=gmul(num,xs[j]); den=gmul(den,(uint8_t)(xs[i]^xs[j])); }
        uint8_t li=gmul(num,ginv(den));
        for(size_t b=0;b<L;b++) out[b]^=gmul(shares[i][17+b],li);
    }
    uint8_t meta[12]; memcpy(meta,s0+4,12); meta[3]=0;
    uint8_t tag[16]; check_tag(out.data(),L,meta,tag);
    bool good=true;
    for(size_t i=0;i<count;i++) if(!shares[i] || !rsx::ct_eq(tag,shares[i]+17+L,16)) good=false;
    rsx::wipe(tag,16);
    if(!good){ rsx::wipe(out.data(),L); return RSX_E_AUTH; }
    memcpy(secret_out,out.data(),L); *secret_len=L;
    rsx::wipe(out.data(),L);
    return RSX_OK;
}
}
