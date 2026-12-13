#include "feistel.hpp"
#include "../util/wipe.hpp"
#include <cstring>
namespace rsx {
namespace {
inline uint32_t load(const uint8_t *p){ uint32_t v; memcpy(&v,p,4); return v; }
inline void store(uint8_t *p, uint32_t v){ memcpy(p,&v,4); }
inline uint32_t rotl(uint32_t x,int n){ return (x<<n)|(x>>(32-n)); }
/* ARX round function: mixes right half with round key → mask for left. No tables. */
inline uint32_t F(uint32_t r, uint32_t k){
    uint32_t x = r + k;
    x ^= rotl(x, 7);
    x += rotl(k, 13);
    x ^= rotl(x, 17);
    return x;
}
void schedule(const uint8_t key[32], uint32_t rk[16]){
    uint32_t a=load(key), b=load(key+4), c=load(key+8), d=load(key+12);
    uint32_t e=load(key+16), f=load(key+20), g=load(key+24), h=load(key+28);
    for(int i=0;i<16;i++){
        a += rotl(b^c, 5) + (uint32_t)(0x9E3779B9u * (i+1));
        b ^= rotl(d+e, 11);
        c += rotl(f^g, 19);
        d ^= rotl(h+a, 23);
        e += rotl(a^b, 3);
        f ^= rotl(c+d, 13);
        g += rotl(e^f, 17);
        h ^= rotl(g+a, 7);
        rk[i] = a ^ c ^ e ^ g;
    }
}
void crypt(const uint8_t key[32], uint8_t *buf, size_t len, bool inv){
    if(len<8) return;
    size_t n = len & ~(size_t)7;          /* process whole 8-byte blocks */
    uint32_t rk[16]; schedule(key, rk);
    for(size_t off=0; off<n; off+=8){
        uint32_t L=load(buf+off), R=load(buf+off+4);
        if(!inv){
            for(int i=0;i<16;i++){ uint32_t nL = R; R = L ^ F(R, rk[i]); L = nL; }
        } else {
            for(int i=15;i>=0;i--){ uint32_t nR = L; L = R ^ F(L, rk[i]); R = nR; }
        }
        store(buf+off, L); store(buf+off+4, R);
    }
    wipe(rk, sizeof rk);
}
}
void feistel_encrypt(const uint8_t key[32], uint8_t *buf, size_t len){ crypt(key,buf,len,false); }
void feistel_decrypt(const uint8_t key[32], uint8_t *buf, size_t len){ crypt(key,buf,len,true); }
}
