/* Side-channel hardening: PR_SET_DUMPABLE=0 on session open (opt-out RSX_ALLOW_COREDUMP=1). */
#include "rsx.h"
#include <cstdio>
#include <cstdlib>
#include <string>
#include <sys/prctl.h>
#include <sys/wait.h>
#include <unistd.h>
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}
static int child(bool optout, const std::string &km){
  if(optout) setenv("RSX_ALLOW_COREDUMP","1",1);
  int err=0; uint32_t warn=0;
  rsx_session *s=rsx_session_open_readonly((const uint8_t*)"pw-h",4,km.c_str(),&warn,&err);
  if(!s) return 10;
  int d=prctl(PR_GET_DUMPABLE,0,0,0,0);
  rsx_session_close(s);
  if(optout) return (d==1 && (warn & RSX_WARN_NO_DUMP_GUARD)) ? 0 : 11;
  return (d==0) ? 0 : 12;
}
int main(){
  char tmpl[]="/tmp/rsx_h_XXXXXX"; std::string d=mkdtemp(tmpl), km=d+"/k.kxai";
  int err=0;
  pid_t c=fork();
  if(c==0){ rsx_session *s=rsx_session_open((const uint8_t*)"pw-h",4,km.c_str(),&err); _exit(s?0:1); }
  int st=0; waitpid(c,&st,0); check("create keymap", WIFEXITED(st)&&WEXITSTATUS(st)==0);
  for(int optout=0;optout<2;optout++){
    c=fork(); if(c==0) _exit(child(optout,km));
    waitpid(c,&st,0);
    check(optout? "opt-out keeps dumpable + sets RSX_WARN_NO_DUMP_GUARD" : "session open sets PR_SET_DUMPABLE=0",
          WIFEXITED(st)&&WEXITSTATUS(st)==0);
  }
  std::string cmd="rm -rf "+d; if(system(cmd.c_str())){}
  printf("%d passed, %d failed\n",ok,fail); return fail?1:0;
}
