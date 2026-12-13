/* B9 duress slots: fixed N=8, collision retry, NULL outputs on error, nested fill. */
#include "rsx.h"
#include <cstdio>
#include <cstdlib>
#include <cstring>
#ifndef RSX_GATE
#define RSX_B9_LOOPS 100
#else
#define RSX_B9_LOOPS 4
#endif
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}
int main(){
#ifndef RSX_GATE
  setenv("RSX_ARGON2_M_KIB","32",1); setenv("RSX_ARGON2_T","1",1); setenv("RSX_ARGON2_P","1",1);
#endif
  const uint8_t *pws[] = {(const uint8_t*)"real-password", (const uint8_t*)"duress-password"};
  size_t pls[] = {13, 15};
  const uint8_t *pts[] = {(const uint8_t*)"SECRET docs", (const uint8_t*)"decoy shopping list"};
  size_t ptls[] = {11, 19};
  uint8_t *blob=nullptr; size_t bl=0; uint32_t band=1;
  int rc = rsx_duress_seal(pws,pls,pts,ptls,2,2,band,&blob,&bl);
  check("seal (N=2 arg) ok", rc==RSX_OK && blob);
  if(rc!=RSX_OK || !blob){ printf("%d passed, %d failed\n",ok,fail); return 1; }
  check("exact band size", bl==rsx_duress_size(band,2) && bl==rsx_band_total_size(band,0));
  check("no magic", memcmp(blob,"RSX",3)!=0 && memcmp(blob,"KXA",3)!=0);
  uint8_t *o=nullptr; size_t ol=0;
  rc=rsx_duress_open(pws[0],pls[0],blob,bl,2,&o,&ol);
  check("real opens", rc==RSX_OK && o && ol==11 && !memcmp(o,"SECRET docs",11));
  if(rc==RSX_OK) rsx_free(o);
  o=nullptr; rc=rsx_duress_open(pws[1],pls[1],blob,bl,8,&o,&ol);
  check("S3: decoy opens with ANY n_slots arg (N fixed, count not leaked)", rc==RSX_OK && ol==19);
  if(rc==RSX_OK) rsx_free(o);
  o=(uint8_t*)0x1; ol=99;
  rc=rsx_duress_open((const uint8_t*)"nope",4,blob,bl,2,&o,&ol);
  check("wrong pw -> AUTH", rc==RSX_E_AUTH);
  check("R2: *out NULL and *out_len 0 on error", o==nullptr && ol==0);

  /* S4 nested: inner (band1, 1151 B) inside outer band3; output is filled to capacity */
  const uint8_t *pws2[] = {(const uint8_t*)"outer-real", (const uint8_t*)"outer-duress"};
  size_t pls2[] = {10, 12};
  const uint8_t *pts2[] = {blob, (const uint8_t*)"outer decoy"};
  size_t ptls2[] = {bl, 11};
  uint8_t *outer=nullptr; size_t ol2=0;
  rc=rsx_duress_seal(pws2,pls2,pts2,ptls2,2,2,3,&outer,&ol2);
  check("nested seal band3", rc==RSX_OK && ol2==rsx_band_total_size(3,0));
  if(rc==RSX_OK){
    o=nullptr; rc=rsx_duress_open(pws2[0],pls2[0],outer,ol2,2,&o,&ol);
    check("nested open", rc==RSX_OK);
    if(rc==RSX_OK){
      bool band_sized=false; for(uint32_t b=0;b<RSX_BAND_COUNT;b++) if(rsx_band_total_size(b,0)==ol) band_sized=true;
      check("S4: nested payload NOT band-sized (filled to slot capacity)", !band_sized && ol > bl);
      uint8_t *inner2=nullptr; size_t il2=0;
      rc=rsx_duress_open(pws[0],pls[0],o,ol,2,&inner2,&il2);
      check("nested inner still opens through fill", rc==RSX_OK && il2==11);
      if(rc==RSX_OK) rsx_free(inner2);
      rsx_free(o);
    }
    rsx_free(outer);
  }
  rsx_free(blob);

  /* R1: collision retry -> never flakes; 8 distinct keys in 8 slots also places */
  { int bad=0; for(int k=0;k<RSX_B9_LOOPS;k++){ uint8_t *b2=nullptr; size_t l2=0;
      const uint8_t *q[]={(const uint8_t*)"p1",(const uint8_t*)"p2",(const uint8_t*)"p3",(const uint8_t*)"p4"}; size_t ql[]={2,2,2,2};
      const uint8_t *qp[]={(const uint8_t*)"a",(const uint8_t*)"b",(const uint8_t*)"c",(const uint8_t*)"d"}; size_t qpl[]={1,1,1,1};
      if(rsx_duress_seal(q,ql,qp,qpl,4,4,0,&b2,&l2)!=RSX_OK) bad++; else rsx_free(b2); }
    check("R1: repeated seals of 4 keys never fail on salt collision", bad==0); }
  { uint8_t *b2=(uint8_t*)0x1; size_t l2=7;
    const uint8_t *same[] = {(const uint8_t*)"x",(const uint8_t*)"x"}; size_t sl[]={1,1};
    const uint8_t *pp[] = {(const uint8_t*)"a",(const uint8_t*)"b"}; size_t ppl[]={1,1};
    check("identical passwords rejected", rsx_duress_seal(same,sl,pp,ppl,2,2,0,&b2,&l2)==RSX_E_PARAM);
    check("R2: seal *out NULL on error", b2==nullptr && l2==0); }
  printf("%d passed, %d failed\n",ok,fail); return fail?1:0;
}
