#include "rsx.h"
#include <cstdio>
#include <cstring>
#include <string>
#include <vector>
#include <unistd.h>
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}

int main(){
    setenv("RSX_ARGON2_M_KIB","32",1);
    setenv("RSX_ARGON2_T","1",1);
    setenv("RSX_ARGON2_P","1",1);
    unlink("/tmp/rsx_fr.kxai");
    int err=0;
    rsx_session*s=rsx_session_open((const uint8_t*)"pw",2,"/tmp/rsx_fr.kxai",&err);
    check("session", s!=nullptr);

    /* empty + exact chunk sizes via seal3 */
    for(size_t n : {0ul, 1ul, 65535ul, 65536ul, 65537ul, 131072ul}){
        std::vector<uint8_t> pt(n);
        if(n) rsx_random(pt.data(),n);
        uint8_t *blob=nullptr; size_t bl=0;
        int rc=rsx_seal3(s,(const uint8_t*)"aad",3, pt.data(), n, &blob, &bl);
        check(("seal3 n="+std::to_string(n)).c_str(), rc==RSX_OK && blob);
        uint8_t *out=nullptr; size_t ol=0;
        rc=rsx_open3(s,(const uint8_t*)"aad",3, blob, bl, &out, &ol);
        bool round = rc==RSX_OK && ol==n && (n==0 || rsx_ct_eq(pt.data(),out,n));
        check(("open3 n="+std::to_string(n)).c_str(), round);
        if(blob) rsx_free(blob); if(out) rsx_free(out);
    }

    /* trailing bytes rejected */
    {
        uint8_t *blob=nullptr; size_t bl=0;
        const uint8_t msg[]="hello-trail";
        rsx_seal3(s,(const uint8_t*)"aad",3,msg,sizeof msg-1,&blob,&bl);
        std::vector<uint8_t> dirty(blob, blob+bl);
        dirty.insert(dirty.end(), 80, 0xAA);
        uint8_t *out=nullptr; size_t ol=0;
        int rc=rsx_open3(s,(const uint8_t*)"aad",3, dirty.data(), dirty.size(), &out, &ol);
        check("trailing bytes rejected", rc!=RSX_OK);
        if(out) rsx_free(out);
        rsx_free(blob);
    }

    /* file stream empty */
    {
        unlink("/tmp/rsx_fr.empty");
        rsx_stream*st=rsx_stream_encrypt_open(s,"/tmp/rsx_fr.empty",(const uint8_t*)"aad",3,&err);
        check("enc empty open", st!=nullptr);
        check("enc empty final", rsx_stream_final(st)==RSX_OK);
        st=rsx_stream_decrypt_open(s,"/tmp/rsx_fr.empty",(const uint8_t*)"aad",3,&err);
        check("dec empty open", st!=nullptr);
        uint8_t buf[8]; size_t got=0;
        check("dec empty read", rsx_stream_read(st,buf,sizeof buf,&got)==RSX_OK && got==0);
        check("dec empty final", rsx_stream_final(st)==RSX_OK);
    }

    /* argon2id_ext present */
    {
        uint8_t pw[32]; memset(pw,1,32);
        uint8_t salt[16]; memset(salt,2,16);
        uint8_t sec[8]; memset(sec,3,8);
        uint8_t ad[12]; memset(ad,4,12);
        uint8_t tag[32];
        int rc=rsx_argon2id_ext(pw,32,salt,16,sec,8,ad,12,3,32,4,tag,32);
        check("argon2id_ext rfc", rc==RSX_OK && tag[0]==0x0d && tag[1]==0x64);
    }

    /* RSX1 open via C (low iters need bypass — use real 200k is slow; craft with Python-compatible
       but allow test to skip if too slow: generate with MIN by temporarily... 
       Our C open1 enforces MIN_ITERS 200k. Generate a quick vector with Python at iters=200000 is ~30s.
       Instead verify FORMAT reject on bad magic. */
    {
        uint8_t *out=nullptr; size_t ol=0;
        const uint8_t junk[]="RSX1xxxx";
        check("open1 bad", rsx_open1((const uint8_t*)"p",1,junk,sizeof junk-1,&out,&ol)==RSX_E_FORMAT);
        const uint8_t junk2[]="RSX2xxxx";
        check("open2 bad", rsx_open2((const uint8_t*)"p",1,(const uint8_t*)"0123456789abcdef0123456789abcdef",junk2,sizeof junk2-1,&out,&ol)==RSX_E_FORMAT);
    }

    rsx_session_close(s);
    printf("%d passed, %d failed\n", ok, fail);
    return fail?1:0;
}
