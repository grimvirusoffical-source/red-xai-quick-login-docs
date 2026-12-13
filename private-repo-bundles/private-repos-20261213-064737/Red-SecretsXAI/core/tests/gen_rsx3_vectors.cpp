/* Emits RSX3 v2 vector material: KXAI file + blobs (hex), one per line "name hex". */
#include "rsx.h"
#include <cstdio>
#include <cstring>
#include <string>
#include <vector>
#include <unistd.h>
static std::string hx(const uint8_t*p,size_t n){static const char*d="0123456789abcdef";std::string s;for(size_t i=0;i<n;i++){s+=d[p[i]>>4];s+=d[p[i]&15];}return s;}
static void emit(const char*n,const std::vector<uint8_t>&v){printf("%s %s\n",n,hx(v.data(),v.size()).c_str());}
int main(){
  setenv("RSX_ARGON2_M_KIB","32",1); setenv("RSX_ARGON2_T","1",1); setenv("RSX_ARGON2_P","1",1);
  const char*km="/tmp/rsx3vec.kxai"; unlink(km); int err=0;
  rsx_session*s=rsx_session_open((const uint8_t*)"vector-password",15,km,&err);
  FILE*f=fopen(km,"rb"); std::vector<uint8_t> k(200); k.resize(fread(k.data(),1,200,f)); fclose(f);
  emit("kxai",k);
  const char*aad="rsx-vec";
  for(size_t n: {0ul,1ul,65535ul,65536ul,65537ul,140000ul}){
    std::vector<uint8_t> pt(n); for(size_t i=0;i<n;i++) pt[i]=(uint8_t)(i*31+7);
    uint8_t*b; size_t bl; rsx_seal3(s,(const uint8_t*)aad,7,pt.data(),n,&b,&bl);
    std::vector<uint8_t> v(b,b+bl); rsx_free(b);
    char name[64]; snprintf(name,64,"pos_%zu",n); emit(name,v);
    if(n==140000){
      /* header layout: 4 magic + 2 + 12 + 32 + 16 + 2 + 7 aad + 8 prefix + 16 tag = 99 */
      size_t H=4+2+12+32+16+2+7+8+16;
      size_t c=3+65536+16;
      emit("neg_truncate_final", std::vector<uint8_t>(v.begin(), v.end()-10));
      emit("neg_drop_final_chunk", std::vector<uint8_t>(v.begin(), v.begin()+H+2*c));
      std::vector<uint8_t> r(v.begin(),v.begin()+H);
      r.insert(r.end(), v.begin()+H+c, v.begin()+H+2*c);
      r.insert(r.end(), v.begin()+H, v.begin()+H+c);
      r.insert(r.end(), v.begin()+H+2*c, v.end());
      emit("neg_reorder_chunks", r);
      std::vector<uint8_t> d(v.begin(),v.begin()+H+c); d.insert(d.end(), v.begin()+H, v.end());
      emit("neg_duplicate_chunk", d);
      std::vector<uint8_t> bh=v; bh[H-1]^=1; emit("neg_bad_header_tag", bh);
      std::vector<uint8_t> ba=v; ba[4+2+12+32+16+2]^=1; emit("neg_bad_aad_byte", ba);
      std::vector<uint8_t> tr=v; tr.push_back(0); emit("neg_trailing_byte", tr);
      std::vector<uint8_t> dg=v; dg[4]=3; emit("neg_downgrade_ver3", dg);
      std::vector<uint8_t> bl2=v; bl2[H]=0x01; bl2[H+1]=0; bl2[H+2]=1; emit("neg_len_over_64k", bl2);
      std::vector<uint8_t> wd=v; wd[4+2+12]^=1; emit("neg_bad_wrapped_dek", wd);
    }
  }
  rsx_session_close(s); unlink(km);
}
