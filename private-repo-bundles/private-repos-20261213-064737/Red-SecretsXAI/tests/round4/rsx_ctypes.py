"""ctypes binding to librsx.so (test-only)."""
import os, ctypes, glob
import ctypes
from ctypes import c_uint8, c_uint32, c_size_t, c_int, c_void_p, POINTER, create_string_buffer

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
CORE = os.path.join(ROOT, 'core')

def _find():
    for p in [os.path.join(CORE,'build','librsx.so'), *glob.glob(os.path.join(CORE,'**','librsx.so'), recursive=True)]:
        if os.path.isfile(p): return p
    return None

LIBPATH = _find()
if not LIBPATH:
    raise ImportError('librsx.so not built yet')
lib = ctypes.CDLL(LIBPATH)
RSX_OK, RSX_E_AUTH, RSX_E_FORMAT, RSX_E_PARAM, RSX_E_RANGE = 0, -1, -2, -3, -6

def _buf(b):
    if b is None: return None, 0
    if isinstance(b, str): b = b.encode()
    return (c_uint8 * len(b)).from_buffer_copy(b) if b else (c_uint8 * 0)(), len(b)

lib.rsx_sha256.argtypes = [POINTER(c_uint8), c_size_t, POINTER(c_uint8)]
lib.rsx_hmac_sha256.argtypes = [POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t, POINTER(c_uint8)]
lib.rsx_hkdf_sha256.argtypes = [POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t,
                                 POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t]
lib.rsx_hkdf_sha256.restype = c_int
lib.rsx_pbkdf2_sha256.argtypes = [POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t, c_uint32, POINTER(c_uint8), c_size_t]
lib.rsx_pbkdf2_sha256.restype = c_int
lib.rsx_blake2b.argtypes = [POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t]
lib.rsx_blake2b.restype = c_int
lib.rsx_argon2id.argtypes = [POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t,
                              c_uint32, c_uint32, c_uint32, POINTER(c_uint8), c_size_t]
lib.rsx_argon2id.restype = c_int
lib.rsx_chacha20.argtypes = [POINTER(c_uint8), POINTER(c_uint8), c_uint32, POINTER(c_uint8), POINTER(c_uint8), c_size_t]
lib.rsx_aead_encrypt.argtypes = [POINTER(c_uint8), POINTER(c_uint8), POINTER(c_uint8), c_size_t,
                                  POINTER(c_uint8), c_size_t, POINTER(c_uint8), POINTER(c_uint8)]
lib.rsx_aead_encrypt.restype = c_int
lib.rsx_aead_decrypt.argtypes = [POINTER(c_uint8), POINTER(c_uint8), POINTER(c_uint8), c_size_t,
                                  POINTER(c_uint8), c_size_t, POINTER(c_uint8), POINTER(c_uint8)]
lib.rsx_aead_decrypt.restype = c_int
lib.rsx_ct_eq.argtypes = [c_void_p, c_void_p, c_size_t]
lib.rsx_ct_eq.restype = c_int

def sha256(msg: bytes) -> bytes:
    out = (c_uint8 * 32)(); m, n = _buf(msg); lib.rsx_sha256(m, n, out); return bytes(out)
def hmac_sha256(key, msg) -> bytes:
    out = (c_uint8 * 32)(); k,kn=_buf(key); m,mn=_buf(msg); lib.rsx_hmac_sha256(k,kn,m,mn,out); return bytes(out)
def hkdf(ikm, salt, info, L) -> bytes:
    out = (c_uint8 * L)(); i,il=_buf(ikm); s,sl=_buf(salt or b''); f,fl=_buf(info or b'')
    rc = lib.rsx_hkdf_sha256(i,il, s if salt is not None else None, sl if salt is not None else 0, f if info is not None else None, fl if info is not None else 0, out, L)
    if rc != RSX_OK: raise RuntimeError(rc)
    return bytes(out)
def pbkdf2(pw, salt, iters, dklen) -> bytes:
    out = (c_uint8 * dklen)(); p,pl=_buf(pw); s,sl=_buf(salt)
    rc = lib.rsx_pbkdf2_sha256(p,pl,s,sl,iters,out,dklen)
    if rc != RSX_OK: raise RuntimeError(rc)
    return bytes(out)
