"""Red-SecretsXAI — librsx C core (ctypes) + Python front end.

Crypto preference:
  * New RSX3 file/message seal via redsecretsxai._librsx (Session + STREAM)
  * Legacy RSX1/RSX2 open still via rsx_crypto (C open1/open2 are stubs)

Image layer: numpy + Pillow + zlib (see _image / rsx_image). Do not import keys into image code.
"""
from __future__ import annotations

import os
import sys


# Legacy pure-Python crypto (RSX1/RSX2 + KATs used by older tests)
from redsecretsxai.rsx_crypto import (  # noqa: E402
    seal as seal_rsx1,
    open_ as open_rsx1,
    open_any as open_any_rsx1,
    open2 as open2_rsx1,
    seal2 as seal2_rsx1,
    sha256 as sha256_py,
    hmac_sha256 as hmac_sha256_py,
    pbkdf2,
    chacha20 as chacha20_py,
    crc32,
    DEFAULT_ITERS,
    encrypt_file as encrypt_file_rsx1,
    decrypt_file as decrypt_file_rsx1,
    FILE_EXT as FILE_EXT_RSX1,
)

from redsecretsxai._image import (  # noqa: E402
    encode_image,
    decode_image,
    encode,
    decode,
    write_png_rgb,
    read_png_rgb,
    DEFAULT_MODULE,
    DEFAULT_NOISE,
    max_safe_noise,
)
from redsecretsxai.rsx_keymap import (  # noqa: E402
    GetMap,
    get_map,
    SetupDeclined,
    SetupCancelled,
    port_exists,
    create_port,
    unlock_port,
    setup_dialog_copy,
    as_open2_provider,
    as_port_provider,
    open_session,
    ensure_session_keymap,
)

# Native binding (may be unavailable if librsx not built)
try:
    from redsecretsxai import _librsx as _native  # noqa: E402

    _NATIVE = _native.available()
except Exception:  # pragma: no cover
    _native = None
    _NATIVE = False

if _NATIVE:
    AuthError = _native.AuthError
    FormatError = _native.FormatError
    LibrsxError = _native.LibrsxError
    Session = _native.Session
    session_open = _native.session_open
    FILE_EXT = _native.FILE_EXT
    abi_version = _native.abi_version

    def seal(password_or_session, plaintext, *args, **kwargs):
        """RSX3 if Session; else legacy RSX1 seal(password, plaintext, iters=...)."""
        if isinstance(password_or_session, Session):
            return _native.seal(password_or_session, plaintext, *args, **kwargs)
        return seal_rsx1(password_or_session, plaintext, *args, **kwargs)

    def open_(password_or_session, blob, *args, **kwargs):
        """RSX3 if Session; RSX1/RSX2 via librsx open1/open2 (no Python fallback)."""
        b = bytes(blob)
        if isinstance(password_or_session, Session):
            return _native.open_(password_or_session, b, *args, **kwargs)
        if b[:4] == b"RSX3":
            raise TypeError("RSX3 blob requires a Session (session_open + open_)")
        if b[:4] == b"RSX2":
            sk = kwargs.get("server_key")
            if sk is None and args:
                sk = args[0]
            if sk is None:
                raise TypeError("RSX2 blob needs server_key=")
            if callable(sk):
                from rsx_crypto import rsx2_key_id
                sk = sk(rsx2_key_id(b))
            try:
                return _native.open2(password_or_session, sk, b)
            except _native.LibrsxError as e:
                raise ValueError(str(e)) from e
        try:
            return _native.open1(password_or_session, b)
        except _native.LibrsxError as e:
            # Map to ValueError for callers/tests that expect legacy exceptions
            raise ValueError(str(e)) from e

    def encrypt_file(session_or_password, in_path, out_path=None, **kwargs):
        """RSX3 STREAM when Session; else legacy RSX1 encrypt_file."""
        if isinstance(session_or_password, Session):
            return _native.encrypt_file(
                session_or_password, in_path, out_path=out_path, **kwargs
            )
        # optional keymap_path= → open session then RSX3
        keymap = kwargs.pop("keymap_path", None)
        if keymap is not None:
            aad = kwargs.pop("aad", b"")
            with session_open(session_or_password, keymap) as s:
                return _native.encrypt_file(s, in_path, out_path=out_path, aad=aad)
        return encrypt_file_rsx1(session_or_password, in_path, out_path, **kwargs)

    def decrypt_file(session_or_password, in_path, out_dir=None, out_path=None, **kwargs):
        if isinstance(session_or_password, Session):
            return _native.decrypt_file(
                session_or_password,
                in_path,
                out_dir=out_dir,
                out_path=out_path,
                **kwargs,
            )
        keymap = kwargs.pop("keymap_path", None)
        if keymap is not None:
            aad = kwargs.pop("aad", b"")
            with session_open(session_or_password, keymap) as s:
                return _native.decrypt_file(
                    s, in_path, out_dir=out_dir, out_path=out_path, aad=aad
                )
        # Detect RSX3 by magic → require keymap
        with open(in_path, "rb") as f:
            magic = f.read(4)
        if magic == b"RSX3":
            raise TypeError(
                "RSX3 file requires Session or keymap_path= (see session_open)"
            )
        return decrypt_file_rsx1(
            session_or_password, in_path, out_dir=out_dir, out_path=out_path, **kwargs
        )

    # Prefer C primitives when callers import from package
    sha256 = _native.sha256
    hmac_sha256 = _native.hmac_sha256
    chacha20 = _native.chacha20
else:  # pragma: no cover
    AuthError = ValueError
    FormatError = ValueError
    LibrsxError = RuntimeError
    Session = None
    session_open = None
    FILE_EXT = FILE_EXT_RSX1
    abi_version = lambda: 0  # noqa: E731
    seal = seal_rsx1
    open_ = open_rsx1
    encrypt_file = encrypt_file_rsx1
    decrypt_file = decrypt_file_rsx1
    sha256 = sha256_py
    hmac_sha256 = hmac_sha256_py
    chacha20 = chacha20_py

__all__ = [
    "seal",
    "open_",
    "seal_rsx1",
    "open_rsx1",
    "encrypt_file",
    "decrypt_file",
    "encrypt_file_rsx1",
    "decrypt_file_rsx1",
    "sha256",
    "hmac_sha256",
    "pbkdf2",
    "chacha20",
    "crc32",
    "DEFAULT_ITERS",
    "FILE_EXT",
    "AuthError",
    "FormatError",
    "LibrsxError",
    "Session",
    "session_open",
    "abi_version",
    "open_session",
    "ensure_session_keymap",
    "encode_image",
    "decode_image",
    "encode",
    "decode",
    "write_png_rgb",
    "read_png_rgb",
    "DEFAULT_MODULE",
    "DEFAULT_NOISE",
    "max_safe_noise",
    "GetMap",
    "get_map",
    "SetupDeclined",
    "SetupCancelled",
    "port_exists",
    "create_port",
    "unlock_port",
    "setup_dialog_copy",
    "as_open2_provider",
    "as_port_provider",
]
__version__ = "0.3.1"
