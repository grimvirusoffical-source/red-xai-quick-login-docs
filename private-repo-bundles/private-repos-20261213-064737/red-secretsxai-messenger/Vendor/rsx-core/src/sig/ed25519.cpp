/* Ed25519 (RFC 8032), written from the specification (ABI 2.13).
 * Field GF(2^255-19) in five 51-bit limbs (unsigned __int128 products), twisted Edwards
 * extended coordinates with the complete unified addition, a fixed 256-step
 * double-and-add with constant-time selection, bit-serial constant-time reduction
 * mod L. Verify is strict: S >= L and non-canonical A encodings are rejected.
 * Mirrors sdk/go/rsx/ed25519.go line for line. */
#include "rsx.h"
#include "../hash/sha512.hpp"
#include "../util/wipe.hpp"
#include <cstring>

namespace {
typedef unsigned __int128 u128;
struct fe { uint64_t v[5]; };
const uint64_t M51 = (1ULL<<51)-1;

inline uint64_t le64(const uint8_t *p){ uint64_t v=0; for(int i=7;i>=0;i--) v=(v<<8)|p[i]; return v; }
inline void put64(uint8_t *p, uint64_t v){ for(int i=0;i<8;i++){ p[i]=(uint8_t)v; v>>=8; } }

void carry(fe &o){
    uint64_t c;
    c=o.v[0]>>51; o.v[0]&=M51; o.v[1]+=c;
    c=o.v[1]>>51; o.v[1]&=M51; o.v[2]+=c;
    c=o.v[2]>>51; o.v[2]&=M51; o.v[3]+=c;
    c=o.v[3]>>51; o.v[3]&=M51; o.v[4]+=c;
    c=o.v[4]>>51; o.v[4]&=M51; o.v[0]+=c*19;
}
void add(fe &o, const fe &a, const fe &b){ for(int i=0;i<5;i++) o.v[i]=a.v[i]+b.v[i]; }
void sub(fe &o, const fe &a, const fe &b){
    fe r;
    r.v[0]=a.v[0]+0xfffffffffffdaULL-b.v[0];
    for(int i=1;i<5;i++) r.v[i]=a.v[i]+0xffffffffffffeULL-b.v[i];
    carry(r); o=r;
}
void mul(fe &o, const fe &a, const fe &b){
    uint64_t a0=a.v[0],a1=a.v[1],a2=a.v[2],a3=a.v[3],a4=a.v[4];
    uint64_t b0=b.v[0],b1=b.v[1],b2=b.v[2],b3=b.v[3],b4=b.v[4];
    uint64_t b1_19=b1*19,b2_19=b2*19,b3_19=b3*19,b4_19=b4*19;
    u128 r0=(u128)a0*b0+(u128)a1*b4_19+(u128)a2*b3_19+(u128)a3*b2_19+(u128)a4*b1_19;
    u128 r1=(u128)a0*b1+(u128)a1*b0+(u128)a2*b4_19+(u128)a3*b3_19+(u128)a4*b2_19;
    u128 r2=(u128)a0*b2+(u128)a1*b1+(u128)a2*b0+(u128)a3*b4_19+(u128)a4*b3_19;
    u128 r3=(u128)a0*b3+(u128)a1*b2+(u128)a2*b1+(u128)a3*b0+(u128)a4*b4_19;
    u128 r4=(u128)a0*b4+(u128)a1*b3+(u128)a2*b2+(u128)a3*b1+(u128)a4*b0;
    uint64_t h0=(uint64_t)r0&M51; r1+=(uint64_t)(r0>>51);
    uint64_t h1=(uint64_t)r1&M51; r2+=(uint64_t)(r1>>51);
    uint64_t h2=(uint64_t)r2&M51; r3+=(uint64_t)(r2>>51);
    uint64_t h3=(uint64_t)r3&M51; r4+=(uint64_t)(r3>>51);
    uint64_t h4=(uint64_t)r4&M51; uint64_t c4=(uint64_t)(r4>>51);
    h0+=c4*19; h1+=h0>>51; h0&=M51;
    o.v[0]=h0; o.v[1]=h1; o.v[2]=h2; o.v[3]=h3; o.v[4]=h4;
}
void sq(fe &o, const fe &a){ mul(o,a,a); }
void sqn(fe &o, const fe &a, int n){ sq(o,a); for(int i=1;i<n;i++) sq(o,o); }
void pow2523(fe &o, const fe &z){
    fe t0,t1,t2;
    sq(t0,z); sqn(t1,t0,2); mul(t1,z,t1); mul(t0,t0,t1); sq(t0,t0); mul(t0,t1,t0);
    sqn(t1,t0,5); mul(t0,t1,t0); sqn(t1,t0,10); mul(t1,t1,t0); sqn(t2,t1,20); mul(t1,t2,t1);
    sqn(t1,t1,10); mul(t0,t1,t0); sqn(t1,t0,50); mul(t1,t1,t0); sqn(t2,t1,100); mul(t1,t2,t1);
    sqn(t1,t1,50); mul(t0,t1,t0); sqn(t0,t0,2); mul(o,t0,z);
}
void inv(fe &o, const fe &z){
    fe t0,t1,t2,t3;
    sq(t0,z); sqn(t1,t0,2); mul(t1,z,t1); mul(t0,t0,t1); sq(t2,t0); mul(t1,t1,t2);
    sqn(t2,t1,5); mul(t1,t2,t1); sqn(t2,t1,10); mul(t2,t2,t1); sqn(t3,t2,20); mul(t2,t3,t2);
    sqn(t2,t2,10); mul(t1,t2,t1); sqn(t2,t1,50); mul(t2,t2,t1); sqn(t3,t2,100); mul(t2,t3,t2);
    sqn(t2,t2,50); mul(t1,t2,t1); sqn(t1,t1,5); mul(o,t1,t0);
}
void frombytes(fe &o, const uint8_t *b){
    o.v[0]=le64(b)&M51; o.v[1]=(le64(b+6)>>3)&M51; o.v[2]=(le64(b+12)>>6)&M51;
    o.v[3]=(le64(b+19)>>1)&M51; o.v[4]=(le64(b+24)>>12)&M51;
}
void tobytes(uint8_t *b, const fe &a){
    fe t=a; carry(t); carry(t);
    uint64_t q=(t.v[0]+19)>>51; q=(t.v[1]+q)>>51; q=(t.v[2]+q)>>51; q=(t.v[3]+q)>>51; q=(t.v[4]+q)>>51;
    t.v[0]+=19*q;
    uint64_t c;
    c=t.v[0]>>51; t.v[0]&=M51; t.v[1]+=c;
    c=t.v[1]>>51; t.v[1]&=M51; t.v[2]+=c;
    c=t.v[2]>>51; t.v[2]&=M51; t.v[3]+=c;
    c=t.v[3]>>51; t.v[3]&=M51; t.v[4]+=c; t.v[4]&=M51;
    put64(b,    t.v[0]|t.v[1]<<51);
    put64(b+8,  t.v[1]>>13|t.v[2]<<38);
    put64(b+16, t.v[2]>>26|t.v[3]<<25);
    put64(b+24, t.v[3]>>39|t.v[4]<<12);
}
bool iszero(const fe &a){ uint8_t b[32], z[32]={}; tobytes(b,a); return rsx::ct_eq(b,z,32); }
uint64_t isneg(const fe &a){ uint8_t b[32]; tobytes(b,a); return b[0]&1; }
void neg(fe &o, const fe &a){ fe z={{0,0,0,0,0}}; sub(o,z,a); }
void cmov(fe &o, const fe &a, uint64_t c){ uint64_t m=0-c; for(int i=0;i<5;i++) o.v[i]^=m&(o.v[i]^a.v[i]); }
bool feeq(const fe &a, const fe &b){ uint8_t x[32],y[32]; tobytes(x,a); tobytes(y,b); return rsx::ct_eq(x,y,32); }

struct pt { fe X,Y,Z,T; };
const fe ONE={{1,0,0,0,0}};
fe D, D2, SQRTM1; pt BASE; bool inited=false;

void ident(pt &p){ p.X=fe{{0,0,0,0,0}}; p.Y=ONE; p.Z=ONE; p.T=fe{{0,0,0,0,0}}; }
void padd(pt &o, const pt &p, const pt &q){
    fe a,b,c,d,e,f,g,h,t;
    sub(a,p.Y,p.X); sub(t,q.Y,q.X); mul(a,a,t);
    add(b,p.Y,p.X); add(t,q.Y,q.X); mul(b,b,t);
    mul(c,p.T,q.T); mul(c,c,D2);
    mul(d,p.Z,q.Z); add(d,d,d);
    sub(e,b,a); sub(f,d,c); add(g,d,c); add(h,b,a);
    mul(o.X,e,f); mul(o.Y,g,h); mul(o.T,e,h); mul(o.Z,f,g);
}
void pcmov(pt &o, const pt &a, uint64_t c){ cmov(o.X,a.X,c); cmov(o.Y,a.Y,c); cmov(o.Z,a.Z,c); cmov(o.T,a.T,c); }
void smul(pt &o, const uint8_t k[32], const pt &p){
    pt q, r; ident(q);
    for(int i=255;i>=0;i--){
        padd(q,q,q); padd(r,q,p);
        pcmov(q,r,(uint64_t)(k[i>>3]>>(i&7))&1);
    }
    o=q;
}
void encode(uint8_t b[32], const pt &p){
    fe zi,x,y; inv(zi,p.Z); mul(x,p.X,zi); mul(y,p.Y,zi);
    tobytes(b,y); b[31]^=(uint8_t)(isneg(x)<<7);
}
bool decode(pt &p, const uint8_t in[32]){
    uint8_t yb[32]; memcpy(yb,in,32);
    uint8_t sign=yb[31]>>7; yb[31]&=0x7f;
    fe y; frombytes(y,yb);
    uint8_t chk[32]; tobytes(chk,y);
    if(!rsx::ct_eq(chk,yb,32)) return false;
    fe u,v,y2,v3,v7,x,vx2,t,negu;
    sq(y2,y); sub(u,y2,ONE); mul(v,y2,D); add(v,v,ONE); carry(v);
    sq(v3,v); mul(v3,v3,v); sq(v7,v3); mul(v7,v7,v);
    mul(t,u,v7); pow2523(t,t); mul(x,u,v3); mul(x,x,t);
    sq(vx2,x); mul(vx2,vx2,v); neg(negu,u);
    if(!feeq(vx2,u)){
        if(!feeq(vx2,negu)) return false;
        mul(x,x,SQRTM1);
    }
    if(iszero(x) && sign==1) return false;
    if(isneg(x)!=sign) neg(x,x);
    p.X=x; p.Y=y; p.Z=ONE; mul(p.T,x,y);
    return true;
}
void init(){
    if(inited) return;
    fe n={{121665,0,0,0,0}}, dd={{121666,0,0,0,0}}, iv;
    inv(iv,dd); mul(D,n,iv); neg(D,D); add(D2,D,D); carry(D2);
    fe two={{2,0,0,0,0}}, t; pow2523(t,two); sq(t,t); mul(SQRTM1,t,two);
    uint8_t bb[32]; bb[0]=0x58; for(int i=1;i<32;i++) bb[i]=0x66;
    decode(BASE,bb);
    inited=true;
}
struct InitOnce { InitOnce(){ init(); } } init_once;

const uint64_t L[4]={0x5812631a5cf5d3edULL,0x14def9dea2f79cd6ULL,0,0x1000000000000000ULL};
inline uint64_t sbb(uint64_t a, uint64_t b, uint64_t &borrow){
    u128 d=(u128)a-b-borrow; borrow=(uint64_t)(d>>64)&1; return (uint64_t)d;
}
void screduce(const uint64_t x[8], uint64_t r[4]){
    r[0]=r[1]=r[2]=r[3]=0;
    for(int i=511;i>=0;i--){
        r[3]=r[3]<<1|r[2]>>63; r[2]=r[2]<<1|r[1]>>63; r[1]=r[1]<<1|r[0]>>63;
        r[0]=r[0]<<1|((x[i>>6]>>(i&63))&1);
        uint64_t t[4], b=0;
        for(int j=0;j<4;j++) t[j]=sbb(r[j],L[j],b);
        uint64_t m=b-1;
        for(int j=0;j<4;j++) r[j]=(r[j]&~m)|(t[j]&m);
    }
}
void sc64(const uint8_t b[64], uint64_t r[4]){ uint64_t x[8]; for(int i=0;i<8;i++) x[i]=le64(b+8*i); screduce(x,r); }
void scbytes(const uint64_t s[4], uint8_t o[32]){ for(int i=0;i<4;i++) put64(o+8*i,s[i]); }
void scmuladd(const uint64_t a[4], const uint64_t b[4], const uint64_t c[4], uint64_t r[4]){
    uint64_t x[8]={};
    for(int i=0;i<4;i++){
        uint64_t carry_=0;
        for(int j=0;j<4;j++){
            u128 p=(u128)a[i]*b[j]+x[i+j]+carry_;
            x[i+j]=(uint64_t)p; carry_=(uint64_t)(p>>64);
        }
        x[i+4]=carry_;
    }
    uint64_t cc=0;
    for(int i=0;i<8;i++){ u128 s=(u128)x[i]+(i<4?c[i]:0)+cc; x[i]=(uint64_t)s; cc=(uint64_t)(s>>64); }
    screduce(x,r);
    rsx::wipe(x,sizeof x);
}
bool sccanonical(const uint8_t s[32]){
    uint64_t b=0; for(int i=0;i<4;i++) sbb(le64(s+8*i),L[i],b); return b==1;
}
void expand(const uint8_t seed[32], uint8_t a[32], uint8_t prefix[32]){
    uint8_t h[64]; rsx::sha512(seed,32,h);
    memcpy(a,h,32); memcpy(prefix,h+32,32);
    a[0]&=248; a[31]&=127; a[31]|=64;
    rsx::wipe(h,64);
}
}

