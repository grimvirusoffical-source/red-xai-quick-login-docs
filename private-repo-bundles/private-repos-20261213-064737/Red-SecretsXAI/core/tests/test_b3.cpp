/* B3: keymap generations, rollback warning, backup/verify/restore drill. */
#include "rsx.h"
#include <cstdio>
#include <cstring>
#include <string>
#include <vector>
#include <unistd.h>
#include <sys/stat.h>
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}
static std::vector<uint8_t> slurp(const std::string&p){FILE*f=fopen(p.c_str(),"rb");std::vector<uint8_t> v; if(!f)return v;
  fseek(f,0,SEEK_END);v.resize(ftell(f));fseek(f,0,SEEK_SET);if(fread(v.data(),1,v.size(),f)){} fclose(f);return v;}
static void spit(const std::string&p,const std::vector<uint8_t>&v){FILE*f=fopen(p.c_str(),"wb");fwrite(v.data(),1,v.size(),f);fclose(f);}
#define PW(x) (const uint8_t*)x, strlen(x)
int main(){
  setenv("RSX_ARGON2_M_KIB","32",1); setenv("RSX_ARGON2_T","1",1); setenv("RSX_ARGON2_P","1",1);
  std::string d="/tmp/rsx_b3_"+std::to_string(getpid()); mkdir(d.c_str(),0700);
  std::string km=d+"/keymap.kxai", bk=d+"/backup.kxai";
  int err=0; uint32_t w=0; uint64_t g=0;
  rsx_session*s=rsx_session_open_ex(PW("pw1"),km.c_str(),0,&w,&err);
  check("create gen=1, no warnings", s && rsx_session_generation(s,&g)==0 && g==1 && w==0);
  struct stat sb; stat(km.c_str(),&sb);
  check("keymap mode 0600", (sb.st_mode&0777)==0600);
  check("no .tmp left", stat((km+".tmp").c_str(),&sb)!=0);
  uint8_t*blob=nullptr; size_t bl=0;
  rsx_seal3(s,nullptr,0,(const uint8_t*)"secret",6,&blob,&bl);
  auto gen1=slurp(km); auto rec1=slurp(km+".gen");
  check("backup written", rsx_keymap_backup(s,PW("backup-pw"),bk.c_str())==RSX_OK);
  check("backup never overwrites", rsx_keymap_backup(s,PW("x"),bk.c_str())!=RSX_OK);
  uint64_t bg=0;
  check("drill: verify backup OK", rsx_keymap_verify_backup(s,PW("backup-pw"),bk.c_str(),&bg)==RSX_OK && bg==1);
  check("drill: wrong backup pw -> AUTH", rsx_keymap_verify_backup(s,PW("nope"),bk.c_str(),nullptr)==RSX_E_AUTH);
  check("change pw -> gen 2", rsx_session_change_password(s,PW("pw2"),km.c_str())==RSX_OK && rsx_session_generation(s,&g)==0 && g==2);
  rsx_session_close(s);
  s=rsx_session_open_ex(PW("pw2"),km.c_str(),0,&w,&err);
  check("reopen gen2 no warn", s && w==0); rsx_session_close(s);
  /* rollback attack: restore old gen-1 file (old password) */
  spit(km,gen1);
  s=rsx_session_open_ex(PW("pw1"),km.c_str(),0,&w,&err);
  check("rollback to gen1 -> RSX_WARN_ROLLBACK", s && (w&RSX_WARN_ROLLBACK));
  if(s) rsx_session_close(s);
  /* record still says 2 (never lowered) */
  s=rsx_session_open_ex(PW("pw1"),km.c_str(),0,&w,&err);
  check("record not lowered by rolled-back open", s && (w&RSX_WARN_ROLLBACK)); if(s) rsx_session_close(s);
  /* attacker also rolls back record: host pin still catches it */
  spit(km+".gen",rec1);
  s=rsx_session_open_ex(PW("pw1"),km.c_str(),0,&w,&err);
  check("record rolled back too: no lib-side detection (documented)", s && !(w&RSX_WARN_ROLLBACK)); if(s) rsx_session_close(s);
  s=rsx_session_open_ex(PW("pw1"),km.c_str(),2,&w,&err);
  check("host-pinned min_gen=2 -> ROLLBACK", s && (w&RSX_WARN_ROLLBACK)); if(s) rsx_session_close(s);
  /* forged record (bad MAC) */
  auto r=rec1; r[12]^=1; spit(km+".gen",r);
  s=rsx_session_open_ex(PW("pw1"),km.c_str(),0,&w,&err);
  check("tampered record -> GEN_RECORD_BAD", s && (w&RSX_WARN_GEN_RECORD_BAD)); if(s) rsx_session_close(s);
  unlink((km+".gen").c_str());
  s=rsx_session_open_ex(PW("pw1"),km.c_str(),0,&w,&err);
  check("missing record -> NO_GEN_RECORD", s && (w&RSX_WARN_NO_GEN_RECORD)); if(s) rsx_session_close(s);
  /* gen field is authenticated */
  auto t=gen1; t[18]^=1; spit(km,t);
  s=rsx_session_open_ex(PW("pw1"),km.c_str(),0,&w,&err);
  check("tampered gen field -> AUTH", !s && err==RSX_E_AUTH);
  /* disaster drill: keymap lost; restore from backup */
  unlink(km.c_str()); unlink((km+".gen").c_str());
  // simulate higher record surviving elsewhere is not needed; restore must produce gen > backup
  check("restore from backup", rsx_keymap_restore(PW("backup-pw"),bk.c_str(),PW("pw3"),km.c_str())==RSX_OK);
  s=rsx_session_open_ex(PW("pw3"),km.c_str(),0,&w,&err);
  check("restored: opens, gen=2, no warn", s && rsx_session_generation(s,&g)==0 && g==2 && w==0);
  uint8_t*pt=nullptr; size_t pl=0;
  check("restored KEK decrypts pre-backup file", s && rsx_open3(s,nullptr,0,blob,bl,&pt,&pl)==RSX_OK && pl==6 && !memcmp(pt,"secret",6));
  rsx_free(pt); rsx_free(blob);
  if(s) rsx_session_close(s);
  /* legacy v2 keymap readable with warning */
  // craft by truncating? not possible offline; covered by vectors/kxai (v2) in rsx3.json via python.
  unlink(km.c_str()); unlink((km+".gen").c_str()); unlink(bk.c_str()); rmdir(d.c_str());
  printf("%d passed, %d failed\n",ok,fail); return fail?1:0;
}
