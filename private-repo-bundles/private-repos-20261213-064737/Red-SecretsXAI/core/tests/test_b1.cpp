/* B1: bounded limits, strict AAD, authenticated completion, cancellation. */
#include "rsx.h"
#include <cstdio>
#include <cstring>
#include <string>
#include <vector>
#include <unistd.h>
#include <sys/stat.h>
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)ok++;else fail++;}
static bool exists(const std::string&p){struct stat s; return stat(p.c_str(),&s)==0;}
static std::vector<uint8_t> slurp(const std::string&p){FILE*f=fopen(p.c_str(),"rb");std::vector<uint8_t> v; if(!f)return v;
  fseek(f,0,SEEK_END);v.resize(ftell(f));fseek(f,0,SEEK_SET);if(fread(v.data(),1,v.size(),f)){} fclose(f);return v;}
static void spit(const std::string&p,const std::vector<uint8_t>&v){FILE*f=fopen(p.c_str(),"wb");fwrite(v.data(),1,v.size(),f);fclose(f);}
static void rmall(const std::string&p){unlink(p.c_str()); unlink((p+".partial").c_str());}
int main(){
  setenv("RSX_ARGON2_M_KIB","32",1); setenv("RSX_ARGON2_T","1",1); setenv("RSX_ARGON2_P","1",1);
  std::string d="/tmp/rsx_b1_"+std::to_string(getpid()); mkdir(d.c_str(),0700);
  std::string km=d+"/k.kxai", src=d+"/src", enc=d+"/enc", out=d+"/out";
  int err=0; rsx_session*s=rsx_session_open((const uint8_t*)"pw",2,km.c_str(),&err);
  check("session",s);
  std::vector<uint8_t> pt(200001); for(size_t i=0;i<pt.size();i++) pt[i]=(uint8_t)(i*13);
  spit(src,pt);
  const uint8_t A[]="ctx"; 
  check("encrypt_file", rsx_encrypt_file(s,src.c_str(),enc.c_str(),A,3,nullptr)==RSX_OK && exists(enc) && !exists(enc+".partial"));
  check("decrypt_file ok", rsx_decrypt_file(s,enc.c_str(),out.c_str(),A,3,nullptr)==RSX_OK && slurp(out)==pt && !exists(out+".partial"));
  rmall(out);
  check("strict aad: empty vs stored rejected", rsx_decrypt_file(s,enc.c_str(),out.c_str(),nullptr,0,nullptr)!=RSX_OK && !exists(out));
  check("strict aad: wrong rejected", rsx_decrypt_file(s,enc.c_str(),out.c_str(),(const uint8_t*)"ctY",3,nullptr)!=RSX_OK && !exists(out));
  auto blob=slurp(enc);
  /* tamper final chunk tag: earlier chunks are valid, so plaintext was streamed — must not be published */
  auto t1=blob; t1.back()^=1; spit(enc+".t",t1);
  int rc=rsx_decrypt_file(s,(enc+".t").c_str(),out.c_str(),A,3,nullptr);
  check("tampered final: rejected, no output, no partial", rc==RSX_E_AUTH && !exists(out) && !exists(out+".partial"));
  auto t2=blob; t2.resize(t2.size()-65000); spit(enc+".t",t2);
  rc=rsx_decrypt_file(s,(enc+".t").c_str(),out.c_str(),A,3,nullptr);
  check("truncated: rejected, no output, no partial", rc!=RSX_OK && !exists(out) && !exists(out+".partial"));
  auto t3=blob; t3.push_back(7); spit(enc+".t",t3);
  rc=rsx_decrypt_file(s,(enc+".t").c_str(),out.c_str(),A,3,nullptr);
  check("trailing byte: rejected, no output", rc==RSX_E_FORMAT && !exists(out) && !exists(out+".partial"));
  volatile int cancel=1;
  rc=rsx_decrypt_file(s,enc.c_str(),out.c_str(),A,3,&cancel);
  check("decrypt cancelled cleanly", rc==RSX_E_CANCELLED && !exists(out) && !exists(out+".partial"));
  std::string enc2=d+"/enc2";
  rc=rsx_encrypt_file(s,src.c_str(),enc2.c_str(),A,3,&cancel);
  check("encrypt cancelled cleanly", rc==RSX_E_CANCELLED && !exists(enc2) && !exists(enc2+".partial"));
  /* existing .partial (e.g. attacker symlink/stale) → refuse (O_EXCL) */
  spit(out+".partial",{1});
  rc=rsx_decrypt_file(s,enc.c_str(),out.c_str(),A,3,nullptr);
  /* Round 4c M2: stale .partial is irrelevant with O_TMPFILE (left alone), and is
     securely wiped in fallback mode (test_r4c). Either way the decrypt succeeds. */
  check("stale .partial does not block decrypt (4c policy)", rc==RSX_OK && slurp(out)==pt);
  rmall(out);
  /* limits */
  std::vector<uint8_t> big(70000,1); uint8_t*o=nullptr; size_t ol=0;
  check("aad > 65535 rejected", rsx_seal3(s,big.data(),big.size(),pt.data(),10,&o,&ol)==RSX_E_PARAM);
  check("aad NULL with len rejected", rsx_seal3(s,nullptr,5,pt.data(),10,&o,&ol)==RSX_E_PARAM);
  check("seal3 empty aad ok", rsx_seal3(s,nullptr,0,pt.data(),10,&o,&ol)==RSX_OK);
  uint8_t*p=nullptr; size_t pl=0;
  check("open3 with unexpected aad rejected", rsx_open3(s,A,3,o,ol,&p,&pl)==RSX_E_FORMAT);
  check("open3 empty aad ok", rsx_open3(s,nullptr,0,o,ol,&p,&pl)==RSX_OK && pl==10);
  rsx_free(p); rsx_free(o);
  check("open3 blob > MAX_BLOB -> LIMIT", rsx_open3(s,nullptr,0,pt.data(),(size_t)RSX_MAX_BLOB+1,&p,&pl)==RSX_E_LIMIT);
  check("abi 2.1", rsx_abi_version()==2 && RSX_ABI_MINOR>=1);
  rsx_session_close(s);
  rmall(enc); unlink((enc+".t").c_str()); unlink(src.c_str()); unlink(km.c_str()); unlink((km+".gen").c_str()); rmdir(d.c_str());
  printf("%d passed, %d failed\n",ok,fail); return fail?1:0;
}
