#include "rsx.h"
#include "cipher/feistel.hpp"
#include <cstdio>
#include <cstring>
#include <string>
#include <vector>
#include <unistd.h>
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}
int main(){
  setenv("RSX_ARGON2_M_KIB","32",1); setenv("RSX_ARGON2_T","1",1); setenv("RSX_ARGON2_P","1",1);
  uint8_t key[32]; rsx_random(key,32);
  for(size_t n: {0ul,1ul,7ul,8ul,9ul,64ul,1000ul,65536ul}){
    std::vector<uint8_t> a(n), b; for(size_t i=0;i<n;i++) a[i]=(uint8_t)(i*17+3);
    b=a; rsx::feistel_encrypt(key,b.data(),n); rsx::feistel_decrypt(key,b.data(),n);
    check(("roundtrip n="+std::to_string(n)).c_str(), a==b);
    if(n>=8){ b=a; rsx::feistel_encrypt(key,b.data(),n); check(("scrambles n="+std::to_string(n)).c_str(), b!=a); }
  }
  /* invertibility: encrypt o decrypt = id; two encrypts != id */
  std::vector<uint8_t> x(64,5), y=x; rsx::feistel_encrypt(key,y.data(),64); auto z=y;
  rsx::feistel_encrypt(key,z.data(),64); check("not involution", z!=x);
  std::string km="/tmp/b7_"+std::to_string(getpid()); int err;
  rsx_session*s=rsx_session_open((const uint8_t*)"pw",2,km.c_str(),&err);
  uint8_t*inner; size_t il; rsx_seal3(s,nullptr,0,(const uint8_t*)"secret",6,&inner,&il);
  uint8_t*wrap; size_t wl; check("outer wrap", rsx_outer_wrap(s,inner,il,&wrap,&wl)==RSX_OK && wl==21+il && !memcmp(wrap,"RSXO",4) && wrap[4]==1);
  check("outer looks different", memcmp(wrap+21,inner,il)!=0);
  uint8_t*back; size_t bl; check("outer unwrap", rsx_outer_unwrap(s,wrap,wl,&back,&bl)==RSX_OK && bl==il && !memcmp(back,inner,il));
  uint8_t*pt; size_t pl; check("inner still opens", rsx_open3(s,nullptr,0,back,bl,&pt,&pl)==RSX_OK && pl==6);
  /* wrong session */
  std::string km2=km+"2"; rsx_session*s2=rsx_session_open((const uint8_t*)"other",5,km2.c_str(),&err);
  uint8_t*w2; size_t w2l; rsx_outer_unwrap(s2,wrap,wl,&w2,&w2l);
  /* unwrap "succeeds" structurally but inner AEAD fails — Feistel doesn't authenticate */
  check("wrong KEK: unwrap is garbage (AEAD fails)", rsx_open3(s2,nullptr,0,w2,w2l,&pt,&pl)!=RSX_OK);
  rsx_free(w2); rsx_free(pt); rsx_free(back); rsx_free(wrap); rsx_free(inner);
  /* tamper salt */
  uint8_t*w3; rsx_outer_wrap(s, (const uint8_t*)"RSX3fake............", 20, &w3, &wl);
  w3[10]^=1; uint8_t*b3; check("tampered salt still returns bytes (no auth in outer)", rsx_outer_unwrap(s,w3,wl,&b3,&bl)==RSX_OK);
  rsx_free(b3); rsx_free(w3);
  rsx_session_close(s); rsx_session_close(s2);
  unlink(km.c_str()); unlink((km+".gen").c_str()); unlink(km2.c_str()); unlink((km2+".gen").c_str());
  printf("%d passed, %d failed\n",ok,fail); return fail?1:0;
}
