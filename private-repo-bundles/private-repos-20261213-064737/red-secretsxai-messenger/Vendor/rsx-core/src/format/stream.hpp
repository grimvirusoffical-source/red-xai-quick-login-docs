#pragma once
#include "../util/atomic_out.hpp"
#include "rsx.h"
#include "../util/wipe.hpp"
#include <cstdio>
#include <cstdint>
#include <string>
#include <vector>

namespace rsx {

/* ===== RSX3 on-disk layout, FORMAT v2 (ver byte = 4), ABI v2 =====
 * See docs/spec/. ver=3 (v1) is NOT readable (downgrade guard; no v1 shipped).
 * magic "RSX3" | header_body{ver=4,flags,wrap_nonce12,wdek_ct32,wdek_tag16,aad_len2,aad}
 * | prefix8 | header_tag16 | chunks{len3, ct, tag16}*
 * hk = HKDF(DEK, salt=prefix, "RSX3v2 hdr"); ck = HKDF(DEK, salt=prefix, "RSX3v2 chunk")
 * header_tag = AEAD(hk, nonce=0^12, aad=header_body, pt="")
 * chunk nonce = prefix || be32((ctr&0x7fffffff)|(last<<31)), key=ck, aad=header_tag||last
 * ================================================================== */

struct StreamEnc {
    uint8_t dek[32];
    uint8_t prefix[8];
    uint32_t counter;
    FILE *fp;
    std::string partial_path;
    std::string final_path;
    rsx::AtomicOut out;
    uint8_t buf[RSX_CHUNK_SIZE];
    size_t buflen;
    uint8_t header_tag[16];
    bool alive;
    /* in-memory mode */
    bool mem_mode;
    std::vector<uint8_t> mem;
};

struct StreamDec {
    uint8_t dek[32];
    uint8_t prefix[8];
    uint32_t counter;
    FILE *fp;
    uint8_t header_tag[16];
    bool saw_final;
    bool alive;
    uint8_t pt[RSX_CHUNK_SIZE];
    size_t pt_len, pt_off;
    /* in-memory */
    bool mem_mode;
    const uint8_t *mem;
    size_t mem_len, mem_off;
};

void encode_lenbe(uint8_t out[3], size_t pt_len);
int  decode_lenbe(const uint8_t in[3], size_t *pt_len);

int stream_encrypt_begin(StreamEnc *st, const uint8_t dek[32], const char *out_path,
                         const uint8_t *hdr_body, size_t hdr_body_len);
int stream_encrypt_begin_mem(StreamEnc *st, const uint8_t dek[32],
                             const uint8_t *hdr_body, size_t hdr_body_len);
int stream_encrypt_update(StreamEnc *st, const uint8_t *data, size_t len);
int stream_encrypt_final(StreamEnc *st);              /* file: rename; mem: leaves st->mem */
int stream_encrypt_final_mem(StreamEnc *st, uint8_t **out, size_t *out_len);
void stream_encrypt_abort(StreamEnc *st);

int stream_decrypt_begin(StreamDec *st, const uint8_t dek[32], const char *in_path,
                         const uint8_t *hdr_body, size_t hdr_body_len);
int stream_decrypt_begin_mem(StreamDec *st, const uint8_t dek[32],
                             const uint8_t *blob, size_t blob_len,
                             const uint8_t *hdr_body, size_t hdr_body_len);
int stream_decrypt_update(StreamDec *st, uint8_t *out, size_t out_cap, size_t *got);
int stream_decrypt_final(StreamDec *st); /* requires saw_final AND clean EOF */
void stream_decrypt_abort(StreamDec *st);

}
