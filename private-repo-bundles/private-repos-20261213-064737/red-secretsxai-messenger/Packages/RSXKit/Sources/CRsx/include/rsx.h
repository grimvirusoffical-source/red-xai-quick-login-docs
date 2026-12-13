/* librsx — Red-SecretsXAI crypto core. Stable C ABI v2 — FROZEN 2026-10-19 (minor 2.1: encrypt_file/decrypt_file). */
#ifndef RSX_H
#define RSX_H
#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

#define RSX_ABI_MINOR   13  /* 2.13 Ed25519, SHA-512, SHA-1/HMAC-SHA1/HOTP/TOTP, PHC; 2.12 hw strength + Argon2 mem cap; 2.1 file+cancel; 2.2 KXAI v3 gens/backup; 2.3 Shamir RSXS; 2.4 no-replace outputs, gen pin; 2.5 RSXC bands/caps; 2.6 read-only open + rsx-recover; 2.7 RSXA archive (D1-D4); 2.8 ARX-Feistel outer (B7); 2.9 HW-bound KEK (B8); 2.10 duress slots (B9); 2.11 visual key ratchet (B10) */
#define RSX_ABI_VERSION 2  /* v2: RSX3 format v2 (ver=4), KXAI v2, change_password */
#define RSX_OK 0
#define RSX_E_AUTH      -1
#define RSX_E_FORMAT    -2
#define RSX_E_PARAM     -3
#define RSX_E_NOMEM     -4
#define RSX_E_IO        -5
#define RSX_E_RANGE     -6
#define RSX_E_RNG       -7
#define RSX_E_INTERNAL  -99

#define RSX_SHA256_LEN 32
#define RSX_KEY_LEN 32
#define RSX_NONCE12_LEN 12
#define RSX_TAG16_LEN 16
#define RSX_TAG32_LEN 32
#define RSX_SALT16_LEN 16
#define RSX_CHUNK_SIZE (64u * 1024u)

#define RSX_ARGON2_M_DEFAULT (256u * 1024u)
#define RSX_ARGON2_T_DEFAULT 3u
#define RSX_ARGON2_P_DEFAULT 4u
#define RSX_ARGON2_M_MAX     (2u * 1024u * 1024u)  /* hard ceiling; needs rsx_argon2_set_mem_cap opt-in */
#define RSX_ARGON2_M_ACCEPT  (1u * 1024u * 1024u)  /* default accept cap (1 GiB) for headers */
#define RSX_ARGON2_T_MAX     10u
#define RSX_ARGON2_P_MAX     16u

/* B1 parser caps (DoS guards; do not change v1 wire layouts) */
#define RSX_MAX_AAD_LEN      65535u
#define RSX_MAX_BLOB         (4ull * 1024ull * 1024ull * 1024ull) /* 4 GiB */
#define RSX_MAX_CHUNKS       (1u << 24)  /* counter space before last-flag bit */
#define RSX_E_LIMIT          -8          /* exceeded parser/resource limit */
#define RSX_E_CANCELLED      -9          /* caller set cancel flag; partial output removed */
#define RSX_E_MISMATCH       -10         /* backup unlocks but holds a different KEK */
#define RSX_E_ECC            -11         /* reserved: uncorrectable error-correction failure (used by the separate image library) */
#define RSX_E_EXISTS         -12         /* output target already exists; never replaced */
#define RSX_E_DOWNGRADE      -13         /* container lacks capabilities the caller requires */
#define RSX_E_HW             -14         /* hardware-bound keymap requires a machine token */
#define RSX_E_UNSUPPORTED    -15         /* operation not available on this platform/build (e.g. folder/drive mode on Windows) */
/* Reserved range -101..-110: owned by the separate image library (rsxi_*). librsx never
 * returns these. Assigned so far: -101 OVER_CEILING, -102 NEEDS_ZLIB, -103 NOHEADER,
 * -104 UNSUPPORTED; -105..-110 are unassigned and held for the image library. */

