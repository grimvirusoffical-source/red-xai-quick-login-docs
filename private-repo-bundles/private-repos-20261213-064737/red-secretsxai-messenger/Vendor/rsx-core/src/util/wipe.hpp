#pragma once
#include <cstddef>
#include <cstdint>
namespace rsx {
void wipe(void *p, size_t n);
bool ct_eq(const uint8_t *a, const uint8_t *b, size_t n);
int  random_bytes(void *buf, size_t n);
/* Side-channel hardening (best-effort). protect_secret: mlock + MADV_DONTDUMP on the
 * pages covering [p,p+n). harden_process: prctl(PR_SET_DUMPABLE,0) once, unless
 * RSX_ALLOW_COREDUMP=1 (debug opt-out). Both return 0 on success, -1 if anything failed. */
int  protect_secret(void *p, size_t n);
void unprotect_secret(void *p, size_t n);
int  dontdump(void *p, size_t n);
int  harden_process();

template<size_t N>
struct SecretBuf {
    uint8_t b[N]{};
    SecretBuf() = default;
    SecretBuf(const SecretBuf&) = delete;
    SecretBuf& operator=(const SecretBuf&) = delete;
    ~SecretBuf() { wipe(b, N); }
    uint8_t *data() { return b; }
    const uint8_t *data() const { return b; }
};
}
