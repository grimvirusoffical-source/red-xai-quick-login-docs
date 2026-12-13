"""B4: k-of-n red-X key cards for the port master key (KEK).

Each card is one RSXS v1 Shamir share (65 bytes, see docs/spec/),
rendered through the normal image layer as an opaque blob (encode_image).
Any k cards rebuild the keymap under a new password; k-1 cards reveal nothing.
Cards are NOT encrypted: store them apart, like physical keys.
"""
import ctypes, os
from ctypes import c_char_p, c_size_t, c_int, c_uint32, c_void_p, POINTER, c_uint8, byref
from . import _librsx
from ._image import encode_image, decode_image

SHARE_LEN = 65

def _L():
    L = _librsx.lib()
    L.rsx_session_open.restype = c_void_p
    L.rsx_session_open.argtypes = [c_char_p, c_size_t, c_char_p, POINTER(c_int)]
    L.rsx_session_close.argtypes = [c_void_p]
    L.rsx_session_split.argtypes = [c_void_p, c_uint32, c_uint32, POINTER(c_uint8)]
    L.rsx_keymap_restore_shares.argtypes = [POINTER(POINTER(c_uint8)), c_size_t, c_char_p, c_size_t, c_char_p]
    return L

def split_port_key(password: bytes, keymap_path: str, k: int, n: int, out_dir: str) -> list:
    """Unlock the keymap and write n key-card PNGs (any k restore). Returns card paths."""
    if not (2 <= k <= n <= 255):
        raise ValueError("need 2 <= k <= n <= 255")
    L = _L(); err = c_int()
    s = L.rsx_session_open(password, len(password), keymap_path.encode(), byref(err))
    if not s:
        _librsx._raise_rc(err.value, "rsx_session_open")
    buf = (c_uint8 * (SHARE_LEN * n))()
    try:
        rc = L.rsx_session_split(s, k, n, buf)
        _librsx._raise_rc(rc, "rsx_session_split")
        os.makedirs(out_dir, mode=0o700, exist_ok=True)
        paths = []
        for i in range(n):
            share = bytes(buf[i*SHARE_LEN:(i+1)*SHARE_LEN])
            p = os.path.join(out_dir, "red-x-keycard-%d-of-%d-k%d.png" % (i+1, n, k))
            fd = os.open(p, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
            os.write(fd, encode_image(share)); os.close(fd)
            paths.append(p)
        return paths
    finally:
        ctypes.memset(buf, 0, ctypes.sizeof(buf))
        L.rsx_session_close(s)

def read_card(path_or_bytes) -> bytes:
    share = decode_image(path_or_bytes)
    if len(share) != SHARE_LEN or share[:4] != b"RSXS":
        raise ValueError("not an RSXS key card")
    return share

def restore_from_cards(cards, new_password: bytes, keymap_path: str) -> None:
    """Rebuild the keymap from >= k card PNGs (paths or bytes) under new_password."""
    L = _L()
    shares = [read_card(c) for c in cards]
    arrs = [(c_uint8 * SHARE_LEN).from_buffer_copy(s) for s in shares]
    ptrs = (POINTER(c_uint8) * len(arrs))(*[ctypes.cast(a, POINTER(c_uint8)) for a in arrs])
    try:
        rc = L.rsx_keymap_restore_shares(ptrs, len(arrs), new_password, len(new_password), keymap_path.encode())
        _librsx._raise_rc(rc, "rsx_keymap_restore_shares")
    finally:
        for a in arrs: ctypes.memset(a, 0, SHARE_LEN)
