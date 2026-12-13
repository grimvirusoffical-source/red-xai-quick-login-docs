/* B5: RSXC capability header + size bands, no silent downgrade. */
#include "rsx.h"
#include <cstdio>
#include <cstring>
#include <string>
#include <vector>
#include <unistd.h>
#include <sys/stat.h>
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}
int main(){
  setenv("RSX_ARGON2_M_KIB","32",1); setenv("RSX_ARGON2_T","1",1); setenv("RSX_ARGON2_P","1",1);
  std::string km="/tmp/rsx_b5_"+std::to_string(getpid());
  int err=0; rsx_session*s=rsx_session_open((const uint8_t*)"pw",2,km.c_str(),&err);
  printf("band table (user_aad_len=0):\n");
  for(uint32_t b=0;b<RSX_BAND_COUNT;b++) printf("  band %u: capacity %llu B, inner pt %llu B, total %llu B\n",b,
     (unsigned long long)rsx_band_capacity(b),(unsigned long long)rsx_band_plaintext(b),(unsigned long long)rsx_band_total_size(b,0));
  /* every length in a band -> identical total size */
  bool same=true; std::vector<size_t> lens={0,1,100,247,248};
  for(size_t L: lens){ std::vector<uint8_t> d(L,7); uint8_t*o; size_t ol;
    if(rsx_sealc(s,nullptr,0,d.data(),L,0,&o,&ol)!=RSX_OK){ same=false; continue; }
    same &= ol==rsx_band_total_size(0,0); rsx_free(o); }
  check("band 0: lengths 0..248 all same total size", same);
  { std::vector<uint8_t> d(249); uint8_t*o; size_t ol; check("band 0 overflow -> RANGE", rsx_sealc(s,nullptr,0,d.data(),249,0,&o,&ol)==RSX_E_RANGE); }
  bool sizes=true;
  for(uint32_t b=0;b<8;b++){ size_t L=rsx_band_capacity(b); std::vector<uint8_t> d(L,1); uint8_t*o; size_t ol;
    sizes &= rsx_sealc(s,(const uint8_t*)"ab",2,d.data(),L,(int)b,&o,&ol)==RSX_OK && ol==rsx_band_total_size(b,2);
    uint8_t*p; size_t pl; uint32_t c=0;
    sizes &= rsx_openc(s,(const uint8_t*)"ab",2,o,ol,RSX_CAP_PADDED,&p,&pl,&c)==RSX_OK && pl==L && c==(RSX_CAP_PADDED|RSX_CAP_RSX3V2);
    rsx_free(p); rsx_free(o); }
  check("bands 0..7 at full capacity: exact total size + roundtrip", sizes);
  check("auto band picks smallest", rsx_band_for_len(248)==0 && rsx_band_for_len(249)==1 && rsx_band_for_len(1<<20)==7);
  const char*msg="attack at dawn"; size_t ml=strlen(msg);
  uint8_t*b; size_t bl; rsx_sealc(s,(const uint8_t*)"ctx",3,(const uint8_t*)msg,ml,RSX_BAND_AUTO,&b,&bl);
  printf("header bytes: %02x %02x %02x %02x %02x %02x %02x %02x\n",b[0],b[1],b[2],b[3],b[4],b[5],b[6],b[7]);
  check("header = RSXC 01 00 0003", !memcmp(b,"RSXC\x01\x00\x00\x03",8));
  uint8_t*p; size_t pl; uint32_t c;
  check("open ok", rsx_openc(s,(const uint8_t*)"ctx",3,b,bl,RSX_CAP_PADDED,&p,&pl,&c)==RSX_OK && pl==ml && !memcmp(p,msg,ml)); rsx_free(p);
  auto mut=[&](int off,uint8_t v){ std::vector<uint8_t> t(b,b+bl); t[off]=v; return t; };
  { auto t=mut(7,0x02); check("strip PADDED cap bit -> rejected", rsx_openc(s,(const uint8_t*)"ctx",3,t.data(),t.size(),0,&p,&pl,&c)!=RSX_OK); }
  { auto t=mut(5,1); check("relabel band -> rejected", rsx_openc(s,(const uint8_t*)"ctx",3,t.data(),t.size(),0,&p,&pl,&c)!=RSX_OK); }
  { auto t=mut(4,2); check("ver 2 -> FORMAT (fail closed)", rsx_openc(s,(const uint8_t*)"ctx",3,t.data(),t.size(),0,&p,&pl,&c)==RSX_E_FORMAT); }
  { auto t=mut(6,0x80); check("unknown cap bit -> FORMAT", rsx_openc(s,(const uint8_t*)"ctx",3,t.data(),t.size(),0,&p,&pl,&c)==RSX_E_FORMAT); }
  check("strip header, open inner as bare RSX3 -> rejected (header bound in AAD)",
        rsx_open3(s,(const uint8_t*)"ctx",3,b+8,bl-8,&p,&pl)!=RSX_OK);
  check("bare RSX3 into openc -> FORMAT", rsx_openc(s,(const uint8_t*)"ctx",3,b+8,bl-8,0,&p,&pl,&c)==RSX_E_FORMAT);
  { std::vector<uint8_t> t(b,b+bl); t.push_back(0); check("size != band total -> FORMAT", rsx_openc(s,(const uint8_t*)"ctx",3,t.data(),t.size(),0,&p,&pl,&c)==RSX_E_FORMAT); }
  check("wrong aad -> rejected", rsx_openc(s,(const uint8_t*)"ctY",3,b,bl,0,&p,&pl,&c)!=RSX_OK);
  rsx_free(b);
  /* unpadded container + downgrade policy */
  rsx_sealc(s,nullptr,0,(const uint8_t*)msg,ml,RSX_BAND_NONE,&b,&bl);
  check("unpadded header = RSXC 01 FF 0002", !memcmp(b,"RSXC\x01\xff\x00\x02",8));
  check("unpadded opens with no requirement", rsx_openc(s,nullptr,0,b,bl,0,&p,&pl,&c)==RSX_OK && pl==ml); rsx_free(p);
  check("caller requires PADDED -> DOWNGRADE", rsx_openc(s,nullptr,0,b,bl,RSX_CAP_PADDED,&p,&pl,&c)==RSX_E_DOWNGRADE);
  { std::vector<uint8_t> t(b,b+bl); t[5]=0; t[7]=3; check("forge unpadded->padded label -> rejected", rsx_openc(s,nullptr,0,t.data(),t.size(),0,&p,&pl,&c)!=RSX_OK); }
  rsx_free(b);
  uint32_t v,bd,cp; uint8_t h8[8]={'R','S','X','C',1,3,0,3};
  check("peekc hint", rsx_peekc(h8,8,&v,&bd,&cp)==RSX_OK && v==1 && bd==3 && cp==3);
  rsx_session_close(s); unlink(km.c_str()); unlink((km+".gen").c_str());
  printf("%d passed, %d failed\n",ok,fail); return fail?1:0;
}
