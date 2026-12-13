#include "rsx.h"
#include <cstdint>
#include <cstring>
#include <cstdio>
#include <unistd.h>
#include <string>
extern "C" int LLVMFuzzerTestOneInput(const uint8_t *data, size_t size) {
    if (size < 8) return 0;
    char path[] = "/tmp/rsx_fuzz_km_XXXXXX";
    int fd = mkstemp(path); if (fd < 0) return 0;
    write(fd, data, size > 4096 ? 4096 : size); close(fd);
    setenv("RSX_ARGON2_M_KIB","8",1); setenv("RSX_ARGON2_T","1",1); setenv("RSX_ARGON2_P","1",1);
    int err=0;
    const uint8_t *pw = data; size_t pwlen = data[0] % 32;
    if (1+pwlen > size) pwlen = size>1?size-1:0;
    rsx_session *s = rsx_session_open(pwlen?data+1: (const uint8_t*)"", pwlen, path, &err);
    if (s) rsx_session_close(s);
    unlink(path);
    return 0;
}
