/* SHA-512 (FIPS 180-4) and SHA-1 (FIPS 180-4, used only for HMAC-SHA1 in HOTP/TOTP). */
#include "sha512.hpp"
#include "../util/wipe.hpp"
#include <cstring>
namespace rsx {
namespace {
const uint64_t K512[80] = {
0x428a2f98d728ae22ULL,0x7137449123ef65cdULL,0xb5c0fbcfec4d3b2fULL,0xe9b5dba58189dbbcULL,0x3956c25bf348b538ULL,
0x59f111f1b605d019ULL,0x923f82a4af194f9bULL,0xab1c5ed5da6d8118ULL,0xd807aa98a3030242ULL,0x12835b0145706fbeULL,
0x243185be4ee4b28cULL,0x550c7dc3d5ffb4e2ULL,0x72be5d74f27b896fULL,0x80deb1fe3b1696b1ULL,0x9bdc06a725c71235ULL,
0xc19bf174cf692694ULL,0xe49b69c19ef14ad2ULL,0xefbe4786384f25e3ULL,0x0fc19dc68b8cd5b5ULL,0x240ca1cc77ac9c65ULL,
0x2de92c6f592b0275ULL,0x4a7484aa6ea6e483ULL,0x5cb0a9dcbd41fbd4ULL,0x76f988da831153b5ULL,0x983e5152ee66dfabULL,
0xa831c66d2db43210ULL,0xb00327c898fb213fULL,0xbf597fc7beef0ee4ULL,0xc6e00bf33da88fc2ULL,0xd5a79147930aa725ULL,
0x06ca6351e003826fULL,0x142929670a0e6e70ULL,0x27b70a8546d22ffcULL,0x2e1b21385c26c926ULL,0x4d2c6dfc5ac42aedULL,
0x53380d139d95b3dfULL,0x650a73548baf63deULL,0x766a0abb3c77b2a8ULL,0x81c2c92e47edaee6ULL,0x92722c851482353bULL,
0xa2bfe8a14cf10364ULL,0xa81a664bbc423001ULL,0xc24b8b70d0f89791ULL,0xc76c51a30654be30ULL,0xd192e819d6ef5218ULL,
0xd69906245565a910ULL,0xf40e35855771202aULL,0x106aa07032bbd1b8ULL,0x19a4c116b8d2d0c8ULL,0x1e376c085141ab53ULL,
0x2748774cdf8eeb99ULL,0x34b0bcb5e19b48a8ULL,0x391c0cb3c5c95a63ULL,0x4ed8aa4ae3418acbULL,0x5b9cca4f7763e373ULL,
0x682e6ff3d6b2b8a3ULL,0x748f82ee5defb2fcULL,0x78a5636f43172f60ULL,0x84c87814a1f0ab72ULL,0x8cc702081a6439ecULL,
0x90befffa23631e28ULL,0xa4506cebde82bde9ULL,0xbef9a3f7b2c67915ULL,0xc67178f2e372532bULL,0xca273eceea26619cULL,
0xd186b8c721c0c207ULL,0xeada7dd6cde0eb1eULL,0xf57d4f7fee6ed178ULL,0x06f067aa72176fbaULL,0x0a637dc5a2c898a6ULL,
0x113f9804bef90daeULL,0x1b710b35131c471bULL,0x28db77f523047d84ULL,0x32caab7b40c72493ULL,0x3c9ebe0a15c9bebcULL,
0x431d67c49c100d4cULL,0x4cc5d4becb3e42b6ULL,0x597f299cfc657e2aULL,0x5fcb6fab3ad6faecULL,0x6c44198c4a475817ULL};
inline uint64_t ror(uint64_t x,int n){ return (x>>n)|(x<<(64-n)); }
inline uint32_t rol32(uint32_t x,int n){ return (x<<n)|(x>>(32-n)); }
inline uint64_t ld64(const uint8_t*p){ uint64_t v=0; for(int i=0;i<8;i++) v=(v<<8)|p[i]; return v; }
inline uint32_t ld32(const uint8_t*p){ return ((uint32_t)p[0]<<24)|((uint32_t)p[1]<<16)|((uint32_t)p[2]<<8)|p[3]; }
inline void st64(uint8_t*p,uint64_t v){ for(int i=7;i>=0;i--){ p[i]=(uint8_t)v; v>>=8; } }
inline void st32(uint8_t*p,uint32_t v){ p[0]=v>>24; p[1]=v>>16; p[2]=v>>8; p[3]=(uint8_t)v; }
}

void Sha512::init(){
    static const uint64_t iv[8]={0x6a09e667f3bcc908ULL,0xbb67ae8584caa73bULL,0x3c6ef372fe94f82bULL,0xa54ff53a5f1d36f1ULL,
                                 0x510e527fade682d1ULL,0x9b05688c2b3e6c1fULL,0x1f83d9abfb41bd6bULL,0x5be0cd19137e2179ULL};
    memcpy(h,iv,sizeof h); n=0; len=0;
}
void Sha512::block(const uint8_t *p){
    uint64_t w[80];
    for(int i=0;i<16;i++) w[i]=ld64(p+8*i);
    for(int i=16;i<80;i++){
        uint64_t s0=ror(w[i-15],1)^ror(w[i-15],8)^(w[i-15]>>7);
        uint64_t s1=ror(w[i-2],19)^ror(w[i-2],61)^(w[i-2]>>6);
        w[i]=w[i-16]+s0+w[i-7]+s1;
    }
    uint64_t a=h[0],b=h[1],c=h[2],d=h[3],e=h[4],f=h[5],g=h[6],hh=h[7];
    for(int i=0;i<80;i++){
        uint64_t t1=hh+(ror(e,14)^ror(e,18)^ror(e,41))+((e&f)^(~e&g))+K512[i]+w[i];
        uint64_t t2=(ror(a,28)^ror(a,34)^ror(a,39))+((a&b)^(a&c)^(b&c));
        hh=g; g=f; f=e; e=d+t1; d=c; c=b; b=a; a=t1+t2;
    }
    h[0]+=a;h[1]+=b;h[2]+=c;h[3]+=d;h[4]+=e;h[5]+=f;h[6]+=g;h[7]+=hh;
    wipe(w,sizeof w);
}
void Sha512::update(const uint8_t *p, size_t l){
    len+=l;
    while(l){
        size_t k=128-n; if(k>l) k=l;
        memcpy(buf+n,p,k); n+=k; p+=k; l-=k;
        if(n==128){ block(buf); n=0; }
    }
}
void Sha512::final(uint8_t out[64]){
    uint64_t bits=len*8;
    uint8_t pad=0x80; update(&pad,1);
    uint8_t z=0; while(n!=112) update(&z,1);
    uint8_t lb[16]={}; st64(lb+8,bits); update(lb,16);
    for(int i=0;i<8;i++) st64(out+8*i,h[i]);
    wipe(this,sizeof *this);
}
void sha512(const uint8_t *msg, size_t len, uint8_t out[64]){ Sha512 s; s.init(); s.update(msg,len); s.final(out); }

void Sha1::init(){
    h[0]=0x67452301; h[1]=0xEFCDAB89; h[2]=0x98BADCFE; h[3]=0x10325476; h[4]=0xC3D2E1F0; n=0; len=0;
}
void Sha1::block(const uint8_t *p){
    uint32_t w[80];
    for(int i=0;i<16;i++) w[i]=ld32(p+4*i);
    for(int i=16;i<80;i++) w[i]=rol32(w[i-3]^w[i-8]^w[i-14]^w[i-16],1);
    uint32_t a=h[0],b=h[1],c=h[2],d=h[3],e=h[4];
    for(int i=0;i<80;i++){
        uint32_t f,k;
        if(i<20){ f=(b&c)|(~b&d); k=0x5A827999; }
        else if(i<40){ f=b^c^d; k=0x6ED9EBA1; }
        else if(i<60){ f=(b&c)|(b&d)|(c&d); k=0x8F1BBCDC; }
        else { f=b^c^d; k=0xCA62C1D6; }
        uint32_t t=rol32(a,5)+f+e+k+w[i];
        e=d; d=c; c=rol32(b,30); b=a; a=t;
    }
    h[0]+=a;h[1]+=b;h[2]+=c;h[3]+=d;h[4]+=e;
    wipe(w,sizeof w);
}
void Sha1::update(const uint8_t *p, size_t l){
    len+=l;
    while(l){
        size_t k=64-n; if(k>l) k=l;
        memcpy(buf+n,p,k); n+=k; p+=k; l-=k;
        if(n==64){ block(buf); n=0; }
    }
}
void Sha1::final(uint8_t out[20]){
    uint64_t bits=len*8;
    uint8_t pad=0x80; update(&pad,1);
    uint8_t z=0; while(n!=56) update(&z,1);
    uint8_t lb[8]; st64(lb,bits); update(lb,8);
    for(int i=0;i<5;i++) st32(out+4*i,h[i]);
    wipe(this,sizeof *this);
}
void sha1(const uint8_t *msg, size_t len, uint8_t out[20]){ Sha1 s; s.init(); s.update(msg,len); s.final(out); }

void hmac_sha1(const uint8_t *key, size_t klen, const uint8_t *msg, size_t mlen, uint8_t out[20]){
    uint8_t k[64]={}, ip[64], op[64], ih[20];
    if(klen>64) sha1(key,klen,k); else if(klen) memcpy(k,key,klen);
    for(int i=0;i<64;i++){ ip[i]=k[i]^0x36; op[i]=k[i]^0x5c; }
    Sha1 s; s.init(); s.update(ip,64); s.update(msg,mlen); s.final(ih);
    s.init(); s.update(op,64); s.update(ih,20); s.final(out);
    wipe(k,64); wipe(ip,64); wipe(op,64); wipe(ih,20);
}
}
