/* B2: librsx ChaCha20 (AVX2 dispatch) vs independent scalar RFC 8439. */
#include "rsx.h"
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <vector>
static inline uint32_t rl(uint32_t v,int c){return (v<<c)|(v>>(32-c));}
#define QR(a,b,c,d) a+=b;d^=a;d=rl(d,16);c+=d;b^=c;b=rl(b,12);a+=b;d^=a;d=rl(d,8);c+=d;b^=c;b=rl(b,7);
static void ref(const uint8_t k[32],const uint8_t n[12],uint32_t ctr,const uint8_t*in,uint8_t*out,size_t len){
  uint32_t st[16]={0x61707865,0x3320646e,0x79622d32,0x6b206574};
  for(int i=0;i<8;i++) memcpy(&st[4+i],k+4*i,4);
  memcpy(&st[13],n,4);memcpy(&st[14],n+4,4);memcpy(&st[15],n+8,4);
  for(size_t off=0;off<len;off+=64){
    st[12]=ctr++; uint32_t x[16]; memcpy(x,st,64);
    for(int r=0;r<10;r++){QR(x[0],x[4],x[8],x[12])QR(x[1],x[5],x[9],x[13])QR(x[2],x[6],x[10],x[14])QR(x[3],x[7],x[11],x[15])
      QR(x[0],x[5],x[10],x[15])QR(x[1],x[6],x[11],x[12])QR(x[2],x[7],x[8],x[13])QR(x[3],x[4],x[9],x[14])}
    uint8_t ks[64]; for(int i=0;i<16;i++){uint32_t v=x[i]+st[i]; memcpy(ks+4*i,&v,4);}
    for(size_t i=0;i<64&&off+i<len;i++) out[off+i]=in[off+i]^ks[i];
  }
}
int main(){
  srand(99); int bad=0, n=0;
  std::vector<size_t> lens={0,1,63,64,65,255,256,257,511,512,1023,1024,2048,4095,4096,8192};
  for(int t=0;t<(int)lens.size();t++){
    size_t L=lens[t];
    for(int trial=0;trial<30;trial++){
      uint8_t k[32],nonce[12]; rsx_random(k,32); rsx_random(nonce,12);
      uint32_t ctr=(uint32_t)rand(); if(trial%5==0) ctr=0xfffffff0u; /* wrap */
      std::vector<uint8_t> in(L?L:1), a(L?L:1), b(L?L:1);
      if(L) rsx_random(in.data(),L);
      rsx_chacha20(k,nonce,ctr,in.data(),a.data(),L);
      ref(k,nonce,ctr,in.data(),b.data(),L);
      if(L && memcmp(a.data(),b.data(),L)) bad++;
      /* in-place */
      std::vector<uint8_t> ip=in;
      rsx_chacha20(k,nonce,ctr,ip.data(),ip.data(),L);
      if(L && memcmp(ip.data(),b.data(),L)) bad++;
      n+=2;
    }
  }
  printf("%s B2 differential vs scalar ref: %d cases, %d mismatches\n", bad?"FAIL":"PASS", n, bad);
  return bad?1:0;
}
