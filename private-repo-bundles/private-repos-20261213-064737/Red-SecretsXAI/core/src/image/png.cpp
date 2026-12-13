#include "img.hpp"
#include "rsx_image_exp.h"
#include <cstring>
#include <algorithm>
namespace rsx { namespace img {
namespace {
struct CrcT { uint32_t t[256]; CrcT(){ for(uint32_t n=0;n<256;n++){ uint32_t c=n; for(int k=0;k<8;k++) c = c&1 ? 0xEDB88320u^(c>>1) : c>>1; t[n]=c; } } };
void be32(std::vector<uint8_t> &o, uint32_t v){ o.push_back(v>>24); o.push_back(v>>16); o.push_back(v>>8); o.push_back(v); }
uint32_t rd32(const uint8_t *p){ return (uint32_t)p[0]<<24|(uint32_t)p[1]<<16|(uint32_t)p[2]<<8|p[3]; }
void chunk(std::vector<uint8_t> &o, const char *type, const uint8_t *d, size_t n){
    be32(o,(uint32_t)n); size_t s=o.size(); o.insert(o.end(), type, type+4);
    if(n) o.insert(o.end(), d, d+n);
    be32(o, crc32(o.data()+s, n+4));
}
} // anon
uint32_t crc32(const uint8_t *p, size_t n, uint32_t c){
    static CrcT T; c ^= 0xFFFFFFFFu;
    for(size_t i=0;i<n;i++) c = T.t[(c^p[i])&0xFF]^(c>>8);
    return c ^ 0xFFFFFFFFu;
}
uint32_t adler32(const uint8_t *p, size_t n){
    uint32_t a=1,b=0;
    while(n){ size_t k = n<5552?n:5552; n-=k; while(k--){ a+=*p++; b+=a; } a%=65521; b%=65521; }
    return b<<16|a;
}
bool png_write_rgb_stored(const uint8_t *rgb, uint32_t w, uint32_t h, std::vector<uint8_t> &out){
    if(!w || !h || w > 0x7FFFFFFFu/3 - 1) return false;
    size_t row = (size_t)w*3 + 1, raw = row*h;
    if(raw / row != h) return false;
    std::vector<uint8_t> z; z.reserve(raw + raw/65535*5 + 16);
    z.push_back(0x78); z.push_back(0x01);
    // stream the filtered scanlines (filter byte 0) into stored blocks of <= 65535 bytes
    std::vector<uint8_t> f(raw);
    for(uint32_t y=0;y<h;y++){ f[y*row]=0; std::memcpy(&f[y*row+1], rgb+(size_t)y*w*3, (size_t)w*3); }
    size_t pos=0;
    do {
        size_t len = raw-pos < 65535 ? raw-pos : 65535;
        z.push_back(pos+len==raw ? 1 : 0);
        z.push_back(len&0xFF); z.push_back(len>>8); z.push_back(~len&0xFF); z.push_back((~len>>8)&0xFF);
        z.insert(z.end(), f.begin()+pos, f.begin()+pos+len); pos+=len;
    } while(pos<raw);
    be32(z, adler32(f.data(), raw));
    out.clear();
    static const uint8_t sig[8]={0x89,'P','N','G','\r','\n',0x1A,'\n'};
    out.insert(out.end(), sig, sig+8);
    std::vector<uint8_t> ih; be32(ih,w); be32(ih,h); ih.push_back(8); ih.push_back(2); ih.push_back(0); ih.push_back(0); ih.push_back(0);
    chunk(out,"IHDR",ih.data(),ih.size());
    chunk(out,"IDAT",z.data(),z.size());
    chunk(out,"IEND",nullptr,0);
    return true;
}

// ---------------- inflate (RFC 1951)
namespace {
struct Bits { const uint8_t *p; size_t n, pos=0; uint32_t bb=0; int bc=0; bool err=false;
    int need(int k){ while(bc<k){ if(pos>=n){ err=true; return 0; } bb |= (uint32_t)p[pos++]<<bc; bc+=8; } return 1; }
    uint32_t get(int k){ if(!k) return 0; if(!need(k)) return 0; uint32_t v = bb & ((1u<<k)-1); bb>>=k; bc-=k; return v; } };
struct Huff { uint16_t cnt[16]; uint16_t sym[320]; };
bool build(Huff &h, const uint8_t *len, int n){
    std::memset(h.cnt,0,sizeof h.cnt);
    for(int i=0;i<n;i++) h.cnt[len[i]]++;
    h.cnt[0]=0; int left=1;
    for(int i=1;i<16;i++){ left<<=1; left-=h.cnt[i]; if(left<0) return false; }
    uint16_t offs[16]; offs[1]=0; for(int i=1;i<15;i++) offs[i+1]=offs[i]+h.cnt[i];
    for(int i=0;i<n;i++) if(len[i]) h.sym[offs[len[i]]++]=i;
    return true;
}
int decode(Bits &b, const Huff &h){
    int code=0, first=0, index=0;
    for(int l=1;l<16;l++){ code |= b.get(1); if(b.err) return -1; int c=h.cnt[l];
        if(code - c < first) return h.sym[index + (code-first)];
        index+=c; first+=c; first<<=1; code<<=1; }
    return -1;
}
const uint16_t LBASE[29]={3,4,5,6,7,8,9,10,11,13,15,17,19,23,27,31,35,43,51,59,67,83,99,115,131,163,195,227,258};
const uint8_t LEXT[29]={0,0,0,0,0,0,0,0,1,1,1,1,2,2,2,2,3,3,3,3,4,4,4,4,5,5,5,5,0};
const uint16_t DBASE[30]={1,2,3,4,5,7,9,13,17,25,33,49,65,97,129,193,257,385,513,769,1025,1537,2049,3073,4097,6145,8193,12289,16385,24577};
const uint8_t DEXT[30]={0,0,0,0,1,1,2,2,3,3,4,4,5,5,6,6,7,7,8,8,9,9,10,10,11,11,12,12,13,13};
}
int inflate_zlib(const uint8_t *in, size_t n, std::vector<uint8_t> &out, size_t max_out){
    if(n<6 || (in[0]&0x0F)!=8 || ((in[0]<<8)|in[1])%31 || (in[1]&0x20)) return -2;
    Bits b{in+2, n-2};
    out.clear();
    int last;
    do {
        last=b.get(1); int type=b.get(2); if(b.err) return -2;
        if(type==0){
            b.bb=0; b.bc=0;
            if(b.pos+4>b.n) return -2;
            unsigned len=b.p[b.pos]|b.p[b.pos+1]<<8, nl=b.p[b.pos+2]|b.p[b.pos+3]<<8; b.pos+=4;
            if((len^0xFFFF)!=nl || b.pos+len>b.n || out.size()+len>max_out) return -2;
            out.insert(out.end(), b.p+b.pos, b.p+b.pos+len); b.pos+=len;
            continue;
        }
        Huff lh, dh; uint8_t lens[320];
        if(type==1){
            int i=0; for(;i<144;i++) lens[i]=8; for(;i<256;i++) lens[i]=9; for(;i<280;i++) lens[i]=7; for(;i<288;i++) lens[i]=8;
            build(lh,lens,288); for(i=0;i<30;i++) lens[i]=5; build(dh,lens,30);
        } else if(type==2){
            int nl=b.get(5)+257, nd=b.get(5)+1, nc=b.get(4)+4; if(b.err||nl>286||nd>30) return -2;
            static const uint8_t ord[19]={16,17,18,0,8,7,9,6,10,5,11,4,12,3,13,2,14,1,15};
            uint8_t cl[19]={0}; for(int i=0;i<nc;i++) cl[ord[i]]=b.get(3);
            Huff ch; if(!build(ch,cl,19)) return -2;
            int i=0;
            while(i<nl+nd){
                int s=decode(b,ch); if(s<0) return -2;
                if(s<16) lens[i++]=s;
                else { int rep, v=0;
                    if(s==16){ if(!i) return -2; v=lens[i-1]; rep=3+b.get(2); }
                    else if(s==17) rep=3+b.get(3); else rep=11+b.get(7);
                    if(b.err || i+rep>nl+nd) return -2;
                    while(rep--) lens[i++]=v; }
            }
            // over-subscribed codes are rejected; incomplete codes are tolerated (as zlib does for 1-code dist trees)
            if(!lens[256] || !build(lh,lens,nl) || !build(dh,lens+nl,nd)) return -2;
        } else return -2;
        for(;;){
            int s=decode(b,lh); if(s<0) return -2;
            if(s<256){ if(out.size()>=max_out) return -2; out.push_back((uint8_t)s); }
            else if(s==256) break;
            else { s-=257; if(s>=29) return -2;
                size_t len=LBASE[s]+b.get(LEXT[s]); int d=decode(b,dh); if(d<0||d>=30) return -2;
                size_t dist=DBASE[d]+b.get(DEXT[d]); if(b.err||dist>out.size()||out.size()+len>max_out) return -2;
                size_t st=out.size()-dist; for(size_t k=0;k<len;k++) out.push_back(out[st+k]); }
        }
    } while(!last);
    // adler32 trailer (byte aligned after final block)
    size_t ap = b.pos - (size_t)(b.bc/8);
    if(ap+4 > b.n || rd32(b.p+ap) != adler32(out.data(), out.size())) return -2;
    return 0;
}

int png_read_rgb(const uint8_t *png, size_t n, uint32_t *pw, uint32_t *ph, std::vector<uint8_t> &rgb, uint64_t max_pixels){
    static const uint8_t sig[8]={0x89,'P','N','G','\r','\n',0x1A,'\n'};
    if(n<8 || std::memcmp(png,sig,8)) return -2;
    size_t pos=8; uint32_t w=0,h=0; int depth=0,ct=-1; bool ihdr=false, end=false;
    std::vector<uint8_t> z;
    while(pos+12<=n){
        uint32_t len=rd32(png+pos); if(len > n-pos-12) return -2;
        const uint8_t *t=png+pos+4, *d=png+pos+8;
        if(crc32(t,len+4)!=rd32(d+len)) return -2;
        if(!std::memcmp(t,"IHDR",4)){ if(len!=13) return -2; w=rd32(d); h=rd32(d+4); depth=d[8]; ct=d[9];
            if(d[10]||d[11]||d[12]) return -2; ihdr=true; }
        else if(!std::memcmp(t,"IDAT",4)) z.insert(z.end(), d, d+len);
        else if(!std::memcmp(t,"IEND",4)){ end=true; break; }
        else if(!(t[0]&0x20)) return -2; // unknown critical chunk
        pos += 12+len;
    }
    if(!ihdr||!end||depth!=8||!w||!h||(uint64_t)w*h>max_pixels) return -2;
    int ch = ct==0?1: ct==2?3: ct==4?2: ct==6?4: 0; if(!ch) return -2;
    size_t stride=(size_t)w*ch, raw=(stride+1)*h;
    std::vector<uint8_t> f; if(inflate_zlib(z.data(),z.size(),f,raw)!=0 || f.size()!=raw) return -2;
    std::vector<uint8_t> img(stride*h), zero(stride,0);
    for(uint32_t y=0;y<h;y++){
        uint8_t ft=f[y*(stride+1)]; const uint8_t *s=&f[y*(stride+1)+1];
        uint8_t *o=&img[y*stride]; const uint8_t *up = y? &img[(y-1)*stride] : zero.data();
        for(size_t x=0;x<stride;x++){
            int a = x>=(size_t)ch ? o[x-ch] : 0, b=up[x], c = x>=(size_t)ch ? up[x-ch] : 0, v;
            switch(ft){ case 0: v=0; break; case 1: v=a; break; case 2: v=b; break; case 3: v=(a+b)>>1; break;
                case 4: { int p=a+b-c, pa=abs(p-a), pb=abs(p-b), pc=abs(p-c); v = (pa<=pb&&pa<=pc)?a:(pb<=pc?b:c); break; }
                default: return -2; }
            o[x]=(uint8_t)(s[x]+v);
        }
    }
    rgb.resize((size_t)w*h*3);
    for(size_t i=0;i<(size_t)w*h;i++){
        const uint8_t *p=&img[i*ch];
        if(ch<3){ rgb[3*i]=rgb[3*i+1]=rgb[3*i+2]=p[0]; } else { rgb[3*i]=p[0]; rgb[3*i+1]=p[1]; rgb[3*i+2]=p[2]; }
    }
    *pw=w; *ph=h; return 0;
}
}} // namespace

