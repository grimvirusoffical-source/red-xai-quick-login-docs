/* Standalone mutation driver when libFuzzer is unavailable. */
#include "rsx.h"
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <cstdlib>

static void mutate(uint8_t *b, size_t n, uint64_t seed) {
    for (int i = 0; i < 8 && n; i++) {
        seed = seed * 6364136223846793005ULL + 1;
        b[seed % n] ^= (uint8_t)(seed >> 40);
    }
}
int main() {
    uint8_t key[32], nonce[12], aad[32], pt[256], ct[256], tag[16], out[256];
    rsx_random(key,32); rsx_random(nonce,12); rsx_random(aad,32); rsx_random(pt,256);
    for (int round = 0; round < 10000; round++) {
        size_t al = round % 33, pl = round % 257;
        if (rsx_aead_encrypt(key,nonce,aad,al,pt,pl,ct,tag) != RSX_OK) return 1;
        if (rsx_aead_decrypt(key,nonce,aad,al,ct,pl,tag,out) != RSX_OK) return 2;
        if (!rsx_ct_eq(pt,out,pl)) return 3;
        /* negative: flip tag */
        uint8_t bad[16]; memcpy(bad,tag,16); mutate(bad,16,(uint64_t)round);
        if (rsx_aead_decrypt(key,nonce,aad,al,ct,pl,bad,out) == RSX_OK && !rsx_ct_eq(bad,tag,16)) return 4;
        mutate(ct, pl ? pl : 1, (uint64_t)round*7);
        mutate(key,32,(uint64_t)round*13);
    }
    puts("fuzz_aead_standalone: ok");
    return 0;
}