def blake2b(msg, outlen=64, key=b'') -> bytes:
    out = (c_uint8 * outlen)(); m,mn=_buf(msg); k,kn=_buf(key)
    rc = lib.rsx_blake2b(m,mn, k if key else None, kn, out, outlen)
    if rc != RSX_OK: raise RuntimeError(rc)
    return bytes(out)
def argon2id(pw, salt, t, m_kib, p, outlen=32) -> bytes:
    out = (c_uint8 * outlen)(); pw_b,pl=_buf(pw); s,sl=_buf(salt)
    rc = lib.rsx_argon2id(pw_b,pl,s,sl,t,m_kib,p,out,outlen)
    if rc != RSX_OK: raise RuntimeError(rc)
    return bytes(out)
def argon2id_rc(pw, salt, t, m_kib, p, outlen=32):
    out = (c_uint8 * outlen)(); pw_b,pl=_buf(pw); s,sl=_buf(salt)
    return lib.rsx_argon2id(pw_b,pl,s,sl,t,m_kib,p,out,outlen), bytes(out)
def chacha20(key, nonce, counter, data) -> bytes:
    out = (c_uint8 * len(data))(); k,_=_buf(key); n,_=_buf(nonce); d,dl=_buf(data)
    lib.rsx_chacha20(k,n,counter,d,out,dl); return bytes(out)
def aead_encrypt(key, nonce, aad, pt):
    ct = (c_uint8 * len(pt))(); tag = (c_uint8 * 16)()
    k,_=_buf(key); n,_=_buf(nonce); a,al=_buf(aad); p,pl=_buf(pt)
    rc = lib.rsx_aead_encrypt(k,n,a,al,p,pl,ct,tag)
    if rc != RSX_OK: raise RuntimeError(rc)
    return bytes(ct), bytes(tag)
def aead_decrypt(key, nonce, aad, ct, tag):
    pt = (c_uint8 * len(ct))(); k,_=_buf(key); n,_=_buf(nonce); a,al=_buf(aad); c,cl=_buf(ct); t,_=_buf(tag)
    rc = lib.rsx_aead_decrypt(k,n,a,al,c,cl,t,pt)
    return rc, bytes(pt)
def ct_eq(a, b):
    return bool(lib.rsx_ct_eq(a, b, len(a)))

# --- legacy + seal3 ---
lib.rsx_open1.argtypes = [POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t,
                           POINTER(POINTER(c_uint8)), POINTER(c_size_t)]
lib.rsx_open1.restype = c_int
lib.rsx_open2.argtypes = [POINTER(c_uint8), c_size_t, POINTER(c_uint8),
                           POINTER(c_uint8), c_size_t, POINTER(POINTER(c_uint8)), POINTER(c_size_t)]
lib.rsx_open2.restype = c_int
lib.rsx_free.argtypes = [c_void_p]
try:
    lib.rsx_seal3.argtypes = [c_void_p, POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t,
                               POINTER(POINTER(c_uint8)), POINTER(c_size_t)]
    lib.rsx_seal3.restype = c_int
    lib.rsx_open3.argtypes = [c_void_p, POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t,
                               POINTER(POINTER(c_uint8)), POINTER(c_size_t)]
    lib.rsx_open3.restype = c_int
except AttributeError:
    pass

def open1(password: bytes, blob: bytes):
    out = POINTER(c_uint8)(); ol = c_size_t()
    p,pl=_buf(password); b,bl=_buf(blob)
    rc = lib.rsx_open1(p,pl,b,bl, ctypes.byref(out), ctypes.byref(ol))
    if rc != RSX_OK:
        return rc, None
    data = bytes(ctypes.cast(out, POINTER(c_uint8 * ol.value)).contents) if ol.value else b''
    # safer copy
    data = ctypes.string_at(out, ol.value) if ol.value else b''
    lib.rsx_free(out)
    return rc, data

def open2(password: bytes, server_key: bytes, blob: bytes):
    out = POINTER(c_uint8)(); ol = c_size_t()
    p,pl=_buf(password); sk,_=_buf(server_key); b,bl=_buf(blob)
    rc = lib.rsx_open2(p,pl,sk,b,bl, ctypes.byref(out), ctypes.byref(ol))
    if rc != RSX_OK:
        return rc, None
    data = ctypes.string_at(out, ol.value) if ol.value else b''
    lib.rsx_free(out)
    return rc, data
