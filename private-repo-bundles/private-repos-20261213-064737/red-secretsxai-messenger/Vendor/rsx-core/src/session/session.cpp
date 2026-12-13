#include <cerrno>
#include <fcntl.h>
#include "rsx.h"
#include "../util/wipe.hpp"
#include "../kdf/argon2id.hpp"
#include "../mac/hmac.hpp"
#include "../cipher/chacha20.hpp"
#include "../cipher/feistel.hpp"
/* hw token via C API */
#include "../hash/sha256.hpp"
#include "../format/stream.hpp"
#include "../util/atomic_out.hpp"
#include <cstring>
#include <string>
#include <vector>
#include <cstdlib>
#include <new>
#include <sys/stat.h>
#if defined(_WIN32)
#  ifndef WIN32_LEAN_AND_MEAN
#    define WIN32_LEAN_AND_MEAN
#  endif
#  include <windows.h>
#  include "../util/win_shim.h"
#else
#  include <unistd.h>
#endif
#if defined(__linux__)
#  include <sys/mman.h>
#endif

struct rsx_session {
    uint8_t kek[32];
    bool open;
    uint64_t gen;        /* B3: keymap generation as unlocked */
};
#define RSX3_FORMAT_VER 4

struct rsx_stream {
    enum { ENC, DEC } mode;
    rsx::StreamEnc enc;
    rsx::StreamDec dec;
    uint8_t dek[32];
};

