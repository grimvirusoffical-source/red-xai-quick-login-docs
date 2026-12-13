/* Host test for Native/PyHost: init with explicit paths, run JF's encoder via the bridge, check PNG. */
#include "../../Native/PyHost/PyHost.h"
#include <stdio.h>
#include <string.h>
#include <stdlib.h>
int main(int argc, char **argv) {
    if (argc < 3) { fprintf(stderr, "usage: home path...\n"); return 2; }
    char err[1024] = {0};
    int rc = rsxm_py_init(argv[1], (const char *const *)&argv[2], argc - 2, err, sizeof err);
    if (rc) { fprintf(stderr, "init rc=%d: %s\n", rc, err); return 1; }
    char v[256]; rsxm_py_warm_up(v, sizeof v); printf("warm_up: %s\n", v);
    uint8_t sealed[600]; for (int i = 0; i < 600; i++) sealed[i] = (uint8_t)(i * 37 + 11);
    uint8_t *png = NULL; size_t n = 0;
    rc = rsxm_py_encode_qr(sealed, sizeof sealed, &png, &n, err, sizeof err);
    if (rc) { fprintf(stderr, "encode rc=%d: %s\n", rc, err); return 1; }
    int ok = n > 8 && memcmp(png, "\x89PNG\r\n\x1a\n", 8) == 0;
    printf("png bytes=%zu sig=%s\n", n, ok ? "ok" : "BAD");
    FILE *f = fopen(getenv("OUT") ? getenv("OUT") : "/tmp/pyhost.png", "wb"); fwrite(png, 1, n, f); fclose(f);
    rsxm_py_free(png);
    rc = rsxm_py_encode_qr(NULL, 0, &png, &n, err, sizeof err);
    printf("empty input rc=%d err=%s\n", rc, err);
    return ok ? 0 : 1;
}
