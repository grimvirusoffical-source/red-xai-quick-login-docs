#include "rsx.h"
#include <cstdint>
#include <cstring>
extern "C" int LLVMFuzzerTestOneInput(const uint8_t *data, size_t size) {
    if (size < 32+12+1) return 0;
    const uint8_t *key=data; const uint8_t *nonce=data+32;
    size_t rest=size-44; const uint8_t *body=data+44;
    size_t aad_len = rest ? body[0]%32 : 0;
    if (rest < 1+aad_len) return 0;
    const uint8_t *aad=body+1; const uint8_t *pt=aad+aad_len; size_t pt_len=rest-1-aad_len;
    if (pt_len > 4096) pt_len = 4096;
    uint8_t ct[4096], tag[16], out[4096];
    if (rsx_aead_encrypt(key,nonce,aad,aad_len,pt,pt_len,ct,tag)==RSX_OK)
        rsx_aead_decrypt(key,nonce,aad,aad_len,ct,pt_len,tag,out);
    return 0;
}
