// Decoder control flow: C++ port of the FROZEN v2.2 Python reference (redsecretsxai/_image.py
// decode path with decode_math / stencil_decode / ct_sample / confidence_map helpers).
// Parity target: identical decoded bytes and identical success/failure classification.
#include "decoder.hpp"
#include "img.hpp"
#include "render.hpp"
#include <algorithm>
#include <cmath>
#include <cstring>
#include <chrono>
#include <map>
#include <set>
#include <tuple>
namespace rsx { namespace img {
namespace {
const int HDR_LEN = 40, HDR_NSYM = 24, HDR_MODULES = 512, MIN_SIDE = 32, BORDER_PX = 10, SEARCH_PX = 4;
const int DEFAULT_MODULE = 5, NSYM = 32, VERSION = 3, ALL_FLAGS = 127;
const float HB = 160.0f, CHAFF_RED = 3.0f;
const float INTENSITY[3] = {0.55f, 0.78f, 1.0f};

struct Img { int H = 0, W = 0; std::vector<float> v; float at(int y, int x) const { return v[(size_t)y * W + x]; } };
struct NoHeader {};
struct Fail {};
struct Deadline { std::chrono::steady_clock::time_point t; bool armed = false; bool over() const { return armed && std::chrono::steady_clock::now() > t; } };
thread_local Deadline g_deadline;
const double GEOM_BUDGET_S = 3.0;   // _image.GEOM_BUDGET_S

void window(int m, int &lo, int &hi){ if(m<=4){ lo=1; hi = m==4 ? m-1 : 2; } else if(m<8){ lo=1; hi=m-1; } else { lo=2; hi=m-2; } }

// mean over the [lo,hi)^2 window of each module of an (rows*m) x (S*m) field
std::vector<float> sample_centre(const float *f, int W, int S, int m, int rows){
    int lo, hi; window(m, lo, hi); int w = hi - lo; double inv = 1.0 / (w * w);
    std::vector<float> o((size_t)rows * S);
    for(int r = 0; r < rows; r++) for(int c = 0; c < S; c++){
        double s = 0;
        for(int y = lo; y < hi; y++){ const float *p = f + (size_t)(r * m + y) * W + c * m; for(int x = lo; x < hi; x++) s += p[x]; }
        o[(size_t)r * S + c] = (float)(s * inv);
    }
    return o;
}
std::vector<float> extract(const Img &red, int oy, int ox, int h, int w, const float *fill, float fillv, std::vector<uint8_t> *valid){
    std::vector<float> out((size_t)h * w);
    if(fill) std::memcpy(out.data(), fill, out.size() * sizeof(float)); else std::fill(out.begin(), out.end(), fillv);
    if(valid) valid->assign((size_t)h * w, 0);
    int y0 = std::max(0, oy), x0 = std::max(0, ox), y1 = std::min(red.H, oy + h), x1 = std::min(red.W, ox + w);
    for(int y = y0; y < y1; y++) for(int x = x0; x < x1; x++){
        out[(size_t)(y - oy) * w + (x - ox)] = red.at(y, x);
        if(valid) (*valid)[(size_t)(y - oy) * w + (x - ox)] = 1;
    }
    return out;
}
int header_rows(int S){ return (HDR_MODULES + S - 1) / S; }

std::map<std::pair<int,int>, std::vector<float>> &gloss_cache(){ static thread_local std::map<std::pair<int,int>, std::vector<float>> c; return c; }
const std::vector<float> &header_gloss(int n, int rows){
    auto &c = gloss_cache(); auto k = std::make_pair(n, rows); auto it = c.find(k);
    if(it != c.end()) return it->second;
    if(c.size() > 64) c.clear();
    std::vector<float> g; rsx::img::gloss_rows(n, n, rows, g);   // rows-limited, same values as the reference
    return c.emplace(k, std::move(g)).first->second;
}
std::vector<float> header_resid(const Img &red, int oy, int ox, int m, int S){
    int rows = header_rows(S), n = S * m;
    const auto &g = header_gloss(n, rows * m);
    std::vector<float> win = extract(red, oy, ox, rows * m, n, nullptr, HB, nullptr);
    for(size_t i = 0; i < win.size(); i++){ float t = win[i] - g[i]; win[i] = t - HB; }
    auto r = sample_centre(win.data(), n, S, m, rows); r.resize(HDR_MODULES); return r;
}
struct Header { int m, bits, border, nsym, S, flags, oy, ox; double A; uint8_t seed[16]; uint32_t length; uint8_t pcrc[3]; };
uint32_t be32(const uint8_t *p){ return (uint32_t)p[0] << 24 | (uint32_t)p[1] << 16 | (uint32_t)p[2] << 8 | p[3]; }
bool try_header_at(const Img &red, int oy, int ox, int m, int S, Header &h){
    auto r = header_resid(red, oy, ox, m, S);
    uint8_t packed[64] = {0};
    for(int i = 0; i < HDR_MODULES; i++) if(r[i] > 0) packed[i >> 3] |= (uint8_t)(0x80 >> (i & 7));
    std::vector<uint8_t> hd; size_t fx;
    if(rs_decode_interleaved(packed, 64, HDR_LEN, HDR_NSYM, nullptr, 0, hd, &fx)) return false;
    if(be32(&hd[36]) != crc32(hd.data(), 36)) return false;
    const uint8_t *f = hd.data();
    if(std::memcmp(f, "RSXV", 4) || f[4] != VERSION || f[5] != m) return false;
    int Sh = f[30] << 8 | f[31]; if(Sh != S) return false;
    h.m = m; h.bits = f[6]; h.border = f[7]; h.A = f[8] / 4.0; h.nsym = f[9]; std::memcpy(h.seed, f + 10, 16);
    h.length = be32(f + 26); h.S = S; h.flags = f[32]; std::memcpy(h.pcrc, f + 33, 3); h.oy = oy; h.ox = ox;
    return true;
}
double header_score(const Img &red, int oy, int ox, int m, int S){
    auto r = header_resid(red, oy, ox, m, S);
    double s = 0; for(float v: r) s += std::fabs(v); double mean = s / r.size();
    double q = 0; for(float v: r){ double d = std::fabs(v) - mean; q += d * d; }
    return mean / (std::sqrt(q / r.size()) + 0.25);
}
bool median_gt100(std::vector<float> &col){
    size_t n = col.size(), k = n / 2;
    std::nth_element(col.begin(), col.begin() + k, col.end()); float hi = col[k];
    if(n % 2) return hi > 100.0f;
    float lo = *std::max_element(col.begin(), col.begin() + k);
    return (lo + hi) / 2.0f > 100.0f;
}
bool core_bbox(const Img &red, int &y0, int &y1, int &x0, int &x1){
    std::vector<float> t; int fx = -1, lx = -1, fy = -1, ly = -1;
    for(int x = 0; x < red.W; x++){ t.resize(red.H); for(int y = 0; y < red.H; y++) t[y] = red.at(y, x); if(median_gt100(t)){ if(fx < 0) fx = x; lx = x; } }
    for(int y = 0; y < red.H; y++){ t.assign(red.v.begin() + (size_t)y * red.W, red.v.begin() + (size_t)(y + 1) * red.W); if(median_gt100(t)){ if(fy < 0) fy = y; ly = y; } }
    if(fx < 0 || fy < 0) return false;
    y0 = fy; y1 = ly + 1; x0 = fx; x1 = lx + 1; return true;
}

// ---- CPython small-set iteration order (table of 8 slots, perturbation probing), for parity of candidate order
int64_t py_hash_int(int64_t v){ return v == -1 ? -2 : v; }
uint64_t py_hash_tuple2(int64_t a, int64_t b){
    const uint64_t P1 = 11400714785074694791ull, P2 = 14029467366897019727ull, P5 = 2870177450012600261ull;
    uint64_t acc = P5;
    for(int64_t it : {a, b}){ uint64_t lane = (uint64_t)py_hash_int(it); acc += lane * P2; acc = (acc << 31) | (acc >> 33); acc *= P1; }
    acc += 2ull ^ (P5 ^ 3527539ull);
    if(acc == (uint64_t)-1) return 1546275796ull;
    return acc;
}
template<class T> std::vector<T> py_set_order(const std::vector<T> &items, const std::vector<uint64_t> &hashes){
    // dedupe (first occurrence), then place into an 8-slot table with CPython's probe sequence
    std::vector<T> uniq; std::vector<uint64_t> uh;
    for(size_t i = 0; i < items.size(); i++){ if(std::find(uniq.begin(), uniq.end(), items[i]) == uniq.end()){ uniq.push_back(items[i]); uh.push_back(hashes[i]); } }
    if(uniq.size() > 4) return uniq;   // never happens here (<= 4 entries keeps the 8-slot table)
    int slot[8]; for(int &s: slot) s = -1;
    const size_t mask = 7;
    for(size_t e = 0; e < uniq.size(); e++){
        uint64_t perturb = uh[e]; size_t i = (size_t)(uh[e] & mask);
        while(slot[i] >= 0){ perturb >>= 5; i = (size_t)((i * 5 + 1 + perturb) & mask); }
        slot[i] = (int)e;
    }
    std::vector<T> out; for(int s: slot) if(s >= 0) out.push_back(uniq[s]);
    return out;
}
std::vector<int> py_int_set(const std::vector<int> &v){
    std::vector<uint64_t> h; for(int x: v) h.push_back((uint64_t)py_hash_int(x));
    return py_set_order(v, h);
}

struct Cand { int oy, ox, m, S; bool operator<(const Cand &o) const { return std::tie(oy, ox, m, S) < std::tie(o.oy, o.ox, o.m, o.S); } };

bool find_header(const Img &red, bool fast, Header &h, int &budget){
    if(std::min(red.H, red.W) < MIN_SIDE * 3 - 2 * SEARCH_PX) throw Fail();
    std::vector<int> order{DEFAULT_MODULE};
    if(fast){ for(int m: {4, 6, 3, 8, 12}) if(m != DEFAULT_MODULE) order.push_back(m); }
    else for(int m = 3; m < 65; m++) if(m != DEFAULT_MODULE) order.push_back(m);
    struct Group { int m, S, rad; std::vector<std::pair<int,int>> anchors; };
    std::vector<Group> groups;
    int y0, y1, x0, x1;
    if(core_bbox(red, y0, y1, x0, x1)){
        int ny = y1 - y0, nx = x1 - x0, mx = std::max(ny, nx);
        for(int m: order){
            int base = (int)std::nearbyint((double)mx / m);
            for(int S: py_int_set({base - 1, base, base + 1})){
                if(S < MIN_SIDE || std::abs(S * m - mx) > SEARCH_PX) continue;
                int n = S * m;
                std::vector<std::pair<int,int>> an{{y0, x0}, {y1 - n, x0}, {y0, x1 - n}, {y1 - n, x1 - n}};
                std::vector<uint64_t> hs; for(auto &a: an) hs.push_back(py_hash_tuple2(a.first, a.second));
                groups.push_back({m, S, 1, py_set_order(an, hs)});
            }
        }
    }
    for(int b: {BORDER_PX, 0}) for(int m: order){
        int base = (int)std::nearbyint((double)(std::min(red.H, red.W) - 2 * b) / m);
        for(int S: py_int_set({base, base + 1})){
            if(S < MIN_SIDE || std::abs(S * m + 2 * b - std::max(red.H, red.W)) > 2 * SEARCH_PX + 2) continue;
            groups.push_back({m, S, SEARCH_PX, {{b, b}}});
        }
    }
    std::set<Cand> seen;
    auto attempt = [&](const Cand &c) -> bool {
        if(--budget < 0 || g_deadline.over()) throw NoHeader();
        return try_header_at(red, c.oy, c.ox, c.m, c.S, h);
    };
    for(auto &g: groups){
        for(auto &a: g.anchors){ Cand c{a.first, a.second, g.m, g.S}; if(seen.insert(c).second && attempt(c)) return true; }
        std::vector<Cand> cand;
        for(auto &a: g.anchors) for(int dy = -g.rad; dy <= g.rad; dy++) for(int dx = -g.rad; dx <= g.rad; dx++){
            Cand c{a.first + dy, a.second + dx, g.m, g.S}; if(seen.insert(c).second) cand.push_back(c); }
        if(cand.empty()) continue;
        std::vector<std::pair<double, size_t>> sc;
        for(size_t i = 0; i < cand.size(); i++){ if(--budget < 0 || g_deadline.over()) throw NoHeader(); sc.push_back({header_score(red, cand[i].oy, cand[i].ox, g.m, g.S), i}); }
        std::stable_sort(sc.begin(), sc.end(), [](auto &a, auto &b){ return a.first > b.first; });
        for(size_t i = 0; i < sc.size() && i < 4; i++) if(attempt(cand[sc[i].second])) return true;
    }
    throw NoHeader();
}

std::vector<float> tilef(const std::vector<float> &v, int R, int C, int m){
    std::vector<float> o((size_t)R * m * C * m); int W = C * m;
    for(int y = 0; y < R * m; y++) for(int x = 0; x < W; x++) o[(size_t)y * W + x] = v[(size_t)(y / m) * C + x / m];
    return o;
}
std::vector<float> offsets_v(const std::vector<int32_t> &lv, int L, float A){ std::vector<float> o; offsets(lv.data(), lv.size(), L, A, o); return o; }

float own_gain_c0(int m, double sigma){
    std::vector<float> eye(9, 0.0f); eye[4] = 1.0f;
    auto t = tilef(eye, 3, 3, m); std::vector<float> b; blur(t.data(), 3 * m, 3 * m, sigma, b);
    return sample_centre(b.data(), 3 * m, 3, m, 3)[4];
}
// least squares r ~ g*e + o (2 params)
bool lstsq2(const std::vector<double> &e, const std::vector<double> &r, double &g, double &o){
    size_t n = e.size(); if(n < 2) return false;
    double se = 0, sr = 0; for(size_t i = 0; i < n; i++){ se += e[i]; sr += r[i]; }
    double me = se / n, mr = sr / n, sxx = 0, sxy = 0;
    for(size_t i = 0; i < n; i++){ double d = e[i] - me; sxx += d * d; sxy += d * (r[i] - mr); }
    if(sxx <= 0){ g = 0; o = mr; return true; }
    g = sxy / sxx; o = mr - g * me; return true;
}
std::vector<float> cancel_isi(const std::vector<float> &r, std::vector<int32_t> lv, int m, int S, double sigma, double gain,
                              double A, int L, int passes, double o, const std::vector<int64_t> &pil, const std::vector<int32_t> &plv,
                              float HA, const std::vector<uint8_t> &hb){
    size_t N = (size_t)S * S, hN = std::min<size_t>(HDR_MODULES, N);
    float c0 = own_gain_c0(m, sigma); if(std::fabs(c0) < 1e-8f) c0 = 1.0f;
    double denom = gain * (double)c0 * A;
    std::vector<float> cleaned = r;
    for(int p = 0; p < passes; p++){
        for(size_t i = 0; i < pil.size(); i++) lv[pil[i]] = plv[i];
        auto off = offsets_v(lv, L, (float)A);
        for(size_t i = 0; i < hN; i++) off[i] = hb[i] ? HA : -HA;
        auto t = tilef(off, S, S, m); std::vector<float> b; blur(t.data(), S * m, S * m, sigma, b);
        auto pred = sample_centre(b.data(), S * m, S, m, S);
        float gf = (float)gain;
        for(size_t i = 0; i < N; i++){ float pr = pred[i] * gf; float own = off[i] * c0; own = own * gf; float d = pr - own; cleaned[i] = r[i] - d; }
        if(std::fabs(denom) < 1e-12) break;
        float of = (float)o, dn = (float)denom;
        for(size_t i = 0; i < N; i++){
            float z = (cleaned[i] - of) / dn; float t2 = (z + (float)(L - 1)) / 2.0f;
            float q = std::nearbyint(t2); q = std::min(std::max(q, 0.0f), (float)(L - 1)); lv[i] = (int32_t)q;
        }
        for(size_t i = 0; i < hN; i++) lv[i] = hb[i] ? L - 1 : 0;
    }
    return cleaned;
}

std::vector<uint8_t> decode_arr(const std::vector<uint8_t> &rgb, int H, int W, bool fast, int &budget){
    Img red; red.H = H; red.W = W; red.v.resize((size_t)H * W);
    for(size_t i = 0; i < red.v.size(); i++) red.v[i] = rgb[3 * i];
    Header h; find_header(red, fast, h, budget);
    int m = h.m, S = h.S, bits = h.bits, nsym = h.nsym;
    if(bits < 1 || bits > 3 || nsym != NSYM) throw Fail();
    { const uint64_t P = 256ull << 18; const uint64_t band_max = 8 + 100 + P + 19 * (P / 65536 + 1);   // _band_total_formula(9)
      if(h.length > band_max || h.length > RSXI_MAX_PAYLOAD) throw Fail(); }
    size_t clen; if(!rs_coded_len(h.length, nsym, &clen)) throw Fail();
    size_t nsyms = (clen * 8 + bits - 1) / bits;
    uint8_t kvis[32]; visual_key(h.seed, kvis);
    int flags = h.flags;
    if(flags & ~ALL_FLAGS) throw Fail();
    if((flags & F_CHROMA) && (flags & (F_PYR | F_OPS))) throw Unsupported();   // pyramid/operator G/B stamps not ported
    Layout lay; if(make_layout_v3(kvis, S, m, bits, nsyms, HDR_MODULES, HB, flags, lay)) throw Fail();
    float A = (float)h.A; int L = lay.L; int n = S * m;
    // carrier = blur(red_static) + post
    std::vector<float> base_t = tilef(lay.base, S, S, m);
    // glyph texture (Layout.glyph_tex): keyed micro-digits, used by the red chaff and the G/B parity texture
    std::vector<float> gtex;
    auto glyph_tex = [&]() -> const std::vector<float> & {
        if(!gtex.empty()) return gtex;
        gtex.assign((size_t)n * n, 0.0f);
        int g = m <= 4 ? 3 : (m <= 6 ? 4 : 5), o = (m - g) / 2; std::vector<float> atlas; glyph_atlas_offsets(g, 4, atlas);
        for(int r = 0; r < S; r++) for(int c = 0; c < S; c++){
            size_t k = (size_t)r * S + c; const float *gl = &atlas[((((size_t)lay.digit[k] * 2 + lay.stroke[k]) * 4 + lay.dx[k]) * 4 + lay.dy[k]) * g * g];
            float it = INTENSITY[lay.inten[k]];
            for(int y = 0; y < g; y++) for(int x = 0; x < g; x++) gtex[(size_t)(r * m + o + y) * n + c * m + o + x] = gl[y * g + x] * it;
        }
        return gtex;
    };
    int hr = (header_rows(S) + 1) * m;
    if(flags & F_CHAFF){
        const auto &gt = glyph_tex();
        for(int py = hr; py < n; py++) for(int px = 0; px < n; px++){ float t = gt[(size_t)py * n + px] * CHAFF_RED; float &b = base_t[(size_t)py * n + px]; b = b + t; }
    }
    std::vector<float> carrier; blur(base_t.data(), n, n, lay.sigma, carrier);
    std::vector<float> gl; gloss(n, n, gl);
    std::vector<float> post = gl;
    if(flags & F_BG){   // look.procedural_bg(n, n, kvis, amp=2.0), zero in the header rows
        std::vector<uint8_t> ks; keyed_stream(kvis, "look/bg", (size_t)n * n, ks);
        std::vector<float> raw((size_t)n * n); for(size_t i = 0; i < raw.size(); i++){ float u = (float)ks[i] / 255.0f; raw[i] = u - 0.5f; }
        std::vector<float> fld; blur(raw.data(), n, n, 8.0, fld);
        double sa = 0; for(float v: fld) sa += std::fabs(v); double mad = (double)(float)(sa / fld.size()) + 1e-8;
        float sc = (float)(2.0 / mad);
        for(int i = hr; i < n; i++) for(int j = 0; j < n; j++){ size_t q = (size_t)i * n + j; float b = fld[q] * sc; post[q] = post[q] + b; }
    }
    for(size_t i = 0; i < carrier.size(); i++) carrier[i] = carrier[i] + post[i];
    auto pe = offsets_v(lay.pilot_lv, L, A);
    std::vector<std::pair<int,int>> shifts{{0, 0}};
    for(int dy = -1; dy <= 1; dy++) for(int dx = -1; dx <= 1; dx++) if(dy || dx) shifts.push_back({dy, dx});
    if(!lay.skel.empty()){
        auto win0 = extract(red, h.oy, h.ox, n, n, nullptr, 0.0f, nullptr);
        // blurred zero-mean unit red-X template (pad canvas, crop centre)
        std::vector<float> t((size_t)m * m, 0.0f);
        for(int i = 0; i < m; i++){ t[i * m + i] = 1; t[i * m + m - 1 - i] = 1; }
        if(m >= 5) for(int i = 0; i < m - 1; i++){ int a = std::min(m - 1, i + 1), b = std::max(0, m - 2 - i);
            t[i * m + a] = std::max(t[i * m + a], 0.5f); t[i * m + b] = std::max(t[i * m + b], 0.5f); }
        double s = 0; for(float v: t) s += v; float mean = (float)(s / t.size());   // float32 mean as numpy
        for(float &v: t) v = v - mean; double e = 0; for(float v: t) e += (double)v * v; float nrm = (float)std::sqrt((double)(float)e);
        for(float &v: t) v = v / nrm;
        double sg = lay.sigma; int pad = std::max(2, (int)std::ceil(3.0 * sg)); int cs = m + 2 * pad;
        std::vector<float> cv((size_t)cs * cs, 0.0f); for(int y = 0; y < m; y++) for(int x = 0; x < m; x++) cv[(size_t)(y + pad) * cs + x + pad] = t[y * m + x];
        std::vector<float> bl; blur(cv.data(), cs, cs, sg, bl);
        std::vector<double> tm((size_t)m * m); for(int y = 0; y < m; y++) for(int x = 0; x < m; x++) tm[y * m + x] = bl[(size_t)(y + pad) * cs + x + pad];
        double best = -1e30; int by = 0, bx = 0;
        for(int dy = -2; dy <= 2; dy++) for(int dx = -2; dx <= 2; dx++){
            double acc = 0; int cnt = 0;
            for(size_t i = 0; i < lay.skel.size(); i++){
                int ym = (int)(lay.skel[i] / S), xm = (int)(lay.skel[i] % S);
                int y0 = dy + ym * m, x0 = dx + xm * m;
                if(y0 < 0 || x0 < 0 || y0 + m > n || x0 + m > n) continue;
                double d = 0; for(int y = 0; y < m; y++) for(int x = 0; x < m; x++) d += (double)win0[(size_t)(y0 + y) * n + x0 + x] * tm[y * m + x];
                acc += d; cnt++;
            }
            double score = acc / std::max(cnt, 1);
            if(score > best){ best = score; by = dy; bx = dx; }
        }
        if(std::find(shifts.begin(), shifts.end(), std::make_pair(by, bx)) == shifts.end()) shifts.push_back({by, bx});
    }
    double best_err = 0; bool have = false; std::vector<float> win; std::vector<uint8_t> valid; int sdy = 0, sdx = 0;
    for(auto &sh: shifts){
        std::vector<uint8_t> vd; auto w = extract(red, h.oy + sh.first, h.ox + sh.second, n, n, carrier.data(), 0, &vd);
        std::vector<float> res(w.size()); for(size_t i = 0; i < w.size(); i++) res[i] = w[i] - carrier[i];
        auto rr_all = sample_centre(res.data(), n, S, m, S);
        std::vector<double> rr(lay.npilot), ee(lay.npilot);
        for(size_t i = 0; i < lay.npilot; i++){ rr[i] = rr_all[lay.pilots[i]]; ee[i] = pe[i]; }
        double gd, od; lstsq2(ee, rr, gd, od);
        float g_ = (float)gd, o_ = (float)od;   // float32 inputs -> float32 lstsq result
        double q = 0; for(size_t i = 0; i < rr.size(); i++){ float pr = g_ * (float)ee[i]; pr = pr + o_; float d = (float)rr[i] - pr; d = d * d; q += d; }
        float mse = (float)(q / rr.size()); float pen = 0.01f * g_; double err = (double)(float)(mse - pen);
        if(!have || err < best_err){ have = true; best_err = err; win.swap(w); valid.swap(vd); sdy = sh.first; sdx = sh.second; }
    }
    std::vector<float> resid(win.size()); for(size_t i = 0; i < win.size(); i++) resid[i] = win[i] - carrier[i];
    int lo, hi; window(m, lo, hi);
    size_t N = (size_t)S * S; std::vector<uint8_t> missing(N, 0);
    for(int r = 0; r < S; r++) for(int c = 0; c < S; c++){
        bool all = true; for(int y = lo; y < hi && all; y++) for(int x = lo; x < hi; x++) if(!valid[(size_t)(r * m + y) * n + c * m + x]){ all = false; break; }
        missing[(size_t)r * S + c] = !all; }
    float c0 = own_gain_c0(m, lay.sigma);
    auto r = sample_centre(resid.data(), n, S, m, S);
    std::vector<double> ro, eo;
    for(size_t i = 0; i < lay.npilot; i++) if(!missing[lay.pilots[i]]){ ro.push_back(r[lay.pilots[i]]); float ex = pe[i] * c0; eo.push_back(ex); }
    double gain, o;
    if(ro.size() < 2 || !lstsq2(eo, ro, gain, o) || !std::isfinite(gain) || !std::isfinite(o) || gain < 0.3) throw Fail();
    float HA = m <= 4 ? 9.0f : 6.0f;
    double step = gain * (double)c0 * (double)A;
    float of = (float)o, stf = (float)step;
    auto zpos = [&](float x){ float t = (x - of) / stf; t = t + (float)(L - 1); return t / 2.0f; };
    auto slicef = [&](float x){ float q = std::nearbyint(zpos(x)); q = std::min(std::max(q, 0.0f), (float)(L - 1)); return (int32_t)q; };
    std::vector<int32_t> lv(N); for(size_t i = 0; i < N; i++) lv[i] = slicef(r[i]);
    std::vector<int64_t> pin_i(lay.pilots); pin_i.insert(pin_i.end(), lay.skel.begin(), lay.skel.end());
    std::vector<int32_t> pin_l(lay.pilot_lv); pin_l.insert(pin_l.end(), lay.skel_lv.begin(), lay.skel_lv.end());
    for(size_t i = 0; i < pin_i.size(); i++) lv[pin_i[i]] = pin_l[i];
    std::vector<uint8_t> hb(HDR_MODULES); for(int i = 0; i < HDR_MODULES; i++) hb[i] = r[i] > of;
    auto cleaned = cancel_isi(r, lv, m, S, lay.sigma, gain, A, L, 2, o, pin_i, pin_l, HA, hb);
    std::vector<float> zall(N), cmap(N);
    for(size_t i = 0; i < N; i++){
        float z = zpos(cleaned[i]); zall[i] = z;
        double zd = z; double idx = std::min(std::max(std::nearbyint(zd), 0.0), (double)(L - 1));
        float c = (float)std::min(std::max(1.0 - 2.0 * std::fabs(zd - idx), 0.0), 1.0);
        if(missing[i]) c = 0.0f;
        if((z < 0 || z > (float)(L - 1)) && !missing[i]) c = 1.0f;
        cmap[i] = c;
    }
    if(flags & F_CHROMA){
        std::vector<int32_t> txh(N);
        for(size_t i = 0; i < N; i++){ float q = std::nearbyint(zall[i]); q = std::min(std::max(q, 0.0f), (float)(L - 1)); txh[i] = (int32_t)q; }
        for(int i = 0; i < HDR_MODULES; i++) txh[i] = r[i] > of ? L - 1 : 0;
        for(size_t i = 0; i < pin_i.size(); i++) txh[pin_i[i]] = pin_l[i];
        Img gch, bch; gch.H = bch.H = H; gch.W = bch.W = W; gch.v.resize((size_t)H * W); bch.v.resize((size_t)H * W);
        for(size_t i = 0; i < gch.v.size(); i++){ gch.v[i] = rgb[3 * i + 1]; bch.v[i] = rgb[3 * i + 2]; }
        auto gwin = extract(gch, h.oy + sdy, h.ox + sdx, n, n, nullptr, 0.0f, nullptr);
        auto bwin = extract(bch, h.oy + sdy, h.ox + sdx, n, n, nullptr, 0.0f, nullptr);
        std::vector<float> tex; blur(glyph_tex().data(), n, n, lay.sigma, tex); for(float &v: tex) v = v * 34.0f;
        std::vector<float> gr(gwin.size()), br(bwin.size());
        for(size_t i = 0; i < gr.size(); i++){
            float a = 26.0f + tex[i]; float b2 = 0.6f * gl[i]; a = a + b2; gr[i] = gwin[i] - a;
            float c = 0.85f * tex[i]; c = 34.0f + c; float d = 0.8f * gl[i]; c = c + d; br[i] = bwin[i] - c; }
        auto gs = sample_centre(gr.data(), n, S, m, S), bs = sample_centre(br.data(), n, S, m, S);
        std::vector<int64_t> excl; for(int i = 0; i < HDR_MODULES; i++) excl.push_back(i); excl.insert(excl.end(), lay.skel.begin(), lay.skel.end());
        ChromaLayout cl; if(chroma_layout(kvis, N, excl.data(), excl.size(), cl)) throw Fail();
        std::vector<int64_t> demote;
        for(size_t i = 0; i < cl.indices.size(); i++){
            int acc = 0; for(int j = 0; j < 4; j++){ int32_t nb = cl.neighbors[i * 4 + j]; if(nb >= 0) acc ^= txh[nb] & 1; }
            int32_t ix = cl.indices[i]; float diff = gs[ix] - bs[ix]; diff = 0.5f * diff; float u = diff * cl.polarity[i];
            int obs = u > 0; if(obs != acc) for(int j = 0; j < 4; j++){ int32_t nb = cl.neighbors[i * 4 + j]; if(nb >= 0) demote.push_back(nb); }
        }
        for(int64_t q: demote) cmap[q] = std::min(cmap[q], 0.1f);
    }
    size_t nd = lay.data.size();
    std::vector<int32_t> syms(nd); std::vector<float> conf(nd); std::vector<uint8_t> dmiss(nd);
    for(size_t i = 0; i < nd; i++){
        int64_t k = lay.data[i]; float q = std::nearbyint(zall[k]); q = std::min(std::max(q, 0.0f), (float)(L - 1));
        int32_t s = (int32_t)q; if(lay.flip[k]) s = L - 1 - s; syms[i] = s; conf[i] = cmap[k]; dmiss[i] = missing[k]; }
    std::vector<uint8_t> coded; if(!syms_to_bytes(syms.data(), nd, bits, clen, coded)) throw Fail();
    std::vector<float> bytec(clen, 1.0f);
    for(size_t b = 0; b < clen; b++){ float mn = 1e30f; for(int k = 0; k < 8; k++){ size_t bi = b * 8 + k; size_t si = bi / bits;
            float v = si < nd ? (dmiss[si] ? -1.0f : conf[si]) : 1.0f; mn = std::min(mn, v); } bytec[b] = mn; }
    RSPlan pl; rs_plan(h.length, nsym, &pl); size_t ncw = pl.ncw;
    auto mod_erasures = [&](double thresh, bool use_missing){
        std::set<size_t> s;
        for(size_t i = 0; i < nd; i++) if((double)conf[i] < thresh || (use_missing && dmiss[i])) for(int b = 0; b < bits; b++) s.insert((i * bits + b) / 8);
        return std::vector<size_t>(s.begin(), s.end());
    };
    std::vector<std::vector<size_t>> ladder;
    ladder.push_back({});
    ladder.push_back(mod_erasures(-1.0, true));
    for(double t: {0.15, 0.3}) ladder.push_back(mod_erasures(t, false));
    for(int bu: {8, 16, 24}){
        std::vector<size_t> out;
        for(size_t c = 0; c < ncw; c++){
            std::vector<size_t> idx; for(size_t b = c; b < clen; b += ncw) idx.push_back(b);
            std::stable_sort(idx.begin(), idx.end(), [&](size_t a, size_t b){ return bytec[a] < bytec[b]; });
            size_t miss = 0; for(size_t b: idx) if(bytec[b] < 0) miss++;
            size_t take = std::max<size_t>(bu, miss); take = std::min<size_t>(take, nsym - 8);
            for(size_t j = 0; j < take && j < idx.size(); j++) out.push_back(idx[j]);
        }
        ladder.push_back(out);
    }
    std::set<std::vector<size_t>> tried;
    for(auto &er: ladder){
        if(!tried.insert(er).second) continue;
        std::vector<uint8_t> data; size_t fx;
        if(rs_decode_interleaved(coded.data(), coded.size(), h.length, nsym, er.data(), er.size(), data, &fx)) continue;
        uint32_t c = crc32(data.data(), data.size());
        uint8_t pc[3] = {(uint8_t)(c >> 16), (uint8_t)(c >> 8), (uint8_t)c};
        if(std::memcmp(pc, h.pcrc, 3)) continue;
        return data;
    }
    throw Fail();
}
// Pillow BICUBIC resize of an 8-bit RGB image (ImagingResample 8bpc, fixed point, PRECISION_BITS = 22)
double bicubic(double x){ const double a = -0.5; if(x < 0) x = -x; if(x < 1.0) return ((a + 2.0) * x - (a + 3.0)) * x * x + 1; if(x < 2.0) return (((x - 5) * x + 8) * x - 4) * a; return 0.0; }
struct Coef8 { int ksize; std::vector<int> b; std::vector<int32_t> k; };
Coef8 coeffs8(int in, int out){
    Coef8 c; double scale = (double)in / out, fs = scale < 1.0 ? 1.0 : scale, support = 2.0 * fs;
    c.ksize = (int)std::ceil(support) * 2 + 1; c.b.resize(2 * out); c.k.assign((size_t)out * c.ksize, 0);
    std::vector<double> kk(c.ksize);
    for(int xx = 0; xx < out; xx++){
        double center = (xx + 0.5) * scale, ww = 0.0, ss = 1.0 / fs;
        int xmin = (int)(center - support + 0.5); if(xmin < 0) xmin = 0;
        int xmax = (int)(center + support + 0.5); if(xmax > in) xmax = in; xmax -= xmin;
        for(int x = 0; x < xmax; x++){ double w = bicubic((x + xmin - center + 0.5) * ss); kk[x] = w; ww += w; }
        for(int x = 0; x < xmax; x++) if(ww != 0.0) kk[x] /= ww;
        for(int x = 0; x < xmax; x++){ double v = kk[x] * (1 << 22); c.k[(size_t)xx * c.ksize + x] = (int32_t)(v < 0 ? v - 0.5 : v + 0.5); }
        c.b[2 * xx] = xmin; c.b[2 * xx + 1] = xmax;
    }
    return c;
}
inline uint8_t clip8(int64_t v){ v >>= 22; return v < 0 ? 0 : (v > 255 ? 255 : (uint8_t)v); }
[[maybe_unused]] std::vector<uint8_t> resize_bicubic_rgb(const std::vector<uint8_t> &in, int W, int H, int ow, int oh){
    std::vector<uint8_t> tmp = in; int tw = W;
    if(ow != W){
        Coef8 c = coeffs8(W, ow); tmp.assign((size_t)H * ow * 3, 0); tw = ow;
        for(int y = 0; y < H; y++) for(int xx = 0; xx < ow; xx++) for(int ch = 0; ch < 3; ch++){
            int64_t s = 1 << 21; int xmin = c.b[2 * xx], xmax = c.b[2 * xx + 1]; const int32_t *k = &c.k[(size_t)xx * c.ksize];
            for(int x = 0; x < xmax; x++) s += (int64_t)in[((size_t)y * W + x + xmin) * 3 + ch] * k[x];
            tmp[((size_t)y * ow + xx) * 3 + ch] = clip8(s); }
    }
    if(oh == H) return tmp;
    Coef8 c = coeffs8(H, oh); std::vector<uint8_t> out((size_t)oh * tw * 3);
    for(int yy = 0; yy < oh; yy++){ int ymin = c.b[2 * yy], ymax = c.b[2 * yy + 1]; const int32_t *k = &c.k[(size_t)yy * c.ksize];
        for(int x = 0; x < tw; x++) for(int ch = 0; ch < 3; ch++){ int64_t s = 1 << 21;
            for(int y = 0; y < ymax; y++) s += (int64_t)tmp[((size_t)(y + ymin) * tw + x) * 3 + ch] * k[y];
            out[((size_t)yy * tw + x) * 3 + ch] = clip8(s); } }
    return out;
}
std::vector<uint8_t> rot90(const std::vector<uint8_t> &in, int H, int W, int k, int &oh, int &ow){
    // numpy rot90(img, k): counter-clockwise k quarter turns on axes (0,1)
    std::vector<uint8_t> o((size_t)H * W * 3);
    if(k % 2){ oh = W; ow = H; } else { oh = H; ow = W; }
    for(int y = 0; y < oh; y++) for(int x = 0; x < ow; x++){
        int sy, sx;
        if(k == 1){ sy = x; sx = W - 1 - y; } else if(k == 2){ sy = H - 1 - y; sx = W - 1 - x; } else { sy = H - 1 - x; sx = y; }
        std::memcpy(&o[((size_t)y * ow + x) * 3], &in[((size_t)sy * W + sx) * 3], 3);
    }
    return o;
}
} // anon

int decode_rgb(const uint8_t *rgb, int H, int W, std::vector<uint8_t> &out){
    if(!rgb || H < 1 || W < 1 || H > (int)RSXI_MAX_DIM || W > (int)RSXI_MAX_DIM || (uint64_t)H * W > RSXI_MAX_PIXELS) return RSXI_DEC_E_PARAM;
    std::vector<uint8_t> img(rgb, rgb + (size_t)H * W * 3);
    int budget = RSXI_DEC_WORK_BUDGET;
    try {
        try { out = decode_arr(img, H, W, false, budget); return 0; }
        catch(const NoHeader &){}
        // Geometry fallback. The reference runs it under a wall-clock budget (GEOM_BUDGET_S inside
        // TOTAL_DECODE_BUDGET_S) and checks the clock only AFTER each rotation, so the 90-degree rotation is the
        // only fallback step it performs on every machine. A faster port that kept going under the same wall
        // budget could accept inputs the reference rejects; so this port performs exactly the steps the
        // reference is guaranteed to perform, and nothing after them (no rot180/rot270/rescale, no recovery).
        {
            int oh, ow; auto r = rot90(img, H, W, 1, oh, ow);
            try { out = decode_arr(r, oh, ow, true, budget); return 0; } catch(const NoHeader &){} catch(const Fail &){} catch(const Unsupported &){}
        }
        return RSXI_DEC_E_NOHEADER;
    } catch(const NoHeader &){ return RSXI_DEC_E_NOHEADER; }
      catch(const Unsupported &){ return RSXI_DEC_E_UNSUPPORTED; }
      catch(const Fail &){ return RSXI_DEC_E_FAIL; }
}
}} // namespace
