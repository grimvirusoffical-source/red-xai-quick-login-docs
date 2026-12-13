/* Embedded CPython host for JF's unmodified red-X QR encoder (app target only). Plain C types only. */
#ifndef RSXM_PYHOST_H
#define RSXM_PYHOST_H
#include <stddef.h>
#include <stdint.h>
#ifdef __cplusplus
extern "C" {
#endif
/* home = <bundle>/python. paths = module search paths (stdlib, lib-dynload, site-packages, app).
 * Returns 0 on success; on failure writes a message into err. Safe to call more than once. */
int  rsxm_py_init(const char *home, const char *const *paths, int npaths, char *err, size_t errcap);
/* Calls rsx_qr_bridge.encode_qr(sealed) -> PNG bytes. *out is malloc'd; free with rsxm_py_free. */
int  rsxm_py_encode_qr(const uint8_t *sealed, size_t n, uint8_t **out, size_t *outlen, char *err, size_t errcap);
/* rsx_qr_bridge.call(name, json) -> JSON string. *out is malloc'd (NUL-terminated); free with rsxm_py_free. */
int  rsxm_py_call_json(const char *name, const char *json, char **out, char *err, size_t errcap);
/* rsx_qr_bridge.warm_up() -> version string (diagnostics). */
int  rsxm_py_warm_up(char *out, size_t cap);
void rsxm_py_free(void *p);
#ifdef __cplusplus
}
#endif
#endif
