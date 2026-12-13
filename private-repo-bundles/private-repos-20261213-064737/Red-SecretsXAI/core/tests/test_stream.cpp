#include "rsx.h"
#include <cstdio>
#include <cstring>
#include <string>
#include <vector>
#include <unistd.h>
int main(){
    setenv("RSX_ARGON2_M_KIB","32",1);
    setenv("RSX_ARGON2_T","1",1);
    setenv("RSX_ARGON2_P","1",1);
    const char *km = "/tmp/rsx_test_keymap.kxai";
    const char *out = "/tmp/rsx_test_stream.rsx3";
    unlink(km); unlink(out); unlink((std::string(out)+".partial").c_str());
    int err=0;
    const char *pw="test-password-please";
    rsx_session *s = rsx_session_open((const uint8_t*)pw, strlen(pw), km, &err);
    if(!s){ printf("FAIL session_open %d\n",err); return 1; }
    printf("PASS session_open\n");
    /* reopen */
    rsx_session_close(s);
    s = rsx_session_open((const uint8_t*)pw, strlen(pw), km, &err);
    if(!s){ printf("FAIL session_reopen %d\n",err); return 1; }
    printf("PASS session_reopen\n");
    /* wrong password */
    rsx_session *bad = rsx_session_open((const uint8_t*)"wrong",5, km, &err);
    if(bad || err!=RSX_E_AUTH){ printf("FAIL wrong pw err=%d\n",err); return 1; }
    printf("PASS wrong password\n");

    std::vector<uint8_t> msg(100000);
    rsx_random(msg.data(), msg.size());
    rsx_stream *st = rsx_stream_encrypt_open(s, out, (const uint8_t*)"aad", 3, &err);
    if(!st){ printf("FAIL enc_open %d\n",err); return 1; }
    if(rsx_stream_write(st, msg.data(), msg.size())!=RSX_OK){ printf("FAIL write\n"); return 1; }
    if(rsx_stream_final(st)!=RSX_OK){ printf("FAIL enc_final\n"); return 1; }
    printf("PASS encrypt %zu B\n", msg.size());

    st = rsx_stream_decrypt_open(s, out, (const uint8_t*)"aad", 3, &err);
    if(!st){ printf("FAIL dec_open %d\n",err); return 1; }
    std::vector<uint8_t> outb(msg.size()+10);
    size_t total=0;
    while(total < msg.size()){
        size_t got=0;
        int rc=rsx_stream_read(st, outb.data()+total, outb.size()-total, &got);
        if(rc!=RSX_OK){ printf("FAIL read %d\n",rc); return 1; }
        if(got==0) break;
        total+=got;
    }
    if(rsx_stream_final(st)!=RSX_OK){ printf("FAIL dec_final (trunc?)\n"); return 1; }
    if(total!=msg.size() || !rsx_ct_eq(msg.data(), outb.data(), msg.size())){
        printf("FAIL roundtrip total=%zu\n", total); return 1;
    }
    printf("PASS stream roundtrip\n");

    /* tamper */
    FILE *fp=fopen(out,"r+b"); fseek(fp,-1,SEEK_END); int c=fgetc(fp); fseek(fp,-1,SEEK_END); fputc(c^1,fp); fclose(fp);
    st = rsx_stream_decrypt_open(s, out, (const uint8_t*)"aad", 3, &err);
    if(st){
        size_t got=0; uint8_t buf[100];
        int rc=RSX_OK;
        while(rc==RSX_OK){ rc=rsx_stream_read(st,buf,sizeof buf,&got); if(got==0&&rc==RSX_OK){rc=rsx_stream_final(st); break;} }
        if(rc==RSX_OK){ printf("FAIL tamper not detected\n"); return 1; }
        rsx_stream_abort(st);
    }
    printf("PASS tamper rejected\n");
    rsx_session_close(s);
    unlink(km); unlink(out);
    printf("all stream tests passed\n");
    return 0;
}