/* B3 session-open warnings (bit flags; session still opens) */
#define RSX_WARN_ROLLBACK        0x1u  /* keymap generation < recorded/pinned generation */
#define RSX_WARN_NO_GEN_RECORD   0x2u  /* <keymap>.gen missing (first open, or deleted) */
#define RSX_WARN_GEN_RECORD_BAD  0x4u  /* <keymap>.gen corrupt / MAC fail */
#define RSX_WARN_LEGACY_KEYMAP   0x8u  /* KXAI v1/v2 (no generation); rewritten as v3 on next write */
#define RSX_WARN_NO_PIN          0x10u /* host pin file missing (first pinned open) */
#define RSX_WARN_HW_BOUND        0x20u /* keymap is hardware-bound (KXAI v4); recovery needed if machine lost */
#define RSX_WARN_NO_DUMP_GUARD   0x100u /* PR_SET_DUMPABLE/mlock/MADV_DONTDUMP failed, or opted out via RSX_ALLOW_COREDUMP=1 */
#define RSX_WARN_HW_WEAK         0x40u /* hw token from public machine-id fallback (NON-SECRET; binding only) */
#define RSX_WARN_HW_BINDING_ONLY 0x80u /* hw token is a user-readable file: binding only, NOT copy protection */

uint32_t rsx_abi_version(void);
void rsx_wipe(void *p, size_t n);
int  rsx_ct_eq(const void *a, const void *b, size_t n);
int  rsx_random(void *buf, size_t n);

void rsx_sha256(const uint8_t *msg, size_t len, uint8_t out[32]);
void rsx_hmac_sha256(const uint8_t *key, size_t klen,
                     const uint8_t *msg, size_t mlen, uint8_t out[32]);
int  rsx_hkdf_sha256(const uint8_t *ikm, size_t ikm_len,
                     const uint8_t *salt, size_t salt_len,
                     const uint8_t *info, size_t info_len,
                     uint8_t *out, size_t out_len);
int  rsx_pbkdf2_sha256(const uint8_t *pw, size_t pw_len,
                       const uint8_t *salt, size_t salt_len,
                       uint32_t iters, uint8_t *out, size_t out_len);
int  rsx_blake2b(const uint8_t *msg, size_t len,
                 const uint8_t *key, size_t key_len,
                 uint8_t *out, size_t out_len);
int  rsx_argon2id(const uint8_t *pw, size_t pw_len,
                  const uint8_t *salt, size_t salt_len,
                  uint32_t t, uint32_t m_kib, uint32_t p,
                  uint8_t *out, size_t out_len);
int  rsx_argon2id_ext(const uint8_t *pw, size_t pw_len,
                      const uint8_t *salt, size_t salt_len,
                      const uint8_t *secret, size_t secret_len,
                      const uint8_t *ad, size_t ad_len,
                      uint32_t t, uint32_t m_kib, uint32_t p,
                      uint8_t *out, size_t out_len);

void rsx_chacha20(const uint8_t key[32], const uint8_t nonce[12],
                  uint32_t counter, const uint8_t *in, uint8_t *out, size_t len);
int  rsx_aead_encrypt(const uint8_t key[32], const uint8_t nonce[12],
                      const uint8_t *aad, size_t aad_len,
                      const uint8_t *pt, size_t pt_len,
                      uint8_t *ct, uint8_t tag[16]);
int  rsx_aead_decrypt(const uint8_t key[32], const uint8_t nonce[12],
                      const uint8_t *aad, size_t aad_len,
                      const uint8_t *ct, size_t ct_len,
                      const uint8_t tag[16], uint8_t *pt);

typedef struct rsx_session rsx_session;
typedef struct rsx_stream  rsx_stream;
typedef struct rsx_ratchet rsx_ratchet;

/* Session keymap file: KXAI (see docs/spec/). Path may be a file or a
 * .red-xai-port directory (opens keymap.rsx / session.kxai inside). */
rsx_session *rsx_session_open(const uint8_t *password, size_t pw_len,
                              const char *keymap_path, int *err);
void rsx_session_close(rsx_session *s);
/* B3 (ABI 2.2). min_gen: host-pinned last-seen generation (0 = none). warn: RSX_WARN_* bits. */
rsx_session *rsx_session_open_ex(const uint8_t *password, size_t pw_len, const char *keymap_path,
                                 uint64_t min_gen, uint32_t *warn, int *err);