#ifdef RSX_IMAGE_HAVE_ZLIB
#include <zlib.h>
#endif
#include <map>
namespace rsx { namespace img {
// Fixed-size carrier PNG (reference _image._to_png): Sub filter, zlib level 6 / memLevel 9, sync flush, then
// padding inside the deflate stream (empty stored blocks + a 2..14 byte empty-block tail) to the IDAT ceiling.
// Without zlib (RSX_IMAGE_ZLIB=OFF) the body is stored deflate blocks (own Adler-32/CRC-32), padded the same way.
static std::vector<uint8_t> deflate_tail(int m, bool final_stored){
    std::vector<int> bits;
    for(int i = 0; i < m; i++){ int b[10] = {0,1,0,0,0,0,0,0,0,0}; bits.insert(bits.end(), b, b + 10); }
    if(final_stored){ bits.push_back(1); bits.push_back(0); bits.push_back(0); }
    else { int b[10] = {1,1,0,0,0,0,0,0,0,0}; bits.insert(bits.end(), b, b + 10); }
    std::vector<uint8_t> out((bits.size() + 7) / 8, 0);
    for(size_t i = 0; i < bits.size(); i++) if(bits[i]) out[i >> 3] |= (uint8_t)(1 << (i & 7));
    if(final_stored){ const uint8_t t[4] = {0, 0, 0xff, 0xff}; out.insert(out.end(), t, t + 4); }
    return out;
}
// stored-mode IDAT length before filler: zlib header 2 + raw + 5 per 65535-byte block + minimal tail 2 + Adler-32 4
uint64_t stored_idat_len(uint64_t raw){ return 2 + raw + 5 * ((raw + 65534) / 65535) + 2 + 4; }
uint64_t idat_ceiling(uint32_t h, uint32_t w, bool carrier){
    static const std::pair<uint32_t, uint64_t> T[] = {{265,135168},{415,339968},{740,1142784},{1435,4374528},{2825,17174528},{5615,67112960}};
    if(carrier && h == w) for(auto &e: T) if(e.first == h) return e.second;
    uint64_t raw = (uint64_t)h * ((uint64_t)w * 3 + 1);
    return raw + (raw >> 12) + (raw >> 14) + (raw >> 25) + 64;
}
// 0 ok, -3 params, RSXI_E_OVER_CEILING, RSXI_E_NEEDS_ZLIB (stored build, band carrier), -4 zlib/alloc
int png_write_padded(const uint8_t *rgb, uint32_t w, uint32_t h, bool carrier, std::vector<uint8_t> &png){
    if(!rgb || !w || !h) return -3;
    size_t stride = (size_t)w * 3 + 1; std::vector<uint8_t> raw((size_t)h * stride);
    for(uint32_t y = 0; y < h; y++){
        uint8_t *o = &raw[y * stride]; const uint8_t *a = rgb + (size_t)y * w * 3; o[0] = 1;
        for(size_t i = 0; i < (size_t)w * 3; i++) o[1 + i] = (uint8_t)(i < 3 ? a[i] : (uint8_t)(a[i] - a[i - 3]));
    }
    std::vector<uint8_t> body;
#ifdef RSX_IMAGE_HAVE_ZLIB
    {
        z_stream zs; std::memset(&zs, 0, sizeof zs);
        if(deflateInit2(&zs, 6, Z_DEFLATED, 15, 9, Z_DEFAULT_STRATEGY) != Z_OK) return -4;
        body.resize(deflateBound(&zs, raw.size()) + 64);
        zs.next_in = raw.data(); zs.avail_in = (uInt)raw.size(); zs.next_out = body.data(); zs.avail_out = (uInt)body.size();
        int rc = deflate(&zs, Z_SYNC_FLUSH); size_t blen = body.size() - zs.avail_out; deflateEnd(&zs);
        if(rc != Z_OK || zs.avail_in) return -4;
        body.resize(blen);
    }
#else
    {   // zlib header (CM=8, CINFO=7, FLEVEL=0) + non-final stored blocks of <= 65535 bytes; stream stays open
        uint64_t need = stored_idat_len(raw.size());
        if(carrier && h == w && idat_ceiling(h, w, true) != idat_ceiling(h, w, false)) return RSXI_E_NEEDS_ZLIB;   // band carrier
        if(need > idat_ceiling(h, w, carrier)) return RSXI_E_OVER_CEILING;      // checked before building anything
        body.reserve((size_t)need); body.push_back(0x78); body.push_back(0x01);
        for(size_t off = 0; off < raw.size(); off += 65535){
            size_t n = std::min<size_t>(65535, raw.size() - off);
            body.push_back(0); body.push_back((uint8_t)n); body.push_back((uint8_t)(n >> 8));
            body.push_back((uint8_t)~n); body.push_back((uint8_t)(~n >> 8));
            body.insert(body.end(), raw.begin() + off, raw.begin() + off + n);
        }
    }
#endif
    size_t blen = body.size();
    static std::map<size_t, std::vector<uint8_t>> tails;
    if(tails.empty()) for(int m = 0; m < 8; m++) for(bool fs: {true, false}){ auto t = deflate_tail(m, fs); tails.emplace(t.size(), t); }
    uint64_t target = idat_ceiling(h, w, carrier);
    int64_t room = (int64_t)target - (int64_t)blen - 4;
    const std::vector<uint8_t> *tail = nullptr;
    for(auto &e: tails) if((int64_t)e.first <= room && (room - (int64_t)e.first) % 5 == 0){ tail = &e.second; break; }
    if(!tail) return RSXI_E_OVER_CEILING;
    size_t nempty = (size_t)(room - (int64_t)tail->size()) / 5;
    std::vector<uint8_t> idat; idat.reserve(target);
    idat.insert(idat.end(), body.begin(), body.end());
    static const uint8_t E[5] = {0, 0, 0, 0xff, 0xff};
    for(size_t i = 0; i < nempty; i++) idat.insert(idat.end(), E, E + 5);
    idat.insert(idat.end(), tail->begin(), tail->end());
    uint32_t ad = adler32(raw.data(), raw.size());
    for(int s = 24; s >= 0; s -= 8) idat.push_back((uint8_t)(ad >> s));
    auto chunk = [&](const char *tag, const std::vector<uint8_t> &d){
        uint32_t L = (uint32_t)d.size(); for(int s = 24; s >= 0; s -= 8) png.push_back((uint8_t)(L >> s));
        size_t st = png.size(); png.insert(png.end(), tag, tag + 4); png.insert(png.end(), d.begin(), d.end());
        uint32_t c = crc32(&png[st], png.size() - st); for(int s = 24; s >= 0; s -= 8) png.push_back((uint8_t)(c >> s)); };
    static const uint8_t SIG[8] = {0x89,'P','N','G','\r','\n',0x1a,'\n'}; png.assign(SIG, SIG + 8);
    std::vector<uint8_t> ih(13); for(int i = 0; i < 4; i++){ ih[i] = (uint8_t)(w >> (24 - 8 * i)); ih[4 + i] = (uint8_t)(h >> (24 - 8 * i)); }
    ih[8] = 8; ih[9] = 2; chunk("IHDR", ih); chunk("IDAT", idat); chunk("IEND", {});
    return 0;
}
}}
