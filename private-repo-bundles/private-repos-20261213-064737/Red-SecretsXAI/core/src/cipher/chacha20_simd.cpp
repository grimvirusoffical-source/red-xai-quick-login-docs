/* B2: AVX2 8-way ChaCha20 (runtime-dispatched). Same keystream as the scalar
 * reference (verified by differential test). Constant-time: no data-dependent
 * branches or tables; only lane-parallel add/xor/rotate. */
#include "chacha20.hpp"
#include "../util/wipe.hpp"
#include <cstring>
#if defined(__x86_64__) || defined(__i386__)
#include <immintrin.h>
#define RSX_HAVE_X86 1
#endif
namespace rsx {
#ifdef RSX_HAVE_X86
static inline uint32_t ld32(const uint8_t *p){uint32_t v; memcpy(&v,p,4); return v;} /* LE host */
__attribute__((target("avx2")))
static inline __m256i rot(__m256i x, int n){
    return _mm256_or_si256(_mm256_slli_epi32(x,n), _mm256_srli_epi32(x,32-n));
}
__attribute__((target("avx2")))
static inline __m256i rot16(__m256i x){
    const __m256i m=_mm256_set_epi8(13,12,15,14,9,8,11,10,5,4,7,6,1,0,3,2,13,12,15,14,9,8,11,10,5,4,7,6,1,0,3,2);
    return _mm256_shuffle_epi8(x,m);
}
__attribute__((target("avx2")))
static inline __m256i rot8(__m256i x){
    const __m256i m=_mm256_set_epi8(14,13,12,15,10,9,8,11,6,5,4,7,2,1,0,3,14,13,12,15,10,9,8,11,6,5,4,7,2,1,0,3);
    return _mm256_shuffle_epi8(x,m);
}
#define QR(a,b,c,d) \
    a=_mm256_add_epi32(a,b); d=rot16(_mm256_xor_si256(d,a)); \
    c=_mm256_add_epi32(c,d); b=rot(_mm256_xor_si256(b,c),12); \
    a=_mm256_add_epi32(a,b); d=rot8(_mm256_xor_si256(d,a)); \
    c=_mm256_add_epi32(c,d); b=rot(_mm256_xor_si256(b,c),7);

/* Produce 8 consecutive blocks (512 B) starting at counter. */
__attribute__((target("avx2")))
static void blocks8(const uint32_t s[16], uint32_t counter, uint8_t out[512]){
    __m256i x[16], o[16];
    for(int i=0;i<16;i++) x[i]=_mm256_set1_epi32((int)s[i]);
    x[12]=_mm256_add_epi32(_mm256_set1_epi32((int)counter), _mm256_setr_epi32(0,1,2,3,4,5,6,7));
    for(int i=0;i<16;i++) o[i]=x[i];
    for(int r=0;r<10;r++){
        QR(x[0],x[4],x[8],x[12]) QR(x[1],x[5],x[9],x[13]) QR(x[2],x[6],x[10],x[14]) QR(x[3],x[7],x[11],x[15])
        QR(x[0],x[5],x[10],x[15]) QR(x[1],x[6],x[11],x[12]) QR(x[2],x[7],x[8],x[13]) QR(x[3],x[4],x[9],x[14])
    }
    alignas(32) uint32_t w[16][8];
    for(int i=0;i<16;i++) _mm256_store_si256((__m256i*)w[i], _mm256_add_epi32(x[i],o[i]));
    for(int b=0;b<8;b++) for(int i=0;i<16;i++) memcpy(out+64*b+4*i, &w[i][b], 4);
    wipe(w,sizeof w); wipe(x,sizeof x); wipe(o,sizeof o);
}
bool chacha20_have_avx2(){
    static int v=-1;
    if(v<0){ __builtin_cpu_init(); v = __builtin_cpu_supports("avx2") ? 1 : 0; }
    return v==1;
}
size_t chacha20_xor_avx2(const uint8_t key[32], const uint8_t nonce[12], uint32_t counter,
                         const uint8_t *in, uint8_t *out, size_t len){
    uint32_t s[16]={0x61707865,0x3320646e,0x79622d32,0x6b206574,
        ld32(key),ld32(key+4),ld32(key+8),ld32(key+12),ld32(key+16),ld32(key+20),ld32(key+24),ld32(key+28),
        counter, ld32(nonce),ld32(nonce+4),ld32(nonce+8)};
    uint8_t ks[512]; size_t off=0;
    while(len-off>=512){
        blocks8(s, counter+(uint32_t)(off/64), ks);
        for(size_t i=0;i<512;i++) out[off+i]=in[off+i]^ks[i];
        off+=512;
    }
    wipe(ks,512); wipe(s,sizeof s);
    return off; /* caller finishes the tail with the scalar path */
}
#else
bool chacha20_have_avx2(){ return false; }
size_t chacha20_xor_avx2(const uint8_t*, const uint8_t*, uint32_t, const uint8_t*, uint8_t*, size_t){ return 0; }
#endif
}
