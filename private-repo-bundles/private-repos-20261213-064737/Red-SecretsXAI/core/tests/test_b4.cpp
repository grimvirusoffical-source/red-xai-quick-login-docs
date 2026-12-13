/* B4: Shamir k-of-n shares of the port master key. */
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
  uint8_t sec[32]; rsx_random(sec,32);
  check("share len 65", rsx_shamir_share_len(32)==65);
  std::vector<uint8_t> sh(5*65);
  check("split 3-of-5", rsx_shamir_split(sec,32,3,5,sh.data())==RSX_OK);
  auto S=[&](int i){return sh.data()+i*65;};
  uint8_t out[64]; size_t L=0; bool all=true; int combos=0;
  for(int a=0;a<5;a++)for(int b=a+1;b<5;b++)for(int c=b+1;c<5;c++){
    const uint8_t* v[3]={S(c),S(a),S(b)};
    all &= rsx_shamir_combine(v,3,65,out,64,&L)==RSX_OK && L==32 && !memcmp(out,sec,32); combos++; }
  check("all 10 3-subsets (any order) reconstruct", all && combos==10);
  { const uint8_t* v[5]={S(0),S(1),S(2),S(3),S(4)}; check("all 5 reconstruct", rsx_shamir_combine(v,5,65,out,64,&L)==RSX_OK && !memcmp(out,sec,32)); }
  { const uint8_t* v[2]={S(0),S(1)}; check("2 < k -> RANGE", rsx_shamir_combine(v,2,65,out,64,&L)==RSX_E_RANGE); }
  { const uint8_t* v[3]={S(0),S(0),S(1)}; check("duplicate share -> FORMAT", rsx_shamir_combine(v,3,65,out,64,&L)==RSX_E_FORMAT); }
  { std::vector<uint8_t> t(S(1),S(1)+65); t[20]^=1; const uint8_t* v[3]={S(0),t.data(),S(2)};
    check("corrupted y -> AUTH", rsx_shamir_combine(v,3,65,out,64,&L)==RSX_E_AUTH); }
  { std::vector<uint8_t> t(S(1),S(1)+65); t[7]=4; const uint8_t* v[3]={S(0),t.data(),S(2)};
    check("relabelled x -> AUTH", rsx_shamir_combine(v,3,65,out,64,&L)==RSX_E_AUTH); }
  { std::vector<uint8_t> o(5*65); rsx_shamir_split(sec,32,3,5,o.data()); const uint8_t* v[3]={S(0),S(1),o.data()+2*65};
    check("mixed sets (set_id) -> FORMAT", rsx_shamir_combine(v,3,65,out,64,&L)==RSX_E_FORMAT); }
  { std::vector<uint8_t> o(5*65); rsx_shamir_split(sec,32,3,5,o.data());
    check("re-split: fresh set_id + different y", memcmp(o.data()+8,sh.data()+8,8)!=0 && memcmp(o.data()+17,sh.data()+17,32)!=0); }
  { const uint8_t* v[3]={S(0),S(1),S(2)}; std::vector<uint8_t> four(S(3),S(3)+65); four[5]=2;
    const uint8_t* w[3]={S(0),S(1),four.data()}; check("k mismatch -> FORMAT", rsx_shamir_combine(w,3,65,out,64,&L)==RSX_E_FORMAT); (void)v; }
  check("param: k=1 rejected", rsx_shamir_split(sec,32,1,5,sh.data())==RSX_E_PARAM);
  check("param: n<k rejected", rsx_shamir_split(sec,32,4,3,sh.data())==RSX_E_PARAM);
  check("param: L=65 rejected", rsx_shamir_split(sec,65,2,3,sh.data())==RSX_E_PARAM);
  /* 255-of-255 edge */
  { std::vector<uint8_t> bs(255*(33+16)); uint8_t s16[16]; rsx_random(s16,16);
    check("split 255-of-255", rsx_shamir_split(s16,16,255,255,bs.data())==RSX_OK);
    std::vector<const uint8_t*> v; for(int i=254;i>=0;i--) v.push_back(bs.data()+i*49);
    check("combine 255-of-255", rsx_shamir_combine(v.data(),255,49,out,64,&L)==RSX_OK && L==16 && !memcmp(out,s16,16)); }
  /* session-level drill */
  std::string d="/tmp/rsx_b4_"+std::to_string(getpid()); mkdir(d.c_str(),0700); std::string km=d+"/k";
  int err=0; rsx_session*s=rsx_session_open((const uint8_t*)"pw",2,km.c_str(),&err);
  uint8_t*blob=nullptr; size_t bl=0; rsx_seal3(s,nullptr,0,(const uint8_t*)"hello",5,&blob,&bl);
  std::vector<uint8_t> cards(5*65);
  check("session split 2-of-5", rsx_session_split(s,2,5,cards.data())==RSX_OK);
  rsx_session_close(s); unlink(km.c_str()); unlink((km+".gen").c_str());  /* keymap + password lost */
  const uint8_t* two[2]={cards.data()+4*65, cards.data()+1*65};
  check("restore keymap from 2 cards", rsx_keymap_restore_shares(two,2,(const uint8_t*)"newpw",5,km.c_str())==RSX_OK);
  uint32_t w=0; uint64_t g=0; s=rsx_session_open_ex((const uint8_t*)"newpw",5,km.c_str(),0,&w,&err);
  uint8_t*pt=nullptr; size_t pl=0;
  check("restored session opens old file", s && rsx_open3(s,nullptr,0,blob,bl,&pt,&pl)==RSX_OK && pl==5 && !memcmp(pt,"hello",5));
  check("restored gen >= 1, no warn", s && rsx_session_generation(s,&g)==0 && g>=1 && w==0);
  rsx_free(pt); rsx_free(blob); if(s) rsx_session_close(s);
  unlink(km.c_str()); unlink((km+".gen").c_str()); rmdir(d.c_str());
  printf("%d passed, %d failed\n",ok,fail); return fail?1:0;
}
