#include "rsx.h"
#include <cstdio>
#include <cstring>
#include <vector>
#include <cstdlib>
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}
int main(){
  uint8_t master[32], salt[16]; rsx_random(master,32); rsx_random(salt,16);
  int err; rsx_ratchet *a=rsx_ratchet_create(master,&salt[0],&err);
  rsx_ratchet *b=rsx_ratchet_create(master,&salt[0],&err);
  check("create", a && b);
  uint64_t idx=9; rsx_ratchet_index(a,&idx); check("index0", idx==0);
  uint8_t *c0,*c1,*p; size_t n0,n1,pn;
  check("seal0", rsx_ratchet_seal(a,nullptr,0,(const uint8_t*)"img0",4,&c0,&n0)==RSX_OK);
  check("seal1", rsx_ratchet_seal(a,nullptr,0,(const uint8_t*)"img1",4,&c1,&n1)==RSX_OK);
  check("advanced", rsx_ratchet_index(a,&idx)==0 && idx==2);
  check("recv0", rsx_ratchet_open(b,nullptr,0,c0,n0,&p,&pn)==RSX_OK && pn==4 && !memcmp(p,"img0",4)); rsx_free(p);
  check("recv1", rsx_ratchet_open(b,nullptr,0,c1,n1,&p,&pn)==RSX_OK && !memcmp(p,"img1",4)); rsx_free(p);
  /* replay old ciphertext with advanced receiver */
  check("replay rejected", rsx_ratchet_open(b,nullptr,0,c0,n0,&p,&pn)==RSX_E_FORMAT);
  /* forward secrecy: fresh ratchet at tip cannot open past — sender tip also advanced.
   * Clone tip by creating third ratchet and advancing twice without saving mks. */
  rsx_ratchet *c=rsx_ratchet_create(master,salt,&err);
  uint8_t mk[32]; rsx_ratchet_next(c,mk); rsx_wipe(mk,32); rsx_ratchet_next(c,mk); rsx_wipe(mk,32);
  check("tip cannot open past blob", rsx_ratchet_open(c,nullptr,0,c0,n0,&p,&pn)==RSX_E_FORMAT);
  /* out-of-order: try c1 before c0 on fresh receiver */
  rsx_ratchet *d=rsx_ratchet_create(master,salt,&err);
  check("out of order rejected", rsx_ratchet_open(d,nullptr,0,c1,n1,&p,&pn)==RSX_E_FORMAT);
  /* S1: forged blob at the right index must NOT advance state */
  { rsx_ratchet *e=rsx_ratchet_create(master,salt,&err);
    std::vector<uint8_t> forged(c0, c0+n0); forged[n0-1]^=1;
    uint8_t *fp=(uint8_t*)0x1; size_t fn=5;
    check("S1 forged -> AUTH", rsx_ratchet_open(e,nullptr,0,forged.data(),n0,&fp,&fn)==RSX_E_AUTH);
    check("S1 *out NULL on error", fp==nullptr && fn==0);
    uint64_t ei=7; rsx_ratchet_index(e,&ei); check("S1 index not advanced by forgery", ei==0);
    uint8_t *gp=nullptr; size_t gn=0;
    check("S1 genuine blob still opens after forgery", rsx_ratchet_open(e,nullptr,0,c0,n0,&gp,&gn)==RSX_OK && gn==4 && !memcmp(gp,"img0",4));
    if(gp) rsx_free(gp);
    rsx_ratchet_close(e); }
  /* X5: v2 format, index not in cleartext */
  check("X5 ver byte 0x02", c0[0]==0x02 && c1[0]==0x02);
  { bool plain_idx0 = !memcmp(c0+13,"\0\0\0\0\0\0\0\0",8);
    bool plain_idx1 = c1[20]==1 && !memcmp(c1+13,"\0\0\0\0\0\0\0",7);
    check("X5 series index not visible in cleartext", !plain_idx0 && !plain_idx1); }
  { rsx_ratchet *e=rsx_ratchet_create(master,salt,&err);
    std::vector<uint8_t> f(c0,c0+n0); f[14]^=0x40; uint8_t *fp=nullptr; size_t fn=0;
    check("X5 tampered enc_index rejected", rsx_ratchet_open(e,nullptr,0,f.data(),n0,&fp,&fn)!=RSX_OK);
    uint64_t ei=9; rsx_ratchet_index(e,&ei); check("X5 tamper does not advance", ei==0);
    rsx_ratchet_close(e); }
#ifndef RSX_GATE  /* needs RSX_TEST_FAIL_RNG hook (smoke only) */
  /* failed seal must not burn a step */
  { rsx_ratchet *e=rsx_ratchet_create(master,salt,&err);
    setenv("RSX_TEST_FAIL_RNG","1",1);
    uint8_t *bp=(uint8_t*)0x1; size_t bn=3;
    int rc=rsx_ratchet_seal(e,nullptr,0,(const uint8_t*)"x",1,&bp,&bn);
    unsetenv("RSX_TEST_FAIL_RNG");
    uint64_t ei=9; rsx_ratchet_index(e,&ei);
    check("failed seal returns error with *out NULL", rc==RSX_E_RNG && bp==nullptr && bn==0);
    check("failed seal does not burn a step", ei==0);
    uint8_t *g=nullptr; size_t gn=0;
    check("next seal after failure uses index 0", rsx_ratchet_seal(e,nullptr,0,(const uint8_t*)"img0",4,&g,&gn)==RSX_OK);
    rsx_ratchet *rr=rsx_ratchet_create(master,salt,&err); uint8_t *q=nullptr; size_t qn=0;
    check("receiver opens it in sync", g && rsx_ratchet_open(rr,nullptr,0,g,gn,&q,&qn)==RSX_OK && qn==4);
    if(q) rsx_free(q); if(g) rsx_free(g);
    rsx_ratchet_close(rr); rsx_ratchet_close(e); }
#endif
  rsx_free(c0); rsx_free(c1);
  rsx_ratchet_close(a); rsx_ratchet_close(b); rsx_ratchet_close(c); rsx_ratchet_close(d);
  printf("%d passed, %d failed\n",ok,fail); return fail?1:0;
}
