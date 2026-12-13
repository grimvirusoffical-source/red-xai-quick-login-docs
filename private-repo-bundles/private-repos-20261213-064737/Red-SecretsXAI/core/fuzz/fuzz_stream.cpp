#include "rsx.h"
#include <cstdint>
#include <cstring>
#include <cstdio>
#include <unistd.h>
#include <string>
#include <vector>
extern "C" int LLVMFuzzerTestOneInput(const uint8_t *data, size_t size) {
    static int once=0; static rsx_session *s=nullptr; static char km[]="/tmp/rsx_fuzz_stream_km.kxai";
    if(!once){
        setenv("RSX_ARGON2_M_KIB","8",1); setenv("RSX_ARGON2_T","1",1); setenv("RSX_ARGON2_P","1",1);
        unlink(km); int err=0;
        s=rsx_session_open((const uint8_t*)"fuzz",4,km,&err); once=1;
        if(!s) return 0;
    }
    if(!s || size<4) return 0;
    char path[]="/tmp/rsx_fuzz_stream_XXXXXX";
    int fd=mkstemp(path); if(fd<0) return 0;
    write(fd,data,size>1<<20?1<<20:size); close(fd);
    int err=0;
    rsx_stream *st=rsx_stream_decrypt_open(s,path,data, size>10?data[0]%8:0, &err);
    if(st){
        uint8_t buf[4096]; size_t got=0;
        for(int i=0;i<16;i++){
            int rc=rsx_stream_read(st,buf,sizeof buf,&got);
            if(rc!=RSX_OK||got==0) break;
        }
        rsx_stream_abort(st);
    }
    unlink(path);
    return 0;
}
