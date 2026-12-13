#include "img.hpp"
#include <algorithm>
#include <map>
namespace rsx { namespace img {
namespace {
struct GF {
    uint8_t exp[512]; uint8_t log[256]; uint8_t mul[256][256];
    GF(){
        int x = 1;
        for(int i=0;i<255;i++){ exp[i]=(uint8_t)x; log[x]=(uint8_t)i; x<<=1; if(x&0x100) x^=0x11D; }
        for(int i=255;i<512;i++) exp[i]=exp[i-255];
        log[0]=0;
        for(int a=0;a<256;a++) for(int b=0;b<256;b++)
            mul[a][b] = (a&&b) ? exp[(log[a]+log[b])%255] : 0;
    }
};
const GF &gf(){ static GF g; return g; }
inline uint8_t M(int a,int b){ return gf().mul[a][b]; }
inline uint8_t INV(int a){ return gf().exp[255-gf().log[a]]; }

std::vector<uint8_t> generator(int nsym){
    std::vector<uint8_t> g{1};
    for(int i=0;i<nsym;i++){
        std::vector<uint8_t> ng(g.size()+1,0);
        for(size_t j=0;j<g.size();j++){ ng[j]^=g[j]; ng[j+1]^=M(g[j],gf().exp[i]); }
        g.swap(ng);
    }
    return g;
}

void syndromes(const uint8_t *cw, size_t n, int nsym, std::vector<uint8_t> &s){
    s.assign(nsym,0);
    for(size_t i=0;i<n;i++) for(int j=0;j<nsym;j++) s[j] = M(s[j], gf().exp[j]) ^ cw[i];
}

// mirrors rs.correct() (errata Berlekamp-Massey, Chien, Forney). false = uncorrectable
bool correct(std::vector<uint8_t> &cw, const std::vector<uint8_t> &synd, int nsym, std::vector<size_t> er){
    const GF &G = gf();
    size_t n = cw.size();
    std::sort(er.begin(), er.end()); er.erase(std::unique(er.begin(),er.end()), er.end());
    int v = (int)er.size();
    if(v > nsym) return false;
    for(size_t p: er) if(p>=n) return false;
    std::vector<uint8_t> Gm{1};
    for(size_t p: er){
        uint8_t X = G.exp[n-1-p];
        std::vector<uint8_t> ng(Gm); ng.push_back(0);
        for(size_t j=0;j<Gm.size();j++) ng[j+1]^=M(Gm[j],X);
        Gm.swap(ng);
    }
    std::vector<uint8_t> C(Gm); C.resize(nsym+1,0);
    std::vector<uint8_t> B(C);
    int L=v, m=1; uint8_t b=1;
    for(int i=v;i<nsym;i++){
        uint8_t d = synd[i];
        for(int j=1;j<=L;j++) d ^= M(C[j], synd[i-j]);
        if(d==0){ m++; continue; }
        uint8_t coef = M(d, INV(b));
        std::vector<uint8_t> T(C);
        for(int j=0;j<nsym+1-m;j++) C[j+m]^=M(coef,B[j]);
        if(2*L <= i+v){ L=i+1-L+v; B=T; b=d; m=1; } else m++;
    }
    C.resize(L+1);
    if(L==0 || 2*(L-v)+v > nsym) return false;
    std::vector<size_t> errpos;
    for(size_t p=0;p<n;p++){
        uint8_t xinv = G.exp[(255 - (n-1-p)%255)%255];
        uint8_t val=0;
        for(int j=L;j>=0;j--) val = M(val,xinv)^C[j];
        if(val==0) errpos.push_back(p);
    }
    if((int)errpos.size()!=L) return false;
    std::vector<uint8_t> omega(nsym,0);
    for(int i=0;i<nsym;i++){ uint8_t acc=0; for(int j=0;j<=std::min(i,L);j++) acc^=M(C[j],synd[i-j]); omega[i]=acc; }
    for(size_t p: errpos){
        size_t e = n-1-p; uint8_t X = G.exp[e]; uint8_t xinv = INV(X);
        uint8_t num=0; for(int i=nsym-1;i>=0;i--) num = M(num,xinv)^omega[i];
        uint8_t den=0;
        for(int j=1;j<=L;j+=2) den ^= M(C[j], G.exp[(G.log[xinv]*(j-1))%255]);
        if(den==0) return false;
        cw[p] ^= M(X, M(num, INV(den)));
    }
    return true;
}
} // anon

bool rs_plan(size_t length, int nsym, RSPlan *out){
    if(nsym<1 || nsym>254) return false;
    size_t kmax = 255 - nsym;
    size_t ncw = std::max<size_t>(1, (length + kmax - 1)/kmax);
    size_t k = std::max<size_t>(1, (length + ncw - 1)/ncw);
    out->ncw=ncw; out->k=k; return true;
}
bool rs_coded_len(size_t length, int nsym, size_t *out){
    RSPlan p; if(!rs_plan(length,nsym,&p)) return false;
    *out = p.ncw*(p.k+nsym); return true;
}
bool rs_encode_interleaved(const uint8_t *data, size_t len, int nsym, std::vector<uint8_t> &out){
    RSPlan p; if(!rs_plan(len,nsym,&p)) return false;
    std::vector<uint8_t> gen = generator(nsym);
    size_t n = p.k + nsym;
    out.assign(p.ncw*n, 0);
    std::vector<uint8_t> rem(nsym);
    for(size_t c=0;c<p.ncw;c++){
        std::fill(rem.begin(),rem.end(),0);
        for(size_t i=0;i<p.k;i++){
            size_t idx = c*p.k+i; uint8_t mb = idx<len ? data[idx] : 0;
            uint8_t fb = mb ^ rem[0];
            for(int j=0;j<nsym-1;j++) rem[j] = rem[j+1] ^ M(fb, gen[j+1]);
            rem[nsym-1] = M(fb, gen[nsym]);
            out[i*p.ncw + c] = mb;
        }
        for(int j=0;j<nsym;j++) out[(p.k+j)*p.ncw + c] = rem[j];
    }
    return true;
}
int rs_decode_interleaved(const uint8_t *coded, size_t clen, size_t length, int nsym,
                          const size_t *erasures, size_t nerase, std::vector<uint8_t> &out, size_t *fixed){
    RSPlan p; if(!rs_plan(length,nsym,&p)) return -1;
    size_t n = p.k + nsym;
    if(clen < p.ncw*n) return -2;
    std::map<size_t, std::vector<size_t>> er;
    for(size_t i=0;i<nerase;i++) if(erasures[i] < p.ncw*n) er[erasures[i]%p.ncw].push_back(erasures[i]/p.ncw);
    out.assign(length,0);
    size_t fx=0;
    std::vector<uint8_t> cw(n), s, s2;
    for(size_t c=0;c<p.ncw;c++){
        for(size_t i=0;i<n;i++) cw[i]=coded[i*p.ncw+c];
        syndromes(cw.data(),n,nsym,s);
        bool bad=false; for(uint8_t x: s) if(x){bad=true;break;}
        if(bad){
            std::vector<uint8_t> nw(cw);
            auto it = er.find(c);
            if(!correct(nw, s, nsym, it==er.end()? std::vector<size_t>() : it->second)) return -2;
            syndromes(nw.data(),n,nsym,s2);
            for(uint8_t x: s2) if(x) return -2;
            for(size_t i=0;i<n;i++) if(nw[i]!=cw[i]) fx++;
            cw.swap(nw);
        }
        for(size_t i=0;i<p.k;i++){ size_t idx=c*p.k+i; if(idx<length) out[idx]=cw[i]; }
    }
    if(fixed) *fixed=fx;
    return 0;
}
}} // namespace
