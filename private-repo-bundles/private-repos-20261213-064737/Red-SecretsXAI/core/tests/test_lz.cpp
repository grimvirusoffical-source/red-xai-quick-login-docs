#include "archive/lz.hpp"
#include <cstdio>
#include <cstring>
#include <random>
#include <string>
#include <vector>
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}
static bool roundtrip(const uint8_t*in,size_t n){
  std::vector<uint8_t> c(rsx::lz_bound(n)+16), o(n?n:1);
  size_t cl=rsx::lz_compress(in,n,c.data(),c.size()); if(!cl && n) return false;
  if(!n){ uint8_t tiny[16]; cl=rsx::lz_compress(in,0,tiny,sizeof tiny); return cl && rsx::lz_decompress(tiny,cl,o.data(),0)==0; }
  return rsx::lz_decompress(c.data(),cl,o.data(),n)==0 && !memcmp(o.data(),in,n);
}
int main(){
  check("empty", roundtrip(nullptr,0));
  for(size_t n: {1ul,15ul,16ul,255ul,256ul,4096ul,65536ul}){ std::vector<uint8_t> v(n,0x41); check(("zeros "+std::to_string(n)).c_str(), roundtrip(v.data(),n)); }
  std::mt19937_64 g(1); std::vector<uint8_t> r(100000); for(auto&b:r)b=(uint8_t)g(); check("random 100k", roundtrip(r.data(),r.size()));
  std::vector<uint8_t> rep; for(int i=0;i<1000;i++){ const char*s="abcdefgh"; rep.insert(rep.end(),s,s+8); }
  check("repeating", roundtrip(rep.data(),rep.size()));
  uint8_t o[16]; uint8_t bad[]={0xF0,10}; check("trunc literal rejected", rsx::lz_decompress(bad,2,o,16)!=0);
  uint8_t bad2[]={0x01,0,0, 0x01,0x00}; check("bad offset rejected", rsx::lz_decompress(bad2,5,o,16)!=0);
  printf("%d passed, %d failed\n",ok,fail); return fail?1:0;
}
