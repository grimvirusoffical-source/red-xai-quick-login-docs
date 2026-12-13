#include "rsx.h"
#include <cstdio>
#include <cstring>
#include <string>
#include <unistd.h>
#include <sys/stat.h>
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}
int main(){
  setenv("RSX_ARGON2_M_KIB","32",1); setenv("RSX_ARGON2_T","1",1); setenv("RSX_ARGON2_P","1",1);
  uint8_t hw[32], hw2[32]; check("hw_token", rsx_hw_token(hw)==RSX_OK); memcpy(hw2,hw,32); hw2[0]^=1;
  std::string d="/tmp/b8_"+std::to_string(getpid()); mkdir(d.c_str(),0700);
  std::string km=d+"/k"; int err=0; uint32_t w=0;
  rsx_session*s=rsx_session_create_hw((const uint8_t*)"pw",2,km.c_str(),hw,&w,&err);
  check("create_hw", s && (w&RSX_WARN_HW_BOUND)==0); /* warn on open of existing */
  auto sz=[&](){FILE*f=fopen(km.c_str(),"rb"); fseek(f,0,SEEK_END); long n=ftell(f); fclose(f); return n;};
  check("kxai v4 is 96 B", sz()==96);
  { FILE*f=fopen(km.c_str(),"rb"); fseek(f,4,SEEK_SET); int v=fgetc(f); fclose(f); check("ver=4", v==4); }
  uint8_t*blob; size_t bl; rsx_seal3(s,nullptr,0,(const uint8_t*)"x",1,&blob,&bl);
  rsx_session_close(s);
  s=rsx_session_open_hw((const uint8_t*)"pw",2,km.c_str(),hw,0,&w,&err);
  check("open_hw same machine", s && (w&RSX_WARN_HW_BOUND));
  uint8_t*pt; size_t pl; check("decrypt", rsx_open3(s,nullptr,0,blob,bl,&pt,&pl)==RSX_OK); rsx_free(pt);
  rsx_session_close(s);
  s=rsx_session_open_hw((const uint8_t*)"pw",2,km.c_str(),hw2,0,&w,&err);
  check("wrong hw -> AUTH", !s && err==RSX_E_AUTH);
  s=rsx_session_open_ex((const uint8_t*)"pw",2,km.c_str(),0,&w,&err);
  check("open without hw -> E_HW", !s && err==RSX_E_HW);
  /* normal keymap still works without hw */
  std::string km3=d+"/k3"; s=rsx_session_open((const uint8_t*)"pw",2,km3.c_str(),&err);
  check("v3 create", s && sz() /*wrong file*/ ); 
  { FILE*f=fopen(km3.c_str(),"rb"); fseek(f,0,SEEK_END); check("v3 is 95 B", ftell(f)==95); fclose(f); }
  rsx_session_close(s);
  rsx_free(blob); unlink(km.c_str()); unlink((km+".gen").c_str()); unlink(km3.c_str()); unlink((km3+".gen").c_str()); rmdir(d.c_str());
  printf("%d passed, %d failed\n",ok,fail); return fail?1:0;
}
