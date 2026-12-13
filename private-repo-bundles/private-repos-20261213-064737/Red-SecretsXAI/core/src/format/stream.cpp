#include <cerrno>
#include "stream.hpp"
#include "../cipher/chacha20.hpp"
#include "../mac/hmac.hpp"
#include "../util/wipe.hpp"
#include <cstring>
#include <cstdlib>
#include <unistd.h>
#include <fcntl.h>

namespace rsx {
namespace {

void be32(uint8_t *p, uint32_t v){ p[0]=v>>24;p[1]=v>>16;p[2]=v>>8;p[3]=v; }

/* RSX3 v2 (ver byte 4): domain-separated subkeys so header tag and chunk tags
 * never share a (key, nonce) pair.  hk = HKDF(dek, salt=prefix, "RSX3v2 hdr"),
 * ck = HKDF(dek, salt=prefix, "RSX3v2 chunk"). */
void derive_subkeys(const uint8_t dek[32], const uint8_t prefix[8], uint8_t hk[32], uint8_t ck[32]){
    hkdf_sha256(dek, 32, prefix, 8, (const uint8_t*)"RSX3v2 hdr", 10, hk, 32);
    hkdf_sha256(dek, 32, prefix, 8, (const uint8_t*)"RSX3v2 chunk", 12, ck, 32);
}

void chunk_nonce(uint8_t nonce[12], const uint8_t prefix[8], uint32_t counter, int last){
    memcpy(nonce, prefix, 8);
    uint32_t c = (counter & 0x7fffffffu) | (last ? 0x80000000u : 0);
    be32(nonce+8, c);
}

int write_all(StreamEnc *st, const uint8_t *p, size_t n){
    if(st->mem_mode){ st->mem.insert(st->mem.end(), p, p+n); return RSX_OK; }
    size_t w=0;   /* raw write(): fd is owned by AtomicOut, no FILE* */
    while(w<n){ ssize_t k=::write(st->out.fd, p+w, n-w);
        if(k<0){ if(errno==EINTR) continue; return RSX_E_IO; } w+=(size_t)k; }
    return RSX_OK;
}

int read_all(StreamDec *st, uint8_t *p, size_t n){
    if(st->mem_mode){
        if(st->mem_off + n > st->mem_len) return RSX_E_FORMAT;
        memcpy(p, st->mem + st->mem_off, n); st->mem_off += n;
        return RSX_OK;
    }
    if(fread(p,1,n,st->fp)!=n) return RSX_E_FORMAT;
    return RSX_OK;
}

/* Returns 1 if more bytes available, 0 if EOF, -1 on error */
int has_more(StreamDec *st){
    if(st->mem_mode) return st->mem_off < st->mem_len ? 1 : 0;
    long pos = ftell(st->fp);
    int c = fgetc(st->fp);
    if(c==EOF) return 0;
    ungetc(c, st->fp);
    (void)pos;
    return 1;
}

int write_chunk(StreamEnc *st, int last, const uint8_t *pt, size_t pt_len){
    uint8_t nonce[12]; chunk_nonce(nonce, st->prefix, st->counter, last);
    uint8_t aadbuf[17]; memcpy(aadbuf, st->header_tag, 16); aadbuf[16]=(uint8_t)last;
    std::vector<uint8_t> ct(pt_len ? pt_len : 1);
    uint8_t tag[16];
    if(aead_chacha20_poly1305_encrypt(st->dek, nonce, aadbuf, 17, pt, pt_len,
                                      pt_len ? ct.data() : ct.data(), tag)!=0)
        return RSX_E_INTERNAL;
    uint8_t lenbe[3]; encode_lenbe(lenbe, pt_len);
    if(write_all(st, lenbe, 3)) return RSX_E_IO;
    if(pt_len && write_all(st, ct.data(), pt_len)) return RSX_E_IO;
    if(write_all(st, tag, 16)) return RSX_E_IO;
    wipe(ct.data(), ct.size()); wipe(tag,16); wipe(nonce,12);
    return RSX_OK;
}

int begin_common(StreamEnc *st, const uint8_t dek[32],
                 const uint8_t *hdr_body, size_t hdr_body_len){
    if(random_bytes(st->prefix, 8)!=0) return RSX_E_RNG;
    uint8_t hk[32];
    derive_subkeys(dek, st->prefix, hk, st->dek);   /* st->dek := chunk key */
    uint8_t hdr_nonce[12]{};
    uint8_t dummy;
    int arc = aead_chacha20_poly1305_encrypt(hk, hdr_nonce, hdr_body, hdr_body_len,
                                             &dummy, 0, &dummy, st->header_tag);
    wipe(hk,32);
    if(arc!=0) return RSX_E_INTERNAL;
    if(write_all(st, (const uint8_t*)"RSX3", 4)) return RSX_E_IO;
    if(hdr_body_len && write_all(st, hdr_body, hdr_body_len)) return RSX_E_IO;
    if(write_all(st, st->prefix, 8)) return RSX_E_IO;
    if(write_all(st, st->header_tag, 16)) return RSX_E_IO;
    st->alive=true; st->counter=0; st->buflen=0;
    return RSX_OK;
}

int dec_begin_common(StreamDec *st, const uint8_t dek[32],
                     const uint8_t *hdr_body, size_t hdr_body_len){
    uint8_t magic[4];
    if(read_all(st, magic, 4)) return RSX_E_FORMAT;
    if(memcmp(magic,"RSX3",4)!=0) return RSX_E_FORMAT;
    if(hdr_body_len){
        std::vector<uint8_t> got(hdr_body_len);
        if(read_all(st, got.data(), hdr_body_len)) return RSX_E_FORMAT;
        if(!ct_eq(got.data(), hdr_body, hdr_body_len)) return RSX_E_FORMAT;
    }
    if(read_all(st, st->prefix, 8)) return RSX_E_FORMAT;
    if(read_all(st, st->header_tag, 16)) return RSX_E_FORMAT;
    uint8_t hk[32];
    derive_subkeys(dek, st->prefix, hk, st->dek);
    uint8_t hdr_nonce[12]{};
    uint8_t dummy, tagcheck[16];
    aead_chacha20_poly1305_encrypt(hk, hdr_nonce, hdr_body, hdr_body_len,
                                   &dummy, 0, &dummy, tagcheck);
    wipe(hk,32);
    if(!ct_eq(tagcheck, st->header_tag, 16)){
        wipe(tagcheck,16); wipe(st->dek,32); return RSX_E_AUTH;
    }
    wipe(tagcheck,16);
    st->alive=true; st->counter=0; st->saw_final=false; st->pt_len=0; st->pt_off=0;
    return RSX_OK;
}

} // anon

void encode_lenbe(uint8_t out[3], size_t pt_len){
    /* 3-byte BE, range 0..65536 inclusive — avoids 0xFFFF empty/full collision */
    out[0]=(uint8_t)(pt_len>>16);
    out[1]=(uint8_t)(pt_len>>8);
    out[2]=(uint8_t)pt_len;
}
int decode_lenbe(const uint8_t in[3], size_t *pt_len){
    size_t n = ((size_t)in[0]<<16)|((size_t)in[1]<<8)|in[2];
    if(n > RSX_CHUNK_SIZE) return -1;
    *pt_len = n;
    return 0;
}

int stream_encrypt_begin(StreamEnc *st, const uint8_t dek[32], const char *out_path,
                         const uint8_t *hdr_body, size_t hdr_body_len){
    st->fp=nullptr; st->alive=false; st->buflen=0; st->counter=0; st->mem_mode=false;
    st->final_path = out_path;
    int orc = atomic_out_open(&st->out, out_path);
    if(orc) return orc;
    st->partial_path = st->out.anon ? std::string() : st->out.partial_path;
    st->fp = nullptr;
    st->mem_mode=false;
    int rc = begin_common(st, dek, hdr_body, hdr_body_len);
    if(rc){ stream_encrypt_abort(st); }
    return rc;
}

int stream_encrypt_begin_mem(StreamEnc *st, const uint8_t dek[32],
                             const uint8_t *hdr_body, size_t hdr_body_len){
    /* StreamEnc holds std::string/vector: reset fields, never memset the object */
    st->fp=nullptr; st->alive=false; st->buflen=0; st->counter=0; st->out=rsx::AtomicOut();
    st->partial_path.clear(); st->final_path.clear(); st->mem.clear();
    st->mem_mode=true;
    st->mem.reserve(hdr_body_len + 64 + 1024);
    return begin_common(st, dek, hdr_body, hdr_body_len);
}

int stream_encrypt_update(StreamEnc *st, const uint8_t *data, size_t len){
    if(!st->alive) return RSX_E_INTERNAL;
    while(len){
        size_t take = RSX_CHUNK_SIZE - st->buflen; if(take>len) take=len;
        memcpy(st->buf+st->buflen, data, take);
        st->buflen+=take; data+=take; len-=take;
        if(st->buflen==RSX_CHUNK_SIZE){
            int rc = write_chunk(st, 0, st->buf, st->buflen);
            if(rc) return rc;
            wipe(st->buf, st->buflen); st->buflen=0; st->counter++;
            if(st->counter >= RSX_MAX_CHUNKS) return RSX_E_LIMIT;
        }
    }
    return RSX_OK;
}

int stream_encrypt_final(StreamEnc *st){
    if(!st->alive) return RSX_E_INTERNAL;
    int rc = write_chunk(st, 1, st->buf, st->buflen);
    if(rc) return rc;
    if(!st->mem_mode){
        int crc = atomic_out_commit(&st->out);   /* fsync + no-replace publish; closes fd */
        if(crc){ wipe(st->dek,32); st->alive=false; return crc; }
    }
    wipe(st->dek,32); wipe(st->buf,sizeof st->buf); st->alive=false;
    return RSX_OK;
}

int stream_encrypt_final_mem(StreamEnc *st, uint8_t **out, size_t *out_len){
    int rc = stream_encrypt_final(st);
    if(rc) return rc;
    *out_len = st->mem.size();
    *out = (uint8_t*)malloc(*out_len ? *out_len : 1);
    if(!*out) return RSX_E_NOMEM;
    if(*out_len) memcpy(*out, st->mem.data(), *out_len);
    wipe(st->mem.data(), st->mem.size()); st->mem.clear();
    return RSX_OK;
}

void stream_encrypt_abort(StreamEnc *st){
    if(!st->mem_mode) atomic_out_abort(&st->out);
    if(!st->mem.empty()){ wipe(st->mem.data(), st->mem.size()); st->mem.clear(); }
    wipe(st->dek,32); wipe(st->buf,sizeof st->buf); st->alive=false;
}

int stream_decrypt_begin(StreamDec *st, const uint8_t dek[32], const char *in_path,
                         const uint8_t *hdr_body, size_t hdr_body_len){
    memset(st,0,sizeof *st);
    st->fp = fopen(in_path,"rb");
    if(!st->fp) return RSX_E_IO;
    st->mem_mode=false;
    int rc = dec_begin_common(st, dek, hdr_body, hdr_body_len);
    if(rc){ if(st->fp) fclose(st->fp); st->fp=nullptr; wipe(st->dek,32); }
    return rc;
}

int stream_decrypt_begin_mem(StreamDec *st, const uint8_t dek[32],
                             const uint8_t *blob, size_t blob_len,
                             const uint8_t *hdr_body, size_t hdr_body_len){
    memset(st,0,sizeof *st);
    st->mem_mode=true; st->mem=blob; st->mem_len=blob_len; st->mem_off=0;
    int rc = dec_begin_common(st, dek, hdr_body, hdr_body_len);
    if(rc) wipe(st->dek,32);
    return rc;
}

int stream_decrypt_update(StreamDec *st, uint8_t *out, size_t out_cap, size_t *got){
    *got=0;
    if(!st->alive) return RSX_E_INTERNAL;
    if(st->pt_off < st->pt_len){
        size_t n = st->pt_len - st->pt_off; if(n>out_cap) n=out_cap;
        memcpy(out, st->pt+st->pt_off, n); st->pt_off+=n; *got=n;
        if(st->pt_off==st->pt_len){ wipe(st->pt, st->pt_len); st->pt_len=0; st->pt_off=0; }
        return RSX_OK;
    }
    if(st->saw_final) return RSX_OK;
    if(st->counter >= RSX_MAX_CHUNKS) return RSX_E_LIMIT;
    uint8_t lenbe[3];
    int hm = has_more(st);
    if(hm==0) return RSX_E_FORMAT; /* missing final chunk */
    if(read_all(st, lenbe, 3)) return RSX_E_FORMAT;
    size_t pt_len=0;
    if(decode_lenbe(lenbe, &pt_len)!=0) return RSX_E_FORMAT;
    std::vector<uint8_t> ct(pt_len ? pt_len : 1);
    if(pt_len && read_all(st, ct.data(), pt_len)) return RSX_E_FORMAT;
    uint8_t tag[16];
    if(read_all(st, tag, 16)) return RSX_E_FORMAT;

    int more = has_more(st);
    int last = more ? 0 : 1;
    uint8_t nonce[12]; chunk_nonce(nonce, st->prefix, st->counter, last);
    uint8_t aadbuf[17]; memcpy(aadbuf, st->header_tag,16); aadbuf[16]=(uint8_t)last;
    if(aead_chacha20_poly1305_decrypt(st->dek, nonce, aadbuf, 17,
                                      ct.data(), pt_len, tag, st->pt)!=0){
        /* If peek said more data but chunk was sealed as final, that is trailing garbage. */
        int alt = !last;
        chunk_nonce(nonce, st->prefix, st->counter, alt);
        aadbuf[16]=(uint8_t)alt;
        if(aead_chacha20_poly1305_decrypt(st->dek, nonce, aadbuf, 17,
                                          ct.data(), pt_len, tag, st->pt)!=0){
            wipe(st->dek,32); wipe(st->pt, pt_len); return RSX_E_AUTH;
        }
        if(alt==1 && more==1){
            /* Final chunk verified but trailing bytes remain → reject */
            wipe(st->dek,32); wipe(st->pt, pt_len); wipe(ct.data(),pt_len); return RSX_E_FORMAT;
        }
        last = alt;
    }
    if(last){
        if(more==1){ /* decrypted as last but more bytes exist */
            wipe(st->dek,32); wipe(st->pt, pt_len); return RSX_E_FORMAT;
        }
        st->saw_final=true;
    }
    st->pt_len=pt_len; st->pt_off=0; st->counter++;
    wipe(ct.data(), pt_len); wipe(tag,16);
    return stream_decrypt_update(st, out, out_cap, got);
}

int stream_decrypt_final(StreamDec *st){
    if(!st->saw_final) return RSX_E_FORMAT;
    /* Require clean EOF — no trailing garbage after final chunk */
    if(has_more(st)==1) return RSX_E_FORMAT;
    if(st->fp){ fclose(st->fp); st->fp=nullptr; }
    wipe(st->dek,32); st->alive=false;
    return RSX_OK;
}
void stream_decrypt_abort(StreamDec *st){
    if(st->fp){ fclose(st->fp); st->fp=nullptr; }
    wipe(st->dek,32); wipe(st->pt,sizeof st->pt); st->alive=false;
}

}
