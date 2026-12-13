/* Argon2 memory accept cap (1 GiB default, opt-in to 2 GiB) + MemAvailable precheck. */
#include "rsx.h"
#include <cstdio>
#include <cstdlib>
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}
int main(){
  uint8_t out[32], salt[16]={1};
  const uint8_t pw[]="pw";
  check("default cap is 1 GiB", rsx_argon2_mem_cap()==RSX_ARGON2_M_ACCEPT);
  /* above cap: refused before allocation (fast, no 1.5 GiB malloc) */
  check("1.5 GiB refused by default", rsx_argon2id(pw,2,salt,16,1,1536u*1024u,1,out,32)==RSX_E_RANGE);
  check("> hard max refused", rsx_argon2id(pw,2,salt,16,1,RSX_ARGON2_M_MAX+1,1,out,32)==RSX_E_RANGE);
  check("set cap > hard max rejected", rsx_argon2_set_mem_cap(RSX_ARGON2_M_MAX+1)==RSX_E_PARAM);
  /* opt-in raises cap, but MemAvailable precheck still refuses (simulated 64 MiB box) */
  setenv("RSX_TEST_MEMAVAIL_KIB","65536",1);
  check("opt-in to 2 GiB", rsx_argon2_set_mem_cap(RSX_ARGON2_M_MAX)==RSX_OK);
  check("1.5 GiB with opt-in but low MemAvailable -> RANGE", rsx_argon2id(pw,2,salt,16,1,1536u*1024u,1,out,32)==RSX_E_RANGE);
  check("64 MiB on 64 MiB-available box -> RANGE (headroom)", rsx_argon2id(pw,2,salt,16,1,65536,1,out,32)==RSX_E_RANGE);
  check("small m still works", rsx_argon2id(pw,2,salt,16,1,1024,1,out,32)==RSX_OK);
  unsetenv("RSX_TEST_MEMAVAIL_KIB");
  rsx_argon2_set_mem_cap(RSX_ARGON2_M_ACCEPT);
  check("cap restored", rsx_argon2_mem_cap()==RSX_ARGON2_M_ACCEPT);
  printf("%d passed, %d failed\n",ok,fail); return fail?1:0;
}