namespace {

/* KXAI v3 (B3): "KXAI"|ver=3|t|p|m(4BE)|gen(8BE)|salt16|nonce12|ct32|tag16  (95 B).
 * AAD = first 35 bytes (magic..salt): params AND generation are authenticated.
 * Fresh random salt AND nonce on EVERY write. Written atomically:
 * tmp (O_EXCL|O_NOFOLLOW, 0600) -> fsync -> rename -> fsync(dir). */
constexpr size_t KXAI3_LEN = 95;
void be64(uint8_t *o, uint64_t v){ for(int i=7;i>=0;i--){ o[i]=(uint8_t)v; v>>=8; } }
uint64_t rd64(const uint8_t *i){ uint64_t v=0; for(int k=0;k<8;k++) v=(v<<8)|i[k]; return v; }

std::string dir_of(const std::string &p){
#if defined(_WIN32)
    size_t k=p.find_last_of("/\\");
#else
    size_t k=p.find_last_of('/');
#endif
    return k==std::string::npos ? "." : (k==0 ? p.substr(0,1) : p.substr(0,k));
}
int atomic_write(const std::string &path, const uint8_t *data, size_t n){
    std::string tmp = path + ".tmp";
    unlink(tmp.c_str());
    #if defined(_WIN32)
    int fd = open(tmp.c_str(), O_WRONLY|O_CREAT|O_EXCL|O_BINARY|O_CLOEXEC, 0600);
#else
    int fd = open(tmp.c_str(), O_WRONLY|O_CREAT|O_EXCL|O_NOFOLLOW|O_CLOEXEC, 0600);
#endif
    if(fd<0) return RSX_E_IO;
    size_t w=0; bool ok=true;
    while(w<n){ ssize_t k=write(fd,data+w,n-w); if(k<0){ if(errno==EINTR) continue; ok=false; break; } w+=(size_t)k; }
    ok = ok && fsync(fd)==0;
    ok = (close(fd)==0) && ok;
    if(!ok || rename(tmp.c_str(), path.c_str())!=0){ unlink(tmp.c_str()); return RSX_E_IO; }
#if !defined(_WIN32)
    int dfd = open(dir_of(path).c_str(), O_RDONLY|O_DIRECTORY|O_CLOEXEC);
    if(dfd>=0){ fsync(dfd); close(dfd); }
#endif
    return RSX_OK;
}

/* KXAI v3 = 95 B; v4 = 96 B with flags after nonce (HW_BOUND=0x01). */
constexpr size_t KXAI4_LEN = 96;
#define KXAI_FLAG_HW 0x01u
void mix_hw(uint8_t wk[32], const uint8_t hw[32]){
    /* roadmap: HKDF(password_key || hw_token) */
    uint8_t ikm[64]; memcpy(ikm,wk,32); memcpy(ikm+32,hw,32);
    uint8_t out[32];
    rsx::hkdf_sha256(ikm, 64, nullptr, 0, (const uint8_t*)"KXAI hw v1", 10, out, 32);
    memcpy(wk,out,32); rsx::wipe(ikm,64); rsx::wipe(out,32);
}
int write_kxai(const char *path, const uint8_t *pw, size_t pw_len, const uint8_t kek[32],
               uint32_t t, uint32_t m, uint32_t p, uint64_t gen,
               const uint8_t *hw_token /*32 or null*/){
    const bool hw = hw_token != nullptr;
    const size_t LEN = hw ? KXAI4_LEN : KXAI3_LEN;
    uint8_t f[96];
    uint8_t *salt=f+19, *nonce=f+35;
    if(rsx::random_bytes(salt,16)!=0 || rsx::random_bytes(nonce,12)!=0) return RSX_E_RNG;
    uint8_t wk[32];
    int rc = rsx::argon2id(pw, pw_len, salt, 16, t, m, p, wk, 32);
    if(rc) return rc==-6?RSX_E_RANGE:RSX_E_PARAM;
    if(hw) mix_hw(wk, hw_token);
    memcpy(f,"KXAI",4); f[4]= hw?4:3; f[5]=(uint8_t)t; f[6]=(uint8_t)p;
    f[7]=m>>24; f[8]=m>>16; f[9]=m>>8; f[10]=m; be64(f+11, gen);
    uint8_t *ct, *tag; size_t aad_len;
    if(hw){ f[47]=KXAI_FLAG_HW; ct=f+48; tag=f+80; aad_len=48; }
    else { ct=f+47; tag=f+79; aad_len=35; }
    rsx::aead_chacha20_poly1305_encrypt(wk, nonce, f, aad_len, kek, 32, ct, tag);
    rsx::wipe(wk,32);
    return atomic_write(path, f, LEN);
}

/* Parse + unlock any supported KXAI version. ver 1/2 have no generation (gen=0). */
int read_kxai(const std::string &path, const uint8_t *pw, size_t pw_len,
              uint8_t kek[32], uint64_t *gen, int *ver_out, const uint8_t *hw_token){
    FILE *fp = fopen(path.c_str(),"rb");
    if(!fp) return RSX_E_IO;
    uint8_t f[128]; size_t n=fread(f,1,sizeof f,fp); fclose(fp);
    if(n<11 || memcmp(f,"KXAI",4)!=0) return RSX_E_FORMAT;
    int ver=f[4]; uint32_t t=f[5], p=f[6];
    uint32_t m=((uint32_t)f[7]<<24)|((uint32_t)f[8]<<16)|((uint32_t)f[9]<<8)|f[10];
    size_t want = ver==4 ? KXAI4_LEN : ver==3 ? KXAI3_LEN : ver==2 ? 87 : ver==1 ? 75 : 0;
    if(!want || n!=want) return RSX_E_FORMAT;
    size_t so = (ver>=3) ? 19 : 11;
    const uint8_t *salt=f+so;
    uint8_t wk[32];
    int rc = rsx::argon2id(pw, pw_len, salt, 16, t, m, p, wk, 32);
    if(rc) return rc==-6?RSX_E_RANGE:RSX_E_PARAM;
    int drc;
    if(ver==1){
        drc = rsx::aead_chacha20_poly1305_decrypt(wk, salt, (const uint8_t*)"KXAI1", 5, f+27, 32, f+59, kek);
        *gen=0;
    } else if(ver==2){
        drc = rsx::aead_chacha20_poly1305_decrypt(wk, f+27, f, 27, f+39, 32, f+71, kek);
        *gen=0;
    } else if(ver==3){
        drc = rsx::aead_chacha20_poly1305_decrypt(wk, f+35, f, 35, f+47, 32, f+79, kek);
        *gen=rd64(f+11);
    } else { /* v4 */
        if(!(f[47] & KXAI_FLAG_HW)) { rsx::wipe(wk,32); return RSX_E_FORMAT; }
        if(!hw_token){ rsx::wipe(wk,32); return RSX_E_HW; }  /* need machine token */
        mix_hw(wk, hw_token);
        drc = rsx::aead_chacha20_poly1305_decrypt(wk, f+35, f, 48, f+48, 32, f+80, kek);
        *gen=rd64(f+11);
    }
    rsx::wipe(wk,32);
    if(drc!=0){ rsx::wipe(kek,32); return RSX_E_AUTH; }
    *ver_out=ver;
    return RSX_OK;
}

/* Generation record "<keymap>.gen": "KXGN"|1|gen(8)|HMAC-SHA256(KEK,"RSX keymap gen"||0..12)[0..16)  (29 B).
 * MAC'd under the KEK so it can't be forged upward; deleting/rolling it back only
 * downgrades to a warning (RSX_WARN_NO_GEN_RECORD). Hosts SHOULD also pin the gen. */
void gen_mac(const uint8_t kek[32], const uint8_t rec[13], uint8_t out[16]){
    std::vector<uint8_t> msg((const uint8_t*)"RSX keymap gen", (const uint8_t*)"RSX keymap gen"+14);
    msg.insert(msg.end(), rec, rec+13);
    uint8_t h[32]; rsx::hmac_sha256(kek,32,msg.data(),msg.size(),h); memcpy(out,h,16); rsx::wipe(h,32);
}
int read_rec_at(const std::string &full, const uint8_t kek[32], uint64_t *gen){
    FILE *fp=fopen(full.c_str(),"rb"); if(!fp) return 1; /* missing */
    uint8_t r[40]; size_t n=fread(r,1,sizeof r,fp); fclose(fp);
    if(n!=29 || memcmp(r,"KXGN",4)!=0 || r[4]!=1) return 2;
    uint8_t mac[16]; gen_mac(kek,r,mac);
    if(!rsx::ct_eq(mac,r+13,16)) return 2;
    *gen=rd64(r+5); return 0;
}
int write_rec_at(const std::string &full, const uint8_t kek[32], uint64_t gen){
    uint8_t r[29]; memcpy(r,"KXGN",4); r[4]=1; be64(r+5,gen); gen_mac(kek,r,r+13);
    return atomic_write(full, r, 29);
}
int read_gen_record(const std::string &kpath, const uint8_t kek[32], uint64_t *gen){ return read_rec_at(kpath+".gen",kek,gen); }
int write_gen_record(const std::string &kpath, const uint8_t kek[32], uint64_t gen){ return write_rec_at(kpath+".gen",kek,gen); }
void default_params(uint32_t *t, uint32_t *m, uint32_t *p){
    *t = RSX_ARGON2_T_DEFAULT; *m = RSX_ARGON2_M_DEFAULT; *p = RSX_ARGON2_P_DEFAULT;
#ifdef RSX_TEST_HOOKS  /* test builds only; shipping librsx.so never reads env */
    if(const char *e = getenv("RSX_ARGON2_M_KIB")) *m = (uint32_t)strtoul(e,nullptr,10);
    if(const char *e = getenv("RSX_ARGON2_T")) *t = (uint32_t)strtoul(e,nullptr,10);
    if(const char *e = getenv("RSX_ARGON2_P")) *p = (uint32_t)strtoul(e,nullptr,10);
#endif
}

std::vector<uint8_t> build_hdr_body(const uint8_t wrap_nonce[12],
                                    const uint8_t wct[32], const uint8_t wtag[16],
                                    const uint8_t *aad, size_t aad_len){
    std::vector<uint8_t> hdr;
    hdr.push_back(RSX3_FORMAT_VER);   /* ver (v2 format) */
    hdr.push_back(1);   /* flags: has_wrapped_dek */
    hdr.insert(hdr.end(), wrap_nonce, wrap_nonce+12);
    hdr.insert(hdr.end(), wct, wct+32);
    hdr.insert(hdr.end(), wtag, wtag+16);
    hdr.push_back((uint8_t)(aad_len>>8));
    hdr.push_back((uint8_t)aad_len);
    if(aad_len) hdr.insert(hdr.end(), aad, aad+aad_len);
    return hdr;
}

/* Parse header_body from a just-opened file to unwrap DEK. Returns hdr_body for stream begin. */
int parse_and_unwrap(rsx_session *s, FILE *fp, const uint8_t *expect_aad, size_t expect_aad_len,
                     uint8_t dek[32], std::vector<uint8_t> *hdr_out){
    uint8_t ver, flags;
    if(fread(&ver,1,1,fp)!=1 || fread(&flags,1,1,fp)!=1) return RSX_E_FORMAT;
    if(ver!=RSX3_FORMAT_VER || !(flags&1)) return RSX_E_FORMAT; /* v1 (3) rejected */
    uint8_t wrap_nonce[12], wct[32], wtag[16];
    if(fread(wrap_nonce,1,12,fp)!=12 || fread(wct,1,32,fp)!=32 || fread(wtag,1,16,fp)!=16)
        return RSX_E_FORMAT;
    uint8_t albe[2];
    if(fread(albe,1,2,fp)!=2) return RSX_E_FORMAT;
    size_t aad_len = ((size_t)albe[0]<<8)|albe[1];
    std::vector<uint8_t> user_aad(aad_len);
    if(aad_len && fread(user_aad.data(),1,aad_len,fp)!=aad_len) return RSX_E_FORMAT;
    /* B1: AAD binding is strict — caller's AAD (possibly empty) must equal stored AAD. */
    if(expect_aad_len != aad_len) return RSX_E_FORMAT;
    if(aad_len && !rsx::ct_eq(user_aad.data(), expect_aad, aad_len)) return RSX_E_FORMAT;
    if(rsx::aead_chacha20_poly1305_decrypt(s->kek, wrap_nonce, (const uint8_t*)"RSX3DEK", 7,
                                           wct, 32, wtag, dek)!=0)
        return RSX_E_AUTH;
    *hdr_out = build_hdr_body(wrap_nonce, wct, wtag, user_aad.data(), aad_len);
    return RSX_OK;
}

std::string resolve_keymap_file(const char *path){
    struct stat st;
    if(stat(path, &st)!=0) return path;
    if(S_ISDIR(st.st_mode)){
        /* Prefer session.kxai then keymap.rsx if KXAI magic */
        std::string a = std::string(path) + "/session.kxai";
        std::string b = std::string(path) + "/keymap.rsx";
        FILE *f = fopen(a.c_str(),"rb");
        if(f){ char m[4]; if(fread(m,1,4,f)==4 && memcmp(m,"KXAI",4)==0){ fclose(f); return a; } fclose(f); }
        f = fopen(b.c_str(),"rb");
        if(f){ char m[4]; if(fread(m,1,4,f)==4 && memcmp(m,"KXAI",4)==0){ fclose(f); return b; } fclose(f); }
        return a; /* default create path */
    }
    return path;
}

} // anon

