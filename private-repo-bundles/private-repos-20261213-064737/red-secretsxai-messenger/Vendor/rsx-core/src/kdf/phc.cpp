/* PHC string encode / strict parse for Argon2id (ABI 2.13).
 *   $argon2id$v=19$m=<KiB>,t=<passes>,p=<lanes>$<salt b64>$<hash b64>
 * Base64 is standard alphabet, no padding, canonical (unused low bits must be zero).
 * Strict: argon2id only, v=19, m,t,p exactly once in that order, canonical decimals,
 * no keyid/data, salt 8..64 bytes, hash 16..64 bytes, params inside librsx bounds.
 * Mirrors sdk/go/rsx/phc.go. */
#include "rsx.h"
#include "argon2id.hpp"
#include "../util/wipe.hpp"
#include <cstring>
#include <string>
#include <vector>
namespace {
const char B64[]="ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
std::string b64(const uint8_t *p, size_t n){
    std::string o; size_t i=0;
    for(; i+3<=n; i+=3){ uint32_t v=(p[i]<<16)|(p[i+1]<<8)|p[i+2];
        o+=B64[v>>18]; o+=B64[(v>>12)&63]; o+=B64[(v>>6)&63]; o+=B64[v&63]; }
    if(n-i==1){ uint32_t v=p[i]<<16; o+=B64[v>>18]; o+=B64[(v>>12)&63]; }
    else if(n-i==2){ uint32_t v=(p[i]<<16)|(p[i+1]<<8); o+=B64[v>>18]; o+=B64[(v>>12)&63]; o+=B64[(v>>6)&63]; }
    return o;
}
int val(char c){
    if(c>='A'&&c<='Z') return c-'A'; if(c>='a'&&c<='z') return c-'a'+26;
    if(c>='0'&&c<='9') return c-'0'+52; if(c=='+') return 62; if(c=='/') return 63; return -1;
}
bool unb64(const std::string &s, std::vector<uint8_t> &o){
    if(s.size()%4==1) return false;
    o.clear(); uint32_t acc=0; int bits=0;
    for(char c: s){ int v=val(c); if(v<0) return false; acc=(acc<<6)|v; bits+=6;
        if(bits>=8){ bits-=8; o.push_back((uint8_t)(acc>>bits)); } }
    if(bits && (acc & ((1u<<bits)-1))) return false;      /* non-canonical trailing bits */
    return true;
}
bool num(const std::string &s, uint32_t *v){
    if(s.empty()||s.size()>10||(s.size()>1&&s[0]=='0')) return false;
    uint64_t x=0; for(char c: s){ if(c<'0'||c>'9') return false; x=x*10+(c-'0'); }
    if(x>0xffffffffULL) return false; *v=(uint32_t)x; return true;
}
int check(uint32_t t, uint32_t m, uint32_t p, size_t sl, size_t hl){
    if(t<1||t>RSX_ARGON2_T_MAX||p<1||p>RSX_ARGON2_P_MAX||m<8*p||m>RSX_ARGON2_M_MAX) return RSX_E_RANGE;
    if(sl<8||sl>64||hl<16||hl>64) return RSX_E_FORMAT;
    return RSX_OK;
}
std::vector<std::string> split(const std::string &s, char d){
    std::vector<std::string> r; size_t a=0;
    for(;;){ size_t b=s.find(d,a); if(b==std::string::npos){ r.push_back(s.substr(a)); return r; } r.push_back(s.substr(a,b-a)); a=b+1; }
}
}
extern "C" {
int rsx_phc_encode(uint32_t t, uint32_t m_kib, uint32_t p, const uint8_t *salt, size_t salt_len,
                   const uint8_t *hash, size_t hash_len, char *out, size_t cap, size_t *out_len){
    if(!salt||!hash||!out||!out_len) return RSX_E_PARAM;
    int rc=check(t,m_kib,p,salt_len,hash_len); if(rc) return rc;
    std::string s="$argon2id$v=19$m="+std::to_string(m_kib)+",t="+std::to_string(t)+",p="+std::to_string(p)
                  +"$"+b64(salt,salt_len)+"$"+b64(hash,hash_len);
    if(cap<s.size()+1) return RSX_E_RANGE;
    memcpy(out,s.c_str(),s.size()+1); *out_len=s.size();
    return RSX_OK;
}
int rsx_phc_parse(const char *str, size_t len, uint32_t *t, uint32_t *m_kib, uint32_t *p,
                  uint8_t *salt, size_t salt_cap, size_t *salt_len,
                  uint8_t *hash, size_t hash_cap, size_t *hash_len){
    if(!str||!t||!m_kib||!p||!salt||!salt_len||!hash||!hash_len) return RSX_E_PARAM;
    if(len>512) return RSX_E_FORMAT;
    std::string s(str,len);
    if(s.find('\0')!=std::string::npos) return RSX_E_FORMAT;
    auto f=split(s,'$');
    if(f.size()!=6||!f[0].empty()||f[1]!="argon2id"||f[2]!="v=19") return RSX_E_FORMAT;
    auto kv=split(f[3],',');
    if(kv.size()!=3) return RSX_E_FORMAT;
    const char *nm[3]={"m=","t=","p="}; uint32_t v[3];
    for(int i=0;i<3;i++){
        if(kv[i].compare(0,2,nm[i])!=0) return RSX_E_FORMAT;
        if(!num(kv[i].substr(2),&v[i])) return RSX_E_FORMAT;
    }
    std::vector<uint8_t> sb, hb;
    if(!unb64(f[4],sb)||!unb64(f[5],hb)) return RSX_E_FORMAT;
    int rc=check(v[1],v[0],v[2],sb.size(),hb.size()); if(rc) return rc;
    if(salt_cap<sb.size()||hash_cap<hb.size()) return RSX_E_PARAM;
    *m_kib=v[0]; *t=v[1]; *p=v[2];
    memcpy(salt,sb.data(),sb.size()); *salt_len=sb.size();
    memcpy(hash,hb.data(),hb.size()); *hash_len=hb.size();
    rsx::wipe(hb.data(),hb.size());
    return RSX_OK;
}
int rsx_phc_hash_password(const uint8_t *pw, size_t pw_len, uint32_t t, uint32_t m_kib, uint32_t p,
                          char *out, size_t cap, size_t *out_len){
    if((pw_len&&!pw)||!out||!out_len) return RSX_E_PARAM;
    uint8_t salt[16], h[32];
    if(rsx::random_bytes(salt,16)!=0) return RSX_E_RNG;
    int rc=rsx_argon2id(pw,pw_len,salt,16,t,m_kib,p,h,32);
    if(rc==RSX_OK) rc=rsx_phc_encode(t,m_kib,p,salt,16,h,32,out,cap,out_len);
    rsx::wipe(h,32); return rc;
}
int rsx_phc_verify_password(const uint8_t *pw, size_t pw_len, const char *phc, size_t phc_len){
    if((pw_len&&!pw)||!phc) return RSX_E_PARAM;
    uint32_t t,m,p; uint8_t salt[64], h[64], c[64]; size_t sl, hl;
    int rc=rsx_phc_parse(phc,phc_len,&t,&m,&p,salt,64,&sl,h,64,&hl); if(rc) return rc;
    rc=rsx_argon2id(pw,pw_len,salt,sl,t,m,p,c,hl); if(rc){ rsx::wipe(h,64); return rc; }
    bool ok=rsx::ct_eq(c,h,hl);
    rsx::wipe(c,64); rsx::wipe(h,64);
    return ok ? RSX_OK : RSX_E_AUTH;
}
}
