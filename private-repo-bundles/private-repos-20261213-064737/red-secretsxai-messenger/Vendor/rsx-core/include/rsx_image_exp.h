/* librsx image layer, EXPERIMENTAL (v0.3 A4). NOT part of the frozen ABI v1 (rsx.h).
 * Built as a separate library (librsx_image) so librsx's v1 export set is unchanged.
 * These are candidate v1.x additions; names/signatures may still change. */
#ifndef RSX_IMAGE_EXP_H
#define RSX_IMAGE_EXP_H
#include <stddef.h>
#include <stdint.h>
#ifdef __cplusplus
extern "C" {
#endif
#if defined(__GNUC__)
#pragma GCC visibility push(default)
#endif
#define RSXI_ABI_VERSION 1
#define RSXI_EXP_VERSION RSXI_ABI_VERSION
/* Return codes: rsx.h values (0 OK, -2 FORMAT, -3 PARAM, -4 NOMEM, -6 RANGE, -8 LIMIT, -99 INTERNAL)
 * plus RSX_E_ECC (-11): Reed-Solomon data uncorrectable. */
#ifndef RSX_E_ECC
#define RSX_E_ECC -11
#endif
/* Image-layer error codes (proposed range -101..-110, outside rsx.h's -1..-14 and -99). */
#define RSXI_E_OVER_CEILING  -101   /* compressed image data does not fit its fixed IDAT ceiling */
#define RSXI_E_NEEDS_ZLIB    -102   /* band-carrier PNG write needs a build with RSX_IMAGE_ZLIB=ON */
#define RSXI_E_NOHEADER      -103   /* decoder: no visual header found */
#define RSXI_E_UNSUPPORTED   -104   /* decoder: visual flags not supported by this build */

/* Resource caps enforced by every entry point (bounds checks). */
#define RSXI_MAX_DIM     20000u          /* image / field side, pixels */
#define RSXI_MAX_PIXELS  80000000ull     /* image / field area */
#define RSXI_MAX_PAYLOAD (256u * 1024u * 1024u) /* RS payload bytes */
uint32_t rsxi_abi_version(void);
uint32_t rsxi_exp_version(void);  /* alias of rsxi_abi_version (deprecated) */
void rsxi_free(void *p);

int rsxi_rs_coded_len(size_t length, int nsym, size_t *out);
int rsxi_rs_encode(const uint8_t *data, size_t len, int nsym, uint8_t **out, size_t *out_len);
int rsxi_rs_decode(const uint8_t *coded, size_t clen, size_t length, int nsym,
                   const size_t *erasures, size_t nerase,
                   uint8_t **out, size_t *fixed);

int rsxi_keystream(const uint8_t key[32], size_t n, uint8_t *out);
int rsxi_visual_key(const uint8_t seed[16], uint8_t out[32]);
int rsxi_keyed_stream(const uint8_t kvis[32], const char *label, size_t n, uint8_t *out);

int rsxi_bytes_to_syms(const uint8_t *d, size_t n, int bits, int32_t **out, size_t *nsyms);
int rsxi_syms_to_bytes(const int32_t *lv, size_t nlv, int bits, size_t nbytes, uint8_t *out);

/* Keyed layout: arrays allocated by the library, free with rsxi_free. */
typedef struct {
    int32_t S, m, bits, L; size_t npilot, ndata, nfill, n;
    int64_t *pilots, *data, *fill; int32_t *pilot_lv; float *base; double sigma;
    uint8_t *digit, *stroke, *dx, *dy, *inten;
} rsxi_layout;
int  rsxi_layout_make(const uint8_t kvis[32], int S, int m, int bits, size_t nsyms,
                      size_t hdr_modules, float hb, rsxi_layout *out);
void rsxi_layout_free(rsxi_layout *l);

/* v2.2 (format VERSION 3) layout: rsxi_layout + flags, skeleton cells/levels, keyed polarity. */
typedef struct {
    rsxi_layout base_layout;
    int32_t flags; size_t nskel;
    int64_t *skel; int32_t *skel_lv; uint8_t *flip;   /* flip has n entries */
} rsxi_layout3;
int  rsxi_layout3_make(const uint8_t kvis[32], int S, int m, int bits, size_t nsyms,
                       size_t hdr_modules, float hb, int flags, rsxi_layout3 *out);
void rsxi_layout3_free(rsxi_layout3 *l);
/* chromatic parity layout: K check cells, neighbors K*4 (-1 = unused), polarity K. Free with rsxi_free. */
int  rsxi_chroma_layout(const uint8_t kvis[32], size_t N, const int64_t *exclude, size_t nex,
                        int32_t **indices, int32_t **neighbors, float **polarity, size_t *K);

uint32_t rsxi_crc32(const uint8_t *p, size_t n);
uint32_t rsxi_adler32(const uint8_t *p, size_t n);
int rsxi_png_write_stored(const uint8_t *rgb, uint32_t w, uint32_t h, uint8_t **out, size_t *out_len);
int rsxi_png_read_rgb(const uint8_t *png, size_t n, uint32_t *w, uint32_t *h, uint8_t **rgb);

/* Renderer primitives (float32, numpy-compatible). Output buffers are caller-allocated. */
int rsxi_gauss_kernel(double sigma, float *out, size_t cap, size_t *n);
int rsxi_blur(const float *in, int h, int w, double sigma, float *out);
int rsxi_tile(const float *vals, int S, int m, float *out);              /* out: (S*m)^2 */
int rsxi_gloss(int h, int w, float *out);
int rsxi_portable_exp(const float *in, size_t n, float *out);   /* bit-identical to portable_exp.py */
int rsxi_gloss_portable(int h, int w, float *out);
int rsxi_offsets(const int32_t *lv, size_t n, int L, float A, float *out);
int rsxi_det_uniform(const uint8_t key[32], const char *label, size_t n, float amp, float *out);
int rsxi_resize_lanczos_f(const float *in, int w, int h, int ow, int oh, float *out);
int rsxi_resize_nearest_u8(const uint8_t *in, int w, int h, int ow, int oh, uint8_t *out);
/* glyph atlas (10,2,4,4,g,g) float32 -> out must hold 320*g*g floats */
int rsxi_glyph_atlas(int g, int supersample, float *out);
/* chaff PRNG: arrays of length N */
int rsxi_chaff_layout(const uint8_t kvis[32], size_t N, int32_t *digit, int32_t *stroke,
                      int32_t *dx, int32_t *dy, int32_t *inten, float *polarity);
#if defined(__GNUC__)
/* Decoder (FROZEN v2.2 reference decode path). 0 = ok (*out via rsxi_free), -2 unreadable PNG, -11 ECC/validation failure,
 * RSXI_E_NOHEADER, RSXI_E_UNSUPPORTED (F_CHROMA with F_PYR/F_OPS), -2 bad PNG, -3 params, -8 limits. */
int rsxi_decode_image(const uint8_t *png, size_t n, uint8_t **out, size_t *outlen);
int rsxi_decode_rgb(const uint8_t *rgb, uint32_t w, uint32_t h, uint8_t **out, size_t *outlen);
/* Fixed-size carrier PNG writer (reference _image._to_png: Sub filter, zlib level 6, padding inside the deflate
 * stream to the per-band IDAT ceiling). With RSX_IMAGE_ZLIB=OFF the body is stored deflate blocks, padded to the
 * same ceiling for non-band sizes; band carriers return RSXI_E_NEEDS_ZLIB there (stored data can never fit a
 * compressed-size band ceiling). RSXI_E_OVER_CEILING = data does not fit. rsxi_png_zlib_enabled() reports the mode;
 * rsxi_strerror(code) returns a static message for any code. */
int rsxi_png_write_padded(const uint8_t *rgb, uint32_t w, uint32_t h, int carrier, uint8_t **out, size_t *out_len);
uint64_t rsxi_idat_ceiling(uint32_t w, uint32_t h, int carrier);
int rsxi_png_zlib_enabled(void);
const char *rsxi_strerror(int code);
#pragma GCC visibility pop
#endif
#ifdef __cplusplus
}
#endif
#endif