extern "C" {

static rsx_session *open_impl(const uint8_t *password, size_t pw_len,
                              const char *keymap_path, uint64_t min_gen,
                              uint32_t *warn, int *err, bool readonly, const uint8_t *hw_token);
rsx_session *rsx_session_open_ex(const uint8_t *password, size_t pw_len,
                                 const char *keymap_path, uint64_t min_gen,
                                 uint32_t *warn, int *err){
    return open_impl(password, pw_len, keymap_path, min_gen, warn, err, false, nullptr);
}
rsx_session *rsx_session_open_readonly(const uint8_t *password, size_t pw_len,
                                       const char *keymap_path, uint32_t *warn, int *err){
    return open_impl(password, pw_len, keymap_path, 0, warn, err, true, nullptr);
}
rsx_session *rsx_session_create_hw(const uint8_t *password, size_t pw_len, const char *keymap_path,
                                   const uint8_t hw_token[32], uint32_t *warn, int *err){
    uint8_t tok[32]; uint32_t hwflags=0; const uint8_t *use = hw_token;
    if(!use){
        int trc = rsx_hw_token_ex(tok, &hwflags);
        if(trc){ if(err)*err=trc; return nullptr; }
        use = tok;
    }
    rsx_session *s = open_impl(password, pw_len, keymap_path, 0, warn, err, false, use);
    if(s && warn && (hwflags & RSX_HW_FLAG_WEAK)) *warn |= RSX_WARN_HW_WEAK;
    if(s && warn && (hwflags & RSX_HW_FLAG_BINDING)) *warn |= RSX_WARN_HW_BINDING_ONLY;
    if(!hw_token) rsx::wipe(tok,32);
    return s;
}
rsx_session *rsx_session_open_hw(const uint8_t *password, size_t pw_len, const char *keymap_path,
                                 const uint8_t hw_token[32], uint64_t min_gen, uint32_t *warn, int *err){
    uint8_t tok[32]; uint32_t hwflags=0; const uint8_t *use = hw_token;
    if(!use){
        int trc = rsx_hw_token_ex(tok, &hwflags);
        if(trc){ if(err)*err=trc; return nullptr; }
        use = tok;
    }
    rsx_session *s = open_impl(password, pw_len, keymap_path, min_gen, warn, err, false, use);
    if(s && warn && (hwflags & RSX_HW_FLAG_WEAK)) *warn |= RSX_WARN_HW_WEAK;
    if(s && warn && (hwflags & RSX_HW_FLAG_BINDING)) *warn |= RSX_WARN_HW_BINDING_ONLY;
    if(!hw_token) rsx::wipe(tok,32);
    return s;
}
static rsx_session *open_impl(const uint8_t *password, size_t pw_len,
                              const char *keymap_path, uint64_t min_gen,
                              uint32_t *warn, int *err, bool readonly, const uint8_t *hw_token){
    if(err) *err = RSX_OK;
    if(warn) *warn = 0;
    uint32_t w=0;
    if(!password || !keymap_path){ if(err)*err=RSX_E_PARAM; return nullptr; }
    auto *s = new (std::nothrow) rsx_session();
    if(!s){ if(err)*err=RSX_E_NOMEM; return nullptr; }
    memset(s,0,sizeof *s);
    if(rsx::harden_process()!=0 || rsx::protect_secret(s->kek, 32)!=0) w |= RSX_WARN_NO_DUMP_GUARD;
    std::string path = resolve_keymap_file(keymap_path);
#if defined(_WIN32)
    DWORD attr = GetFileAttributesA(path.c_str());
    if(attr == INVALID_FILE_ATTRIBUTES){
        if(GetLastError() != ERROR_FILE_NOT_FOUND && GetLastError() != ERROR_PATH_NOT_FOUND){
            delete s; if(err)*err=RSX_E_IO; return nullptr;
        }
#else
    struct stat sb;
    if(lstat(path.c_str(), &sb)!=0){
        if(errno!=ENOENT){ delete s; if(err)*err=RSX_E_IO; return nullptr; }
#endif
        if(readonly){ delete s; if(err)*err=RSX_E_IO; return nullptr; }  /* B6: never create */
        uint32_t t,m,p; default_params(&t,&m,&p);
        if(rsx::random_bytes(s->kek,32)!=0){ delete s; if(err)*err=RSX_E_RNG; return nullptr; }
        s->gen=1;
        int rc = write_kxai(path.c_str(), password, pw_len, s->kek, t, m, p, s->gen, hw_token);
        if(!rc) rc = write_gen_record(path, s->kek, s->gen);
        if(rc){ unlink(path.c_str()); rsx::wipe(s,sizeof *s); delete s; if(err)*err=rc; return nullptr; }
    } else {
        int ver=0;
        int rc = read_kxai(path, password, pw_len, s->kek, &s->gen, &ver, hw_token);
        if(rc){ rsx::wipe(s,sizeof *s); delete s; if(err)*err=rc; return nullptr; }
        if(ver<3) w |= RSX_WARN_LEGACY_KEYMAP;
        if(ver==4) w |= RSX_WARN_HW_BOUND;
        uint64_t rec=0;
        int gr = read_gen_record(path, s->kek, &rec);
        if(gr==1) w |= RSX_WARN_NO_GEN_RECORD;
        else if(gr==2) w |= RSX_WARN_GEN_RECORD_BAD;
        else if(s->gen < rec) w |= RSX_WARN_ROLLBACK;
        if(s->gen < min_gen) w |= RSX_WARN_ROLLBACK;
        /* advance the record (never lower it) */
        if(!readonly && (gr!=0 || rec < s->gen)) write_gen_record(path, s->kek, s->gen);
    }
    s->open=true;
    if(warn) *warn=w;
    return s;
}

rsx_session *rsx_session_open(const uint8_t *password, size_t pw_len,
                              const char *keymap_path, int *err){
    return rsx_session_open_ex(password, pw_len, keymap_path, 0, nullptr, err);
}

int rsx_session_generation(const rsx_session *s, uint64_t *gen){
    if(!s||!s->open||!gen) return RSX_E_PARAM;
    *gen=s->gen; return RSX_OK;
}

/* Write a standalone backup KXAI (same KEK, same generation) under backup_pw. */
int rsx_keymap_backup(rsx_session *s, const uint8_t *backup_pw, size_t bpw_len, const char *backup_path){
    if(!s||!s->open||!backup_pw||!backup_path) return RSX_E_PARAM;
#if defined(_WIN32)
    if(GetFileAttributesA(backup_path) != INVALID_FILE_ATTRIBUTES) return RSX_E_IO; /* never overwrite */
#else
    struct stat sb; if(lstat(backup_path,&sb)==0) return RSX_E_IO; /* never overwrite */
#endif
    uint32_t t,m,p; default_params(&t,&m,&p);
    return write_kxai(backup_path, backup_pw, bpw_len, s->kek, t, m, p, s->gen, nullptr);
}

/* Restoration drill: unlock backup read-only and confirm it holds THIS session's KEK.
 * Changes nothing on disk. RSX_E_AUTH = wrong pw/corrupt; RSX_E_MISMATCH = other keymap. */
int rsx_keymap_verify_backup(rsx_session *s, const uint8_t *backup_pw, size_t bpw_len,
                             const char *backup_path, uint64_t *backup_gen){
    if(!s||!s->open||!backup_pw||!backup_path) return RSX_E_PARAM;
    uint8_t kek[32]; uint64_t g=0; int ver=0;
    int rc = read_kxai(backup_path, backup_pw, bpw_len, kek, &g, &ver, nullptr);
    if(rc) return rc;
    bool same = rsx::ct_eq(kek, s->kek, 32);
    rsx::wipe(kek,32);
    if(backup_gen) *backup_gen=g;
    return same ? RSX_OK : RSX_E_MISMATCH;
}

/* Explicit restore: unlock backup, write it as the live keymap under new_pw with
 * generation = max(record, live, backup)+1 so a deliberate restore is never a rollback. */
static int restore_with_kek(uint8_t kek[32], uint64_t g, const uint8_t *new_pw, size_t npw_len,
                            const char *keymap_path){
    std::string path = resolve_keymap_file(keymap_path);
    uint64_t rec=0; if(read_gen_record(path, kek, &rec)==0 && rec>g) g=rec;
    uint8_t lk[32]; uint64_t lg=0; int lv=0;
    if(read_kxai(path, new_pw, npw_len, lk, &lg, &lv, nullptr)==0 && rsx::ct_eq(lk,kek,32) && lg>g) g=lg;
    rsx::wipe(lk,32);
    if(g==UINT64_MAX){ rsx::wipe(kek,32); return RSX_E_RANGE; }
    uint32_t t,m,p; default_params(&t,&m,&p);
    int rc = write_kxai(path.c_str(), new_pw, npw_len, kek, t, m, p, g+1, nullptr);
    if(!rc) rc = write_gen_record(path, kek, g+1);
    rsx::wipe(kek,32);
    return rc;
}

int rsx_keymap_restore(const uint8_t *backup_pw, size_t bpw_len, const char *backup_path,
                       const uint8_t *new_pw, size_t npw_len, const char *keymap_path){
    if(!backup_pw||!backup_path||!new_pw||!keymap_path) return RSX_E_PARAM;
    uint8_t kek[32]; uint64_t g=0; int ver=0;
    int rc = read_kxai(backup_path, backup_pw, bpw_len, kek, &g, &ver, nullptr);
    if(rc) return rc;
    return restore_with_kek(kek, g, new_pw, npw_len, keymap_path);
}

/* B4: split this session's port master key (KEK) into k-of-n RSXS share cards (65 B each). */
int rsx_session_split(rsx_session *s, uint32_t k, uint32_t n, uint8_t *shares_out /* n*65 */){
    if(!s||!s->open) return RSX_E_PARAM;
    return rsx_shamir_split(s->kek, 32, k, n, shares_out);
}

/* B4: rebuild the keymap from >=k share cards under a new password (gen = max(...)+1). */
int rsx_keymap_restore_shares(const uint8_t *const *shares, size_t count,
                              const uint8_t *new_pw, size_t npw_len, const char *keymap_path){
    if(!shares||!new_pw||!keymap_path) return RSX_E_PARAM;
    uint8_t kek[32]; size_t L=0;
    int rc = rsx_shamir_combine(shares, count, 65, kek, 32, &L);
    if(rc) return rc;
    if(L!=32){ rsx::wipe(kek,32); return RSX_E_FORMAT; }
    return restore_with_kek(kek, 0, new_pw, npw_len, keymap_path);
}

void rsx_session_close(rsx_session *s){
    if(!s) return;
    rsx::unprotect_secret(s->kek, 32);
    rsx::wipe(s, sizeof *s);
    delete s;
}

rsx_stream *rsx_stream_encrypt_open(rsx_session *s, const char *out_path,
                                    const uint8_t *aad, size_t aad_len, int *err){
    if(!s||!s->open||!out_path||aad_len>RSX_MAX_AAD_LEN||(aad_len&&!aad)){ if(err)*err=RSX_E_PARAM; return nullptr; }
    auto *st = new (std::nothrow) rsx_stream();
    if(st) rsx::protect_secret(st->dek, 32);
    if(!st){ if(err)*err=RSX_E_NOMEM; return nullptr; }
    st->mode = rsx_stream::ENC;
    if(rsx::random_bytes(st->dek,32)!=0){ delete st; if(err)*err=RSX_E_RNG; return nullptr; }
    uint8_t wrap_nonce[12]; rsx::random_bytes(wrap_nonce,12);
    uint8_t wct[32], wtag[16];
    rsx::aead_chacha20_poly1305_encrypt(s->kek, wrap_nonce, (const uint8_t*)"RSX3DEK", 7, st->dek, 32, wct, wtag);
    auto hdr = build_hdr_body(wrap_nonce, wct, wtag, aad, aad_len);
    int rc = rsx::stream_encrypt_begin(&st->enc, st->dek, out_path, hdr.data(), hdr.size());
    if(rc){ rsx::wipe(st->dek,32); rsx::unprotect_secret(st->dek,32); delete st; if(err)*err=rc; return nullptr; }
    if(err)*err=RSX_OK;
    return st;
}

rsx_stream *rsx_stream_decrypt_open(rsx_session *s, const char *in_path,
                                    const uint8_t *aad, size_t aad_len, int *err){
    if(!s||!s->open||!in_path){ if(err)*err=RSX_E_PARAM; return nullptr; }
    auto *st = new (std::nothrow) rsx_stream();
    if(st) rsx::protect_secret(st->dek, 32);
    if(!st){ if(err)*err=RSX_E_NOMEM; return nullptr; }
    st->mode = rsx_stream::DEC;
    FILE *fp = fopen(in_path,"rb");
    if(!fp){ delete st; if(err)*err=RSX_E_IO; return nullptr; }
    char magic[4];
    if(fread(magic,1,4,fp)!=4 || memcmp(magic,"RSX3",4)!=0){ fclose(fp); delete st; if(err)*err=RSX_E_FORMAT; return nullptr; }
    std::vector<uint8_t> hdr;
    int urc = parse_and_unwrap(s, fp, aad, aad_len, st->dek, &hdr);
    fclose(fp);
    if(urc){ rsx::wipe(st->dek,32); rsx::unprotect_secret(st->dek,32); delete st; if(err)*err=urc; return nullptr; }
    int rc = rsx::stream_decrypt_begin(&st->dec, st->dek, in_path, hdr.data(), hdr.size());
    if(rc){ rsx::wipe(st->dek,32); rsx::unprotect_secret(st->dek,32); delete st; if(err)*err=rc; return nullptr; }
    if(err)*err=RSX_OK;
    return st;
}

int rsx_stream_write(rsx_stream *st, const uint8_t *buf, size_t len){
    if(!st||st->mode!=rsx_stream::ENC) return RSX_E_PARAM;
    return rsx::stream_encrypt_update(&st->enc, buf, len);
}
int rsx_stream_read(rsx_stream *st, uint8_t *buf, size_t len, size_t *got){
    if(!st||st->mode!=rsx_stream::DEC||!got) return RSX_E_PARAM;
    return rsx::stream_decrypt_update(&st->dec, buf, len, got);
}
int rsx_stream_final(rsx_stream *st){
    if(!st) return RSX_E_PARAM;
    int rc = (st->mode==rsx_stream::ENC) ? rsx::stream_encrypt_final(&st->enc)
                                         : rsx::stream_decrypt_final(&st->dec);
    rsx::wipe(st->dek,32); rsx::unprotect_secret(st->dek,32); delete st; return rc;
}
void rsx_stream_abort(rsx_stream *st){
    if(!st) return;
    if(st->mode==rsx_stream::ENC) rsx::stream_encrypt_abort(&st->enc);
    else rsx::stream_decrypt_abort(&st->dec);
    rsx::wipe(st->dek,32); rsx::unprotect_secret(st->dek,32); delete st;
}

int rsx_seal3(rsx_session *s, const uint8_t *aad, size_t aad_len,
              const uint8_t *pt, size_t pt_len, uint8_t **out, size_t *out_len){
    if(!s||!s->open||!out||!out_len) return RSX_E_PARAM;
    if(pt_len && !pt) return RSX_E_PARAM;
    if(aad_len>RSX_MAX_AAD_LEN || (aad_len && !aad)) return RSX_E_PARAM;
    if(pt_len > RSX_MAX_BLOB) return RSX_E_LIMIT;
    uint8_t dek[32];
    if(rsx::random_bytes(dek,32)!=0) return RSX_E_RNG;
    uint8_t wrap_nonce[12]; rsx::random_bytes(wrap_nonce,12);
    uint8_t wct[32], wtag[16];
    rsx::aead_chacha20_poly1305_encrypt(s->kek, wrap_nonce, (const uint8_t*)"RSX3DEK", 7, dek, 32, wct, wtag);
    auto hdr = build_hdr_body(wrap_nonce, wct, wtag, aad, aad_len);
    rsx::StreamEnc enc;
    int rc = rsx::stream_encrypt_begin_mem(&enc, dek, hdr.data(), hdr.size());
    if(rc){ rsx::wipe(dek,32); return rc; }
    if(pt_len){ rc = rsx::stream_encrypt_update(&enc, pt, pt_len); if(rc){ rsx::stream_encrypt_abort(&enc); rsx::wipe(dek,32); return rc; } }
    rc = rsx::stream_encrypt_final_mem(&enc, out, out_len);
    rsx::wipe(dek,32);
    return rc;
}

int rsx_open3(rsx_session *s, const uint8_t *aad, size_t aad_len,
              const uint8_t *blob, size_t blob_len, uint8_t **out, size_t *out_len){
    if(!s||!s->open||!blob||!out||!out_len) return RSX_E_PARAM;
    if(blob_len > RSX_MAX_BLOB) return RSX_E_LIMIT;
    if(aad_len && !aad) return RSX_E_PARAM;
    if(blob_len < 4+2+12+32+16+2+8+16) return RSX_E_FORMAT;
    if(memcmp(blob,"RSX3",4)!=0) return RSX_E_FORMAT;
    /* parse header from memory */
    size_t off=4;
    uint8_t ver=blob[off++], flags=blob[off++];
    if(ver!=RSX3_FORMAT_VER || !(flags&1)) return RSX_E_FORMAT; /* v1 (3) rejected */
    const uint8_t *wrap_nonce=blob+off; off+=12;
    const uint8_t *wct=blob+off; off+=32;
    const uint8_t *wtag=blob+off; off+=16;
    size_t ual = ((size_t)blob[off]<<8)|blob[off+1]; off+=2;
    if(off+ual+8+16 > blob_len) return RSX_E_FORMAT;
    const uint8_t *ua = blob+off; off+=ual;
    if(aad_len!=ual || (ual && !rsx::ct_eq(ua,aad,ual))) return RSX_E_FORMAT;
    uint8_t dek[32];
    if(rsx::aead_chacha20_poly1305_decrypt(s->kek, wrap_nonce, (const uint8_t*)"RSX3DEK", 7,
                                           wct, 32, wtag, dek)!=0)
        return RSX_E_AUTH;
    auto hdr = build_hdr_body(wrap_nonce, wct, wtag, ua, ual);
    rsx::StreamDec dec;
    int rc = rsx::stream_decrypt_begin_mem(&dec, dek, blob, blob_len, hdr.data(), hdr.size());
    if(rc){ rsx::wipe(dek,32); return rc; }
    std::vector<uint8_t> plain;
    uint8_t buf[65536];
    while(true){
        size_t got=0;
        rc = rsx::stream_decrypt_update(&dec, buf, sizeof buf, &got);
        if(rc){ rsx::stream_decrypt_abort(&dec); rsx::wipe(dek,32);
                if(!plain.empty()) rsx::wipe(plain.data(), plain.size()); return rc; }
        if(got) plain.insert(plain.end(), buf, buf+got);
        if(got==0 && dec.saw_final) break;
        if(got==0) break;
    }
    rsx::wipe(buf,sizeof buf);
    rc = rsx::stream_decrypt_final(&dec);
    rsx::wipe(dek,32);
    if(rc){ if(!plain.empty()) rsx::wipe(plain.data(), plain.size()); return rc; }
    *out_len = plain.size();
    *out = (uint8_t*)malloc(*out_len ? *out_len : 1);
    if(!*out) return RSX_E_NOMEM;
    if(*out_len) memcpy(*out, plain.data(), *out_len);
    if(!plain.empty()) rsx::wipe(plain.data(), plain.size());
    return RSX_OK;
}

/* B1 authenticated completion: plaintext goes to out_path.partial (O_EXCL, 0600) and
 * is renamed to out_path ONLY after the final chunk verified and EOF is clean.
 * Any failure or cancellation unlinks the partial file; nothing is ever marked complete. */
static int copy_cancelled(const volatile int *cancel){ return cancel && *cancel; }

int rsx_decrypt_file(rsx_session *s, const char *in_path, const char *out_path,
                     const uint8_t *aad, size_t aad_len, const volatile int *cancel){
    if(!s||!s->open||!in_path||!out_path||aad_len>RSX_MAX_AAD_LEN||(aad_len&&!aad)) return RSX_E_PARAM;
    int err=0;
    rsx_stream *st = rsx_stream_decrypt_open(s, in_path, aad, aad_len, &err);
    if(!st) return err;
    /* Round 4c M2: plaintext goes to an anonymous O_TMPFILE (nothing to leak after SIGKILL);
     * fallback .partial is O_EXCL|O_NOFOLLOW and stale ones are wiped first. */
    rsx::AtomicOut o;
    int rc = rsx::atomic_out_open(&o, out_path);
    if(rc){ rsx_stream_abort(st); return rc; }
    std::vector<uint8_t> buf(RSX_CHUNK_SIZE);
    for(;;){
        if(copy_cancelled(cancel)){ rc=RSX_E_CANCELLED; break; }
        size_t got=0;
        rc = rsx_stream_read(st, buf.data(), buf.size(), &got);
        if(rc) break;
        if(!got) break;
        size_t w=0;
        while(w<got){ ssize_t k=write(o.fd, buf.data()+w, got-w);
            if(k<0){ if(errno==EINTR) continue; rc=RSX_E_IO; break; } w+=(size_t)k; }
        if(rc) break;
    }
    rsx::wipe(buf.data(), buf.size());
    if(rc){ rsx_stream_abort(st); rsx::atomic_out_abort(&o); return rc; }
    rc = rsx_stream_final(st);   /* verifies final tag + clean EOF; frees st */
    if(rc){ rsx::atomic_out_abort(&o); return rc; }
    return rsx::atomic_out_commit(&o);   /* fsync, then linkat/renameat2-NOREPLACE */
}

/* L1: host-side generation pin at a host-chosen path (keep it OUTSIDE the port dir, e.g.
 * app config / OS keyring export). Same 29-byte KXGN record, MAC'd under the KEK.
 * Opens with min_gen = pinned gen, then raises the pin to the current gen. */
rsx_session *rsx_session_open_pinned(const uint8_t *password, size_t pw_len, const char *keymap_path,
                                     const char *pin_path, uint32_t *warn, int *err){
    if(!pin_path){ if(err)*err=RSX_E_PARAM; return nullptr; }
    uint32_t w=0;
    rsx_session *s = rsx_session_open_ex(password, pw_len, keymap_path, 0, &w, err);
    if(!s) return nullptr;
    uint64_t pin=0;
    int pr = read_rec_at(pin_path, s->kek, &pin);
    if(pr==1) w |= RSX_WARN_NO_PIN;
    else if(pr==2) w |= RSX_WARN_GEN_RECORD_BAD;
    else if(s->gen < pin) w |= RSX_WARN_ROLLBACK;
    if(pr!=0 || pin < s->gen) write_rec_at(pin_path, s->kek, s->gen);
    if(warn) *warn=w;
    return s;
}

int rsx_session_pin_update(rsx_session *s, const char *pin_path){
    if(!s||!s->open||!pin_path) return RSX_E_PARAM;
    uint64_t pin=0;
    if(read_rec_at(pin_path, s->kek, &pin)==0 && pin>=s->gen) return RSX_OK;  /* never lower */
    return write_rec_at(pin_path, s->kek, s->gen);
}

int rsx_encrypt_file(rsx_session *s, const char *in_path, const char *out_path,
                     const uint8_t *aad, size_t aad_len, const volatile int *cancel){
    if(!s||!s->open||!in_path||!out_path||aad_len>RSX_MAX_AAD_LEN||(aad_len&&!aad)) return RSX_E_PARAM;
    int in = open(in_path, O_RDONLY|O_CLOEXEC);
    if(in<0) return RSX_E_IO;
    int err=0;
    rsx_stream *st = rsx_stream_encrypt_open(s, out_path, aad, aad_len, &err);
    if(!st){ close(in); return err; }
    std::vector<uint8_t> buf(RSX_CHUNK_SIZE);
    int rc=RSX_OK;
    for(;;){
        if(copy_cancelled(cancel)){ rc=RSX_E_CANCELLED; break; }
        ssize_t k = read(in, buf.data(), buf.size());
        if(k<0){ if(errno==EINTR) continue; rc=RSX_E_IO; break; }
        if(k==0) break;
        rc = rsx_stream_write(st, buf.data(), (size_t)k);
        if(rc) break;
    }
    close(in);
    rsx::wipe(buf.data(), buf.size());
    if(rc){ rsx_stream_abort(st); return rc; }   /* abort unlinks out_path.partial */
    return rsx_stream_final(st);                  /* fsync + atomic rename */
}

int rsx_session_change_password(rsx_session *s, const uint8_t *new_pw, size_t new_pw_len,
                                const char *keymap_path){
    if(!s||!s->open||!new_pw||!keymap_path) return RSX_E_PARAM;
    if(s->gen==UINT64_MAX) return RSX_E_RANGE;
    std::string path = resolve_keymap_file(keymap_path);
    uint32_t t,m,p; default_params(&t,&m,&p);
    uint64_t next=s->gen+1, rec=0;
    if(read_gen_record(path, s->kek, &rec)==0 && rec>=next) next=rec+1;
    int rc = write_kxai(path.c_str(), new_pw, new_pw_len, s->kek, t, m, p, next, nullptr);
    if(rc) return rc;
    s->gen=next;
    return write_gen_record(path, s->kek, next);
}

int rsx_outer_wrap(rsx_session *s, const uint8_t *inner, size_t inner_len, uint8_t **out, size_t *out_len){
    if(!s||!s->open||!inner||!out||!out_len||inner_len<8) return RSX_E_PARAM;
    uint8_t salt[16]; if(rsx::random_bytes(salt,16)!=0) return RSX_E_RNG;
    uint8_t k[32];
    rsx::hkdf_sha256(s->kek,32, salt,16, (const uint8_t*)"RSXO v1",7, k,32);
    uint8_t *o=(uint8_t*)malloc(4+1+16+inner_len); if(!o){ rsx::wipe(k,32); return RSX_E_NOMEM; }
    memcpy(o,"RSXO",4); o[4]=1; memcpy(o+5,salt,16);
    memcpy(o+21,inner,inner_len);
    rsx::feistel_encrypt(k, o+21, inner_len);
    rsx::wipe(k,32); rsx::wipe(salt,16);
    *out=o; *out_len=21+inner_len; return RSX_OK;
}
int rsx_outer_unwrap(rsx_session *s, const uint8_t *blob, size_t blob_len, uint8_t **out, size_t *out_len){
    if(!s||!s->open||!blob||!out||!out_len) return RSX_E_PARAM;
    if(blob_len<21+8 || memcmp(blob,"RSXO",4)!=0 || blob[4]!=1) return RSX_E_FORMAT;
    uint8_t k[32];
    rsx::hkdf_sha256(s->kek,32, blob+5,16, (const uint8_t*)"RSXO v1",7, k,32);
    size_t il=blob_len-21;
    uint8_t *o=(uint8_t*)malloc(il); if(!o){ rsx::wipe(k,32); return RSX_E_NOMEM; }
    memcpy(o,blob+21,il);
    rsx::feistel_decrypt(k, o, il);
    rsx::wipe(k,32);
    *out=o; *out_len=il; return RSX_OK;
}

} // extern C