int  rsx_session_generation(const rsx_session *s, uint64_t *gen);
/* B6 (ABI 2.6): read-only unlock for recovery: never creates or writes anything. */
/* B8: platform-sealed 32-byte hw token (provider chain). KXAI v4 unchanged.
 * Prefer TPM / Keychain / DPAPI / 0600 file; machine-id is last and sets RSX_WARN_HW_WEAK. */
#define RSX_HW_FLAG_WEAK    0x1u
#define RSX_HW_FLAG_SEALED  0x2u
#define RSX_HW_FLAG_TPM     0x4u
#define RSX_HW_FLAG_BINDING 0x8u   /* plain 0600 file: any same-user process can copy it */
/* Provider strength for UI: never claim copy protection below RSX_HW_STRENGTH_OS_SEALED. */
#define RSX_HW_STRENGTH_NONE       0  /* no token obtained yet */
#define RSX_HW_STRENGTH_WEAK       1  /* public machine-id: binding only, not secret */
#define RSX_HW_STRENGTH_BINDING    2  /* linux-file 0600: secret but copyable by same user/root */
#define RSX_HW_STRENGTH_OS_SEALED  3  /* Keychain ThisDeviceOnly / DPAPI user scope */
#define RSX_HW_STRENGTH_HARDWARE   4  /* TPM-held */
int  rsx_hw_provider_strength(void);
int  rsx_hw_token(uint8_t out[32]);
int  rsx_hw_token_ex(uint8_t out[32], uint32_t *flags);
const char *rsx_hw_provider_name(void); /* name of provider that satisfied the last get */
/* Create/open hardware-bound keymap (KXAI v4). hw_token may be NULL → use provider chain.
 * Losing the machine requires the recovery key (RSX1 recovery.rsx, not hw-bound). */
rsx_session *rsx_session_create_hw(const uint8_t *password, size_t pw_len, const char *keymap_path,
                                   const uint8_t hw_token[32] /*nullable*/, uint32_t *warn, int *err);
rsx_session *rsx_session_open_hw(const uint8_t *password, size_t pw_len, const char *keymap_path,
                                 const uint8_t hw_token[32] /*nullable*/, uint64_t min_gen,
                                 uint32_t *warn, int *err);
rsx_session *rsx_session_open_readonly(const uint8_t *password, size_t pw_len,
                                       const char *keymap_path, uint32_t *warn, int *err);
/* L1 (ABI 2.4): host gen pin at a host-chosen path OUTSIDE the port dir. Detects rollback of
 * keymap+.gen together as long as the pin file is not rolled back too. */
rsx_session *rsx_session_open_pinned(const uint8_t *password, size_t pw_len, const char *keymap_path,
                                     const char *pin_path, uint32_t *warn, int *err);
int  rsx_session_pin_update(rsx_session *s, const char *pin_path);
int  rsx_keymap_backup(rsx_session *s, const uint8_t *backup_pw, size_t bpw_len, const char *backup_path);
int  rsx_keymap_verify_backup(rsx_session *s, const uint8_t *backup_pw, size_t bpw_len,
                              const char *backup_path, uint64_t *backup_gen);
int  rsx_keymap_restore(const uint8_t *backup_pw, size_t bpw_len, const char *backup_path,
                        const uint8_t *new_pw, size_t npw_len, const char *keymap_path);
/* Rewrap KEK under a new password. Always fresh random salt + nonce (KXAI v2). */
int  rsx_session_change_password(rsx_session *s, const uint8_t *new_pw, size_t new_pw_len,
                                 const char *keymap_path);

rsx_stream *rsx_stream_encrypt_open(rsx_session *s, const char *out_path,
                                    const uint8_t *aad, size_t aad_len, int *err);
rsx_stream *rsx_stream_decrypt_open(rsx_session *s, const char *in_path,
                                    const uint8_t *aad, size_t aad_len, int *err);
int  rsx_stream_write(rsx_stream *st, const uint8_t *buf, size_t len);
int  rsx_stream_read(rsx_stream *st, uint8_t *buf, size_t len, size_t *got);
int  rsx_stream_final(rsx_stream *st);
void rsx_stream_abort(rsx_stream *st);

