/* Rough dudect-style timing: early vs late byte difference in rsx_ct_eq. */
#include "rsx.h"
#include <cstdio>
#include <cstdint>
#include <cstring>
#include <ctime>
#include <cstdlib>
#include <algorithm>
#include <vector>

static inline uint64_t rdtsc() {
#if defined(__x86_64__) || defined(__i386__)
    uint32_t lo, hi; __asm__ __volatile__("rdtsc" : "=a"(lo), "=d"(hi)); return ((uint64_t)hi<<32)|lo;
#else
    timespec ts; clock_gettime(CLOCK_MONOTONIC, &ts); return (uint64_t)ts.tv_sec*1000000000ull + ts.tv_nsec;
#endif
}

int main() {
    uint8_t a[32]; rsx_random(a,32);
    uint8_t early[32], late[32];
    memcpy(early,a,32); early[0]^=1;
    memcpy(late,a,32); late[31]^=1;
    const int N = 200000;
    std::vector<uint64_t> te, tl; te.reserve(N); tl.reserve(N);
    for (int i=0;i<N;i++) {
        uint64_t t0=rdtsc(); rsx_ct_eq(a,early,32); uint64_t t1=rdtsc(); te.push_back(t1-t0);
        t0=rdtsc(); rsx_ct_eq(a,late,32); t1=rdtsc(); tl.push_back(t1-t0);
    }
    std::sort(te.begin(), te.end()); std::sort(tl.begin(), tl.end());
    auto med=[&](std::vector<uint64_t>&v){ return v[v.size()/2]; };
    double me=med(te), ml=med(tl);
    double ratio = ml/me;
    printf("ct_eq median cycles early=%.0f late=%.0f ratio=%.4f (N=%d)\n", me, ml, ratio, N);
    /* Also wall-clock batch */
    timespec s,e;
    clock_gettime(CLOCK_MONOTONIC,&s);
    for(int i=0;i<5000000;i++) rsx_ct_eq(a,early,32);
    clock_gettime(CLOCK_MONOTONIC,&e);
    double we = (e.tv_sec-s.tv_sec)+1e-9*(e.tv_nsec-s.tv_nsec);
    clock_gettime(CLOCK_MONOTONIC,&s);
    for(int i=0;i<5000000;i++) rsx_ct_eq(a,late,32);
    clock_gettime(CLOCK_MONOTONIC,&e);
    double wl = (e.tv_sec-s.tv_sec)+1e-9*(e.tv_nsec-s.tv_nsec);
    printf("ct_eq wall 5e6 calls early=%.4fs late=%.4fs ratio=%.4f\n", we, wl, wl/we);
    if (ratio > 1.15 || wl/we > 1.15) { puts("WARN possible timing leak"); return 2; }
    puts("PASS ct_eq timing within 15%");
    return 0;
}
