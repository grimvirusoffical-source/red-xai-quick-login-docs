#include "rsx_image_exp.h"
#include "img.hpp"
#include "render.hpp"
#include <cstdlib>
#include <cstring>
#include <algorithm>
#include <cmath>
#include <new>
using namespace rsx::img;
template<class T> static T *dup(const std::vector<T> &v){
    T *p = (T*)std::malloc(v.empty() ? 1 : v.size()*sizeof(T));
    if(p && !v.empty()) std::memcpy(p, v.data(), v.size()*sizeof(T));
    return p;
}
static bool dims_ok(long long w, long long h){ return w>=1 && h>=1 && w<=(long long)RSXI_MAX_DIM && h<=(long long)RSXI_MAX_DIM && (unsigned long long)(w*h)<=RSXI_MAX_PIXELS; }
#define GUARD try {
#define END } catch(const std::bad_alloc&){ return -4; } catch(...){ return -99; }
extern "C" {
uint32_t rsxi_abi_version(void){ return RSXI_ABI_VERSION; }
uint32_t rsxi_exp_version(void){ return RSXI_ABI_VERSION; }
void rsxi_free(void *p){ std::free(p); }
int rsxi_rs_coded_len(size_t length, int nsym, size_t *out){ if(!out) return -3; return rs_coded_len(length,nsym,out)?0:-3; }
int rsxi_rs_encode(const uint8_t *data, size_t len, int nsym, uint8_t **out, size_t *ol){ GUARD
    if((!data&&len)||!out||!ol) return -3; if(len>RSXI_MAX_PAYLOAD) return -8;
    std::vector<uint8_t> v; if(!rs_encode_interleaved(data,len,nsym,v)) return -3;
    *out=dup(v); if(!*out) return -4; *ol=v.size(); return 0; END }
int rsxi_rs_decode(const uint8_t *c, size_t cl, size_t length, int nsym, const size_t *er, size_t ne, uint8_t **out, size_t *fixed){ GUARD
    if((!c&&cl)||!out||(!er&&ne)) return -3; if(length>RSXI_MAX_PAYLOAD||ne>cl) return -8;
    { size_t need=0; if(!rs_coded_len(length,nsym,&need)) return -3; if(cl<need) return -2; }
    std::vector<uint8_t> v; int rc=rs_decode_interleaved(c,cl,length,nsym,er,ne,v,fixed);
    if(rc==-1) return -3; if(rc) return RSX_E_ECC;
    *out=dup(v); return *out?0:-4; END }
int rsxi_keystream(const uint8_t key[32], size_t n, uint8_t *out){ GUARD
    if(!key||(!out&&n)) return -3; if(n>RSXI_MAX_PIXELS*4) return -8; std::vector<uint8_t> v; chacha20_keystream(key,n,v); if(n) std::memcpy(out,v.data(),n); return 0; END }
int rsxi_visual_key(const uint8_t seed[16], uint8_t out[32]){ if(!seed||!out) return -3; visual_key(seed,out); return 0; }
int rsxi_keyed_stream(const uint8_t k[32], const char *label, size_t n, uint8_t *out){ GUARD
    if(!k||!label||(!out&&n)) return -3; if(n>RSXI_MAX_PIXELS*4) return -8; std::vector<uint8_t> v; keyed_stream(k,label,n,v); if(n) std::memcpy(out,v.data(),n); return 0; END }
int rsxi_bytes_to_syms(const uint8_t *d, size_t n, int bits, int32_t **out, size_t *ns){ GUARD
    if((!d&&n)||!out||!ns) return -3; if(n>RSXI_MAX_PAYLOAD) return -8; std::vector<int32_t> v; if(!bytes_to_syms(d,n,bits,v)) return -3;
    *out=dup(v); if(!*out) return -4; *ns=v.size(); return 0; END }
int rsxi_syms_to_bytes(const int32_t *lv, size_t nlv, int bits, size_t nb, uint8_t *out){ GUARD
    if((!lv&&nlv)||(!out&&nb)) return -3; if(nb>RSXI_MAX_PAYLOAD||nlv>RSXI_MAX_PIXELS) return -8; std::vector<uint8_t> v; if(!syms_to_bytes(lv,nlv,bits,nb,v)) return -3;
    if(nb) std::memcpy(out,v.data(),nb); return 0; END }
int rsxi_layout_make(const uint8_t k[32], int S, int m, int bits, size_t nsyms, size_t hdrm, float hb, rsxi_layout *o){ GUARD
    if(!k||!o) return -3; std::memset(o,0,sizeof *o); if(S<1||S>(int)RSXI_MAX_DIM||(unsigned long long)S*S>RSXI_MAX_PIXELS||m<1||m>64) return -3;
    Layout L; if(make_layout(k,S,m,bits,nsyms,hdrm,hb,L)) return -3;
    o->S=L.S; o->m=L.m; o->bits=L.bits; o->L=L.L; o->npilot=L.npilot; o->ndata=L.data.size(); o->nfill=L.fill.size();
    o->n=L.base.size(); o->sigma=L.sigma;
    o->pilots=dup(L.pilots); o->data=dup(L.data); o->fill=dup(L.fill); o->pilot_lv=dup(L.pilot_lv); o->base=dup(L.base);
    o->digit=dup(L.digit); o->stroke=dup(L.stroke); o->dx=dup(L.dx); o->dy=dup(L.dy); o->inten=dup(L.inten);
    if(!o->pilots||!o->data||!o->fill||!o->pilot_lv||!o->base||!o->digit||!o->stroke||!o->dx||!o->dy||!o->inten){ rsxi_layout_free(o); return -4; }
    return 0; END }
void rsxi_layout_free(rsxi_layout *o){ if(!o) return;
    void *ps[]={o->pilots,o->data,o->fill,o->pilot_lv,o->base,o->digit,o->stroke,o->dx,o->dy,o->inten};
    for(void *p: ps) std::free(p); std::memset(o,0,sizeof *o); }
static int fill_layout(const Layout &L, rsxi_layout *o){
    o->S=L.S; o->m=L.m; o->bits=L.bits; o->L=L.L; o->npilot=L.npilot; o->ndata=L.data.size(); o->nfill=L.fill.size();
    o->n=L.base.size(); o->sigma=L.sigma;
    o->pilots=dup(L.pilots); o->data=dup(L.data); o->fill=dup(L.fill); o->pilot_lv=dup(L.pilot_lv); o->base=dup(L.base);
    o->digit=dup(L.digit); o->stroke=dup(L.stroke); o->dx=dup(L.dx); o->dy=dup(L.dy); o->inten=dup(L.inten);
    return (o->pilots&&o->data&&o->fill&&o->pilot_lv&&o->base&&o->digit&&o->stroke&&o->dx&&o->dy&&o->inten)?0:-4;
}
int rsxi_layout3_make(const uint8_t k[32], int S, int m, int bits, size_t nsyms, size_t hdrm, float hb, int flags, rsxi_layout3 *o){ GUARD
    if(!k||!o) return -3; std::memset(o,0,sizeof *o);
    if(S<1||S>(int)RSXI_MAX_DIM||(unsigned long long)S*S>RSXI_MAX_PIXELS||m<1||m>64||flags<0||flags>127) return -3;
    Layout L; if(make_layout_v3(k,S,m,bits,nsyms,hdrm,hb,flags,L)) return -3;
    int rc=fill_layout(L,&o->base_layout);
    o->flags=flags; o->nskel=L.skel.size(); o->skel=dup(L.skel); o->skel_lv=dup(L.skel_lv); o->flip=dup(L.flip);
    if(rc||!o->skel||!o->skel_lv||!o->flip){ rsxi_layout3_free(o); return -4; }
    return 0; END }
void rsxi_layout3_free(rsxi_layout3 *o){ if(!o) return; rsxi_layout_free(&o->base_layout);
    std::free(o->skel); std::free(o->skel_lv); std::free(o->flip); std::memset(o,0,sizeof *o); }
int rsxi_chroma_layout(const uint8_t k[32], size_t N, const int64_t *ex, size_t nex, int32_t **idx, int32_t **nb, float **pol, size_t *K){ GUARD
    if(!k||!idx||!nb||!pol||!K||(!ex&&nex)) return -3; if(N>RSXI_MAX_PIXELS||nex>RSXI_MAX_PIXELS) return -8;
    ChromaLayout c; if(chroma_layout(k,N,ex,nex,c)) return -3;
    *idx=dup(c.indices); *nb=dup(c.neighbors); *pol=dup(c.polarity); *K=c.indices.size();
    if(!*idx||!*nb||!*pol){ std::free(*idx); std::free(*nb); std::free(*pol); return -4; }
    return 0; END }
uint32_t rsxi_crc32(const uint8_t *p, size_t n){ return crc32(p,n); }
uint32_t rsxi_adler32(const uint8_t *p, size_t n){ return adler32(p,n); }
int rsxi_png_write_stored(const uint8_t *rgb, uint32_t w, uint32_t h, uint8_t **out, size_t *ol){ GUARD
    if(!rgb||!out||!ol) return -3; if(!dims_ok(w,h)) return -8; std::vector<uint8_t> v; if(!png_write_rgb_stored(rgb,w,h,v)) return -3;
    *out=dup(v); if(!*out) return -4; *ol=v.size(); return 0; END }
int rsxi_png_read_rgb(const uint8_t *png, size_t n, uint32_t *w, uint32_t *h, uint8_t **rgb){ GUARD
    if(!png||!w||!h||!rgb) return -3; std::vector<uint8_t> v; if(png_read_rgb(png,n,w,h,v,RSXI_MAX_PIXELS)) return -2; if(!dims_ok(*w,*h)) return -8;
    *rgb=dup(v); return *rgb?0:-4; END }
#define CP(v,dst) do{ if(!v.empty()) std::memcpy(dst, v.data(), v.size()*sizeof(v[0])); }while(0)
int rsxi_gauss_kernel(double sigma, float *out, size_t cap, size_t *n){ GUARD
    if(!(sigma>0)||sigma>64||!n) return -3; auto k=gauss_kernel(sigma); *n=k.size(); if(!out) return 0;
    if(cap<k.size()) return -6; CP(k,out); return 0; END }
int rsxi_blur(const float *in, int h, int w, double sigma, float *out){ GUARD
    if(!in||!out||h<2||w<2||!(sigma>0)||sigma>64) return -3; if(!dims_ok(w,h)) return -8;
    if((int)std::ceil(3*sigma) > std::min(h,w)-1) return -3;   /* reflect pad must fit (numpy semantics) */ std::vector<float> o; blur(in,h,w,sigma,o); CP(o,out); return 0; END }
int rsxi_tile(const float *v, int S, int m, float *out){ GUARD
    if(!v||!out||S<1||m<1||m>64) return -3; if(!dims_ok((long long)S*m,(long long)S*m)) return -8; std::vector<float> o; tile(v,S,m,o); CP(o,out); return 0; END }
int rsxi_gloss(int h, int w, float *out){ GUARD
    if(!out||h<1||w<1) return -3; if(!dims_ok(w,h)) return -8; std::vector<float> o; gloss(h,w,o); CP(o,out); return 0; END }
int rsxi_portable_exp(const float *in, size_t n, float *out){ GUARD
    if((!in||!out)&&n) return -3; if(n>RSXI_MAX_PIXELS) return -8; for(size_t i=0;i<n;i++) out[i]=portable_expf(in[i]); return 0; END }
int rsxi_gloss_portable(int h, int w, float *out){ GUARD
    if(!out||h<1||w<1) return -3; if(!dims_ok(w,h)) return -8; std::vector<float> o; gloss_portable(h,w,o); CP(o,out); return 0; END }
int rsxi_offsets(const int32_t *lv, size_t n, int L, float A, float *out){ GUARD
    if((!lv||!out)&&n) return -3; if(n>RSXI_MAX_PIXELS||L<2||L>8) return -3; std::vector<float> o; offsets(lv,n,L,A,o); CP(o,out); return 0; END }
int rsxi_det_uniform(const uint8_t key[32], const char *label, size_t n, float amp, float *out){ GUARD
    if(!key||!label||(!out&&n)) return -3; if(n>RSXI_MAX_PIXELS) return -8; std::vector<float> o; det_uniform(key,label,n,amp,o); CP(o,out); return 0; END }
int rsxi_resize_lanczos_f(const float *in, int w, int h, int ow, int oh, float *out){ GUARD
    if(!in||!out) return -3; if(!dims_ok(w,h)||!dims_ok(ow,oh)) return -8; std::vector<float> o; pil_resize_lanczos_f(in,w,h,ow,oh,o); CP(o,out); return 0; END }
int rsxi_resize_nearest_u8(const uint8_t *in, int w, int h, int ow, int oh, uint8_t *out){ GUARD
    if(!in||!out) return -3; if(!dims_ok(w,h)||!dims_ok(ow,oh)) return -8; std::vector<uint8_t> o; pil_resize_nearest_u8(in,w,h,ow,oh,o); CP(o,out); return 0; END }
int rsxi_glyph_atlas(int g, int sup, float *out){ GUARD
    if(!out) return -3; std::vector<float> o; if(!glyph_atlas_offsets(g,sup,o)) return -3; CP(o,out); return 0; END }
int rsxi_chaff_layout(const uint8_t k[32], size_t N, int32_t *d, int32_t *s, int32_t *dx, int32_t *dy, int32_t *in, float *pol){ GUARD
    if(!k||!d||!s||!dx||!dy||!in||!pol) return -3; if(N>RSXI_MAX_PIXELS) return -8; Chaff c; if(!chaff_layout(k,N,c)) return -3;
    CP(c.digit,d); CP(c.stroke,s); CP(c.dx,dx); CP(c.dy,dy); CP(c.inten,in); CP(c.polarity,pol); return 0; END }
}
#include "decoder.hpp"
extern "C" int rsxi_decode_rgb(const uint8_t *rgb, uint32_t w, uint32_t h, uint8_t **out, size_t *outlen){ GUARD
    if(!rgb||!out||!outlen) return -3; if(!dims_ok(w,h)) return -8; *out=nullptr; *outlen=0;
    std::vector<uint8_t> v; int rc=rsx::img::decode_rgb(rgb,(int)h,(int)w,v); if(rc) return rc;
    *out=(uint8_t*)std::malloc(v.size()?v.size():1); if(!*out) return -4; if(!v.empty()) std::memcpy(*out,v.data(),v.size()); *outlen=v.size(); return 0; END }
