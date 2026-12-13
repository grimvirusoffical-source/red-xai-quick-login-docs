/* KXAI read-compat: v1 and v2 keymaps still unlock (gen=0, RSX_WARN_LEGACY_KEYMAP),
 * and a password change rewrites them as v3. */
#include "rsx.h"
#include <cstdio>
#include <cstring>
#include <string>
#include <vector>
#include <unistd.h>
#include <sys/stat.h>
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}
static void spit(const std::string&p,const std::vector<uint8_t>&v){FILE*f=fopen(p.c_str(),"wb");fwrite(v.data(),1,v.size(),f);fclose(f);}
static std::vector<uint8_t> slurp(const std::string&p){FILE*f=fopen(p.c_str(),"rb");std::vector<uint8_t> v(256); v.resize(fread(v.data(),1,256,f)); fclose(f); return v;}
static std::vector<uint8_t> mk(int ver,const uint8_t kek[32],const char*pw){
  std::vector<uint8_t> f={'K','X','A','I',(uint8_t)ver,1,1,0,0,0,32};
  uint8_t salt[16],nonce[12],wk[32],ct[32],tag[16];
  rsx_random(salt,16); rsx_random(nonce,12);
  rsx_argon2id((const uint8_t*)pw,strlen(pw),salt,16,1,32,1,wk,32);
  f.insert(f.end(),salt,salt+16);
  if(ver==1){ rsx_aead_encrypt(wk,salt,(const uint8_t*)"KXAI1",5,kek,32,ct,tag); }
  else { rsx_aead_encrypt(wk,nonce,f.data(),27,kek,32,ct,tag); f.insert(f.end(),nonce,nonce+12); }
  f.insert(f.end(),ct,ct+32); f.insert(f.end(),tag,tag+16); return f;
}
int main(){
  setenv("RSX_ARGON2_M_KIB","32",1); setenv("RSX_ARGON2_T","1",1); setenv("RSX_ARGON2_P","1",1);
  std::string d="/tmp/rsx_kc_"+std::to_string(getpid()); mkdir(d.c_str(),0700);
  uint8_t kek[32]; rsx_random(kek,32);
  for(int ver: {1,2}){
    std::string km=d+"/k"+std::to_string(ver);
    auto f=mk(ver,kek,"legacy");
    check(ver==1?"v1 file is 75 B":"v2 file is 87 B", f.size()==(ver==1?75u:87u));
    spit(km,f);
    int err=0; uint32_t w=0; uint64_t g=99;
    rsx_session*s=rsx_session_open_ex((const uint8_t*)"legacy",6,km.c_str(),0,&w,&err);
    std::string tag="v"+std::to_string(ver);
    check((tag+" unlocks").c_str(), s!=nullptr);
    if(!s) continue;
    check((tag+" gen=0").c_str(), rsx_session_generation(s,&g)==0 && g==0);
    check((tag+" LEGACY warning").c_str(), (w&RSX_WARN_LEGACY_KEYMAP)!=0);
    uint8_t*b=nullptr; size_t bl=0; rsx_seal3(s,nullptr,0,(const uint8_t*)"x",1,&b,&bl);
    check((tag+" wrong pw -> AUTH").c_str(), !rsx_session_open((const uint8_t*)"nope",4,km.c_str(),&err) && err==RSX_E_AUTH);
    check((tag+" change pw -> v3 gen 1").c_str(), rsx_session_change_password(s,(const uint8_t*)"new",3,km.c_str())==RSX_OK
          && slurp(km).size()==95 && slurp(km)[4]==3 && rsx_session_generation(s,&g)==0 && g==1);
    rsx_session_close(s);
    s=rsx_session_open_ex((const uint8_t*)"new",3,km.c_str(),0,&w,&err);
    uint8_t*p=nullptr; size_t pl=0;
    check((tag+" upgraded keymap keeps KEK").c_str(), s && w==0 && rsx_open3(s,nullptr,0,b,bl,&p,&pl)==RSX_OK && pl==1);
    rsx_free(p); rsx_free(b); if(s) rsx_session_close(s);
    unlink(km.c_str()); unlink((km+".gen").c_str());
  }
  rmdir(d.c_str());
  printf("%d passed, %d failed\n",ok,fail); return fail?1:0;
}