/* In-memory RSX3 (no temp files). out from rsx_free. */
int  rsx_seal3(rsx_session *s, const uint8_t *aad, size_t aad_len,
               const uint8_t *pt, size_t pt_len, uint8_t **out, size_t *out_len);
int  rsx_open3(rsx_session *s, const uint8_t *aad, size_t aad_len,
               const uint8_t *blob, size_t blob_len, uint8_t **out, size_t *out_len);

/* Legacy RSX1 / RSX2 whole-blob open (PBKDF2). */
int  rsx_open1(const uint8_t *password, size_t pw_len,
               const uint8_t *blob, size_t blob_len,
               uint8_t **out, size_t *out_len);
int  rsx_open2(const uint8_t *password, size_t pw_len,
               const uint8_t *server_key /*32*/,
               const uint8_t *blob, size_t blob_len,
               uint8_t **out, size_t *out_len);
void rsx_free(void *p);

/* B5 (ABI 2.5): RSXC v1 capability container + size bands. Layout: docs/spec/. */
#define RSX_BAND_COUNT   10u
#define RSX_BAND_AUTO    (-1)   /* smallest band that fits */
#define RSX_BAND_NONE    (-2)   /* unpadded (length visible) */
#define RSX_CAP_PADDED   0x0001u
#define RSX_CAP_RSX3V2   0x0002u
#define RSX_CAP_OUTER    0x0004u  /* B7: ARX-Feistel over inner AEAD blob; RSXC ver 2 */
uint64_t rsx_band_plaintext(uint32_t band);           /* inner framed plaintext bytes */
uint64_t rsx_band_capacity(uint32_t band);            /* max user data bytes */
uint64_t rsx_band_total_size(uint32_t band, size_t user_aad_len); /* exact container bytes */
int  rsx_band_for_len(size_t data_len);
int  rsx_sealc(rsx_session *s, const uint8_t *aad, size_t aad_len, const uint8_t *data, size_t len,
               int band, uint8_t **out, size_t *out_len);
int  rsx_openc(rsx_session *s, const uint8_t *aad, size_t aad_len, const uint8_t *blob, size_t blob_len,
               uint32_t required_caps, uint8_t **out, size_t *out_len, uint32_t *caps_out);
/* Unauthenticated header hint for UI only. */
int  rsx_peekc(const uint8_t *blob, size_t blob_len, uint32_t *ver, uint32_t *band, uint32_t *caps);
/* B7: wrap/unwrap an AEAD blob under K_outer = HKDF(KEK, salt, "RSXO v1"). salt is 16 random bytes.
 * The Feistel cannot weaken the inner AEAD (it is keyed independently and applied outside). */
int  rsx_outer_wrap(rsx_session *s, const uint8_t *inner, size_t inner_len, uint8_t **out, size_t *out_len);
/* B9: duress/decoy multi-slot (no magic). Size = band total. See docs/spec/. */
uint64_t rsx_duress_size(uint32_t band, uint32_t n_slots);
int  rsx_duress_seal(const uint8_t *const *passwords, const size_t *pw_lens,
                    const uint8_t *const *plains, const size_t *plain_lens,
                    uint32_t n_keys, uint32_t n_slots, uint32_t band,
                    uint8_t **out, size_t *out_len);
/* B10: forward-secure ratchet for image series (internal state). */
rsx_ratchet *rsx_ratchet_create(const uint8_t master[32], const uint8_t salt[16] /*nullable*/, int *err);
void rsx_ratchet_close(rsx_ratchet *r);
int  rsx_ratchet_index(const rsx_ratchet *r, uint64_t *index);
int  rsx_ratchet_next(rsx_ratchet *r, uint8_t mk[32]);
int  rsx_ratchet_seal(rsx_ratchet *r, const uint8_t *aad, size_t aad_len,
                     const uint8_t *pt, size_t pt_len, uint8_t **out, size_t *out_len);
int  rsx_ratchet_open(rsx_ratchet *r, const uint8_t *aad, size_t aad_len,
                     const uint8_t *blob, size_t blob_len, uint8_t **out, size_t *out_len);
int  rsx_duress_open(const uint8_t *password, size_t pw_len,
                    const uint8_t *blob, size_t blob_len, uint32_t n_slots,
                    uint8_t **out, size_t *out_len);