extern "C" int rsxi_decode_image(const uint8_t *png, size_t n, uint8_t **out, size_t *outlen){ GUARD
    if(!png||!out||!outlen) return -3; *out=nullptr; *outlen=0; uint32_t w,h; uint8_t *rgb=nullptr;
    /* 'image too large' (-8) is decided from IHDR before any inflate, like the reference _load */
    if(n>=24 && !std::memcmp(png,"\x89PNG\r\n\x1a\n",8) && !std::memcmp(png+12,"IHDR",4)){
        uint32_t iw=(uint32_t)png[16]<<24|(uint32_t)png[17]<<16|(uint32_t)png[18]<<8|png[19], ih=(uint32_t)png[20]<<24|(uint32_t)png[21]<<16|(uint32_t)png[22]<<8|png[23];
        if(!dims_ok(iw,ih)) return -8; }
    int rc=rsxi_png_read_rgb(png,n,&w,&h,&rgb); if(rc) return rc;
    rc=rsxi_decode_rgb(rgb,w,h,out,outlen); rsxi_free(rgb);
    if(rc!=0 && rc!=-2 && rc!=-3 && rc!=-4 && rc!=-8 && rc!=-11 && rc!=RSXI_E_NOHEADER && rc!=RSXI_E_UNSUPPORTED) rc=-11;   /* documented codes only */
    return rc; END }

