#include "chacha20.hpp"
#include "../util/wipe.hpp"
#include <cstring>
namespace rsx {
static inline uint32_t rotl(uint32_t x,int n){return (x<<n)|(x>>(32-n));}
static inline uint32_t load32(const uint8_t *p){return (uint32_t)p[0]|((uint32_t)p[1]<<8)|((uint32_t)p[2]<<16)|((uint32_t)p[3]<<24);}
static inline void store32(uint8_t *p,uint32_t v){p[0]=v;p[1]=v>>8;p[2]=v>>16;p[3]=v>>24;}
static inline void qr(uint32_t &a,uint32_t &b,uint32_t &c,uint32_t &d){
    a+=b;d^=a;d=rotl(d,16); c+=d;b^=c;b=rotl(b,12);
    a+=b;d^=a;d=rotl(d,8);  c+=d;b^=c;b=rotl(b,7);
}
void chacha20_block(const uint8_t key[32], uint32_t counter, const uint8_t nonce[12], uint8_t out[64]){
    uint32_t s[16]={0x61707865,0x3320646e,0x79622d32,0x6b206574,
        load32(key),load32(key+4),load32(key+8),load32(key+12),
        load32(key+16),load32(key+20),load32(key+24),load32(key+28),
        counter, load32(nonce),load32(nonce+4),load32(nonce+8)};
    uint32_t x[16]; memcpy(x,s,sizeof x);
    for(int i=0;i<10;i++){
        qr(x[0],x[4],x[8],x[12]); qr(x[1],x[5],x[9],x[13]);
        qr(x[2],x[6],x[10],x[14]); qr(x[3],x[7],x[11],x[15]);
        qr(x[0],x[5],x[10],x[15]); qr(x[1],x[6],x[11],x[12]);
        qr(x[2],x[7],x[8],x[13]);  qr(x[3],x[4],x[9],x[14]);
    }
    for(int i=0;i<16;i++) store32(out+4*i, x[i]+s[i]);
    wipe(x,sizeof x); wipe(s,sizeof s);
}
void chacha20_xor(const uint8_t key[32], const uint8_t nonce[12], uint32_t counter,
                  const uint8_t *in, uint8_t *out, size_t len){
    size_t done = 0;
    if(len >= 512 && chacha20_have_avx2())
        done = chacha20_xor_avx2(key, nonce, counter, in, out, len);
    if(done < len)
        chacha20_xor_ref(key, nonce, counter + (uint32_t)(done/64), in+done, out+done, len-done);
}
void chacha20_xor_ref(const uint8_t key[32], const uint8_t nonce[12], uint32_t counter,
                      const uint8_t *in, uint8_t *out, size_t len){
    uint8_t block[64];
    size_t off=0;
    while(off<len){
        chacha20_block(key, counter + (uint32_t)(off/64), nonce, block);
        size_t n = len-off; if(n>64) n=64;
        for(size_t i=0;i<n;i++) out[off+i]=in[off+i]^block[i];
        off+=n;
    }
    wipe(block,64);
}

/* ---- Poly1305 (RFC 8439 §2.5) ---- */
struct Poly1305 {
    /* r,s and accumulator as 5x26-bit limbs (or use 3x64 + carry). Use classic 5-limb. */
    uint32_t r[5], h[5];
    uint8_t  pad[16];
    uint8_t  buf[16];
    size_t   buflen;
    bool     finished;
};
static void poly_init(Poly1305 *st, const uint8_t key[32]){
    memset(st,0,sizeof *st);
    uint32_t t0=load32(key), t1=load32(key+4), t2=load32(key+8), t3=load32(key+12);
    st->r[0]= t0                   & 0x3ffffff;
    st->r[1]=(t0>>26 | t1<<6)      & 0x3ffff03;
    st->r[2]=(t1>>20 | t2<<12)     & 0x3ffc0ff;
    st->r[3]=(t2>>14 | t3<<18)     & 0x3f03fff;
    st->r[4]=(t3>>8)               & 0x00fffff;
    memcpy(st->pad, key+16, 16);
}
static void poly_blocks(Poly1305 *st, const uint8_t *m, size_t bytes, uint32_t hibit){
    const uint32_t r0=st->r[0],r1=st->r[1],r2=st->r[2],r3=st->r[3],r4=st->r[4];
    const uint32_t s1=r1*5,s2=r2*5,s3=r3*5,s4=r4*5;
    uint32_t h0=st->h[0],h1=st->h[1],h2=st->h[2],h3=st->h[3],h4=st->h[4];
    while(bytes>=16){
        h0 += (load32(m))                  & 0x3ffffff;
        h1 += (load32(m+3)>>2)             & 0x3ffffff;
        h2 += (load32(m+6)>>4)             & 0x3ffffff;
        h3 += (load32(m+9)>>6)             & 0x3ffffff;
        h4 += (load32(m+12)>>8) | hibit;
        uint64_t d0=(uint64_t)h0*r0+(uint64_t)h1*s4+(uint64_t)h2*s3+(uint64_t)h3*s2+(uint64_t)h4*s1;
        uint64_t d1=(uint64_t)h0*r1+(uint64_t)h1*r0+(uint64_t)h2*s4+(uint64_t)h3*s3+(uint64_t)h4*s2;
        uint64_t d2=(uint64_t)h0*r2+(uint64_t)h1*r1+(uint64_t)h2*r0+(uint64_t)h3*s4+(uint64_t)h4*s3;
        uint64_t d3=(uint64_t)h0*r3+(uint64_t)h1*r2+(uint64_t)h2*r1+(uint64_t)h3*r0+(uint64_t)h4*s4;
        uint64_t d4=(uint64_t)h0*r4+(uint64_t)h1*r3+(uint64_t)h2*r2+(uint64_t)h3*r1+(uint64_t)h4*r0;
        uint64_t c; c=d0>>26; h0=(uint32_t)d0&0x3ffffff; d1+=c;
                  c=d1>>26; h1=(uint32_t)d1&0x3ffffff; d2+=c;
                  c=d2>>26; h2=(uint32_t)d2&0x3ffffff; d3+=c;
                  c=d3>>26; h3=(uint32_t)d3&0x3ffffff; d4+=c;
                  c=d4>>26; h4=(uint32_t)d4&0x3ffffff; h0+=(uint32_t)c*5;
                  c=h0>>26; h0&=0x3ffffff; h1+=(uint32_t)c;
        m+=16; bytes-=16;
    }
    st->h[0]=h0;st->h[1]=h1;st->h[2]=h2;st->h[3]=h3;st->h[4]=h4;
}
static void poly_update(Poly1305 *st, const uint8_t *m, size_t n){
    if(st->buflen){
        size_t want=16-st->buflen; if(want>n) want=n;
        memcpy(st->buf+st->buflen,m,want); st->buflen+=want; m+=want; n-=want;
        if(st->buflen==16){ poly_blocks(st,st->buf,16,1<<24); st->buflen=0; }
    }
    if(n>=16){ size_t nb=n&~(size_t)15; poly_blocks(st,m,nb,1<<24); m+=nb; n-=nb; }
    if(n){ memcpy(st->buf,m,n); st->buflen=n; }
}
static void poly_finish(Poly1305 *st, uint8_t tag[16]){
    if(st->buflen){
        st->buf[st->buflen]=1;
        memset(st->buf+st->buflen+1,0,15-st->buflen);
        poly_blocks(st,st->buf,16,0);
    }
    uint32_t h0=st->h[0],h1=st->h[1],h2=st->h[2],h3=st->h[3],h4=st->h[4];
    uint32_t c; c=h1>>26; h1&=0x3ffffff; h2+=c;
              c=h2>>26; h2&=0x3ffffff; h3+=c;
              c=h3>>26; h3&=0x3ffffff; h4+=c;
              c=h4>>26; h4&=0x3ffffff; h0+=c*5;
              c=h0>>26; h0&=0x3ffffff; h1+=c;
    uint32_t g0=h0+5; c=g0>>26; g0&=0x3ffffff;
    uint32_t g1=h1+c; c=g1>>26; g1&=0x3ffffff;
    uint32_t g2=h2+c; c=g2>>26; g2&=0x3ffffff;
    uint32_t g3=h3+c; c=g3>>26; g3&=0x3ffffff;
    uint32_t g4=h4+c- (1<<26);
    uint32_t mask=(g4>>31)-1; /* if g4 underflowed, mask=0 keep h; else mask=all1s use g */
    g0&=mask; g1&=mask; g2&=mask; g3&=mask; g4&=mask;
    mask=~mask;
    h0=(h0&mask)|g0; h1=(h1&mask)|g1; h2=(h2&mask)|g2; h3=(h3&mask)|g3; h4=(h4&mask)|g4;
    uint64_t f0=((uint64_t)h0    )|((uint64_t)h1<<26);
    uint64_t f1=((uint64_t)h2    )|((uint64_t)h3<<26)|((uint64_t)h4<<52);
    /* actually pack into 128-bit then add pad — use 4x32 */
    uint32_t t0= h0     | (h1<<26);
    uint32_t t1=(h1>>6) | (h2<<20);
    uint32_t t2=(h2>>12)| (h3<<14);
    uint32_t t3=(h3>>18)| (h4<<8);
    (void)f0;(void)f1;
    uint64_t a = (uint64_t)t0 + load32(st->pad);           t0=(uint32_t)a; a>>=32;
             a+= (uint64_t)t1 + load32(st->pad+4);         t1=(uint32_t)a; a>>=32;
             a+= (uint64_t)t2 + load32(st->pad+8);         t2=(uint32_t)a; a>>=32;
             a+= (uint64_t)t3 + load32(st->pad+12);        t3=(uint32_t)a;
    store32(tag,t0); store32(tag+4,t1); store32(tag+8,t2); store32(tag+12,t3);
    wipe(st,sizeof *st);
}

static void write_le64(uint8_t *p, uint64_t v){ for(int i=0;i<8;i++) p[i]=(uint8_t)(v>>(8*i)); }

int aead_chacha20_poly1305_encrypt(const uint8_t key[32], const uint8_t nonce[12],
    const uint8_t *aad, size_t aad_len, const uint8_t *pt, size_t pt_len,
    uint8_t *ct, uint8_t tag[16]){
    uint8_t otk_block[64];
    chacha20_block(key, 0, nonce, otk_block);          /* Poly1305 one-time key */
    if(pt_len) chacha20_xor(key, nonce, 1, pt, ct, pt_len);
    Poly1305 st; poly_init(&st, otk_block);
    if(aad_len) poly_update(&st, aad, aad_len);
    size_t pad = (16 - (aad_len % 16)) % 16;
    uint8_t z[16]{}; if(pad) poly_update(&st, z, pad);
    if(pt_len) poly_update(&st, ct, pt_len);
    pad = (16 - (pt_len % 16)) % 16;
    if(pad) poly_update(&st, z, pad);
    uint8_t lens[16]; write_le64(lens, aad_len); write_le64(lens+8, pt_len);
    poly_update(&st, lens, 16);
    poly_finish(&st, tag);
    wipe(otk_block,64);
    return 0;
}
int aead_chacha20_poly1305_decrypt(const uint8_t key[32], const uint8_t nonce[12],
    const uint8_t *aad, size_t aad_len, const uint8_t *ct, size_t ct_len,
    const uint8_t tag[16], uint8_t *pt){
    uint8_t otk_block[64], expect[16];
    chacha20_block(key, 0, nonce, otk_block);
    Poly1305 st; poly_init(&st, otk_block);
    if(aad_len) poly_update(&st, aad, aad_len);
    size_t pad = (16 - (aad_len % 16)) % 16;
    uint8_t z[16]{}; if(pad) poly_update(&st, z, pad);
    if(ct_len) poly_update(&st, ct, ct_len);
    pad = (16 - (ct_len % 16)) % 16;
    if(pad) poly_update(&st, z, pad);
    uint8_t lens[16]; write_le64(lens, aad_len); write_le64(lens+8, ct_len);
    poly_update(&st, lens, 16);
    poly_finish(&st, expect);
    wipe(otk_block,64);
    if(!ct_eq(expect, tag, 16)){ wipe(expect,16); return -1; }
    wipe(expect,16);
    if(ct_len) chacha20_xor(key, nonce, 1, ct, pt, ct_len);
    return 0;
}
}
