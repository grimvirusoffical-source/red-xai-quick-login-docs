/* B6: read-only open never creates/modifies the keymap or writes .gen. */
#include "rsx.h"
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <string>
#include <vector>
#include <unistd.h>
#include <sys/stat.h>
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}
static std::vector<uint8_t> slurp(const std::string&p){ std::vector<uint8_t> v; FILE*f=fopen(p.c_str(),"rb"); if(!f) return v; int c; while((c=fgetc(f))!=EOF) v.push_back((uint8_t)c); fclose(f); return v; }
int main(){
#ifndef RSX_GATE
  setenv("RSX_ARGON2_M_KIB","32",1); setenv("RSX_ARGON2_T","1",1); setenv("RSX_ARGON2_P","1",1);
#endif
  char tmpl[]="/tmp/rsx_b6_XXXXXX"; std::string d=mkdtemp(tmpl);
  std::string km=d+"/k.kxai", missing=d+"/none.kxai";
  int err=0; uint32_t warn=0;
  rsx_session *s=rsx_session_open((const uint8_t*)"pw-b6",5,km.c_str(),&err);
  check("create keymap (rw)", s!=nullptr);
  uint8_t *ct=nullptr; size_t cl=0;
  check("seal3", s && rsx_seal3(s,nullptr,0,(const uint8_t*)"hello",5,&ct,&cl)==RSX_OK);
  if(s) rsx_session_close(s);
  auto before=slurp(km); auto gen_before=slurp(km+".gen"); bool gen_existed=access((km+".gen").c_str(),F_OK)==0;
  s=rsx_session_open_readonly((const uint8_t*)"pw-b6",5,km.c_str(),&warn,&err);
  check("readonly open", s!=nullptr);
  uint8_t *pt=nullptr; size_t pl=0;
  check("readonly decrypt", s && rsx_open3(s,nullptr,0,ct,cl,&pt,&pl)==RSX_OK && pl==5 && !memcmp(pt,"hello",5));
  if(pt) rsx_free(pt);
  if(s) rsx_session_close(s);
  check("keymap bytes unchanged", slurp(km)==before);
  check("readonly leaves .gen untouched", (access((km+".gen").c_str(),F_OK)==0)==gen_existed && slurp(km+".gen")==gen_before);
  err=0; s=rsx_session_open_readonly((const uint8_t*)"wrong",5,km.c_str(),&warn,&err);
  check("wrong pw -> AUTH", !s && err==RSX_E_AUTH);
  err=0; s=rsx_session_open_readonly((const uint8_t*)"pw-b6",5,missing.c_str(),&warn,&err);
  check("missing keymap not created", !s && access(missing.c_str(),F_OK)!=0);
  rsx_free(ct);
  std::string cmd="rm -rf "+d; if(system(cmd.c_str())){}
  printf("%d passed, %d failed\n",ok,fail); return fail?1:0;
}
