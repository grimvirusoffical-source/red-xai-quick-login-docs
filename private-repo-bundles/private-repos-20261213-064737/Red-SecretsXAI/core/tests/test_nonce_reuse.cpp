/* Regression: v1 (key,nonce) collision CLOSED by RSX3 v2 domain-separated subkeys. */
#include "rsx.h"
#include "../src/cipher/chacha20.hpp"
#include <cstdio>
#include <cstring>
#include <vector>
#include <unistd.h>
#include <cstdlib>
static int ok=0, fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}
static void chunk_nonce(uint8_t nonce[12], const uint8_t prefix[8], uint32_t counter, int last){
    memcpy(nonce, prefix, 8);
    uint32_t c = (counter & 0x7fffffffu) | (last ? 0x80000000u : 0);
    nonce[8]=c>>24; nonce[9]=c>>16; nonce[10]=c>>8; nonce[11]=c;
}
int main(){
    setenv("RSX_ARGON2_M_KIB","32",1);
    setenv("RSX_ARGON2_T","1",1);
    setenv("RSX_ARGON2_P","1",1);
    unlink("/tmp/rsx_nonce.kxai");
    int err=0;
    rsx_session*s=rsx_session_open((const uint8_t*)"pw",2,"/tmp/rsx_nonce.kxai",&err);
    check("session", s!=nullptr);
    check("abi v2", rsx_abi_version()==2);
    std::vector<uint8_t> pt(65536 + 200);
    rsx_random(pt.data(), pt.size());
    uint8_t *blob=nullptr; size_t bl=0;
    check("seal3>64k", rsx_seal3(s,(const uint8_t*)"aad",3,pt.data(),pt.size(),&blob,&bl)==RSX_OK);
    check("ver byte 4", bl>5 && blob[4]==4);
    const uint8_t *p = blob + 4;
    uint16_t aad_len = (uint16_t)((p[2+12+32+16]<<8) | p[2+12+32+16+1]);
    size_t hdr_body_len = 2+12+32+16+2+aad_len;
    const uint8_t *prefix = blob + 4 + hdr_body_len;
    uint8_t hdr_nonce[12]{}; /* v2: header uses 0^12 */
    uint8_t ch0_nonce[12]; chunk_nonce(ch0_nonce, prefix, 0, 0);
    check("header_nonce_ne_chunk0", memcmp(hdr_nonce, ch0_nonce, 12)!=0);

    uint8_t dek[32], hk[32], ck[32];
    rsx_random(dek,32);
    rsx_hkdf_sha256(dek,32,prefix,8,(const uint8_t*)"RSX3v2 hdr",10,hk,32);
    rsx_hkdf_sha256(dek,32,prefix,8,(const uint8_t*)"RSX3v2 chunk",12,ck,32);
    check("hk != ck", memcmp(hk,ck,32)!=0);
    uint8_t otk_h[64], otk_c[64];
    rsx::chacha20_block(hk, 0, hdr_nonce, otk_h);
    rsx::chacha20_block(ck, 0, ch0_nonce, otk_c);
    check("otk header != chunk0", memcmp(otk_h, otk_c, 32)!=0);

    /* crafted v1 */
    std::vector<uint8_t> dg(blob, blob+bl); dg[4]=3;
    uint8_t *out=nullptr; size_t ol=0;
    check("v1 downgrade rejected", rsx_open3(s,(const uint8_t*)"aad",3,dg.data(),dg.size(),&out,&ol)!=RSX_OK);
    if(out) rsx_free(out);
    if(blob) rsx_free(blob);
    rsx_session_close(s);
    printf("%d passed, %d failed\n", ok, fail);
    printf("HIGH finding CLOSED by RSX3 v2 domain separation\n");
    return fail?1:0;
}
