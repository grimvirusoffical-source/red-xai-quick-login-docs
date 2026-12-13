/* B2: SIMD ChaCha20 == scalar reference (differential), Argon2 lanes threaded == RFC, perf. */
#include "rsx.h"
#include "cipher/chacha20.hpp"
#include <chrono>
#include <cstdio>
#include <cstring>
#include <vector>
#include <random>
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}
static double now(){return std::chrono::duration<double>(std::chrono::steady_clock::now().time_since_epoch()).count();}
int main(){
  printf("avx2: %s\n", rsx::chacha20_have_avx2()?"yes":"no");
  std::mt19937_64 g(1234);
  bool all=true; int cases=0;
  for(int it=0; it<400; it++){
    uint8_t key[32], nonce[12]; for(auto&b:key)b=g(); for(auto&b:nonce)b=g();
    size_t len = it<50 ? (size_t)it*37 : (size_t)(g()%5000);
    if(it%10==0) len = 512*(1+g()%8) + (g()%3);
    uint32_t ctr = it%7==0 ? 0xFFFFFFFFu-(uint32_t)(g()%10) : (uint32_t)g();  /* incl. 32-bit wrap */
    std::vector<uint8_t> in(len), a(len), b(len); for(auto&x:in)x=g();
    rsx::chacha20_xor(key,nonce,ctr,in.data(),a.data(),len);
    rsx::chacha20_xor_ref(key,nonce,ctr,in.data(),b.data(),len);
    all &= (a==b); cases++;
  }
  check("simd == scalar on 400 random (len, counter incl. wrap)", all);
  /* in-place */
  { uint8_t k[32]={1},n[12]={2}; std::vector<uint8_t> x(4096,7),y=x,z(4096);
    rsx::chacha20_xor(k,n,1,x.data(),x.data(),x.size()); rsx::chacha20_xor_ref(k,n,1,y.data(),z.data(),y.size());
    check("in-place simd == ref", x==z); }
  /* RFC 8439 2.4.2 via public API */
  { const char*pt="Ladies and Gentlemen of the class of '99: If I could offer you only one tip for the future, sunscreen would be it.";
    uint8_t k[32]; for(int i=0;i<32;i++)k[i]=i; uint8_t n[12]={0,0,0,0,0,0,0,0x4a,0,0,0,0};
    size_t L=strlen(pt); std::vector<uint8_t> ct(L); rsx_chacha20(k,n,1,(const uint8_t*)pt,ct.data(),L);
    check("rfc8439 2.4.2 first bytes", ct[0]==0x6e && ct[1]==0x2e && ct[2]==0x35 && ct[L-1]==0x4d); }
  /* perf */
  std::vector<uint8_t> buf(64<<20), o(buf.size()); uint8_t k[32]={0},n[12]={0};
  double t0=now(); rsx::chacha20_xor_ref(k,n,0,buf.data(),o.data(),buf.size()); double tr=now()-t0;
  t0=now(); rsx::chacha20_xor(k,n,0,buf.data(),o.data(),buf.size()); double ts=now()-t0;
  printf("chacha20 64MiB: scalar %.0f MB/s, dispatched %.0f MB/s (x%.1f)\n",64/tr,64/ts,tr/ts);
  /* AEAD throughput */
  uint8_t tag[16]; t0=now(); rsx_aead_encrypt(k,n,nullptr,0,buf.data(),buf.size(),o.data(),tag); double ta=now()-t0;
  printf("aead 64MiB: %.0f MB/s\n",64/ta);
  /* argon2 threaded: p=4 vs p=1 time at 64MiB, and RFC vector covered in test_primitives */
  uint8_t out[32];
  t0=now(); rsx_argon2id((const uint8_t*)"pw",2,(const uint8_t*)"saltsaltsaltsalt",16,1,65536,1,out,32); double a1=now()-t0;
  t0=now(); rsx_argon2id((const uint8_t*)"pw",2,(const uint8_t*)"saltsaltsaltsalt",16,1,65536,4,out,32); double a4=now()-t0;
  printf("argon2id t=1 m=64MiB: p=1 %.2fs, p=4 %.2fs (x%.1f)\n",a1,a4,a1/a4);
  t0=now(); int rc=rsx_argon2id((const uint8_t*)"pw",2,(const uint8_t*)"saltsaltsaltsalt",16,3,262144,4,out,32); double ad=now()-t0;
  printf("argon2id default t=3 m=256MiB p=4: %.2fs\n",ad);
  check("argon2 default params ok", rc==0);
  printf("%d passed, %d failed\n",ok,fail); return fail?1:0;
}
