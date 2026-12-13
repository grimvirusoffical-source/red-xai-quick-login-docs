#include "render.hpp"
#include "img.hpp"
#include <algorithm>
#include <cmath>
#include <cstring>
namespace rsx { namespace img {

std::vector<float> gauss_kernel(double sigma){
    int r = std::max(1, (int)std::ceil(3*sigma));
    std::vector<double> k(2*r+1); double s=0;
    for(int i=-r;i<=r;i++){ double x=i; k[i+r]=std::exp(-x*x/(2*sigma*sigma)); }
    // numpy sum uses pairwise summation; for n < 8 it is a plain left-to-right loop
    if(k.size() < 8){ for(double v: k) s+=v; }
    else { // pairwise (numpy pairwise_sum, blocks of 8 unrolled)
        size_t n=k.size(); double rr[8]; for(int j=0;j<8;j++) rr[j]=k[j];
        size_t i=8; for(;i+8<=n;i+=8) for(int j=0;j<8;j++) rr[j]+=k[i+j];
        s=((rr[0]+rr[1])+(rr[2]+rr[3]))+((rr[4]+rr[5])+(rr[6]+rr[7]));
        for(;i<n;i++) s+=k[i];
    }
    std::vector<float> o(k.size()); for(size_t i=0;i<k.size();i++) o[i]=(float)(k[i]/s);
    return o;
}
static inline int reflect(int i, int n){ // numpy 'reflect' (edge not repeated); n>=2 assumed, r small
    while(i<0 || i>=n){ if(i<0) i=-i; if(i>=n) i=2*(n-1)-i; }
    return i;
}
void blur(const float *f, int H, int W, double sigma, std::vector<float> &out){
    std::vector<float> k = gauss_kernel(sigma); int r=(int)k.size()/2;
    std::vector<float> t((size_t)H*W, 0.0f);
    // pass 1 (rows): out += w * p[:, i:i+W], i over taps (accumulation order = tap order)
    std::vector<float> pr(W+2*r);
    for(int y=0;y<H;y++){
        const float *row=f+(size_t)y*W;
        for(int x=-r;x<W+r;x++) pr[x+r]=row[reflect(x,W)];
        float *o=&t[(size_t)y*W];
        for(size_t i=0;i<k.size();i++){ float w=k[i]; for(int x=0;x<W;x++){ float p=w*pr[x+i]; o[x]=o[x]+p; } }
    }
    out.assign((size_t)H*W, 0.0f);
    for(size_t i=0;i<k.size();i++){ float w=k[i];
        for(int y=0;y<H;y++){ const float *src=&t[(size_t)reflect(y+(int)i-r,H)*W]; float *o=&out[(size_t)y*W];
            for(int x=0;x<W;x++){ float p=w*src[x]; o[x]=o[x]+p; } } }
}
void tile(const float *v, int S, int m, std::vector<float> &out){
    int n=S*m; out.resize((size_t)n*n);
    for(int y=0;y<n;y++) for(int x=0;x<n;x++) out[(size_t)y*n+x]=v[(y/m)*S + x/m];
}
static std::vector<float> linspace01(int n){ // np.linspace(0,1,n,dtype=float32)
    std::vector<float> o(n);
    if(n==1){ o[0]=0.0f; return o; }
    double step=1.0/(n-1);
    for(int i=0;i<n;i++) o[i]=(float)(i*step);
    o[n-1]=1.0f; return o;
}
// numpy's SIMD float32 exp (AVX512F/AVX2 path, loops_exponent_log): Cody-Waite reduction +
// rational (5,2) polynomial with FMA, then scale by 2^q. glibc expf differs by up to 2 ulp.
float np_expf(float x){
    const float log2e=1.442695040888963407359924681001892137f;
    const float c1=-6.93145752e-1f, c2=-1.42860677e-6f;
    const float p0=9.999999999980870924916e-01f, p1=7.257664613233124478488e-01f, p2=2.473615434895520810817e-01f,
                p3=5.114512081637298353406e-02f, p4=6.757896990527504603057e-03f, p5=5.082762527590693718096e-04f;
    const float q0=1.0f, q1=-2.742335390411667452936e-01f, q2=2.159509375685829852307e-02f;
    if(x > 88.72283935546875f) return INFINITY;
    if(x < -103.97208404541015625f) return 0.0f;
    if(x != x) return x;
    float q = std::nearbyint(x*log2e);
    float r = std::fma(q, c1, x); r = std::fma(q, c2, r);
    float num = std::fma(p5, r, p4); num = std::fma(num, r, p3); num = std::fma(num, r, p2);
    num = std::fma(num, r, p1); num = std::fma(num, r, p0);
    float den = std::fma(q2, r, q1); den = std::fma(den, r, q0);
    return std::ldexp(num/den, (int)q);
}
// Portable float32 exp, bit-identical twin of tests/portable_exp.py (reference) (keep in sync).
float portable_expf(float x){
    if(x!=x) return x;
    const float LOG2E=1.44269502162933349609375f, HI=0.693145751953125f, LO=1.428606765330187045e-06f;
    const float C[8]={1.0f,1.0f,0.5f,(float)(1.0/6),(float)(1.0/24),(float)(1.0/120),(float)(1.0/720),(float)(1.0/5040)};
    float xc = x<-87.0f ? -87.0f : (x>88.0f ? 88.0f : x);
    float t = xc*LOG2E; float q = std::nearbyint(t);
    float a = q*HI; float r = xc - a; float b = q*LO; r = r - b;
    float p = C[7];
    for(int i=6;i>=0;i--){ p = p*r; p = p + C[i]; }
    return std::ldexp(p, (int)q);
}
void gloss_portable(int H, int W, std::vector<float> &out){
    std::vector<float> y=linspace01(H), x=linspace01(W);
    out.resize((size_t)H*W);
    for(int i=0;i<H;i++) for(int j=0;j<W;j++){
        float s=x[j]+y[i]; float a=12.0f*(1.0f - s/2.0f);
        float dx=x[j]-0.3f, dy=y[i]-0.25f; float e=-(dx*dx+dy*dy)/0.05f;
        out[(size_t)i*W+j]=a + 10.0f*portable_expf(e);
    }
}
void gloss(int H, int W, std::vector<float> &out){
    std::vector<float> y=linspace01(H), x=linspace01(W);
    out.resize((size_t)H*W);
    for(int i=0;i<H;i++) for(int j=0;j<W;j++){
        float s=x[j]+y[i]; float a=12.0f*(1.0f - s/2.0f);
        float dx=x[j]-0.3f, dy=y[i]-0.25f; float e=-(dx*dx+dy*dy)/0.05f;
        out[(size_t)i*W+j]=a + 10.0f*np_expf(e);
    }
}
void gloss_rows(int H, int W, int rows, std::vector<float> &out){   // first `rows` rows of gloss(H, W)
    std::vector<float> y=linspace01(H), x=linspace01(W); rows=std::min(rows,H);
    out.resize((size_t)rows*W);
    for(int i=0;i<rows;i++) for(int j=0;j<W;j++){
        float s=x[j]+y[i]; float a=12.0f*(1.0f - s/2.0f);
        float dx=x[j]-0.3f, dy=y[i]-0.25f; float e=-(dx*dx+dy*dy)/0.05f;
        out[(size_t)i*W+j]=a + 10.0f*np_expf(e);
    }
}
void offsets(const int32_t *lv, size_t n, int L, float A, std::vector<float> &out){
    out.resize(n); for(size_t i=0;i<n;i++){ float t=2.0f*(float)lv[i]; t=t-(float)(L-1); out[i]=t*A; }
}
void det_uniform(const uint8_t key[32], const char *label, size_t n, float amp, std::vector<float> &out){
    out.assign(n, 0.0f); if(amp<=0) return;
    std::vector<uint8_t> ks; keyed_stream(key,label,2*n,ks);
    for(size_t i=0;i<n;i++){ float u=(float)(ks[2*i]|ks[2*i+1]<<8)/65535.0f; out[i]=(u*2.0f-1.0f)*amp; }
}

// Pillow ImagingScaleAffine (NEAREST resize path)
void pil_resize_nearest_u8(const uint8_t *in, int w, int h, int ow, int oh, std::vector<uint8_t> &out){
    out.assign((size_t)ow*oh,0);
    double a0=(double)w/ow, a4=(double)h/oh;
    std::vector<int> xin(ow);
    double xo=a0*0.5; for(int x=0;x<ow;x++){ xin[x] = xo<0?-1:(int)xo; xo+=a0; }
    double yo=a4*0.5;
    for(int y=0;y<oh;y++){ int yi = yo<0?-1:(int)yo; yo+=a4;
        if(yi<0||yi>=h) continue;
        for(int x=0;x<ow;x++) if(xin[x]>=0 && xin[x]<w) out[(size_t)y*ow+x]=in[(size_t)yi*w+xin[x]]; }
}
static inline double sinc(double x){ if(x==0.0) return 1.0; x*=M_PI; return std::sin(x)/x; }
static inline double lanczos(double x){ return (-3.0<=x && x<3.0) ? sinc(x)*sinc(x/3) : 0.0; }
struct Coef { int ksize; std::vector<int> bounds; std::vector<double> k; };
static Coef precompute(int inSize, int outSize){ // Pillow precompute_coeffs (in0=0, in1=inSize)
    Coef c; double scale=(double)inSize/outSize, fs = scale<1.0?1.0:scale, support=3.0*fs;
    c.ksize=(int)std::ceil(support)*2+1; c.k.assign((size_t)outSize*c.ksize,0.0); c.bounds.resize(2*outSize);
    for(int xx=0;xx<outSize;xx++){
        double center=(xx+0.5)*scale, ww=0.0, ss=1.0/fs;
        int xmin=(int)(center-support+0.5); if(xmin<0) xmin=0;
        int xmax=(int)(center+support+0.5); if(xmax>inSize) xmax=inSize; xmax-=xmin;
        double *k=&c.k[(size_t)xx*c.ksize];
        for(int x=0;x<xmax;x++){ double wv=lanczos((x+xmin-center+0.5)*ss); k[x]=wv; ww+=wv; }
        for(int x=0;x<xmax;x++) if(ww!=0.0) k[x]/=ww;
        for(int x=xmax;x<c.ksize;x++) k[x]=0;
        c.bounds[2*xx]=xmin; c.bounds[2*xx+1]=xmax;
    }
    return c;
}
void pil_resize_lanczos_f(const float *in, int w, int h, int ow, int oh, std::vector<float> &out){
    Coef cx=precompute(w,ow), cy=precompute(h,oh);
    // horizontal pass (float32 temp), then vertical, double accumulation (ImagingResample*_32bpc)
    std::vector<float> t((size_t)h*ow);
    for(int y=0;y<h;y++) for(int xx=0;xx<ow;xx++){
        int xmin=cx.bounds[2*xx], xmax=cx.bounds[2*xx+1]; const double *k=&cx.k[(size_t)xx*cx.ksize]; double ss=0.0;
        for(int x=0;x<xmax;x++) ss += in[(size_t)y*w + x+xmin]*k[x];
        t[(size_t)y*ow+xx]=(float)ss; }
    out.resize((size_t)oh*ow);
    for(int yy=0;yy<oh;yy++){ int ymin=cy.bounds[2*yy], ymax=cy.bounds[2*yy+1]; const double *k=&cy.k[(size_t)yy*cy.ksize];
        for(int xx=0;xx<ow;xx++){ double ss=0.0; for(int y=0;y<ymax;y++) ss += t[(size_t)(y+ymin)*ow+xx]*k[y]; out[(size_t)yy*ow+xx]=(float)ss; } }
}

static const char *DIG[10]={"111101101101111","010110010010111","111001111100111","111001111001111","101101111001001",
                            "111100111001111","111100111101111","111001010010010","111101111101111","111101111001111"};
bool glyph_atlas_offsets(int g, int sup, std::vector<float> &out){
    if(g<1||g>64||sup<1||sup>16) return false;
    int S=sup*g, ch=std::max(3,S-2), cw=std::max(3,(int)std::nearbyint((S-2)*0.6)); // python round(): ties-to-even
    out.assign((size_t)10*2*4*4*g*g, 0.0f);
    for(int d=0;d<10;d++){
        uint8_t src[15]; for(int i=0;i<15;i++) src[i]= DIG[d][i]=='1'?255:0;
        std::vector<uint8_t> nb; pil_resize_nearest_u8(src,3,5,cw,ch,nb);
        std::vector<float> big0((size_t)ch*cw); for(size_t i=0;i<big0.size();i++) big0[i]=(float)nb[i]/255.0f;
        for(int s=0;s<2;s++){
            std::vector<float> big=big0;
            if(s>=1){ std::vector<float> o(big.size());
                auto at=[&](int y,int x)->float{ return (y<0||x<0||y>=ch||x>=cw)?0.0f:big[(size_t)y*cw+x]; };
                for(int y=0;y<ch;y++) for(int x=0;x<cw;x++)
                    o[(size_t)y*cw+x]=std::max({at(y,x),at(y-1,x),at(y+1,x),at(y,x-1),at(y,x+1)});
                big.swap(o); }
            std::vector<float> canvas((size_t)S*S,0.0f);
            int oy=(S-ch)/2, ox=(S-cw)/2;
            for(int y=0;y<ch;y++) for(int x=0;x<cw;x++) canvas[(size_t)(oy+y)*S+ox+x]=big[(size_t)y*cw+x];
            for(int dx=0;dx<4;dx++) for(int dy=0;dy<4;dy++){
                // shifted window = canvas shifted by (dy,dx) inside an SxS crop
                std::vector<float> win((size_t)S*S,0.0f);
                for(int y=0;y<S;y++) for(int x=0;x<S;x++){ int sy=y-dy, sx=x-dx;
                    if(sy>=0&&sx>=0) win[(size_t)y*S+x]=canvas[(size_t)sy*S+sx]; }
                std::vector<float> r; pil_resize_lanczos_f(win.data(),S,S,g,g,r);
                float *o=&out[((((size_t)d*2+s)*4+dx)*4+dy)*g*g];
                for(int i=0;i<g*g;i++) o[i]=std::min(1.0f,std::max(0.0f,r[i]));
            }
        }
    }
    return true;
}
bool chaff_layout(const uint8_t kvis[32], size_t N, Chaff &c){
    if(N<1) return false;
    std::vector<uint8_t> gb, pb; keyed_stream(kvis,"chaff/glyph",2*N,gb); keyed_stream(kvis,"chaff/polarity",N,pb);
    c.digit.resize(N); c.stroke.resize(N); c.dx.resize(N); c.dy.resize(N); c.inten.resize(N); c.polarity.resize(N);
    for(size_t i=0;i<N;i++){ uint8_t q=gb[2*i+1]; c.digit[i]=gb[2*i]%10; c.stroke[i]=q&1; c.dx[i]=(q>>1)&3; c.dy[i]=(q>>3)&3;
        c.inten[i]=(q>>5)%3; c.polarity[i]=(pb[i]&1)?1.0f:-1.0f; }
    return true;
}
}}
