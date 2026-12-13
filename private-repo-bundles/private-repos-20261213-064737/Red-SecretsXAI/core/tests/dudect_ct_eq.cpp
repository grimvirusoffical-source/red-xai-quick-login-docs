/* dudect harness: classify by whether first differing byte is early vs late. */
#include "rsx.h"
#include <cstdint>
#include <cstring>
#include <cstdlib>
#define DUDECT_IMPLEMENTATION
#include "../../../dudect/src/dudect.h"

#define N 32
static uint8_t secret[N];

static uint8_t do_one(uint8_t *data) {
    /* data[0]=class (0 early-diff, 1 late-diff), data[1..]=mutated input */
    uint8_t other[N];
    memcpy(other, secret, N);
    if (data[0] == 0) other[0] ^= 0x01;
    else other[N-1] ^= 0x01;
    /* touch: call ct_eq; return value discarded */
    volatile int r = rsx_ct_eq(secret, other, N);
    (void)r;
    return 0;
}
#define DUDECT_NUMBER_MEASUREMENTS (50000)
#include "../../../dudect/src/fixture.h"  /* may not exist — fallback below */