int  rsx_outer_unwrap(rsx_session *s, const uint8_t *blob, size_t blob_len, uint8_t **out, size_t *out_len);

/* D1-D4 (ABI 2.7): RSXA v1 streaming archive. Layout in docs/spec/.
 * Metadata (paths, modes, sizes, mtimes) is inside the RSX3 ciphertext.
 * AAD prefix "RSXA1" prevents swapping archives with plain RSX3 files. */
typedef void (*rsx_progress_cb)(uint64_t bytes_done, uint64_t bytes_total_or_zero, void *user_data);
#define RSX_ARCH_COMPRESS        0x01u  /* LZ before encryption (skipped for already-compressed types) */
#define RSX_ARCH_ALLOW_SYMLINKS  0x02u  /* extract: allow relative symlinks (still refuse abs/..) */
#define RSX_ARCH_ALLOW_SETUID    0x04u  /* extract: keep setuid/setgid/sticky bits */
#define RSX_ARCH_WRITE_DEVICE    0x08u  /* decrypt_drive: write to a block device (needs confirm name) */
#define RSX_PREVIEW_REJECTED 0xFFu
#define RSX_PREVIEW_MAX_CAP  (1u<<20)  /* caller contract: entries[cap], cap<=this; aad_len<=RSX_MAX_AAD_LEN-5 */
typedef struct rsx_preview_entry {
    char     path[4096];
    uint8_t  type;       /* 0=file 1=dir 2=symlink 3=raw, RSX_PREVIEW_REJECTED=unsafe path (extract would refuse; path blanked) */
    uint32_t mode;
    uint64_t size;
    uint64_t mtime;
} rsx_preview_entry;
typedef struct rsx_diag_report {
    int      code;
    uint64_t entries, files, dirs, symlinks, total_bytes;
    char     message[128];  /* no host paths, no secrets */
} rsx_diag_report;
/* List archive contents without writing files or returning file data. */
int  rsx_archive_preview(rsx_session *s, const char *archive_path,
                         const uint8_t *aad, size_t aad_len,
                         rsx_preview_entry *entries, size_t cap, size_t *count,
                         rsx_diag_report *diag);
int  rsx_encrypt_folder(rsx_session *s, const char *src_dir, const char *out_path,
                        const uint8_t *aad, size_t aad_len, uint32_t flags,
                        rsx_progress_cb progress, void *progress_ud, const volatile int *cancel);
int  rsx_decrypt_folder(rsx_session *s, const char *archive_path, const char *dest_dir,
                        const uint8_t *aad, size_t aad_len, uint32_t flags,
                        rsx_progress_cb progress, void *progress_ud, const volatile int *cancel);
/* Source is opened O_RDONLY. Writing to a block device requires RSX_ARCH_WRITE_DEVICE
 * AND confirm_device_name equal to dest_path (typed confirmation). Without that flag,
 * dest_path is a regular image file. */
int  rsx_encrypt_drive(rsx_session *s, const char *device_or_image, const char *out_path,
                       const uint8_t *aad, size_t aad_len, uint32_t flags,
                       rsx_progress_cb progress, void *progress_ud, const volatile int *cancel);
int  rsx_decrypt_drive(rsx_session *s, const char *archive_path, const char *dest_path,
                       const uint8_t *aad, size_t aad_len, uint32_t flags,
                       const char *confirm_device_name,
                       rsx_progress_cb progress, void *progress_ud, const volatile int *cancel);

/* B4 (ABI 2.3): Shamir k-of-n over GF(2^8), RSXS v1 share cards (33+L bytes; 65 for a port key).
 * Layout in docs/spec/. combine verifies an authenticated check -> RSX_E_AUTH on
 * wrong/mixed/forged shares; RSX_E_RANGE if fewer than k. */
int  rsx_shamir_share_len(size_t secret_len);
int  rsx_shamir_split(const uint8_t *secret, size_t secret_len, uint32_t k, uint32_t n, uint8_t *shares_out);
int  rsx_shamir_combine(const uint8_t *const *shares, size_t count, size_t share_len,
                        uint8_t *secret_out, size_t secret_cap, size_t *secret_len);
