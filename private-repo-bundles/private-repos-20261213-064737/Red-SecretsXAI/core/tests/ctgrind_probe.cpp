#include "rsx.h"
#include <cstdio>
#include <cstring>
int main(){
    uint8_t key[32], nonce[12], pt[64], ct[64], tag[16], out[64];
    memset(key,0x42,32); memset(nonce,7,12); memset(pt,'A',64);
    rsx_aead_encrypt(key,nonce,nullptr,0,pt,64,ct,tag);
    rsx_aead_decrypt(key,nonce,nullptr,0,ct,64,tag,out);
    uint8_t a[32],b[32]; memset(a,1,32); memcpy(b,a,32); b[31]^=1;
    rsx_ct_eq(a,b,32);
    puts("ctgrind_probe ok");
    return 0;
}
