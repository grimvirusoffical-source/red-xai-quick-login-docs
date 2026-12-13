/* Critical-fix attack tests: RSX3 v2 domain separation, v1 downgrade reject, KXAI rewrap fresh salt+nonce. */
#include "rsx.h"
#include "format/stream.hpp"
#include "cipher/chacha20.hpp"
#include "mac/hmac.hpp"
#include <cstdio>
#include <cstring>
#include <string>
#include <vector>
#include <unistd.h>
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}
static std::vector<uint8_t> slurp(const char*p){FILE*f=fopen(p,"rb");std::vector<uint8_t> v; if(!f)return v;
  fseek(f,0,SEEK_END);v.resize(ftell(f));fseek(f,0,SEEK_SET);fread(v.data(),1,v.size(),f);fclose(f);return v;}
int main(){
    setenv("RSX_ARGON2_M_KIB","32",1); setenv("RSX_ARGON2_T","1",1); setenv("RSX_ARGON2_P","1",1);
    const char*km="/tmp/rsx_nv2.kxai"; unlink(km);
    int err=0;
    rsx_session*s=rsx_session_open((const uint8_t*)"pw",2,km,&err);
    check("session", s!=nullptr);
    check("abi v2", rsx_abi_version()==2);

    /* 1. Domain separation: header key != chunk key for the same DEK/prefix */
    uint8_t dek[32], pre[8], hk[32], ck[32];
    rsx_random(dek,32); rsx_random(pre,8);
    rsx_hkdf_sha256(dek,32,pre,8,(const uint8_t*)"RSX3v2 hdr",10,hk,32);
    rsx_hkdf_sha256(dek,32,pre,8,(const uint8_t*)"RSX3v2 chunk",12,ck,32);
    check("header subkey != chunk subkey", !rsx_ct_eq(hk,ck,32));
    /* Poly1305 one-time keys: header (hk, 0^12) vs chunk0 (ck, prefix||0) differ */
    uint8_t n0[12]{}; uint8_t nc[12]; memcpy(nc,pre,8); memset(nc+8,0,4);
    uint8_t otk_h[64], otk_c[64];
    rsx::chacha20_block(hk,0,n0,otk_h); rsx::chacha20_block(ck,0,nc,otk_c);
    check("poly1305 otk header != chunk0", !rsx_ct_eq(otk_h,otk_c,32));

    /* 2. multi-chunk blob roundtrip with v2 + ver byte 4 */
    std::vector<uint8_t> pt(200000); rsx_random(pt.data(),pt.size());
    uint8_t*blob=nullptr; size_t bl=0;
    check("seal3 multi-chunk", rsx_seal3(s,nullptr,0,pt.data(),pt.size(),&blob,&bl)==RSX_OK);
    check("ver byte = 4", bl>5 && blob[4]==4);
    uint8_t*out=nullptr; size_t ol=0;
    check("open3 multi-chunk", rsx_open3(s,nullptr,0,blob,bl,&out,&ol)==RSX_OK && ol==pt.size());
    if(out) rsx_free(out);

    /* 3. Downgrade: same blob with ver byte patched to 3 (v1) must be rejected */
    std::vector<uint8_t> dg(blob,blob+bl); dg[4]=3;
    out=nullptr;
    check("v1 (ver=3) downgrade rejected", rsx_open3(s,nullptr,0,dg.data(),dg.size(),&out,&ol)!=RSX_OK);
    if(out) rsx_free(out);
    rsx_free(blob);

    /* 4. Rewrap: fresh salt AND nonce every write */
    auto k1=slurp(km);
    check("kxai v3 written (95B, ver 3)", k1.size()==95 && k1[4]==3);
    check("change_password", rsx_session_change_password(s,(const uint8_t*)"pw2",3,km)==RSX_OK);
    auto k2=slurp(km);
    check("rewrap new salt", k2.size()==k1.size() && memcmp(k1.data()+19,k2.data()+19,16)!=0);
    check("rewrap new nonce", memcmp(k1.data()+35,k2.data()+35,12)!=0);
    check("rewrap same-pw again new salt", rsx_session_change_password(s,(const uint8_t*)"pw2",3,km)==RSX_OK
          && memcmp(slurp(km).data()+19,k2.data()+19,16)!=0);
    rsx_session_close(s);
    s=rsx_session_open((const uint8_t*)"pw",2,km,&err);
    check("old password rejected after rewrap", s==nullptr && err==RSX_E_AUTH);
    s=rsx_session_open((const uint8_t*)"pw2",3,km,&err);
    check("new password opens", s!=nullptr);
    if(s) rsx_session_close(s);
    unlink(km); unlink((std::string(km)+".gen").c_str());
    printf("%d passed, %d failed\n",ok,fail);
    return fail?1:0;
}