namespace rsx { namespace img { int png_write_padded(const uint8_t*, uint32_t, uint32_t, bool, std::vector<uint8_t>&); uint64_t idat_ceiling(uint32_t, uint32_t, bool); }}
extern "C" int rsxi_png_write_padded(const uint8_t *rgb, uint32_t w, uint32_t h, int carrier, uint8_t **out, size_t *ol){ GUARD
    if(!rgb||!out||!ol) return -3; if(!dims_ok(w,h)) return -8; std::vector<uint8_t> v;
    int rc=rsx::img::png_write_padded(rgb,w,h,carrier!=0,v); if(rc) return rc; *out=dup(v); *ol=v.size(); return *out?0:-4; END }
extern "C" uint64_t rsxi_idat_ceiling(uint32_t w, uint32_t h, int carrier){ return rsx::img::idat_ceiling(h,w,carrier!=0); }
extern "C" int rsxi_png_zlib_enabled(void){
#ifdef RSX_IMAGE_HAVE_ZLIB
    return 1;
#else
    return 0;
#endif
}

extern "C" const char *rsxi_strerror(int code){
    switch(code){
    case 0: return "ok";
    case -2: return "unreadable or malformed PNG";
    case -3: return "invalid parameter";
    case -4: return "out of memory";
    case -6: return "output buffer too small";
    case -8: return "resource limit exceeded (image dimensions / payload)";
    case -11: return "uncorrectable error-correction or integrity failure";
    case RSXI_E_OVER_CEILING: return "compressed image data does not fit its fixed IDAT ceiling";
    case RSXI_E_NEEDS_ZLIB: return "band-carrier PNG needs a build with RSX_IMAGE_ZLIB=ON (stored deflate cannot fit the band ceiling)";
    case RSXI_E_NOHEADER: return "no visual header found";
    case RSXI_E_UNSUPPORTED: return "visual flags not supported by this build";
    case -99: return "internal error";
    default: return "unknown error";
    }
}
