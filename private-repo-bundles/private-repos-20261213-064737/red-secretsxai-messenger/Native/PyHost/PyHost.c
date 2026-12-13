/* Embedded CPython host (Python.xcframework from BeeWare Python-Apple-support). */
#include "PyHost.h"
#include <Python/Python.h>
#include <stdlib.h>
#include <string.h>

static int g_ready = 0;

static void put_err(char *err, size_t cap, const char *msg) {
    if (err && cap) { strncpy(err, msg ? msg : "error", cap - 1); err[cap - 1] = 0; }
}

static void py_err(char *err, size_t cap) {
    PyObject *exc = PyErr_GetRaisedException();
    const char *m = "Python error";
    PyObject *s = exc ? PyObject_Str(exc) : NULL;
    if (s) { const char *u = PyUnicode_AsUTF8(s); if (u) m = u; }
    put_err(err, cap, m);
    Py_XDECREF(s);
    Py_XDECREF(exc);
    PyErr_Clear();
}

int rsxm_py_init(const char *home, const char *const *paths, int npaths, char *err, size_t errcap) {
    if (g_ready) return 0;
    PyStatus st;
    PyPreConfig pre;
    PyPreConfig_InitIsolatedConfig(&pre);
    pre.utf8_mode = 1;
    st = Py_PreInitialize(&pre);
    if (PyStatus_Exception(st)) { put_err(err, errcap, st.err_msg); return -1; }

    PyConfig cfg;
    PyConfig_InitIsolatedConfig(&cfg);
    cfg.write_bytecode = 0;
    cfg.install_signal_handlers = 0;
    cfg.buffered_stdio = 0;
    cfg.site_import = 0;
    st = PyConfig_SetBytesString(&cfg, &cfg.home, home);
    if (PyStatus_Exception(st)) { put_err(err, errcap, st.err_msg); PyConfig_Clear(&cfg); return -1; }
    cfg.module_search_paths_set = 1;
    for (int i = 0; i < npaths; i++) {
        wchar_t *w = Py_DecodeLocale(paths[i], NULL);
        if (!w) { put_err(err, errcap, "bad path"); PyConfig_Clear(&cfg); return -1; }
        st = PyWideStringList_Append(&cfg.module_search_paths, w);
        PyMem_RawFree(w);
        if (PyStatus_Exception(st)) { put_err(err, errcap, st.err_msg); PyConfig_Clear(&cfg); return -1; }
    }
    st = Py_InitializeFromConfig(&cfg);
    PyConfig_Clear(&cfg);
    if (PyStatus_Exception(st)) { put_err(err, errcap, st.err_msg); return -1; }

    PyObject *mod = PyImport_ImportModule("rsx_qr_bridge");
    if (!mod) { py_err(err, errcap); PyEval_SaveThread(); g_ready = 1; return -2; }
    Py_DECREF(mod);
    PyEval_SaveThread();   /* release the GIL; calls take it with PyGILState_Ensure */
    g_ready = 1;
    return 0;
}

int rsxm_py_encode_qr(const uint8_t *sealed, size_t n, uint8_t **out, size_t *outlen, char *err, size_t errcap) {
    if (!g_ready) { put_err(err, errcap, "Python not started"); return -1; }
    *out = NULL; *outlen = 0;
    int rc = -1;
    PyGILState_STATE g = PyGILState_Ensure();
    PyObject *mod = PyImport_ImportModule("rsx_qr_bridge");
    PyObject *fn = mod ? PyObject_GetAttrString(mod, "encode_qr") : NULL;
    PyObject *arg = fn ? PyBytes_FromStringAndSize((const char *)sealed, (Py_ssize_t)n) : NULL;
    PyObject *res = arg ? PyObject_CallOneArg(fn, arg) : NULL;
    if (!res) {
        py_err(err, errcap);
    } else {
        char *buf = NULL; Py_ssize_t len = 0;
        if (PyBytes_AsStringAndSize(res, &buf, &len) == 0 && len > 0) {
            *out = (uint8_t *)malloc((size_t)len);
            if (*out) { memcpy(*out, buf, (size_t)len); *outlen = (size_t)len; rc = 0; }
            else put_err(err, errcap, "out of memory");
        } else {
            py_err(err, errcap);
        }
    }
    Py_XDECREF(res); Py_XDECREF(arg); Py_XDECREF(fn); Py_XDECREF(mod);
    PyGILState_Release(g);
    return rc;
}

int rsxm_py_call_json(const char *name, const char *json, char **out, char *err, size_t errcap) {
    if (!g_ready) { put_err(err, errcap, "Python not started"); return -1; }
    *out = NULL;
    int rc = -1;
    PyGILState_STATE g = PyGILState_Ensure();
    PyObject *mod = PyImport_ImportModule("rsx_qr_bridge");
    PyObject *res = mod ? PyObject_CallMethod(mod, "call", "ss", name, json) : NULL;
    const char *u = res ? PyUnicode_AsUTF8(res) : NULL;
    if (u) {
        size_t n = strlen(u);
        *out = (char *)malloc(n + 1);
        if (*out) { memcpy(*out, u, n + 1); rc = 0; } else put_err(err, errcap, "out of memory");
    } else {
        py_err(err, errcap);
    }
    Py_XDECREF(res); Py_XDECREF(mod);
    PyGILState_Release(g);
    return rc;
}

int rsxm_py_warm_up(char *out, size_t cap) {
    if (!g_ready) { put_err(out, cap, "Python not started"); return -1; }
    int rc = -1;
    PyGILState_STATE g = PyGILState_Ensure();
    PyObject *mod = PyImport_ImportModule("rsx_qr_bridge");
    PyObject *res = mod ? PyObject_CallMethod(mod, "warm_up", NULL) : NULL;
    if (res) { const char *u = PyUnicode_AsUTF8(res); put_err(out, cap, u); rc = 0; }
    else py_err(out, cap);
    Py_XDECREF(res); Py_XDECREF(mod);
    PyGILState_Release(g);
    return rc;
}

void rsxm_py_free(void *p) { free(p); }
