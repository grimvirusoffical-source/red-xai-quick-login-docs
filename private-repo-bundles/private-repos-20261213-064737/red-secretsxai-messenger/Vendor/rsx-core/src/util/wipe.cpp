#include "wipe.hpp"
#include <cstring>
#if defined(__EMSCRIPTEN__)
#include <unistd.h>   /* getentropy */
#endif

#if defined(__APPLE__)
#  ifndef __STDC_WANT_LIB_EXT1__
#    define __STDC_WANT_LIB_EXT1__ 1
#  endif
#  include <string.h>
#  include <stdlib.h> /* arc4random_buf */
#endif

#if defined(__linux__)
#  include <sys/random.h>
#  include <sys/mman.h>
#  include <sys/prctl.h>
#  include <atomic>
#  include <cstdlib>
#  include <cstdint>
#  include <unistd.h>
#elif defined(_WIN32)
#  define WIN32_LEAN_AND_MEAN
#  include <windows.h>
#  include <bcrypt.h>
#endif

namespace rsx {

#if defined(__linux__) || defined(__FreeBSD__) || defined(__OpenBSD__)
extern "C" void explicit_bzero(void *, size_t) __attribute__((weak));
#endif

#if defined(__APPLE__) && !defined(__STDC_LIB_EXT1__)
/* Some SDKs expose memset_s without defining __STDC_LIB_EXT1__. */
extern "C" int memset_s(void *, size_t, int, size_t);
#endif

static void wipe_fallback(void *p, size_t n) {
    volatile unsigned char *v = (volatile unsigned char *)p;
    while (n--) *v++ = 0;
#if defined(__GNUC__) || defined(__clang__)
    __asm__ __volatile__("" ::: "memory");
#endif
}

void wipe(void *p, size_t n) {
    if (!p || !n) return;
#if defined(_WIN32)
    SecureZeroMemory(p, n);
#elif defined(__APPLE__)
    if (memset_s(p, n, 0, n) != 0) wipe_fallback(p, n);
#elif defined(__linux__) || defined(__FreeBSD__) || defined(__OpenBSD__)
    if (explicit_bzero) explicit_bzero(p, n);
    else wipe_fallback(p, n);
#else
    wipe_fallback(p, n);
#endif
}

bool ct_eq(const uint8_t *a, const uint8_t *b, size_t n) {
    uint8_t r = 0;
    for (size_t i = 0; i < n; i++) r |= (uint8_t)(a[i] ^ b[i]);
    volatile uint8_t vr = r;
    return vr == 0;
}

int random_bytes(void *buf, size_t n) {
    if (!n) return 0;
#if defined(__linux__)
    uint8_t *p = (uint8_t *)buf;
    size_t left = n;
    while (left) {
        ssize_t r = getrandom(p, left, 0);
        if (r < 0) return -1;
        p += (size_t)r; left -= (size_t)r;
    }
    return 0;
#elif defined(__EMSCRIPTEN__)
    /* getentropy() is backed by crypto.getRandomValues (Web Crypto / Node crypto); 256-byte limit per call */
    uint8_t *p = (uint8_t *)buf;
    for (size_t left = n; left; ) {
        size_t k = left < 256 ? left : 256;
        if (getentropy(p, k) != 0) return -1;
        p += k; left -= k;
    }
    return 0;
#elif defined(__APPLE__) || defined(__FreeBSD__) || defined(__OpenBSD__)
    arc4random_buf(buf, n);
    return 0;
#elif defined(_WIN32)
    return BCryptGenRandom(NULL, (PUCHAR)buf, (ULONG)n, BCRYPT_USE_SYSTEM_PREFERRED_RNG) ? -1 : 0;
#else
    return -1;
#endif
}

#if defined(__linux__)
static bool page_range(void *p, size_t n, void **a, size_t *len){
    if(!p||!n) return false;
    long ps = sysconf(_SC_PAGESIZE); if(ps<=0) ps=4096;
    uintptr_t s=(uintptr_t)p & ~(uintptr_t)(ps-1), e=((uintptr_t)p+n+ps-1) & ~(uintptr_t)(ps-1);
    *a=(void*)s; *len=e-s; return true;
}
#endif
int dontdump(void *p, size_t n){
#if defined(__linux__) && defined(MADV_DONTDUMP)
    void *a; size_t l; if(!page_range(p,n,&a,&l)) return -1;
    return madvise(a,l,MADV_DONTDUMP)==0 ? 0 : -1;
#else
    (void)p;(void)n; return -1;
#endif
}
int protect_secret(void *p, size_t n){
#if defined(__linux__)
    int rc = mlock(p,n)==0 ? 0 : -1;
    if(dontdump(p,n)!=0) rc=-1;
    return rc;
#else
    (void)p;(void)n; return -1;
#endif
}
void unprotect_secret(void *p, size_t n){
#if defined(__linux__)
    munlock(p,n);
#else
    (void)p;(void)n;
#endif
}
int harden_process(){
#if defined(__linux__)
    static std::atomic<int> state{0};   /* 0 untried, 1 ok, 2 failed, 3 opted out */
    int s=state.load();
    if(s==0){
        const char *e=getenv("RSX_ALLOW_COREDUMP");
        if(e && *e=='1') s=3;
        else s = prctl(PR_SET_DUMPABLE,0,0,0,0)==0 ? 1 : 2;
        state.store(s);
    }
    return s==1 ? 0 : -1;
#else
    return -1;
#endif
}

} // namespace rsx

