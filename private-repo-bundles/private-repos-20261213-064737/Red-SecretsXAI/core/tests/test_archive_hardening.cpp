/* Regression: A16 duplicates, A18b data after E, A14/A14d preview bounds + rejected paths, F01 caps. */
#include "rsx.h"
#include <cstdio>
#include <cstdlib>
#include <string>
#include <vector>
#include <unistd.h>
#include <sys/stat.h>
typedef std::vector<uint8_t> B;
static int fails=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(!p)fails++;}
static void be(B&v,uint64_t x,int n){for(int i=n-1;i>=0;i--)v.push_back((uint8_t)(x>>(8*i)));}
static void fent(B&pt,const std::string&p,const std::string&d){pt.push_back('F');be(pt,p.size(),2);be(pt,0644,4);be(pt,0,8);pt.insert(pt.end(),p.begin(),p.end());pt.push_back(0);be(pt,d.size(),8);pt.insert(pt.end(),d.begin(),d.end());}
static std::string root; static rsx_session*s;
static std::string seal(const B&pt,const char*n){ std::string a=root+"/"+n; int e=0; const uint8_t aad[5]={'R','S','X','A','1'};
  auto*st=rsx_stream_encrypt_open(s,a.c_str(),aad,5,&e); rsx_stream_write(st,pt.data(),pt.size()); rsx_stream_final(st); return a; }
static int dec(const std::string&a){ std::string d=root+"/d"+std::to_string(rand()); mkdir(d.c_str(),0700);
  return rsx_decrypt_folder(s,a.c_str(),d.c_str(),nullptr,0,0,nullptr,nullptr,nullptr); }
int main(){
  setenv("RSX_ARGON2_M_KIB","32",1); setenv("RSX_ARGON2_T","1",1); setenv("RSX_ARGON2_P","1",1);
  root="/tmp/rsx_ah_"+std::to_string(getpid()); system(("rm -rf "+root+" && mkdir -p "+root).c_str());
  int e=0; s=rsx_session_open((const uint8_t*)"pw",2,(root+"/k").c_str(),&e);
  B hdr={'R','S','X','A',1,0,0,0};
  { B pt=hdr; fent(pt,"a","x"); fent(pt,"a","y"); pt.push_back('E'); be(pt,2,8); be(pt,2,8);
    check("A16 duplicate -> FORMAT", dec(seal(pt,"dup"))==RSX_E_FORMAT); }
  { B pt=hdr; fent(pt,"a","x"); pt.push_back('E'); be(pt,1,8); be(pt,1,8); pt.push_back('Z');
    auto a=seal(pt,"tail");
    check("A18b data after E -> FORMAT (extract)", dec(a)==RSX_E_FORMAT);
    size_t c=0; check("A18b data after E -> FORMAT (preview)", rsx_archive_preview(s,a.c_str(),nullptr,0,nullptr,0,&c,nullptr)==RSX_E_FORMAT); }
  { B pt=hdr; pt.push_back('P'); be(pt,~0ull-3,8); pt.push_back('E'); be(pt,0,8); be(pt,0,8);
    auto a=seal(pt,"pad"); size_t c=0;
    check("A14 huge P -> FORMAT (preview)", rsx_archive_preview(s,a.c_str(),nullptr,0,nullptr,0,&c,nullptr)==RSX_E_FORMAT);
    check("A14 huge P -> error (extract)", dec(a)!=RSX_OK); }
  { B pt=hdr; fent(pt,"../evil","x"); fent(pt,"ok","y"); pt.push_back('E'); be(pt,2,8); be(pt,2,8);
    auto a=seal(pt,"evil"); rsx_preview_entry en[4]; size_t c=0; rsx_diag_report dg;
    int rc=rsx_archive_preview(s,a.c_str(),nullptr,0,en,4,&c,&dg);
    check("A14d preview ok", rc==RSX_OK && c==2);
    check("A14d unsafe flagged + blanked", en[0].type==RSX_PREVIEW_REJECTED && en[0].path[0]==0);
    check("A14d diag flags rejection", dg.code==RSX_E_FORMAT);
    check("A14d safe entry kept", en[1].type==0 && std::string(en[1].path)=="ok"); }
  { size_t c=0; std::vector<uint8_t> big(70000,1);
    check("F01 aad cap", rsx_archive_preview(s,(root+"/dup").c_str(),big.data(),big.size(),nullptr,0,&c,nullptr)==RSX_E_RANGE);
    check("F01 entries NULL with cap", rsx_archive_preview(s,(root+"/dup").c_str(),nullptr,0,nullptr,3,&c,nullptr)==RSX_E_PARAM); }
  rsx_session_close(s); system(("rm -rf "+root).c_str());
  printf("%d failed\n",fails); return fails?1:0;
}
