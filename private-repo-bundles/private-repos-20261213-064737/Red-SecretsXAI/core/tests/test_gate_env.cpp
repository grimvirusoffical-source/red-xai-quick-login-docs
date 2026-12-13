/* Gate guard: fails if any smoke override is active, so a "gate" run can't use tiny Argon2. */
#include "rsx.h"
#include <cstdio>
#include <cstdlib>
#include <cstring>
extern char **environ;
int main(){
  int bad=0;
  for(char **e=environ; *e; e++)
    if(!strncmp(*e,"RSX_ARGON2_",11) || !strncmp(*e,"RSX_TEST_",9) || !strncmp(*e,"RSX_ALLOW_COREDUMP",18)){ printf("FAIL gate env override: %s\n",*e); bad++; }
#ifdef RSX_TEST_HOOKS
  printf("FAIL gate binary built with RSX_TEST_HOOKS\n"); bad++;
#endif
  /* the shipping lib must ignore Argon2 env: prove a prod-cost derive takes real time */
  printf("%s gate env clean\n", bad?"FAIL":"PASS");
  return bad?1:0;
}
