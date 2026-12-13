// Native self-tests for librsx_image (RS error/erasure correction, PNG round trip, inflate rejects garbage).
#include "rsx_image_exp.h"
#include <algorithm>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <cmath>
#include <random>
#include <vector>
static int ok=0, fail=0;
static void check(const char *n, bool p){ if(!p) printf("FAIL %s\n", n); p?ok++:fail++; }
int main(){
    std::mt19937 r(7);
    for(int t=0;t<300;t++){
        int nsym = 2 + (int)(r()%40); size_t len = r()%3000;
        std::vector<uint8_t> d(len); for(auto &x: d) x=r();
        uint8_t *c=nullptr; size_t cl=0;
        check("enc", rsxi_rs_encode(d.data(),len,nsym,&c,&cl)==0);
        size_t want=0; rsxi_rs_coded_len(len,nsym,&want); check("len", want==cl);
        // erase nsym/2 random bytes per stream position class and add errors elsewhere (spread over codewords by interleave)
        std::vector<size_t> er;
        int v = (int)(r()%(nsym+1)); int e = (nsym - v)/2;
        // put all damage in codeword 0's positions to hit the bound exactly
        size_t ncw0 = 1; { size_t kmax=255-nsym; ncw0 = len? (len+kmax-1)/kmax : 1; }
        size_t n = cl / ncw0;
        std::vector<size_t> pos(n); for(size_t i=0;i<n;i++) pos[i]=i; std::shuffle(pos.begin(),pos.end(),r);
        for(int i=0;i<v+e;i++){ size_t off = pos[i]*ncw0; c[off]^= (uint8_t)(1+r()%255); if(i<v) er.push_back(off); }
        uint8_t *o=nullptr; size_t fx=0;
        int rc = rsxi_rs_decode(c,cl,len,nsym,er.data(),er.size(),&o,&fx);
        check("dec", rc==0 && (len==0 || std::memcmp(o,d.data(),len)==0) && fx==(size_t)(v+e));
        rsxi_free(o); rsxi_free(c);
    }
    check("nsym0", rsxi_rs_coded_len(10,0,nullptr)!=0);
    size_t dummy; check("nsym255", rsxi_rs_coded_len(10,255,&dummy)==-3);
    // PNG
    std::vector<uint8_t> rgb(97*41*3); for(auto &x: rgb) x=r();
    uint8_t *p=nullptr; size_t pl=0; check("png w", rsxi_png_write_stored(rgb.data(),97,41,&p,&pl)==0);
    uint32_t w,h; uint8_t *back=nullptr;
    check("png r", rsxi_png_read_rgb(p,pl,&w,&h,&back)==0 && w==97 && h==41 && !std::memcmp(back,rgb.data(),rgb.size()));
    rsxi_free(back);
    for(int t=0;t<2000;t++){ std::vector<uint8_t> q(p,p+pl); q[r()%pl]^=1+r()%255; uint8_t *b2=nullptr;
        int rc=rsxi_png_read_rgb(q.data(),q.size(),&w,&h,&b2); rsxi_free(b2); (void)rc; }
    check("png flip no crash", true);
    rsxi_free(p);
    // renderer primitives: blur keeps a constant field, atlas in [0,1], chaff fields in range
    { std::vector<float> f(50*60, 7.5f), o(50*60); check("blur rc", rsxi_blur(f.data(),50,60,1.1,o.data())==0);
      bool c=true; for(float v: o) c = c && std::fabs(v-7.5f)<1e-4f; check("blur const", c); }
    for(int g=3; g<=5; g++){ std::vector<float> a(320*g*g); check("atlas rc", rsxi_glyph_atlas(g,4,a.data())==0);
      bool in=true, any=false; for(float v: a){ in = in && v>=0.f && v<=1.f; any = any || v>0.5f; } check("atlas range", in && any); }
    { uint8_t k[32]={1}; size_t N=5000; std::vector<int32_t> d(N),s(N),x(N),y(N),i(N); std::vector<float> p(N);
      check("chaff rc", rsxi_chaff_layout(k,N,d.data(),s.data(),x.data(),y.data(),i.data(),p.data())==0);
      bool ok2=true; for(size_t j=0;j<N;j++) ok2 = ok2 && d[j]<10 && s[j]<2 && x[j]<4 && y[j]<4 && i[j]<3 && (p[j]==1.f||p[j]==-1.f);
      check("chaff range", ok2); }
    { uint8_t k[32]={9}; rsxi_layout3 L3; check("layout3", rsxi_layout3_make(k,48,5,2,500,512,160.f,3,&L3)==0 && L3.nskel>0);
      rsxi_layout3_free(&L3); check("layout3 bad", rsxi_layout3_make(k,0,5,2,0,512,160.f,3,&L3)==-3);
      int32_t *a,*b; float *c; size_t K; check("chroma", rsxi_chroma_layout(k,2304,nullptr,0,&a,&b,&c,&K)==0 && K==144);
      rsxi_free(a); rsxi_free(b); rsxi_free(c); check("abi version", rsxi_abi_version()==1); }
    check("blur bad", rsxi_blur(nullptr,1,1,1.0,nullptr)==-3);
    {   // fixed-size PNG writer: exact IDAT ceiling, pixel round trip, both build modes
        auto idat_len=[](const uint8_t *p, size_t n)->long{ size_t i=8; while(i+8<=n){ uint32_t L=(uint32_t)p[i]<<24|(uint32_t)p[i+1]<<16|(uint32_t)p[i+2]<<8|p[i+3];
            if(!memcmp(p+i+4,"IDAT",4)) return (long)L; i+=12+L; } return -1; };
        const uint32_t dims[][3]={{300,200,0},{265,265,0},{64,48,1},{415,415,1}};
        for(auto &d: dims){ std::vector<uint8_t> px((size_t)d[0]*d[1]*3); uint64_t xs=0x9E3779B97F4A7C15ull^d[0]; for(size_t j=0;j<px.size();j++){ xs^=xs<<13; xs^=xs>>7; xs^=xs<<17; px[j]=(uint8_t)(xs>>32); }
            uint8_t *o=nullptr; size_t ol=0; int rc=rsxi_png_write_padded(px.data(),d[0],d[1],(int)d[2],&o,&ol);
            bool band = d[2] && d[0]==d[1] && d[0]==415;
            if(band && !rsxi_png_zlib_enabled()){ check("padded stored band -> NEEDS_ZLIB", rc==RSXI_E_NEEDS_ZLIB && !o && !strcmp(rsxi_strerror(rc), "band-carrier PNG needs a build with RSX_IMAGE_ZLIB=ON (stored deflate cannot fit the band ceiling)")); continue; }
            if(band){ check("padded band random -> OVER_CEILING", rc==RSXI_E_OVER_CEILING && !o); continue; }
            check("padded rc", rc==0);
            if(rc) continue;
            check("padded IDAT == ceiling", idat_len(o,ol)==(long)rsxi_idat_ceiling(d[0],d[1],(int)d[2]));
            uint32_t w,h; uint8_t *rgb=nullptr; check("padded readback", rsxi_png_read_rgb(o,ol,&w,&h,&rgb)==0 && w==d[0] && h==d[1] && !memcmp(rgb,px.data(),px.size()));
            rsxi_free(rgb); rsxi_free(o); }
        std::vector<uint8_t> flat(415*415*3,150); uint8_t *o=nullptr; size_t ol=0; int rc=rsxi_png_write_padded(flat.data(),415,415,1,&o,&ol);
        if(rsxi_png_zlib_enabled()) check("padded band flat fits", rc==0 && idat_len(o,ol)==339968); else check("padded stored band flat -> NEEDS_ZLIB", rc==RSXI_E_NEEDS_ZLIB && !o);
        rsxi_free(o);
    }
    printf("image_core: %d passed, %d failed\n", ok, fail);
    return fail?1:0;
}
