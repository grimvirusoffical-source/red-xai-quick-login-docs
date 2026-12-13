/* BLAKE2b — RFC 7693. From-scratch, no crypto libs. */
#include "blake2b.hpp"
#include "../util/wipe.hpp"
#include <cstring>
namespace rsx {

static inline uint64_t rotr64(uint64_t x, int n){ return (x>>n)|(x<<(64-n)); }
static inline uint64_t load64(const uint8_t *p){
    uint64_t w=0; for(int i=0;i<8;i++) w|=(uint64_t)p[i]<<(8*i); return w;
}
static inline void store64(uint8_t *p, uint64_t w){
    for(int i=0;i<8;i++) p[i]=(uint8_t)(w>>(8*i));
}

static const uint64_t IV[8]={
    0x6a09e667f3bcc908ULL,0xbb67ae8584caa73bULL,0x3c6ef372fe94f82bULL,0xa54ff53a5f1d36f1ULL,
    0x510e527fade682d1ULL,0x9b05688c2b3e6c1fULL,0x1f83d9abfb41bd6bULL,0x5be0cd19137e2179ULL};
static const uint8_t sigma[12][16]={
    {0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15},
    {14,10,4,8,9,15,13,6,1,12,0,2,11,7,5,3},
    {11,8,12,0,5,2,15,13,10,14,3,6,7,1,9,4},
    {7,9,3,1,13,12,11,14,2,6,5,10,4,0,15,8},
    {9,0,5,7,2,4,10,15,14,1,11,12,6,8,3,13},
    {2,12,6,10,0,11,8,3,4,13,7,5,15,14,1,9},
    {12,5,1,15,14,13,4,10,0,7,6,3,9,2,8,11},
    {13,11,7,14,12,1,3,9,5,0,15,4,8,6,2,10},
    {6,15,14,9,11,3,0,8,12,2,13,7,1,4,10,5},
    {10,2,8,4,7,6,1,5,15,11,9,14,3,12,13,0},
    {0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15},
    {14,10,4,8,9,15,13,6,1,12,0,2,11,7,5,3}};

struct Ctx {
    uint64_t h[8], t[2], f[2];
    uint8_t buf[256]; /* 2 blocks to simplify */
    size_t buflen, outlen;
};

static void G(uint64_t v[16], int a,int b,int c,int d, uint64_t x, uint64_t y){
    v[a]=v[a]+v[b]+x; v[d]=rotr64(v[d]^v[a],32);
    v[c]=v[c]+v[d];   v[b]=rotr64(v[b]^v[c],24);
    v[a]=v[a]+v[b]+y; v[d]=rotr64(v[d]^v[a],16);
    v[c]=v[c]+v[d];   v[b]=rotr64(v[b]^v[c],63);
}

static void compress(Ctx *ctx, const uint8_t block[128], int last){
    uint64_t m[16], v[16];
    for(int i=0;i<16;i++) m[i]=load64(block+8*i);
    for(int i=0;i<8;i++){ v[i]=ctx->h[i]; v[i+8]=IV[i]; }
    v[12]^=ctx->t[0]; v[13]^=ctx->t[1];
    if(last){ v[14]^=0xFFFFFFFFFFFFFFFFULL; }
    for(int r=0;r<12;r++){
        G(v,0,4,8,12,m[sigma[r][0]],m[sigma[r][1]]);
        G(v,1,5,9,13,m[sigma[r][2]],m[sigma[r][3]]);
        G(v,2,6,10,14,m[sigma[r][4]],m[sigma[r][5]]);
        G(v,3,7,11,15,m[sigma[r][6]],m[sigma[r][7]]);
        G(v,0,5,10,15,m[sigma[r][8]],m[sigma[r][9]]);
        G(v,1,6,11,12,m[sigma[r][10]],m[sigma[r][11]]);
        G(v,2,7,8,13,m[sigma[r][12]],m[sigma[r][13]]);
        G(v,3,4,9,14,m[sigma[r][14]],m[sigma[r][15]]);
    }
    for(int i=0;i<8;i++) ctx->h[i]^=v[i]^v[i+8];
    wipe(m,sizeof m); wipe(v,sizeof v);
}

static void increment_counter(Ctx *ctx, uint64_t inc){
    ctx->t[0]+=inc;
    if(ctx->t[0]<inc) ctx->t[1]++;
}

static void init(Ctx *ctx, size_t outlen, const uint8_t *key, size_t keylen){
    memset(ctx,0,sizeof *ctx);
    ctx->outlen=outlen;
    for(int i=0;i<8;i++) ctx->h[i]=IV[i];
    ctx->h[0] ^= 0x01010000ULL ^ ((uint64_t)keylen<<8) ^ (uint64_t)outlen;
    if(keylen>0){
        uint8_t block[128]{};
        memcpy(block,key,keylen);
        /* keyed: process key block as first data */
        memcpy(ctx->buf, block, 128);
        ctx->buflen=128;
        wipe(block,128);
    }
}

static void update(Ctx *ctx, const uint8_t *in, size_t inlen){
    const uint8_t *pin=in;
    size_t left=inlen;
    if(left==0) return;
    size_t fill = 128 - ctx->buflen;
    if(left > fill){
        memcpy(ctx->buf + ctx->buflen, pin, fill);
        increment_counter(ctx, 128);
        compress(ctx, ctx->buf, 0);
        ctx->buflen = 0;
        pin += fill; left -= fill;
        while(left > 128){
            increment_counter(ctx, 128);
            compress(ctx, pin, 0);
            pin += 128; left -= 128;
        }
    }
    memcpy(ctx->buf + ctx->buflen, pin, left);
    ctx->buflen += left;
}

static void final_(Ctx *ctx, uint8_t *out){
    increment_counter(ctx, ctx->buflen);
    memset(ctx->buf + ctx->buflen, 0, 128 - ctx->buflen);
    compress(ctx, ctx->buf, 1);
    uint8_t buffer[64];
    for(int i=0;i<8;i++) store64(buffer+8*i, ctx->h[i]);
    memcpy(out, buffer, ctx->outlen);
    wipe(buffer,64); wipe(ctx, sizeof *ctx);
}

int blake2b(const uint8_t *msg, size_t len, const uint8_t *key, size_t key_len,
            uint8_t *out, size_t out_len){
    if(out_len<1||out_len>64||key_len>64) return -3;
    Ctx ctx; init(&ctx, out_len, key, key_len);
    update(&ctx, msg, len);
    final_(&ctx, out);
    return 0;
}

void blake2b_long(const uint8_t *in, size_t in_len, uint8_t *out, size_t out_len){
    uint8_t pref[4]={(uint8_t)out_len,(uint8_t)(out_len>>8),(uint8_t)(out_len>>16),(uint8_t)(out_len>>24)};
    if(out_len<=64){
        Ctx ctx; init(&ctx, out_len, nullptr, 0);
        update(&ctx, pref, 4);
        if(in_len) update(&ctx, in, in_len);
        final_(&ctx, out);
        return;
    }
    uint8_t V[64];
    Ctx ctx; init(&ctx, 64, nullptr, 0);
    update(&ctx, pref, 4);
    if(in_len) update(&ctx, in, in_len);
    final_(&ctx, V);
    memcpy(out, V, 32);
    size_t produced = 32;
    uint8_t prev[64]; memcpy(prev, V, 64);
    while(out_len - produced > 64){
        blake2b(prev, 64, nullptr, 0, V, 64);
        memcpy(out+produced, V, 32);
        produced += 32;
        memcpy(prev, V, 64);
    }
    size_t last = out_len - produced;
    blake2b(prev, 64, nullptr, 0, V, last);
    memcpy(out+produced, V, last);
    wipe(V,64); wipe(prev,64);
}

}
