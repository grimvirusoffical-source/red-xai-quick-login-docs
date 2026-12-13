#include "rsx.h"
#include <cstdio>
#include <cstring>
#include <vector>
#include <string>
#include <unistd.h>
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}

int main(){
    setenv("RSX_ARGON2_M_KIB","32",1);
    setenv("RSX_ARGON2_T","1",1);
    setenv("RSX_ARGON2_P","1",1);
    unlink("/tmp/rsx_lenbe.kxai");
    int err=0;
    rsx_session*s=rsx_session_open((const uint8_t*)"pw",2,"/tmp/rsx_lenbe.kxai",&err);
    if(!s){puts("FAIL session"); return 1;}

    for(size_t n:{0ul,1ul,65535ul,65536ul,65537ul, 200000ul}){
        std::vector<uint8_t> pt(n);
        if(n) rsx_random(pt.data(), n);
        uint8_t *blob=nullptr; size_t bl=0;
        char label[64];
        snprintf(label,sizeof label,"seal/open n=%zu", n);
        bool fine = rsx_seal3(s,nullptr,0,pt.data(),n,&blob,&bl)==RSX_OK;
        uint8_t *out=nullptr; size_t ol=0;
        fine = fine && rsx_open3(s,nullptr,0,blob,bl,&out,&ol)==RSX_OK && ol==n
               && (n==0 || rsx_ct_eq(pt.data(),out,n));
        check(label, fine);
        if(out) rsx_free(out);

        if(blob && bl>8){
            std::vector<uint8_t> bad(blob, blob+bl);
            /* Set three consecutive body bytes to 0xFFFFFF as a forged length */
            size_t pos = bl/2;
            if(pos+2 < bad.size()){ bad[pos]=0xff; bad[pos+1]=0xff; bad[pos+2]=0xff; }
            out=nullptr; ol=0;
            int rc=rsx_open3(s,nullptr,0,bad.data(),bad.size(),&out,&ol);
            snprintf(label,sizeof label,"reject corrupt@mid n=%zu", n);
            check(label, rc!=RSX_OK);
            if(out) rsx_free(out);

            /* Trailing after valid */
            bad.assign(blob, blob+bl);
            bad.push_back(0x00);
            rc=rsx_open3(s,nullptr,0,bad.data(),bad.size(),&out,&ol);
            snprintf(label,sizeof label,"reject +1 trailing n=%zu", n);
            check(label, rc!=RSX_OK);
            if(out) rsx_free(out);
        }
        if(blob) rsx_free(blob);
    }

    rsx_session_close(s);
    printf("%d passed, %d failed\n", ok, fail);
    return fail?1:0;
}
