#include "lz.hpp"
#include <cstring>
#include <vector>
namespace rsx {
size_t lz_bound(size_t n){ return n + n/255 + 16; }
static inline uint32_t rd32(const uint8_t *p){ uint32_t v; memcpy(&v,p,4); return v; }
static inline uint32_t hsh(uint32_t v){ return (v*2654435761u)>>20; }   /* 12-bit table */
static bool put_len(uint8_t *&o, uint8_t *end, size_t v){
    while(v>=255){ if(o>=end) return false; *o++=255; v-=255; }
    if(o>=end) return false; *o++=(uint8_t)v; return true;
}
size_t lz_compress(const uint8_t *in, size_t n, uint8_t *out, size_t cap){
    uint8_t *o=out, *end=out+cap;
    std::vector<uint32_t> tab(4096, 0xFFFFFFFFu);
    size_t anchor=0, i=0;
    auto emit=[&](size_t lit_end, size_t mlen, size_t off)->bool{
        size_t lit=lit_end-anchor;
        if(o>=end) return false;
        uint8_t *tok=o++;
        *tok = (uint8_t)((lit>=15?15:lit)<<4);
        if(lit>=15 && !put_len(o,end,lit-15)) return false;
        if((size_t)(end-o)<lit) return false;
        if(lit){ memcpy(o,in+anchor,lit); o+=lit; }
        if(mlen){
            if(end-o<2) return false;
            o[0]=(uint8_t)off; o[1]=(uint8_t)(off>>8); o+=2;
            size_t ml=mlen-4; *tok |= (uint8_t)(ml>=15?15:ml);
            if(ml>=15 && !put_len(o,end,ml-15)) return false;
        }
        return true;
    };
    if(n>=12){
        while(i+12<=n){
            uint32_t h=hsh(rd32(in+i)); uint32_t cand=tab[h]; tab[h]=(uint32_t)i;
            if(cand!=0xFFFFFFFFu && i-cand<=65535 && rd32(in+cand)==rd32(in+i)){
                size_t m=4; while(i+m<n-5 && in[cand+m]==in[i+m]) m++;   /* keep last 5 bytes literal */
                if(!emit(i,m,i-cand)) return 0;
                i+=m; anchor=i;
            } else i++;
        }
    }
    if(!emit(n,0,0)) return 0;
    return (size_t)(o-out);
}
int lz_decompress(const uint8_t *in, size_t n, uint8_t *out, size_t raw_len){
    size_t ip=0, op=0;
    auto get_len=[&](size_t &v)->bool{ uint8_t b; do{ if(ip>=n) return false; b=in[ip++]; v+=b; if(v>raw_len) return false; }while(b==255); return true; };
    while(ip<n){
        uint8_t tok=in[ip++];
        size_t lit=tok>>4; if(lit==15 && !get_len(lit)) return -1;
        if(lit>n-ip || lit>raw_len-op) return -1;
        if(lit){ memcpy(out+op,in+ip,lit); ip+=lit; op+=lit; } else { /* empty */ }
        if(ip==n) break;                         /* final literal-only sequence */
        if(n-ip<2) return -1;
        size_t off=(size_t)in[ip]|((size_t)in[ip+1]<<8); ip+=2;
        if(off==0 || off>op) return -1;
        size_t ml=tok&15; if(ml==15 && !get_len(ml)) return -1; ml+=4;
        if(ml>raw_len-op) return -1;
        for(size_t k=0;k<ml;k++){ out[op]=out[op-off]; op++; }   /* overlap-safe */
    }
    return op==raw_len ? 0 : -1;
}
}
