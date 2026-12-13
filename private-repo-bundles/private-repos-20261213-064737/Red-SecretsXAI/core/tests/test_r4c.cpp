/* Round 4c: no-replace publish, SIGKILL leaves no plaintext, symlink .partial refused, host gen pin. */
#include "rsx.h"
#include <algorithm>
#include <cstdio>
#include <cstring>
#include <string>
#include <vector>
#include <unistd.h>
#include <signal.h>
#include <dirent.h>
#include <sys/stat.h>
#include <sys/wait.h>
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}
static bool exists(const std::string&p){struct stat s; return lstat(p.c_str(),&s)==0;}
static std::vector<uint8_t> slurp(const std::string&p){FILE*f=fopen(p.c_str(),"rb");std::vector<uint8_t> v; if(!f)return v;
  fseek(f,0,SEEK_END);v.resize(ftell(f));fseek(f,0,SEEK_SET);if(fread(v.data(),1,v.size(),f)){} fclose(f);return v;}
static void spit(const std::string&p,const std::vector<uint8_t>&v){FILE*f=fopen(p.c_str(),"wb");fwrite(v.data(),1,v.size(),f);fclose(f);}
static const char MARK[]="PLAINTEXT-MARKER-RSX4C";
/* scan every file in dir for the marker (proves no plaintext left behind) */
static bool dir_has_marker(const std::string&d, const std::string&skip){
  DIR*D=opendir(d.c_str()); struct dirent*e; bool found=false;
  while((e=readdir(D))){ std::string n=e->d_name; if(n=="."||n==".."||n==skip) continue;
    auto v=slurp(d+"/"+n); if(v.size()>=sizeof MARK-1 && std::search(v.begin(),v.end(),MARK,MARK+sizeof MARK-1)!=v.end()) found=true; }
  closedir(D); return found;
}
static int count_files(const std::string&d){ DIR*D=opendir(d.c_str()); int n=0; struct dirent*e; while((e=readdir(D))) if(e->d_name[0]!='.') n++; closedir(D); return n; }
#include <algorithm>
int main(){
  setenv("RSX_ARGON2_M_KIB","32",1); setenv("RSX_ARGON2_T","1",1); setenv("RSX_ARGON2_P","1",1);
  std::string root="/tmp/rsx_r4c_"+std::to_string(getpid()); mkdir(root.c_str(),0700);
  std::string km=root+"/k", src=root+"/src", enc=root+"/enc";
  std::string od=root+"/out"; mkdir(od.c_str(),0700);
  int err=0; rsx_session*s=rsx_session_open((const uint8_t*)"pw",2,km.c_str(),&err);
  std::vector<uint8_t> pt(48u<<20); for(size_t i=0;i<pt.size();i+=sizeof MARK-1) memcpy(&pt[i],MARK,std::min(sizeof MARK-1,pt.size()-i));
  spit(src,pt);
  check("encrypt_file 48MiB", rsx_encrypt_file(s,src.c_str(),enc.c_str(),nullptr,0,nullptr)==RSX_OK);
  unlink(src.c_str());
  for(int mode=0; mode<2; mode++){
    if(mode) setenv("RSX_TEST_NO_TMPFILE","1",1); else unsetenv("RSX_TEST_NO_TMPFILE");
    std::string M = mode? "[fallback .partial] " : "[O_TMPFILE] ";
    std::string out=od+"/plain";
    /* M1: existing target never replaced */
    spit(out,{'o','l','d'});
    int rc=rsx_decrypt_file(s,enc.c_str(),out.c_str(),nullptr,0,nullptr);
    check((M+"decrypt to existing target -> EXISTS, untouched").c_str(), rc==RSX_E_EXISTS && slurp(out)==std::vector<uint8_t>({'o','l','d'}));
    std::string e2=root+"/enc2"; spit(e2,{'x'});
    check((M+"encrypt to existing target -> EXISTS").c_str(), rsx_encrypt_file(s,enc.c_str(),e2.c_str(),nullptr,0,nullptr)==RSX_E_EXISTS && slurp(e2).size()==1);
    unlink(e2.c_str());
    /* target appears between open and commit (race) -> EXISTS, racer's file kept */
    rsx_stream*st=rsx_stream_encrypt_open(s,e2.c_str(),nullptr,0,&err);
    rsx_stream_write(st,(const uint8_t*)"abc",3);
    spit(e2,{'r','a','c','e'});
    rc=rsx_stream_final(st);
    check((M+"target created mid-write -> EXISTS, racer file intact").c_str(), rc==RSX_E_EXISTS && slurp(e2).size()==4 && !exists(e2+".partial"));
    unlink(e2.c_str()); unlink(out.c_str());
    /* M2: SIGKILL mid-decrypt */
    pid_t pid=fork();
    if(pid==0){ rsx_decrypt_file(s,enc.c_str(),out.c_str(),nullptr,0,nullptr); _exit(0); }
    usleep(mode? 60000 : 60000);
    kill(pid,SIGKILL); int stv; waitpid(pid,&stv,0);
    bool killed = WIFSIGNALED(stv);
    check((M+"child was SIGKILLed mid-decrypt").c_str(), killed);
    check((M+"no final output after SIGKILL").c_str(), !exists(out));
    if(!mode){
      check((M+"no plaintext anywhere in output dir").c_str(), !dir_has_marker(od,"") && count_files(od)==0);
    } else {
      bool stale = exists(out+".partial");
      printf("info: fallback stale .partial present after SIGKILL: %s\n", stale?"yes (expected window)":"no");
      rc=rsx_decrypt_file(s,enc.c_str(),out.c_str(),nullptr,0,nullptr);
      check((M+"next run wipes stale .partial and succeeds").c_str(), rc==RSX_OK && !exists(out+".partial") && slurp(out)==pt);
      unlink(out.c_str());
      /* L2: symlink .partial refused, victim untouched */
      std::string victim=root+"/victim"; spit(victim,{'v'});
      symlink(victim.c_str(),(out+".partial").c_str());
      rc=rsx_decrypt_file(s,enc.c_str(),out.c_str(),nullptr,0,nullptr);
      check((M+"symlink .partial refused, victim untouched").c_str(), rc==RSX_E_IO && slurp(victim)==std::vector<uint8_t>({'v'}) && !exists(out));
      unlink((out+".partial").c_str()); unlink(victim.c_str());
      /* stale non-regular .partial (dir) refused */
      mkdir((out+".partial").c_str(),0700);
      check((M+"directory .partial refused").c_str(), rsx_decrypt_file(s,enc.c_str(),out.c_str(),nullptr,0,nullptr)==RSX_E_IO);
      rmdir((out+".partial").c_str());
      /* tamper -> fallback partial removed */
      auto b=slurp(enc); b[b.size()-1]^=1; std::string bad=root+"/bad"; spit(bad,b);
      rc=rsx_decrypt_file(s,bad.c_str(),out.c_str(),nullptr,0,nullptr);
      check((M+"tampered: AUTH, no output, no partial, no plaintext").c_str(), rc==RSX_E_AUTH && !exists(out) && !exists(out+".partial") && !dir_has_marker(od,""));
      unlink(bad.c_str());
    }
    unlink(out.c_str());
  }
  unsetenv("RSX_TEST_NO_TMPFILE");
  /* L1: host pin defeats dual rollback (keymap + .gen) */
  std::string pin=root+"/host-pin";
  uint32_t w=0; rsx_session_close(s);
  s=rsx_session_open_pinned((const uint8_t*)"pw",2,km.c_str(),pin.c_str(),&w,&err);
  check("first pinned open: NO_PIN warning, pin written", s && (w&RSX_WARN_NO_PIN) && exists(pin));
  auto k1=slurp(km), g1=slurp(km+".gen");
  rsx_session_change_password(s,(const uint8_t*)"pw2",3,km.c_str());
  check("pin_update", rsx_session_pin_update(s,pin.c_str())==RSX_OK);
  rsx_session_close(s);
  spit(km,k1); spit(km+".gen",g1);   /* attacker rolls back BOTH */
  s=rsx_session_open_ex((const uint8_t*)"pw",2,km.c_str(),0,&w,&err);
  check("dual rollback invisible without pin (documented limit)", s && !(w&RSX_WARN_ROLLBACK)); if(s) rsx_session_close(s);
  s=rsx_session_open_pinned((const uint8_t*)"pw",2,km.c_str(),pin.c_str(),&w,&err);
  check("dual rollback caught by host pin", s && (w&RSX_WARN_ROLLBACK));
  if(s){ check("pin not lowered", rsx_session_pin_update(s,pin.c_str())==RSX_OK); rsx_session_close(s); }
  s=rsx_session_open_pinned((const uint8_t*)"pw",2,km.c_str(),pin.c_str(),&w,&err);
  check("still caught on next pinned open", s && (w&RSX_WARN_ROLLBACK)); if(s) rsx_session_close(s);
  auto pv=slurp(pin); pv[10]^=1; spit(pin,pv);
  s=rsx_session_open_pinned((const uint8_t*)"pw",2,km.c_str(),pin.c_str(),&w,&err);
  check("forged pin -> GEN_RECORD_BAD", s && (w&RSX_WARN_GEN_RECORD_BAD)); if(s) rsx_session_close(s);
  system(("rm -rf "+root).c_str());
  printf("%d passed, %d failed\n",ok,fail); return fail?1:0;
}
