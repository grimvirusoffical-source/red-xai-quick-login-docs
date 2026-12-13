#include "argon2id.hpp"
#include "../hash/blake2b.hpp"
#include "../util/wipe.hpp"
#include <cstring>
#include <vector>
#include <thread>
#include <atomic>
#include <cstdio>
#include <cstdlib>
#if defined(__linux__)
#include <sys/sysinfo.h>
#endif

namespace rsx {
namespace {

constexpr uint32_t M_MAX_KIB = 2u * 1024u * 1024u;          /* hard ceiling (opt-in only) */
constexpr uint32_t M_ACCEPT_KIB = 1u * 1024u * 1024u;       /* default accept cap: 1 GiB */
std::atomic<uint32_t> g_m_cap{M_ACCEPT_KIB};

/* Available memory in KiB, or 0 if unknown. Linux: MemAvailable, else sysinfo. */
uint64_t mem_available_kib(){
#if defined(__linux__)
    if(FILE *f = fopen("/proc/meminfo","r")){
        char line[128]; unsigned long long v=0; bool got=false;
        while(fgets(line,sizeof line,f)){
            if(sscanf(line,"MemAvailable: %llu kB",&v)==1){ got=true; break; }
        }
        fclose(f);
        if(got) return v;
    }
    struct sysinfo si;
    if(sysinfo(&si)==0) return ((uint64_t)si.freeram + si.bufferram) * si.mem_unit / 1024u;
#endif
    return 0;
}
constexpr uint32_t T_MAX = 10, P_MAX = 16;
constexpr size_t BLOCK = 1024;

struct Block { uint64_t v[128]; };

static void load_block(Block *dst, const uint8_t *src){
    for(int i=0;i<128;i++){
        const uint8_t *p=src+8*i;
        dst->v[i]=(uint64_t)p[0]|((uint64_t)p[1]<<8)|((uint64_t)p[2]<<16)|((uint64_t)p[3]<<24)
                 |((uint64_t)p[4]<<32)|((uint64_t)p[5]<<40)|((uint64_t)p[6]<<48)|((uint64_t)p[7]<<56);
    }
}
static void store_block(uint8_t *dst, const Block *src){
    for(int i=0;i<128;i++){
        uint64_t x=src->v[i];
        for(int j=0;j<8;j++) dst[8*i+j]=(uint8_t)(x>>(8*j));
    }
}
static void copy_block(Block *d, const Block *s){ memcpy(d->v,s->v,sizeof d->v); }
static void xor_block(Block *d, const Block *s){ for(int i=0;i<128;i++) d->v[i]^=s->v[i]; }

static inline uint64_t fBlaMka(uint64_t x, uint64_t y){
    uint64_t xy = (x & 0xffffffffULL) * (y & 0xffffffffULL);
    return x + y + 2*xy;
}
static inline uint64_t rotr64(uint64_t x, int n){ return (x>>n)|(x<<(64-n)); }
static void G(uint64_t *a, uint64_t *b, uint64_t *c, uint64_t *d){
    *a = fBlaMka(*a,*b); *d = rotr64(*d^*a,32);
    *c = fBlaMka(*c,*d); *b = rotr64(*b^*c,24);
    *a = fBlaMka(*a,*b); *d = rotr64(*d^*a,16);
    *c = fBlaMka(*c,*d); *b = rotr64(*b^*c,63);
}
static void P(uint64_t *v0,uint64_t *v1,uint64_t *v2,uint64_t *v3,
              uint64_t *v4,uint64_t *v5,uint64_t *v6,uint64_t *v7,
              uint64_t *v8,uint64_t *v9,uint64_t *v10,uint64_t *v11,
              uint64_t *v12,uint64_t *v13,uint64_t *v14,uint64_t *v15){
    G(v0,v4,v8,v12); G(v1,v5,v9,v13); G(v2,v6,v10,v14); G(v3,v7,v11,v15);
    G(v0,v5,v10,v15); G(v1,v6,v11,v12); G(v2,v7,v8,v13); G(v3,v4,v9,v14);
}
static void blake2b_round_block(Block *out, const Block *ref, const Block *prev){
    Block t; 
    for(int i=0;i<128;i++) t.v[i]=ref->v[i]^prev->v[i];
    Block tmp; copy_block(&tmp,&t);
    /* 8 column rounds on 16-word groups, then 8 row rounds — Argon2 G over the block */
    for(int i=0;i<8;i++){
        uint64_t *r = t.v + 16*i;
        P(&r[0],&r[1],&r[2],&r[3],&r[4],&r[5],&r[6],&r[7],
          &r[8],&r[9],&r[10],&r[11],&r[12],&r[13],&r[14],&r[15]);
    }
    for(int i=0;i<8;i++){
        uint64_t *r0=&t.v[2*i], *r1=&t.v[2*i+1];
        /* row: elements 0,1 of each pair of columns — standard Argon2 layout */
        P(&t.v[2*i], &t.v[2*i+1], &t.v[2*i+16], &t.v[2*i+17],
          &t.v[2*i+32], &t.v[2*i+33], &t.v[2*i+48], &t.v[2*i+49],
          &t.v[2*i+64], &t.v[2*i+65], &t.v[2*i+80], &t.v[2*i+81],
          &t.v[2*i+96], &t.v[2*i+97], &t.v[2*i+112], &t.v[2*i+113]);
        (void)r0;(void)r1;
    }
    for(int i=0;i<128;i++) out->v[i] = tmp.v[i] ^ t.v[i];
}

/* Correct Argon2 compression: BlaMka rounds on columns then rows as in RFC. */
static void fill_block(Block *out, const Block *ref, const Block *prev, bool with_xor){
    Block r; for(int i=0;i<128;i++) r.v[i]=ref->v[i]^prev->v[i];
    Block z; copy_block(&z,&r);
    /* Apply Blake2b-style rounds: 8 columns of 16, then 8 rows */
    auto apply = [](uint64_t v[128]){
        for(int i=0;i<8;i++){
            uint64_t *p=v+16*i;
            P(&p[0],&p[1],&p[2],&p[3],&p[4],&p[5],&p[6],&p[7],
              &p[8],&p[9],&p[10],&p[11],&p[12],&p[13],&p[14],&p[15]);
        }
        for(int i=0;i<8;i++){
            P(&v[2*i],&v[2*i+1],&v[2*i+16],&v[2*i+17],
              &v[2*i+32],&v[2*i+33],&v[2*i+48],&v[2*i+49],
              &v[2*i+64],&v[2*i+65],&v[2*i+80],&v[2*i+81],
              &v[2*i+96],&v[2*i+97],&v[2*i+112],&v[2*i+113]);
        }
    };
    apply(r.v);
    if(with_xor) for(int i=0;i<128;i++) out->v[i] ^= z.v[i] ^ r.v[i];
    else         for(int i=0;i<128;i++) out->v[i]  = z.v[i] ^ r.v[i];
}

static void le32(uint8_t *p, uint32_t v){ p[0]=v;p[1]=v>>8;p[2]=v>>16;p[3]=v>>24; }

static void H0(uint8_t out[64], uint32_t p, uint32_t diglen, uint32_t m, uint32_t t,
               uint32_t version, uint32_t type,
               const uint8_t *pw, uint32_t pw_len,
               const uint8_t *salt, uint32_t salt_len,
               const uint8_t *secret, uint32_t secret_len,
               const uint8_t *ad, uint32_t ad_len){
    /* H0 = Blake2b-512( LE32(p)||LE32(T)||LE32(m)||LE32(t)||LE32(v)||LE32(y)
                         ||LE32(len pw)||pw||LE32(len salt)||salt
                         ||LE32(len K)||K||LE32(len X)||X ) */
    size_t total = 10*4 + pw_len + salt_len + secret_len + ad_len + 4*4;
    std::vector<uint8_t> buf(total);
    size_t o=0;
    auto put32=[&](uint32_t v){ le32(buf.data()+o,v); o+=4; };
    auto putb=[&](const uint8_t *b, uint32_t n){ put32(n); if(n){ memcpy(buf.data()+o,b,n); o+=n; } };
    put32(p); put32(diglen); put32(m); put32(t); put32(version); put32(type);
    putb(pw,pw_len); putb(salt,salt_len); putb(secret,secret_len); putb(ad,ad_len);
    blake2b(buf.data(), o, nullptr, 0, out, 64);
    wipe(buf.data(), buf.size());
}

/* Indexing — Argon2id: first half of first pass data-independent, rest data-dependent. */
static uint32_t index_alpha(uint32_t pass, uint32_t slice, uint32_t lane,
                            uint32_t index, uint32_t lane_len, uint32_t segment_len,
                            uint64_t pseudo, uint32_t lanes){
    uint32_t ref_lane = (uint32_t)(pseudo>>32) % lanes;
    if (pass==0 && slice==0) ref_lane = lane;
    uint32_t ref_area;
    if (pass==0){
        if (slice==0) ref_area = index - 1;
        else if (ref_lane==lane) ref_area = slice*segment_len + index - 1;
        else ref_area = slice*segment_len + (index==0? -1u : 0) + (index?0:0);
        /* simplify with standard formula */
        if (ref_lane == lane) ref_area = slice * segment_len + index - 1;
        else ref_area = slice * segment_len + (index == 0 ? segment_len - 1 : 0);
        /* Actually for pass=0, slice>0, other lane: ref_area = slice*segment_len - (index==0?1:0) wait */
        if (ref_lane != lane) {
            ref_area = slice * segment_len;
            if (index == 0) ref_area -= 1;
        }
    } else {
        if (ref_lane == lane) ref_area = lane_len - segment_len + index - 1;
        else {
            ref_area = lane_len - segment_len;
            if (index == 0) ref_area -= 1;
        }
    }
    uint64_t x = pseudo & 0xffffffffULL;
    uint64_t y = (x * x) >> 32;
    uint64_t z = ref_area - 1 - ((ref_area * y) >> 32);
    uint32_t start;
    if (pass != 0 && slice != 3 /* SYNC_POINTS-1 = 3 */) {
        start = (slice + 1) * segment_len;
        if (start >= lane_len) start = 0; /* wrap — actually start position relative */
    }
    /* Absolute position in lane: */
    uint32_t rel = (uint32_t)z;
    if (pass == 0) {
        return rel; /* within [0, ref_area) starting at 0 */
    }
    /* For pass>0: start at (slice+1)*segment_len mod lane_len */
    start = ((slice + 1) % 4) * segment_len;
    return (start + rel) % lane_len;
}

} // anon

int argon2id(const uint8_t *pw, size_t pw_len, const uint8_t *salt, size_t salt_len,
             uint32_t t_cost, uint32_t m_kib, uint32_t parallelism,
             uint8_t *out, size_t out_len,
             const uint8_t *secret, size_t secret_len,
             const uint8_t *ad, size_t ad_len){
    /* Bounds BEFORE any allocation (redesign §3 / review M6 successor). */
    if (!pw || !salt || !out || salt_len < 8 || out_len < 4 || out_len > 0xffffffffu) return -3;
    if (t_cost < 1 || t_cost > T_MAX) return -6;
    if (parallelism < 1 || parallelism > P_MAX) return -6;
    if (m_kib < 8 * parallelism || m_kib > M_MAX_KIB) return -6;
    if (m_kib > g_m_cap.load()) return -6;           /* above profile max: needs opt-in */
    {   /* refuse before allocating if the machine can't hold it */
        uint64_t avail = mem_available_kib();
#ifdef RSX_TEST_HOOKS
        if(const char *e = getenv("RSX_TEST_MEMAVAIL_KIB")) avail = strtoull(e,nullptr,10);
#endif
        if (avail && (uint64_t)m_kib + 16u*1024u > avail) return -6;
    }
    if (secret_len && !secret) return -3;
    if (ad_len && !ad) return -3;

    const uint32_t p = parallelism;
    const uint32_t sync = 4;
    uint32_t m = m_kib;
    /* m must be divisible by 4*p */
    uint32_t q = m / (sync * p);          /* segment length in blocks */
    m = q * sync * p;                     /* actual memory blocks */
    if (m < 8*p || q < 2) return -6;
    const uint32_t lane_len = m / p;
    const uint32_t segment_len = lane_len / sync;

    Block *B = nullptr;
    try { B = new Block[m]; } catch (...) { return -4; }
    memset(B, 0, sizeof(Block)*m);
    dontdump(B, sizeof(Block)*m);   /* best-effort: keep Argon2 memory out of core dumps */

    uint8_t h0[72]; /* 64 + space for LE32(lane)||LE32(0or1) */
    H0(h0, p, (uint32_t)out_len, m_kib, t_cost, 0x13, /*type=*/2,
       pw, (uint32_t)pw_len, salt, (uint32_t)salt_len,
       secret, (uint32_t)secret_len, ad, (uint32_t)ad_len);

    /* Initial blocks B[i][0], B[i][1] */
    for (uint32_t lane = 0; lane < p; lane++) {
        uint8_t tmp[72]; memcpy(tmp, h0, 64);
        le32(tmp+64, 0); le32(tmp+68, lane);
        uint8_t blockhash[1024];
        blake2b_long(tmp, 72, blockhash, 1024);
        load_block(&B[lane*lane_len + 0], blockhash);
        le32(tmp+64, 1);
        blake2b_long(tmp, 72, blockhash, 1024);
        load_block(&B[lane*lane_len + 1], blockhash);
        wipe(tmp,72); wipe(blockhash,1024);
    }
    wipe(h0, sizeof h0);

    /* Fill memory */
    for (uint32_t pass = 0; pass < t_cost; pass++) {
        for (uint32_t slice = 0; slice < sync; slice++) {
            /* parallel over lanes — use threads if p>1 */
            auto fill_lane = [&](uint32_t lane){
                uint32_t start = (pass==0 && slice==0) ? 2 : 0;
                /* data-independent addressing for Argon2id first half of first pass */
                bool data_independent = (pass == 0) && (slice < sync/2);
                Block address_block{}, input_block{}, zero{};
                if (data_independent) {
                    memset(&input_block,0,sizeof input_block);
                    input_block.v[0]=pass; input_block.v[1]=lane; input_block.v[2]=slice;
                    input_block.v[3]=m; input_block.v[4]=t_cost; input_block.v[5]=2; /* type id */
                    input_block.v[6]=0; /* address index starts at 1 after first gen */
                }
                for (uint32_t i = start; i < segment_len; i++) {
                    uint32_t cur = lane*lane_len + slice*segment_len + i;
                    uint32_t prev_idx = (cur % lane_len == 0) ? (cur + lane_len - 1) : (cur - 1);
                    const Block *prev = &B[prev_idx];
                    uint64_t pseudo;
                    if (data_independent) {
                        if (i % 128 == 0 || (pass==0 && slice==0 && i==2) || i==start) {
                            /* regenerate address block */
                            input_block.v[6]++;
                            fill_block(&address_block, &zero, &input_block, false);
                            fill_block(&address_block, &zero, &address_block, false);
                        }
                        pseudo = address_block.v[i % 128];
                    } else {
                        pseudo = prev->v[0];
                    }
                    uint32_t ref_lane = (uint32_t)(pseudo >> 32) % p;
                    if (pass == 0 && slice == 0) ref_lane = lane;

                    uint32_t ref_index;
                    /* compute ref area size */
                    uint32_t ref_area_size;
                    if (pass == 0) {
                        if (slice == 0) ref_area_size = i - 1;
                        else if (ref_lane == lane) ref_area_size = slice*segment_len + i - 1;
                        else ref_area_size = slice*segment_len + (i == 0 ? -1u : 0);
                        if (ref_lane != lane) {
                            ref_area_size = slice * segment_len;
                            if (i == 0) ref_area_size--;
                        }
                    } else {
                        if (ref_lane == lane) ref_area_size = lane_len - segment_len + i - 1;
                        else {
                            ref_area_size = lane_len - segment_len;
                            if (i == 0) ref_area_size--;
                        }
                    }
                    uint64_t x = (uint32_t)pseudo;
                    uint64_t y = (x * x) >> 32;
                    uint64_t zzz = (ref_area_size - 1) - ((ref_area_size * y) >> 32);
                    uint32_t start_pos = 0;
                    if (pass != 0) start_pos = ((slice + 1) % sync) * segment_len;
                    else start_pos = 0;
                    if (pass == 0) ref_index = (uint32_t)zzz;
                    else ref_index = (start_pos + (uint32_t)zzz) % lane_len;

                    const Block *ref = &B[ref_lane * lane_len + ref_index];
                    bool with_xor = (pass != 0);
                    fill_block(&B[cur], ref, prev, with_xor);
                }
            };
            /* B2: lanes of one slice are independent -> one thread per lane (lane 0 on the
             * caller's thread). If the OS refuses a thread, that lane runs serially
             * after the joins: same result, never an exception across the C ABI. */
            if (p == 1) fill_lane(0);
#if defined(__EMSCRIPTEN__) && !defined(__EMSCRIPTEN_PTHREADS__)
            /* single-threaded WebAssembly: no threads exist, so run the lanes of this
             * slice one after another. Lanes in a slice are independent: same output. */
            else for (uint32_t lane=0; lane<p; lane++) fill_lane(lane);
#else
            else {
                std::vector<std::thread> th; th.reserve(p);
                std::vector<uint32_t> serial;
                for (uint32_t lane=1; lane<p; lane++) {
                    try { th.emplace_back(fill_lane, lane); }
                    catch (...) { serial.push_back(lane); }
                }
                fill_lane(0);
                for (auto &t : th) t.join();
                for (uint32_t lane : serial) fill_lane(lane);
            }
#endif
        }
    }

    /* Final XOR of last block of each lane */
    Block finalb; copy_block(&finalb, &B[(p-1)*lane_len + lane_len - 1]);
    /* Actually: XOR last blocks of ALL lanes */
    copy_block(&finalb, &B[0*lane_len + lane_len - 1]);
    for (uint32_t lane=1; lane<p; lane++) xor_block(&finalb, &B[lane*lane_len + lane_len - 1]);

    uint8_t final_bytes[1024];
    store_block(final_bytes, &finalb);
    blake2b_long(final_bytes, 1024, out, out_len);

    wipe(B, sizeof(Block)*m);
    delete[] B;
    wipe(final_bytes, 1024);
    wipe(&finalb, sizeof finalb);
    return 0;
}
}

extern "C" {
/* Raise (or lower) the process-wide Argon2 memory accept cap. Values above the
 * 1 GiB default are an explicit opt-in; the hard ceiling stays RSX_ARGON2_M_MAX. */
int rsx_argon2_set_mem_cap(uint32_t m_kib){
    if(m_kib < 8 || m_kib > rsx::M_MAX_KIB) return -3;
    rsx::g_m_cap.store(m_kib); return 0;
}
uint32_t rsx_argon2_mem_cap(void){ return rsx::g_m_cap.load(); }
}
