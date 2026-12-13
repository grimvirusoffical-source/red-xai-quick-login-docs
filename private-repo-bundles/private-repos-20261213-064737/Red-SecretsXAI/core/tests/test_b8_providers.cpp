/* B8 providers: Linux sealed file + weak machine-id warning path. */
#include "rsx.h"
#include <cstdio>
#include <cstring>
#include <string>
#include <unistd.h>
#include <sys/stat.h>
#include <cstdlib>
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}

int main(){
  setenv("RSX_ARGON2_M_KIB","32",1); setenv("RSX_ARGON2_T","1",1); setenv("RSX_ARGON2_P","1",1);
  unsetenv("RSX_TEST_HW_PROVIDER");

  /* Isolate HOME so we don't touch the developer's real token */
  std::string home="/tmp/rsx_hw_"+std::to_string(getpid());
  mkdir(home.c_str(),0700);
  setenv("HOME", home.c_str(), 1);

  uint8_t a[32], b[32]; uint32_t flags=0;
  check("file provider creates sealed token", rsx_hw_token_ex(a, &flags)==RSX_OK);
  check("file is FLAG_BINDING (not SEALED)", (flags & RSX_HW_FLAG_BINDING)!=0 && !(flags & RSX_HW_FLAG_SEALED));
  check("strength BINDING", rsx_hw_provider_strength()==RSX_HW_STRENGTH_BINDING);
  check("not WEAK", (flags & RSX_HW_FLAG_WEAK)==0);
  check("provider name linux-file", std::strcmp(rsx_hw_provider_name(),"linux-file")==0);
  check("0600 file exists", access((home+"/.red-xai/hw_token").c_str(), R_OK)==0);
  { struct stat st; stat((home+"/.red-xai/hw_token").c_str(),&st);
    check("mode 0600", (st.st_mode & 0777)==0600); }
  flags=0; check("second get same secret", rsx_hw_token_ex(b,&flags)==RSX_OK && !memcmp(a,b,32));

  /* Weak path forced */
  setenv("RSX_TEST_HW_PROVIDER","weak",1);
  uint8_t w[32]; flags=0;
  int rc = rsx_hw_token_ex(w, &flags);
  check("weak provider ok", rc==RSX_OK);
  check("FLAG_WEAK", (flags & RSX_HW_FLAG_WEAK)!=0);
  check("strength WEAK", rsx_hw_provider_strength()==RSX_HW_STRENGTH_WEAK);
  check("weak name", std::strcmp(rsx_hw_provider_name(),"linux-machine-id-weak")==0);
  check("weak token != sealed file token", memcmp(w,a,32)!=0);
  unsetenv("RSX_TEST_HW_PROVIDER");

  /* create_hw with NULL token uses provider; weak warn propagates */
  setenv("RSX_TEST_HW_PROVIDER","weak",1);
  std::string km=home+"/k.kxai"; int err=0; uint32_t warn=0;
  rsx_session *s=rsx_session_create_hw((const uint8_t*)"pw",2,km.c_str(), nullptr, &warn, &err);
  check("create_hw via weak provider", s!=nullptr);
  check("RSX_WARN_HW_WEAK set", (warn & RSX_WARN_HW_WEAK)!=0);
  if(s) rsx_session_close(s);
  unsetenv("RSX_TEST_HW_PROVIDER");

  /* reopen with file provider token must AUTH-fail (keymap bound to weak token) */
  warn=0; s=rsx_session_open_hw((const uint8_t*)"pw",2,km.c_str(), a, 0, &warn, &err);
  check("file token cannot open weak-bound keymap", !s && err==RSX_E_AUTH);

  /* reopen with weak provider succeeds + HW_BOUND + HW_WEAK */
  setenv("RSX_TEST_HW_PROVIDER","weak",1);
  warn=0; s=rsx_session_open_hw((const uint8_t*)"pw",2,km.c_str(), nullptr, 0, &warn, &err);
  check("weak reopen", s && (warn & RSX_WARN_HW_BOUND) && (warn & RSX_WARN_HW_WEAK));
  if(s) rsx_session_close(s);
  unsetenv("RSX_TEST_HW_PROVIDER");

  /* Explicit sealed token create (no weak) */
  std::string km2=home+"/k2.kxai";
  warn=0; s=rsx_session_create_hw((const uint8_t*)"pw",2,km2.c_str(), a, &warn, &err);
  check("create with explicit sealed token", s && !(warn & RSX_WARN_HW_WEAK));
  if(s) rsx_session_close(s);
  warn=0; s=rsx_session_open_hw((const uint8_t*)"pw",2,km2.c_str(), nullptr, 0, &warn, &err);
  check("auto file provider opens keymap", s && (warn & RSX_WARN_HW_BOUND) && !(warn & RSX_WARN_HW_WEAK));
  check("file provider sets WARN_HW_BINDING_ONLY", (warn & RSX_WARN_HW_BINDING_ONLY)!=0);
  if(s) rsx_session_close(s);

  system(("rm -rf "+home).c_str());
  printf("%d passed, %d failed\n",ok,fail); return fail?1:0;
}