extern "C" {
int rsx_ed25519_seed_keypair(const uint8_t seed[32], uint8_t pub[32], uint8_t priv[64]){
    if(!seed||!pub||!priv) return RSX_E_PARAM;
    init();
    uint8_t a[32], prefix[32]; expand(seed,a,prefix);
    pt A; smul(A,a,BASE);
    uint8_t P[32]; encode(P,A);
    memmove(priv,seed,32); memcpy(priv+32,P,32); memcpy(pub,P,32);
    rsx::wipe(a,32); rsx::wipe(prefix,32); rsx::wipe(&A,sizeof A);
    return RSX_OK;
}
int rsx_ed25519_keypair(uint8_t pub[32], uint8_t priv[64]){
    if(!pub||!priv) return RSX_E_PARAM;
    uint8_t seed[32];
    if(rsx::random_bytes(seed,32)!=0) return RSX_E_RNG;
    int rc=rsx_ed25519_seed_keypair(seed,pub,priv);
    rsx::wipe(seed,32); return rc;
}
int rsx_ed25519_sign(const uint8_t priv[64], const uint8_t *msg, size_t len, uint8_t sig[64]){
    if(!priv||!sig||(len&&!msg)) return RSX_E_PARAM;
    init();
    uint8_t a[32], prefix[32], h[64]; expand(priv,a,prefix);
    rsx::Sha512 s; s.init(); s.update(prefix,32); s.update(msg,len); s.final(h);
    uint64_t r[4]; sc64(h,r);
    uint8_t rb[32]; scbytes(r,rb);
    pt R; smul(R,rb,BASE);
    uint8_t out[64]; encode(out,R);
    s.init(); s.update(out,32); s.update(priv+32,32); s.update(msg,len); s.final(h);
    uint64_t k[4]; sc64(h,k);
    uint64_t av[4]; for(int i=0;i<4;i++) av[i]=le64(a+8*i);
    uint64_t S[4]; scmuladd(k,av,r,S);
    scbytes(S,out+32);
    memcpy(sig,out,64);
    rsx::wipe(a,32); rsx::wipe(prefix,32); rsx::wipe(h,64); rsx::wipe(r,sizeof r);
    rsx::wipe(rb,32); rsx::wipe(av,sizeof av); rsx::wipe(&R,sizeof R);
    return RSX_OK;
}
int rsx_ed25519_verify(const uint8_t pub[32], const uint8_t *msg, size_t len, const uint8_t sig[64]){
    if(!pub||!sig||(len&&!msg)) return RSX_E_PARAM;
    init();
    if(!sccanonical(sig+32)) return RSX_E_AUTH;
    pt A; if(!decode(A,pub)) return RSX_E_AUTH;
    uint8_t h[64]; rsx::Sha512 s; s.init(); s.update(sig,32); s.update(pub,32); s.update(msg,len); s.final(h);
    uint64_t k[4]; sc64(h,k); uint8_t kb[32]; scbytes(k,kb);
    pt sB, kA, nA=A, Rp;
    neg(nA.X,A.X); neg(nA.T,A.T);
    smul(sB,sig+32,BASE); smul(kA,kb,nA); padd(Rp,sB,kA);
    uint8_t enc[32]; encode(enc,Rp);
    return rsx::ct_eq(enc,sig,32) ? RSX_OK : RSX_E_AUTH;
}
}