int  rsx_session_split(rsx_session *s, uint32_t k, uint32_t n, uint8_t *shares_out);
int  rsx_keymap_restore_shares(const uint8_t *const *shares, size_t count,
                               const uint8_t *new_pw, size_t npw_len, const char *keymap_path);

/* B1 (ABI 2.1): whole-file RSX3 with authenticated completion and cancellation.
 * Output is written to out_path.partial and atomically renamed only after full
 * authentication (final chunk + clean EOF). On error/cancel the partial is unlinked.
 * cancel may be NULL; set *cancel=1 from another thread to stop (RSX_E_CANCELLED). */
int  rsx_encrypt_file(rsx_session *s, const char *in_path, const char *out_path,
                      const uint8_t *aad, size_t aad_len, const volatile int *cancel);
int  rsx_decrypt_file(rsx_session *s, const char *in_path, const char *out_path,
                      const uint8_t *aad, size_t aad_len, const volatile int *cancel);

/* Argon2 memory accept cap (process-wide). Default RSX_ARGON2_M_ACCEPT; raise up to
 * RSX_ARGON2_M_MAX only as an explicit opt-in. Headers above the cap, or above
 * MemAvailable, are refused with RSX_E_RANGE before any allocation. */
int      rsx_argon2_set_mem_cap(uint32_t m_kib);
uint32_t rsx_argon2_mem_cap(void);

/* ABI 2.13: additional primitives, all implemented in-tree (no third-party crypto).
 * Ed25519 is RFC 8032 (priv = seed || pub, 64 bytes); verify is strict (S < L,
 * canonical A) and returns RSX_OK or RSX_E_AUTH. */
void rsx_sha512(const uint8_t *msg, size_t len, uint8_t out[64]);
void rsx_sha1(const uint8_t *msg, size_t len, uint8_t out[20]);   /* HOTP/TOTP only */
void rsx_hmac_sha1(const uint8_t *key, size_t klen, const uint8_t *msg, size_t mlen, uint8_t out[20]);
int  rsx_ed25519_seed_keypair(const uint8_t seed[32], uint8_t pub[32], uint8_t priv[64]);
int  rsx_ed25519_keypair(uint8_t pub[32], uint8_t priv[64]);
int  rsx_ed25519_sign(const uint8_t priv[64], const uint8_t *msg, size_t len, uint8_t sig[64]);
int  rsx_ed25519_verify(const uint8_t pub[32], const uint8_t *msg, size_t len, const uint8_t sig[64]);
/* RFC 4226 / RFC 6238 (HMAC-SHA1). digits 6..8; T = floor((unix - t0) / step).
 * verify accepts +/- skew steps (skew <= 10): RSX_OK or RSX_E_AUTH. */
int  rsx_hotp(const uint8_t *key, size_t klen, uint64_t counter, uint32_t digits, uint32_t *code);
int  rsx_totp(const uint8_t *key, size_t klen, int64_t unix_time, int64_t t0, int64_t step,
              uint32_t digits, uint32_t *code);
int  rsx_totp_verify(const uint8_t *key, size_t klen, uint32_t code, int64_t unix_time, int64_t t0,
                     int64_t step, uint32_t digits, uint32_t skew);
/* Argon2id PHC strings: $argon2id$v=19$m=..,t=..,p=..$salt$hash (strict; see docs/spec/primitives.md).
 * encode writes a NUL-terminated string (cap includes the NUL). */
int  rsx_phc_encode(uint32_t t, uint32_t m_kib, uint32_t p, const uint8_t *salt, size_t salt_len,
                    const uint8_t *hash, size_t hash_len, char *out, size_t cap, size_t *out_len);
int  rsx_phc_parse(const char *str, size_t len, uint32_t *t, uint32_t *m_kib, uint32_t *p,
                   uint8_t *salt, size_t salt_cap, size_t *salt_len,
                   uint8_t *hash, size_t hash_cap, size_t *hash_len);
int  rsx_phc_hash_password(const uint8_t *pw, size_t pw_len, uint32_t t, uint32_t m_kib, uint32_t p,
                           char *out, size_t cap, size_t *out_len);
int  rsx_phc_verify_password(const uint8_t *pw, size_t pw_len, const char *phc, size_t phc_len);

#ifdef __cplusplus
}
#endif
#endif
