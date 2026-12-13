/* SHA-1 / SHA-512 / HMAC-SHA1 exports, HOTP (RFC 4226) and TOTP (RFC 6238, HMAC-SHA1). ABI 2.13. */
#include "rsx.h"
#include "../hash/sha512.hpp"
#include "../util/wipe.hpp"
extern "C" {
void rsx_sha512(const uint8_t *msg, size_t len, uint8_t out[64]){ rsx::sha512(msg,len,out); }
void rsx_sha1(const uint8_t *msg, size_t len, uint8_t out[20]){ rsx::sha1(msg,len,out); }
void rsx_hmac_sha1(const uint8_t *key, size_t klen, const uint8_t *msg, size_t mlen, uint8_t out[20]){
    rsx::hmac_sha1(key,klen,msg,mlen,out);
}
int rsx_hotp(const uint8_t *key, size_t klen, uint64_t counter, uint32_t digits, uint32_t *code){
    if(!code||(klen&&!key)||digits<6||digits>8) return RSX_E_PARAM;
    uint8_t c[8]; for(int i=7;i>=0;i--){ c[i]=(uint8_t)counter; counter>>=8; }
    uint8_t h[20]; rsx::hmac_sha1(key,klen,c,8,h);
    unsigned off=h[19]&0x0f;
    uint32_t bin=((uint32_t)(h[off]&0x7f)<<24)|((uint32_t)h[off+1]<<16)|((uint32_t)h[off+2]<<8)|h[off+3];
    uint32_t mod=1; for(uint32_t i=0;i<digits;i++) mod*=10;
    *code=bin%mod; rsx::wipe(h,20); return RSX_OK;
}
int rsx_totp(const uint8_t *key, size_t klen, int64_t unix_time, int64_t t0, int64_t step,
             uint32_t digits, uint32_t *code){
    if(step<=0||unix_time<t0) return RSX_E_PARAM;
    return rsx_hotp(key,klen,(uint64_t)((unix_time-t0)/step),digits,code);
}
int rsx_totp_verify(const uint8_t *key, size_t klen, uint32_t code, int64_t unix_time, int64_t t0,
                    int64_t step, uint32_t digits, uint32_t skew){
    if(step<=0||digits<6||digits>8||skew>10) return RSX_E_PARAM;
    uint32_t ok=0;
    for(int64_t d=-(int64_t)skew; d<=(int64_t)skew; d++){
        int64_t u=unix_time+d*step; if(u<t0) continue;
        uint32_t c=0; if(rsx_totp(key,klen,u,t0,step,digits,&c)!=RSX_OK) continue;
        uint32_t x=c^code; ok |= (uint32_t)(((uint64_t)x-1)>>63);   /* x==0 -> 1, branch-free */
    }
    return ok ? RSX_OK : RSX_E_AUTH;
}
}
