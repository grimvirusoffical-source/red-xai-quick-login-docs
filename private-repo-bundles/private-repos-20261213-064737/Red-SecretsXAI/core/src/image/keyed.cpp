#include "img.hpp"
#include "../cipher/chacha20.hpp"
#include "../hash/sha256.hpp"
#include <algorithm>
#include <cmath>
#include <cstring>
#include <numeric>
namespace rsx { namespace img {

void chacha20_keystream(const uint8_t key[32], size_t n, std::vector<uint8_t> &out,
                        const uint8_t nonce[12], uint32_t counter){
    static const uint8_t zero[12] = {0};
    if(!nonce) nonce = zero;
    out.assign(n, 0);
    uint8_t blk[64];
    for(size_t off=0, i=0; off<n; off+=64, i++){
        chacha20_block(key, counter + (uint32_t)i, nonce, blk);
        size_t c = std::min<size_t>(64, n-off);
        std::memcpy(out.data()+off, blk, c);
    }
}
void visual_key(const uint8_t seed[16], uint8_t out[32]){
    Sha256 h; h.update(seed,16); h.update((const uint8_t*)"rsx visual",10); h.final(out);
}
void keyed_stream(const uint8_t kvis[32], const char *label, size_t n, std::vector<uint8_t> &out){
    uint8_t sub[32]; Sha256 h; h.update(kvis,32); h.update((const uint8_t*)"/",1);
    h.update((const uint8_t*)label, std::strlen(label)); h.final(sub);
    // Python: chacha20_keystream(sub, n) emits >= 1 block even when n == 0, then slices to n
    chacha20_keystream(sub, n, out);
}

static const int GRAY1[2]={0,1}, GRAY2[4]={0,1,3,2}, GRAY3[8]={0,1,3,2,6,7,5,4};
static const int *gray(int bits){ return bits==1?GRAY1:bits==2?GRAY2:bits==3?GRAY3:nullptr; }

bool bytes_to_syms(const uint8_t *d, size_t n, int bits, std::vector<int32_t> &out){
    const int *g = gray(bits); if(!g) return false;
    int inv[8]; for(int i=0;i<(1<<bits);i++) inv[g[i]]=i;
    size_t nb = n*8, ns = (nb + bits - 1)/bits;
    out.assign(ns,0);
    for(size_t s=0;s<ns;s++){
        int v=0;
        for(int k=0;k<bits;k++){ size_t bi=s*bits+k; int bit = bi<nb ? (d[bi>>3]>>(7-(bi&7)))&1 : 0; v=(v<<1)|bit; }
        out[s]=inv[v];
    }
    return true;
}
bool syms_to_bytes(const int32_t *lv, size_t nlv, int bits, size_t nbytes, std::vector<uint8_t> &out){
    const int *g = gray(bits); if(!g) return false;
    if(nlv*bits < nbytes*8) return false;
    out.assign(nbytes,0);
    for(size_t bi=0; bi<nbytes*8; bi++){
        int32_t l = lv[bi/bits]; if(l<0 || l>=(1<<bits)) return false;
        int bit = (g[l] >> (bits-1-(int)(bi%bits))) & 1;
        if(bit) out[bi>>3] |= (uint8_t)(0x80 >> (bi&7));
    }
    return true;
}

int make_layout(const uint8_t kvis[32], int S, int m, int bits, size_t nsyms, size_t hdrm, float hb, Layout &o){
    if(S<=0 || bits<1 || bits>3) return -1;
    size_t N = (size_t)S*S; if(N < hdrm) return -1;
    size_t nd = N - hdrm;
    o.S=S; o.m=m; o.bits=bits; o.L=1<<bits;
    std::vector<uint8_t> ks; keyed_stream(kvis,"perm",4*nd,ks);
    std::vector<uint32_t> keys(nd);
    for(size_t i=0;i<nd;i++) keys[i] = (uint32_t)ks[4*i] | (uint32_t)ks[4*i+1]<<8 | (uint32_t)ks[4*i+2]<<16 | (uint32_t)ks[4*i+3]<<24;
    std::vector<int64_t> order(nd); std::iota(order.begin(),order.end(),0);
    std::stable_sort(order.begin(),order.end(),[&](int64_t a,int64_t b){return keys[a]<keys[b];});
    for(auto &x: order) x += (int64_t)hdrm;
    o.npilot = std::max<size_t>(32, nd/40);
    if(o.npilot + nsyms > nd) return -1;
    o.pilots.assign(order.begin(), order.begin()+o.npilot);
    o.data.assign(order.begin()+o.npilot, order.begin()+o.npilot+nsyms);
    o.fill.assign(order.begin()+o.npilot+nsyms, order.end());
    keyed_stream(kvis,"pilot",o.npilot,ks);
    o.pilot_lv.resize(o.npilot); for(size_t i=0;i<o.npilot;i++) o.pilot_lv[i]=ks[i]%o.L;
    keyed_stream(kvis,"base",N,ks);
    o.base.resize(N); for(size_t i=0;i<N;i++) o.base[i] = i<hdrm ? hb : 150.0f + (float)(ks[i]%21);
    keyed_stream(kvis,"sigma",1,ks);
    double u = ks[0]/255.0;
    o.sigma = 0.7 + (m>=5 ? 0.5 : 0.1)*u;
    keyed_stream(kvis,"glyph",2*N,ks);
    o.digit.resize(N); o.stroke.resize(N); o.dx.resize(N); o.dy.resize(N); o.inten.resize(N);
    for(size_t i=0;i<N;i++){
        uint8_t q = ks[2*i+1];
        o.digit[i]=ks[2*i]%10; o.stroke[i]=q&1; o.dx[i]=(q>>1)&3; o.dy[i]=(q>>3)&3; o.inten[i]=(q>>5)%3;
    }
    return 0;
}

static std::vector<uint32_t> keys_u32(const std::vector<uint8_t> &ks, size_t n){
    std::vector<uint32_t> k(n);
    for(size_t i=0;i<n;i++) k[i]=(uint32_t)ks[4*i]|(uint32_t)ks[4*i+1]<<8|(uint32_t)ks[4*i+2]<<16|(uint32_t)ks[4*i+3]<<24;
    return k;
}
static std::vector<int64_t> stable_order(const std::vector<uint32_t> &k){
    std::vector<int64_t> o(k.size()); std::iota(o.begin(),o.end(),0);
    std::stable_sort(o.begin(),o.end(),[&](int64_t a,int64_t b){return k[a]<k[b];}); return o;
}
int skeleton_points(const uint8_t kvis[32], int rows, int cols, int n, std::vector<int32_t> &ys, std::vector<int32_t> &xs){
    if(rows<1||cols<1||n<1) return -1;
    int margin = (rows>=4 && cols>=4) ? 1 : 0;
    int y0=margin, y1=rows-margin, x0=margin, x1=cols-margin;
    if(rows-2*margin<1){ y0=0; y1=rows; }
    if(cols-2*margin<1){ x0=0; x1=cols; }
    std::vector<int32_t> cy, cx;
    for(int y=y0;y<y1;y++) for(int x=x0;x<x1;x++){ cy.push_back(y); cx.push_back(x); }
    size_t nc=cy.size(); if((size_t)n>nc) return -1;
    std::vector<uint8_t> ks; keyed_stream(kvis,"look/skeleton",4*nc,ks);
    auto ord = stable_order(keys_u32(ks,nc));
    ys.resize(n); xs.resize(n);
    for(int i=0;i<n;i++){ ys[i]=cy[ord[i]]; xs[i]=cx[ord[i]]; }
    return 0;
}
int make_layout_v3(const uint8_t kvis[32], int S, int m, int bits, size_t nsyms, size_t hdrm, float hb, int flags, Layout &o){
    if(S<=0 || bits<1 || bits>3) return -1;
    size_t N=(size_t)S*S; if(N<hdrm) return -1;
    size_t nd=N-hdrm;
    o=Layout(); o.S=S; o.m=m; o.bits=bits; o.L=1<<bits; o.flags=flags;
    std::vector<uint8_t> ks; keyed_stream(kvis,"perm",4*nd,ks);
    auto order = stable_order(keys_u32(ks,nd));
    for(auto &x: order) x+=(int64_t)hdrm;
    if(flags & F_SKEL){
        int nm = std::max(8, (S*S)/64);
        std::vector<int32_t> ys,xs; if(skeleton_points(kvis,S,S,nm,ys,xs)) return -1;
        std::vector<uint8_t> isk(N,0);
        for(int i=0;i<nm;i++){ int64_t idx=(int64_t)ys[i]*S+xs[i]; if(idx>=(int64_t)hdrm){ o.skel.push_back(idx); isk[idx]=1; } }
        std::vector<int64_t> keep; keep.reserve(order.size());
        for(auto x: order) if(!isk[x]) keep.push_back(x);
        order.swap(keep);
        keyed_stream(kvis,"skel-level",o.skel.size(),ks);
        o.skel_lv.resize(o.skel.size()); for(size_t i=0;i<o.skel.size();i++) o.skel_lv[i]=ks[i]%o.L;
    }
    o.npilot=std::max<size_t>(32, nd/40);
    if(o.npilot+nsyms > order.size()) return -1;
    o.pilots.assign(order.begin(),order.begin()+o.npilot);
    o.data.assign(order.begin()+o.npilot,order.begin()+o.npilot+nsyms);
    o.fill.assign(order.begin()+o.npilot+nsyms,order.end());
    keyed_stream(kvis,"pilot",o.npilot,ks);
    o.pilot_lv.resize(o.npilot); for(size_t i=0;i<o.npilot;i++) o.pilot_lv[i]=ks[i]%o.L;
    keyed_stream(kvis,"base",N,ks);
    o.base.resize(N); for(size_t i=0;i<N;i++) o.base[i]= i<hdrm ? hb : 150.0f+(float)(ks[i]%21);
    keyed_stream(kvis,"sigma",1,ks); o.sigma = 0.7 + (m>=5?0.5:0.1)*(ks[0]/255.0);
    o.digit.resize(N); o.stroke.resize(N); o.dx.resize(N); o.dy.resize(N); o.inten.resize(N); o.flip.assign(N,0);
    if(flags & F_CHAFF){
        std::vector<uint8_t> gb,pb; keyed_stream(kvis,"chaff/glyph",2*N,gb); keyed_stream(kvis,"chaff/polarity",N,pb);
        for(size_t i=0;i<N;i++){ uint8_t q=gb[2*i+1]; o.digit[i]=gb[2*i]%10; o.stroke[i]=q&1; o.dx[i]=(q>>1)&3; o.dy[i]=(q>>3)&3; o.inten[i]=(q>>5)%3; o.flip[i]=(pb[i]&1)?0:1; }
    } else {
        keyed_stream(kvis,"glyph",2*N,ks);
        for(size_t i=0;i<N;i++){ uint8_t q=ks[2*i+1]; o.digit[i]=ks[2*i]%10; o.stroke[i]=q&1; o.dx[i]=(q>>1)&3; o.dy[i]=(q>>3)&3; o.inten[i]=(q>>5)%3; }
    }
    for(size_t i=0;i<hdrm && i<N;i++) o.flip[i]=0;
    return 0;
}
int chroma_layout(const uint8_t kvis[32], size_t N, const int64_t *ex, size_t nex, ChromaLayout &c){
    if(N<2) return -1;
    size_t K = std::max<size_t>(1, (size_t)std::nearbyint((double)N*(1.0/16.0)));
    K = std::min(K, N/2);
    std::vector<uint8_t> ks; keyed_stream(kvis,"chroma/perm",4*N,ks);
    auto ord = stable_order(keys_u32(ks,N));
    std::vector<uint8_t> exm(N,0); for(size_t i=0;i<nex;i++) if(ex[i]>=0 && (size_t)ex[i]<N) exm[ex[i]]=1;
    std::vector<int32_t> cand; for(auto x: ord) if(!exm[x]) cand.push_back((int32_t)x);
    if(cand.size()<K) return -1;
    c.indices.assign(cand.begin(),cand.begin()+K);
    int side=(int)std::ceil(std::sqrt((double)N)); c.side=side;
    c.neighbors.assign(K*4,-1);
    for(size_t k=0;k<K;k++){ int idx=c.indices[k], r=idx/side, cc=idx%side, t=0;
        const int d[4][2]={{-1,0},{1,0},{0,-1},{0,1}};
        for(auto &dd: d){ int rr=r+dd[0], c2=cc+dd[1]; long j=(long)rr*side+c2;
            if(rr>=0&&rr<side&&c2>=0&&c2<side&&j>=0&&j<(long)N&&j!=idx && t<4) c.neighbors[k*4+t++]=(int32_t)j; } }
    keyed_stream(kvis,"chroma/pol",K,ks);
    c.polarity.resize(K); for(size_t k=0;k<K;k++) c.polarity[k]=(ks[k]&1)?1.0f:-1.0f;
    return 0;
}
}} // namespace
