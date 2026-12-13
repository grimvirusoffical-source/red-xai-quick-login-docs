/* B4 RSXS share attacks + short parser fuzz (run under ASan/UBSan). */
#include "rsx.h"
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <vector>
static int ok=0,fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); p?ok++:fail++;}
typedef std::vector<uint8_t> V;
static int comb(std::vector<V>&sh,size_t len,V*out=nullptr){
  std::vector<const uint8_t*> p; for(auto&s:sh) p.push_back(s.data());
  uint8_t sec[128]; size_t sl=0; int rc=rsx_shamir_combine(p.data(),p.size(),len,sec,sizeof sec,&sl);
  if(out&&rc==0) out->assign(sec,sec+sl); return rc;}
int main(){
  uint8_t secret[32]; rsx_random(secret,32);
  int L=rsx_shamir_share_len(32); check("share_len 65", L==65);
  const int k=3,n=5; V all((size_t)L*n);
  check("split", rsx_shamir_split(secret,32,k,n,all.data())==RSX_OK);
  auto S=[&](int i){ return V(all.begin()+i*L, all.begin()+(i+1)*L); };
  { std::vector<V> s={S(0),S(2),S(4)}; V o; check("k valid -> secret", comb(s,L,&o)==0 && o==V(secret,secret+32)); }
  { std::vector<V> s={S(0),S(1)}; check("k-1 -> RANGE", comb(s,L)==RSX_E_RANGE); }
  { std::vector<V> s={S(0),S(1),S(1)}; check("dup x -> FORMAT", comb(s,L)==RSX_E_FORMAT); }
  { auto a=S(0); a[7]=0; std::vector<V> s={a,S(1),S(2)}; check("x=0 -> FORMAT", comb(s,L)==RSX_E_FORMAT); }
  { auto a=S(0); a[7]=200; std::vector<V> s={a,S(1),S(2)}; int r=comb(s,L); check("x>n -> rejected", r!=0); }
  { auto a=S(0); a[7]=S(3)[7]; std::vector<V> s={a,S(1),S(2)}; check("relabel x -> AUTH", comb(s,L)==RSX_E_AUTH); }
  { auto a=S(0); a[20]^=1; std::vector<V> s={a,S(1),S(2)}; check("flip y -> AUTH", comb(s,L)==RSX_E_AUTH); }
  { auto a=S(0); a[L-1]^=1; std::vector<V> s={a,S(1),S(2)}; int r=comb(s,L); check("flip check on one share -> rejected", r!=0); }
  { auto a=S(0); a[5]=2; std::vector<V> s={a,S(1),S(2)}; check("k mismatch -> FORMAT", comb(s,L)==RSX_E_FORMAT); }
  { auto a=S(0); a[6]=4; std::vector<V> s={a,S(1),S(2)}; check("n mismatch -> FORMAT", comb(s,L)==RSX_E_FORMAT); }
  { auto a=S(0); a[8]^=1; std::vector<V> s={a,S(1),S(2)}; check("set_id mix -> FORMAT", comb(s,L)==RSX_E_FORMAT); }
  { V b(all.size()); rsx_shamir_split(secret,32,k,n,b.data()); V o(b.begin()+L,b.begin()+2*L);
    std::vector<V> s={S(0),o,S(2)}; check("share from other split -> FORMAT", comb(s,L)==RSX_E_FORMAT); }
  { auto a=S(0); a[4]=2; std::vector<V> s={a,S(1),S(2)}; check("ver 2 -> FORMAT", comb(s,L)==RSX_E_FORMAT); }
  { auto a=S(0); a[0]='X'; std::vector<V> s={a,S(1),S(2)}; check("bad magic -> FORMAT", comb(s,L)==RSX_E_FORMAT); }
  { auto a=S(0); a[16]=31; std::vector<V> s={a,S(1),S(2)}; check("L field lies -> FORMAT", comb(s,L)==RSX_E_FORMAT); }
  { std::vector<V> s={S(0),S(1),S(2)}; check("share_len-1 -> rejected", comb(s,L-1)!=0); }
  { auto bad=S(3); bad[20]^=1; std::vector<V> s={S(0),S(1),S(2),bad}; V o; int r=comb(s,L,&o);
    printf("  [info] k valid + corrupted extra share -> rc=%d\n", r); check("extra corrupted share: not a wrong secret", r!=0 || o==V(secret,secret+32)); }
  { uint8_t big[65]; check("split L=65 rejected", rsx_shamir_split(secret,0,k,n,big)!=0); }
  check("split k=1 rejected", rsx_shamir_split(secret,32,1,n,all.data())!=0);
  check("split n<k rejected", rsx_shamir_split(secret,32,4,3,all.data())!=0);
  check("combine NULL -> PARAM", rsx_shamir_combine(nullptr,3,L,nullptr,0,nullptr)!=0);
  { std::vector<V> s={S(0),S(1),S(2)}; std::vector<const uint8_t*> p; for(auto&x:s)p.push_back(x.data());
    uint8_t sec[8]; size_t sl; check("secret_cap too small -> rejected", rsx_shamir_combine(p.data(),3,L,sec,8,&sl)!=0); }
  /* fuzz: random mutations of valid shares + random blobs, any share_len */
  srand(1234); long accepted_wrong=0;
  for(int it=0; it<200000; it++){
    std::vector<V> s={S(0),S(1),S(2)}; int m=1+rand()%4;
    for(int j=0;j<m;j++){ auto&t=s[rand()%3]; t[rand()%L]^=(uint8_t)(1+rand()%255); }
    size_t sl_len = (it%50==0) ? (size_t)(rand()%200) : (size_t)L;
    std::vector<V> s2; for(auto&x:s){ V y=x; y.resize(sl_len<1?1:sl_len, (uint8_t)rand()); s2.push_back(y);} 
    V o; int r=comb(s2,sl_len,&o); if(r==0 && o!=V(secret,secret+32)) accepted_wrong++;
  }
  check("fuzz 200k: never returns a wrong secret", accepted_wrong==0);
  printf("%d passed, %d failed\n",ok,fail); return fail?1:0;
}
