#pragma once
#include <cstddef>
#include <cstdint>
namespace rsx {
/* D4: small LZ77 block codec (our own, LZ4-style token stream). Blocks are <= 65536 bytes.
 * Compressed stream: sequences of
 *   token(1): hi nibble = literal count (15 => +ext), lo nibble = match_len-4 (15 => +ext)
 *   [ext bytes: 255,255,...,n]  literals  offset(2 LE, 1..65535)  [match ext]
 * The final sequence has literals only (no offset). The decoder is fully bounds-checked
 * and returns -1 on any malformed input or if the output would not be exactly raw_len. */
size_t lz_bound(size_t n);
size_t lz_compress(const uint8_t *in, size_t n, uint8_t *out, size_t cap);   /* 0 = didn't fit */
int    lz_decompress(const uint8_t *in, size_t n, uint8_t *out, size_t raw_len);
}
