"""ctypes binding to librsx (C ABI in core/include/rsx.h).

ABI v2 FROZEN (docs/spec/). Python never holds raw keys —
only opaque Session / stream handles. Blobs use rsx_seal3/rsx_open3; KXAI v2; RSX3 ver=4.
Passwords are accepted as bytearray (or copied into one) and zeroed after
the C call returns. Caller-owned output buffers only.
"""
from __future__ import annotations

import ctypes
import os
import struct
import sys
import tempfile
from ctypes import (
    CFUNCTYPE,
    POINTER,
    c_char,
    c_char_p,
    c_int,
    c_size_t,
    c_uint32,
    c_uint64,
    c_uint8,
    c_void_p,
    create_string_buffer,
)

__all__ = [
    "sha512",
    "sha1",
    "hmac_sha1",
    "ed25519_seed_keypair",
    "ed25519_keypair",
    "ed25519_sign",
    "ed25519_verify",
    "hotp",
    "totp",
    "totp_verify",
    "phc_encode",
    "phc_parse",
    "phc_hash_password",
    "phc_verify_password",

    "AuthError",
    "FormatError",
    "ParamError",
    "RangeError",
    "IoError",
    "NomemError",
    "RngError",
    "InternalError",
    "LimitError",
    "LibrsxError",
    "LibrsxUnavailable",
    "Session",
    "available",
    "lib",
    "abi_version",
    "session_open",
    "seal",
    "open_",
    "encrypt_file",
    "RSX_WARN_HW_BOUND",
    "RSX_WARN_HW_WEAK",
    "hw_token_ex",
    "hw_provider_name",
    "hw_provider_strength",
    "argon2_mem_cap",
    "argon2_set_mem_cap",
    "RSX_WARN_HW_BINDING_ONLY",
    "hw_provider_strength",
    "hw_strength_note",
    "warning_messages",
    "RSX_WARN_HW_BINDING_ONLY",
    "RSX_WARN_NO_DUMP_GUARD",
    "RSX_DURESS_SLOTS",
    "HW_WEAK_NOTE",
    "RSX_E_HW",
    "RSX_E_UNSUPPORTED",
    "has_symbol",
    "drive_supported",
    "UnsupportedError",
    "duress_size",
    "HwError",
    "RSX_E_DOWNGRADE",
    "RSX_E_EXISTS",
    "RSX_CAP_OUTER",
    "RSX_ARCH_WRITE_DEVICE",
    "RSX_ARCH_ALLOW_SETUID",
    "RSX_ARCH_ALLOW_SYMLINKS",
    "RSX_ARCH_COMPRESS",
    "MismatchError",
    "DowngradeError",
    "ExistsError",
    "CancelledError",
    "decrypt_file",
    "FILE_EXT",
    "wipe_bytearray",
    "password_bytearray",
    # primitives (KATs / vectors)
    "sha256",
    "hmac_sha256",
    "hkdf_sha256",
    "pbkdf2_sha256",
    "blake2b",
    "argon2id",
    "argon2id_ext",
    "chacha20",
    "aead_encrypt",
    "aead_decrypt",
    "ct_eq",
    "random_bytes",
    "wipe",
    "open1",
    "open2",
]

# ---------------------------------------------------------------------------
# Error codes (mirror rsx.h)
# ---------------------------------------------------------------------------
RSX_OK = 0
RSX_E_AUTH = -1
RSX_E_FORMAT = -2
RSX_E_PARAM = -3
RSX_E_NOMEM = -4
RSX_E_IO = -5
RSX_E_RANGE = -6
RSX_E_RNG = -7
RSX_E_INTERNAL = -99

RSX_E_LIMIT = -8
RSX_E_CANCELLED = -9
RSX_E_MISMATCH = -10
RSX_E_ECC = -11
RSX_E_EXISTS = -12
RSX_E_DOWNGRADE = -13
RSX_E_HW = -14
RSX_E_UNSUPPORTED = -15
RSX_WARN_HW_BOUND = 0x20
RSX_WARN_HW_WEAK = 0x40
RSX_PREVIEW_REJECTED = 0xFF
RSX_WARN_HW_BINDING_ONLY = 0x80
RSX_WARN_NO_DUMP_GUARD = 0x100
RSX_DURESS_SLOTS = 8   # RSXD is fixed at 8 slots

WARN_TEXT = {
    0x40: "This hardware lock binds the file to this machine but adds no secrecy or copy protection.",
    0x80: "This hardware lock binds the file to this machine but adds no secrecy or copy protection.",
    0x100: "Memory dump protection could not be enabled on this system; secrets may appear in a crash dump.",
}

def warning_messages(warn: int) -> list:
    """User-facing text for warn flags (deduplicated, stable order)."""
    out = []
    for bit in (0x40, 0x80, 0x100):
        if warn & bit and WARN_TEXT[bit] not in out:
            out.append(WARN_TEXT[bit])
    return out
RSX_PREVIEW_MAX_CAP = 1 << 20
RSX_WARN_HW_BINDING_ONLY = 0x80   # hw token is a user-readable file: binding only
RSX_HW_STRENGTH_NONE = 0
RSX_HW_STRENGTH_WEAK = 1        # public machine-id
RSX_HW_STRENGTH_BINDING = 2     # linux-file 0600 (copyable by same user/root)
RSX_HW_STRENGTH_OS_SEALED = 3   # Keychain ThisDeviceOnly / DPAPI
RSX_HW_STRENGTH_HARDWARE = 4    # TPM
RSX_ARGON2_M_ACCEPT = 1024 * 1024
RSX_ARGON2_M_MAX = 2 * 1024 * 1024
RSX_HW_FLAG_WEAK, RSX_HW_FLAG_SEALED, RSX_HW_FLAG_TPM, RSX_HW_FLAG_BINDING = 0x1, 0x2, 0x4, 0x8
RSX_HW_STRENGTH_NONE, RSX_HW_STRENGTH_WEAK, RSX_HW_STRENGTH_BINDING, RSX_HW_STRENGTH_OS_SEALED, RSX_HW_STRENGTH_HARDWARE = 0, 1, 2, 3, 4

RSX_CAP_PADDED = 0x0001
RSX_CAP_RSX3V2 = 0x0002
RSX_CAP_OUTER = 0x0004

RSX_ARCH_COMPRESS = 0x01
RSX_ARCH_ALLOW_SYMLINKS = 0x02
RSX_ARCH_ALLOW_SETUID = 0x04
RSX_ARCH_WRITE_DEVICE = 0x08

RSX_SHA256_LEN = 32
RSX_KEY_LEN = 32
RSX_NONCE12_LEN = 12
RSX_TAG16_LEN = 16
RSX_CHUNK_SIZE = 64 * 1024
FILE_EXT = ".Red_SecretXAI"
SESSION_KEYMAP_NAME = "session.kxai"


class LibrsxError(Exception):
    """Base for librsx failures."""

    code = RSX_E_INTERNAL

    def __init__(self, message: str = "", code: int | None = None):
        self.code = self.__class__.code if code is None else code
        super().__init__(message or self.__class__.__name__)


class AuthError(LibrsxError):
    """Tag / password / key failure (generic; no oracle)."""

    code = RSX_E_AUTH


class FormatError(LibrsxError):
    code = RSX_E_FORMAT


class ParamError(LibrsxError):
    code = RSX_E_PARAM


class NomemError(LibrsxError):
    code = RSX_E_NOMEM


class IoError(LibrsxError):
    code = RSX_E_IO


class RangeError(LibrsxError):
    code = RSX_E_RANGE


class RngError(LibrsxError):
    code = RSX_E_RNG


class InternalError(LibrsxError):
    code = RSX_E_INTERNAL


class LimitError(LibrsxError):
    code = RSX_E_LIMIT


class CancelledError(LibrsxError):
    code = RSX_E_CANCELLED


class MismatchError(LibrsxError):
    code = RSX_E_MISMATCH


class ExistsError(LibrsxError):
    code = RSX_E_EXISTS


class DowngradeError(LibrsxError):
    code = RSX_E_DOWNGRADE


class HwError(LibrsxError):
    code = RSX_E_HW


class UnsupportedError(LibrsxError):
    """The operation is not available on this platform (e.g. raw drive mode on Windows)."""
    code = RSX_E_UNSUPPORTED


class LibrsxUnavailable(LibrsxError):
    """Shared library missing or failed to load."""


_CODE_MAP = {
    RSX_E_AUTH: AuthError,
    RSX_E_FORMAT: FormatError,
    RSX_E_PARAM: ParamError,
    RSX_E_NOMEM: NomemError,
    RSX_E_IO: IoError,
    RSX_E_RANGE: RangeError,
    RSX_E_RNG: RngError,
    RSX_E_INTERNAL: InternalError,
    RSX_E_LIMIT: LimitError,
    RSX_E_CANCELLED: CancelledError,
    RSX_E_MISMATCH: MismatchError,
    RSX_E_EXISTS: ExistsError,
    RSX_E_DOWNGRADE: DowngradeError,
    RSX_E_HW: HwError,
    RSX_E_UNSUPPORTED: UnsupportedError,
}


def _raise_rc(rc: int, what: str = "librsx") -> None:
    if rc == RSX_OK:
        return
    cls = _CODE_MAP.get(rc, LibrsxError)
    raise cls("%s failed (code %d)" % (what, rc), code=rc)


# ---------------------------------------------------------------------------
# Locate / load shared library
# ---------------------------------------------------------------------------
def _repo_root() -> str:
    return os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def _candidate_paths() -> list[str]:
    root = _repo_root()
    here = os.path.dirname(os.path.abspath(__file__))
    env = os.environ.get("RSX_LIB") or os.environ.get("LIBRSX_PATH")
    names = []
    if env:
        names.append(env)
    # Bundled package natives (redxai wheel / redsecretsxai)
    import platform
    mach = platform.machine().lower()
    sysname = platform.system().lower()
    if sysname == "linux" and mach in ("x86_64", "amd64"):
        plat = "linux-x86_64"
    elif sysname == "linux" and mach in ("aarch64", "arm64"):
        plat = "linux-aarch64"
    elif sysname == "darwin" and mach in ("arm64", "aarch64"):
        plat = "darwin-arm64"
    elif sysname == "darwin":
        plat = "darwin-x86_64"
    elif sysname == "windows":
        plat = "win-x86_64"
    else:
        plat = "%s-%s" % (sysname, mach)
    for base in (
        os.path.join(root, "redxai", "_native"),
        os.path.join(os.path.dirname(here), "redxai", "_native"),
        os.path.join(root, "natives", plat),
        os.path.join(here, "_native"),
    ):
        names.extend([
            os.path.join(base, "librsx.so"),
            os.path.join(base, "librsx.dylib"),
            os.path.join(base, "rsx.dll"),
            os.path.join(base, "librsx.dll"),
        ])
    names.extend(
        [
            os.path.join(root, "core", "build", "librsx.so"),
            os.path.join(root, "core", "build", "librsx.dylib"),
            os.path.join(root, "core", "build", "rsx.dll"),
            os.path.join(root, "build", "librsx.so"),
            "librsx.so",
            "librsx.dylib",
            "rsx.dll",
        ]
    )
    return names


def _try_build() -> str | None:
    """Build librsx (see core/CMakeLists.txt) if cmake+ninja available. Returns .so path or None."""
    root = _repo_root()
    core = os.path.join(root, "core")
    build = os.path.join(core, "build")
    so = os.path.join(build, "librsx.so")
    if os.path.isfile(so):
        return so
    cmake = os.path.join(core, "CMakeLists.txt")
    if not os.path.isfile(cmake):
        return None
    import shutil
    import subprocess

    if not shutil.which("cmake") or not shutil.which("ninja"):
        return None
    env = os.environ.copy()
    # Prefer unsanitized build for ctypes (ASan .so needs LD_PRELOAD)
    try:
        subprocess.run(
            [
                "cmake",
                "-B",
                build,
                "-G",
                "Ninja",
                "-DCMAKE_CXX_COMPILER=clang++",
                "-DRSX_SANITIZE=OFF",
            ],
            cwd=core,
            check=True,
            capture_output=True,
            env=env,
        )
        subprocess.run(
            ["cmake", "--build", build],
            cwd=core,
            check=True,
            capture_output=True,
            env=env,
        )
    except (subprocess.CalledProcessError, OSError):
        return None
    return so if os.path.isfile(so) else None


def _load_lib():
    last_err = None
    for path in _candidate_paths():
        try:
            if path in ("librsx.so", "librsx.dylib", "rsx.dll") or os.path.isfile(path):
                return ctypes.CDLL(path)
        except OSError as e:
            last_err = e
            continue
    built = _try_build()
    if built:
        try:
            return ctypes.CDLL(built)
        except OSError as e:
            last_err = e
    raise LibrsxUnavailable(
        "could not load librsx (set RSX_LIB). last error: %r" % (last_err,)
    )


_lib = None
_lib_error = None


class _MissingFn:
    """Placeholder for a symbol this build of librsx does not export. Binding
    (argtypes/restype) succeeds; calling raises UnsupportedError."""

    def __init__(self, name):
        self.__name__ = name

    def __call__(self, *a, **k):
        raise UnsupportedError(
            "%s: not supported by this librsx build on %s" % (self.__name__, sys.platform)
        )


class _SafeLib:
    """Lazy symbol lookup: missing exports become _MissingFn instead of failing at import."""

    def __init__(self, L):
        object.__setattr__(self, "_L", L)
        object.__setattr__(self, "_missing", {})

    def __getattr__(self, name):
        try:
            return getattr(self._L, name)
        except AttributeError:
            if not name.startswith("rsx_"):
                raise
            m = self._missing.get(name)
            if m is None:
                m = self._missing[name] = _MissingFn(name)
            return m

    def has(self, name):
        try:
            getattr(self._L, name)
            return True
        except AttributeError:
            return False


def has_symbol(name: str) -> bool:
    """True if the loaded librsx exports `name` (e.g. "rsx_encrypt_drive")."""
    return _get_lib().has(name)


def drive_supported() -> bool:
    """Raw drive/image mode is available on this platform and build."""
    if sys.platform.startswith("win"):
        return False
    L = _get_lib()
    return L.has("rsx_encrypt_drive") and L.has("rsx_decrypt_drive")


def _get_lib():
    global _lib, _lib_error
    if _lib is not None:
        return _lib
    if _lib_error is not None:
        raise _lib_error
    try:
        _lib = _bind(_SafeLib(_load_lib()))
        ver = int(_lib.rsx_abi_version())
        # Major ABI family 2 (minors 2.1 … 2.4+ are additive and compatible).
        if ver < 2:
            _lib = None
            raise LibrsxUnavailable(
                "librsx ABI %d loaded; this binding requires ABI >= 2" % ver
            )
        if ver > 2:
            _lib = None
            raise LibrsxUnavailable(
                "librsx ABI %d loaded; this binding supports ABI 2.x only" % ver
            )
        return _lib
    except LibrsxUnavailable as e:
        _lib_error = e
        raise


def available() -> bool:
    try:
        _get_lib()
        return True
    except LibrsxUnavailable:
        return False


def lib():
    """Return the bound CDLL (raises LibrsxUnavailable if missing)."""
    return _get_lib()


class _rsx_session(ctypes.Structure):
    pass


class _rsx_stream(ctypes.Structure):
    pass


rsx_session_p = POINTER(_rsx_session)
rsx_stream_p = POINTER(_rsx_stream)
PROGRESS_CB = CFUNCTYPE(None, c_uint64, c_uint64, c_void_p)

class _PreviewEntry(ctypes.Structure):
    _fields_ = [
        ("path", c_char * 4096),
        ("type", c_uint8),
        ("mode", c_uint32),
        ("size", c_uint64),
        ("mtime", c_uint64),
    ]

class _DiagReport(ctypes.Structure):
    _fields_ = [
        ("code", c_int),
        ("entries", c_uint64),
        ("files", c_uint64),
        ("dirs", c_uint64),
        ("symlinks", c_uint64),
        ("total_bytes", c_uint64),
        ("message", c_char * 128),
    ]

rsx_ratchet_p = c_void_p


def _bind(L):
    """Declare argtypes/restype for every exported ABI symbol."""
    L.rsx_abi_version.argtypes = []
    L.rsx_abi_version.restype = c_uint32

    L.rsx_wipe.argtypes = [c_void_p, c_size_t]
    L.rsx_wipe.restype = None

    L.rsx_ct_eq.argtypes = [c_void_p, c_void_p, c_size_t]
    L.rsx_ct_eq.restype = c_int

    L.rsx_random.argtypes = [c_void_p, c_size_t]
    L.rsx_random.restype = c_int

    L.rsx_sha256.argtypes = [POINTER(c_uint8), c_size_t, POINTER(c_uint8)]
    L.rsx_sha256.restype = None

    L.rsx_hmac_sha256.argtypes = [
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
    ]
    L.rsx_hmac_sha256.restype = None

    L.rsx_hkdf_sha256.argtypes = [
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        c_size_t,
    ]
    L.rsx_hkdf_sha256.restype = c_int

    L.rsx_pbkdf2_sha256.argtypes = [
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        c_size_t,
        c_uint32,
        POINTER(c_uint8),
        c_size_t,
    ]
    L.rsx_pbkdf2_sha256.restype = c_int

    L.rsx_blake2b.argtypes = [
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        c_size_t,
    ]
    L.rsx_blake2b.restype = c_int

    L.rsx_argon2id.argtypes = [
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        c_size_t,
        c_uint32,
        c_uint32,
        c_uint32,
        POINTER(c_uint8),
        c_size_t,
    ]
    L.rsx_argon2id.restype = c_int

    L.rsx_argon2id_ext.argtypes = [
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        c_size_t,
        c_uint32,
        c_uint32,
        c_uint32,
        POINTER(c_uint8),
        c_size_t,
    ]
    L.rsx_argon2id_ext.restype = c_int

    L.rsx_chacha20.argtypes = [
        POINTER(c_uint8),
        POINTER(c_uint8),
        c_uint32,
        POINTER(c_uint8),
        POINTER(c_uint8),
        c_size_t,
    ]
    L.rsx_chacha20.restype = None

    L.rsx_aead_encrypt.argtypes = [
        POINTER(c_uint8),
        POINTER(c_uint8),
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        POINTER(c_uint8),
    ]
    L.rsx_aead_encrypt.restype = c_int

    L.rsx_aead_decrypt.argtypes = [
        POINTER(c_uint8),
        POINTER(c_uint8),
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        POINTER(c_uint8),
    ]
    L.rsx_aead_decrypt.restype = c_int

    L.rsx_session_open.argtypes = [POINTER(c_uint8), c_size_t, c_char_p, POINTER(c_int)]
    L.rsx_session_open.restype = rsx_session_p

    L.rsx_session_close.argtypes = [rsx_session_p]
    L.rsx_session_close.restype = None

    L.rsx_session_change_password.argtypes = [
        rsx_session_p, POINTER(c_uint8), c_size_t, c_char_p,
    ]
    L.rsx_session_change_password.restype = c_int

    L.rsx_stream_encrypt_open.argtypes = [
        rsx_session_p,
        c_char_p,
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_int),
    ]
    L.rsx_stream_encrypt_open.restype = rsx_stream_p

    L.rsx_stream_decrypt_open.argtypes = [
        rsx_session_p,
        c_char_p,
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_int),
    ]
    L.rsx_stream_decrypt_open.restype = rsx_stream_p

    L.rsx_stream_write.argtypes = [rsx_stream_p, POINTER(c_uint8), c_size_t]
    L.rsx_stream_write.restype = c_int

    L.rsx_stream_read.argtypes = [
        rsx_stream_p,
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_size_t),
    ]
    L.rsx_stream_read.restype = c_int

    L.rsx_stream_final.argtypes = [rsx_stream_p]
    L.rsx_stream_final.restype = c_int

    L.rsx_stream_abort.argtypes = [rsx_stream_p]
    L.rsx_stream_abort.restype = None

    L.rsx_seal3.argtypes = [
        rsx_session_p,
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        c_size_t,
        POINTER(POINTER(c_uint8)),
        POINTER(c_size_t),
    ]
    L.rsx_seal3.restype = c_int

    L.rsx_open3.argtypes = [
        rsx_session_p,
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        c_size_t,
        POINTER(POINTER(c_uint8)),
        POINTER(c_size_t),
    ]
    L.rsx_open3.restype = c_int

    L.rsx_open1.argtypes = [
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        c_size_t,
        POINTER(POINTER(c_uint8)),
        POINTER(c_size_t),
    ]
    L.rsx_open1.restype = c_int

    L.rsx_open2.argtypes = [
        POINTER(c_uint8),
        c_size_t,
        POINTER(c_uint8),
        POINTER(c_uint8),
        c_size_t,
        POINTER(POINTER(c_uint8)),
        POINTER(c_size_t),
    ]
    L.rsx_open2.restype = c_int

    L.rsx_free.argtypes = [c_void_p]
    L.rsx_free.restype = None

    L.rsx_session_open_readonly.argtypes = [
        POINTER(c_uint8), c_size_t, c_char_p, POINTER(c_uint32), POINTER(c_int),
    ]
    L.rsx_session_open_readonly.restype = rsx_session_p

    L.rsx_outer_wrap.argtypes = [
        rsx_session_p, POINTER(c_uint8), c_size_t, POINTER(POINTER(c_uint8)), POINTER(c_size_t),
    ]
    L.rsx_outer_wrap.restype = c_int
    L.rsx_outer_unwrap.argtypes = [
        rsx_session_p, POINTER(c_uint8), c_size_t, POINTER(POINTER(c_uint8)), POINTER(c_size_t),
    ]
    L.rsx_outer_unwrap.restype = c_int

    L.rsx_encrypt_folder.argtypes = [
        rsx_session_p, c_char_p, c_char_p, POINTER(c_uint8), c_size_t, c_uint32,
        PROGRESS_CB, c_void_p, POINTER(c_int),
    ]
    L.rsx_encrypt_folder.restype = c_int
    L.rsx_decrypt_folder.argtypes = [
        rsx_session_p, c_char_p, c_char_p, POINTER(c_uint8), c_size_t, c_uint32,
        PROGRESS_CB, c_void_p, POINTER(c_int),
    ]
    L.rsx_decrypt_folder.restype = c_int
    L.rsx_encrypt_drive.argtypes = [
        rsx_session_p, c_char_p, c_char_p, POINTER(c_uint8), c_size_t, c_uint32,
        PROGRESS_CB, c_void_p, POINTER(c_int),
    ]
    L.rsx_encrypt_drive.restype = c_int
    L.rsx_decrypt_drive.argtypes = [
        rsx_session_p, c_char_p, c_char_p, POINTER(c_uint8), c_size_t, c_uint32,
        c_char_p, PROGRESS_CB, c_void_p, POINTER(c_int),
    ]
    L.rsx_decrypt_drive.restype = c_int

    L.rsx_hw_token.argtypes = [POINTER(c_uint8)]
    L.rsx_hw_token.restype = c_int
    L.rsx_hw_token_ex.argtypes = [POINTER(c_uint8), POINTER(c_uint32)]
    L.rsx_hw_token_ex.restype = c_int
    L.rsx_hw_provider_name.argtypes = []
    L.rsx_hw_provider_name.restype = c_char_p
    L.rsx_hw_provider_strength.argtypes = []
    L.rsx_hw_provider_strength.restype = c_int
    L.rsx_argon2_set_mem_cap.argtypes = [c_uint32]
    L.rsx_argon2_set_mem_cap.restype = c_int
    L.rsx_argon2_mem_cap.argtypes = []
    L.rsx_argon2_mem_cap.restype = c_uint32
    L.rsx_hw_provider_strength.argtypes = []
    L.rsx_hw_provider_strength.restype = c_int
    L.rsx_session_create_hw.argtypes = [
        POINTER(c_uint8), c_size_t, c_char_p, POINTER(c_uint8), POINTER(c_uint32), POINTER(c_int),
    ]
    L.rsx_session_create_hw.restype = rsx_session_p
    L.rsx_session_open_hw.argtypes = [
        POINTER(c_uint8), c_size_t, c_char_p, POINTER(c_uint8), c_uint64, POINTER(c_uint32), POINTER(c_int),
    ]
    L.rsx_session_open_hw.restype = rsx_session_p

    L.rsx_duress_size.argtypes = [c_uint32, c_uint32]
    L.rsx_duress_size.restype = c_uint64
    L.rsx_duress_seal.argtypes = [
        POINTER(POINTER(c_uint8)), POINTER(c_size_t),
        POINTER(POINTER(c_uint8)), POINTER(c_size_t),
        c_uint32, c_uint32, c_uint32,
        POINTER(POINTER(c_uint8)), POINTER(c_size_t),
    ]
    L.rsx_duress_seal.restype = c_int
    L.rsx_duress_open.argtypes = [
        POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t, c_uint32,
        POINTER(POINTER(c_uint8)), POINTER(c_size_t),
    ]
    L.rsx_duress_open.restype = c_int

    L.rsx_ratchet_create.argtypes = [POINTER(c_uint8), POINTER(c_uint8), POINTER(c_int)]
    L.rsx_ratchet_create.restype = rsx_ratchet_p
    L.rsx_ratchet_close.argtypes = [rsx_ratchet_p]
    L.rsx_ratchet_close.restype = None
    L.rsx_ratchet_index.argtypes = [rsx_ratchet_p, POINTER(c_uint64)]
    L.rsx_ratchet_index.restype = c_int
    L.rsx_ratchet_next.argtypes = [rsx_ratchet_p, POINTER(c_uint8)]
    L.rsx_ratchet_next.restype = c_int
    L.rsx_ratchet_seal.argtypes = [
        rsx_ratchet_p, POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t,
        POINTER(POINTER(c_uint8)), POINTER(c_size_t),
    ]
    L.rsx_ratchet_seal.restype = c_int
    L.rsx_ratchet_open.argtypes = [
        rsx_ratchet_p, POINTER(c_uint8), c_size_t, POINTER(c_uint8), c_size_t,
        POINTER(POINTER(c_uint8)), POINTER(c_size_t),
    ]
    L.rsx_ratchet_open.restype = c_int

    L.rsx_archive_preview.argtypes = [
        rsx_session_p, c_char_p, POINTER(c_uint8), c_size_t,
        POINTER(_PreviewEntry), c_size_t, POINTER(c_size_t), POINTER(_DiagReport),
    ]
    L.rsx_archive_preview.restype = c_int
    return L


# ---------------------------------------------------------------------------
# Buffer helpers
# ---------------------------------------------------------------------------
def wipe_bytearray(buf: bytearray) -> None:
    if not isinstance(buf, bytearray):
        return
    L = None
    try:
        L = _get_lib()
    except LibrsxUnavailable:
        pass
    if L is not None and buf:
        # Prefer C wipe (explicit_bzero-style)
        arr = (c_uint8 * len(buf)).from_buffer(buf)
        L.rsx_wipe(ctypes.cast(arr, c_void_p), len(buf))
    else:
        for i in range(len(buf)):
            buf[i] = 0


def password_bytearray(password) -> bytearray:
    """Always copy into a fresh bytearray (wiped after the C call; caller buffer untouched)."""
    if isinstance(password, str):
        return bytearray(password.encode("utf-8"))
    if isinstance(password, (bytes, bytearray, memoryview)):
        return bytearray(password)
    raise TypeError("password must be str, bytes, or bytearray")


def _bytes_like(v, what="data") -> bytes:
    """Strict: bytes/bytearray/memoryview only. Never bytes(int) (that yields NUL bytes)."""
    if not isinstance(v, (bytes, bytearray, memoryview)):
        raise TypeError("%s must be bytes-like, got %s" % (what, type(v).__name__))
    return bytes(v)

def _u8(data) -> tuple:
    """Return (POINTER(c_uint8), length) for read-only input; empty -> (None, 0)."""
    if data is None:
        return None, 0
    if not isinstance(data, (bytes, bytearray, memoryview)):
        # bytes(5) would silently become five NUL bytes; refuse anything not bytes-like
        raise TypeError("expected bytes, bytearray or memoryview, got %s" % type(data).__name__)
    if isinstance(data, bytearray):
        if not data:
            return None, 0
        arr = (c_uint8 * len(data)).from_buffer(data)
        return ctypes.cast(arr, POINTER(c_uint8)), len(data)
    b = _bytes_like(data, "data")
    if not b:
        return None, 0
    arr = (c_uint8 * len(b)).from_buffer_copy(b)
    return ctypes.cast(arr, POINTER(c_uint8)), len(b)


def _out_buf(n: int):
    return (c_uint8 * n)()


def abi_version() -> int:
    return int(_get_lib().rsx_abi_version())


# ---------------------------------------------------------------------------
# Primitives
# ---------------------------------------------------------------------------
def wipe(buf: bytearray) -> None:
    wipe_bytearray(buf)


def ct_eq(a, b) -> bool:
    L = _get_lib()
    ba, la = _u8(a)
    bb, lb = _u8(b)
    if la != lb:
        return False
    if la == 0:
        return True
    return bool(L.rsx_ct_eq(ba, bb, la))


def random_bytes(n: int) -> bytes:
    L = _get_lib()
    out = _out_buf(n)
    _raise_rc(L.rsx_random(out, n), "rsx_random")
    return bytes(out)


def sha256(msg) -> bytes:
    L = _get_lib()
    p, n = _u8(msg)
    out = _out_buf(32)
    L.rsx_sha256(p, n, out)
    return bytes(out)


def hmac_sha256(key, msg) -> bytes:
    L = _get_lib()
    pk, nk = _u8(key)
    pm, nm = _u8(msg)
    out = _out_buf(32)
    L.rsx_hmac_sha256(pk, nk, pm, nm, out)
    return bytes(out)


def hkdf_sha256(ikm, salt, info, length: int) -> bytes:
    L = _get_lib()
    pi, ni = _u8(ikm)
    ps, ns = _u8(salt)
    pf, nf = _u8(info)
    out = _out_buf(length)
    _raise_rc(L.rsx_hkdf_sha256(pi, ni, ps, ns, pf, nf, out, length), "rsx_hkdf_sha256")
    return bytes(out)


def pbkdf2_sha256(password, salt, iters: int, dklen: int = 32) -> bytes:
    L = _get_lib()
    pw = password_bytearray(password)
    try:
        pp, np = _u8(pw)
        ps, ns = _u8(salt)
        out = _out_buf(dklen)
        _raise_rc(
            L.rsx_pbkdf2_sha256(pp, np, ps, ns, c_uint32(iters), out, dklen),
            "rsx_pbkdf2_sha256",
        )
        return bytes(out)
    finally:
        wipe_bytearray(pw)


def blake2b(msg, key=b"", out_len: int = 64) -> bytes:
    L = _get_lib()
    pm, nm = _u8(msg)
    pk, nk = _u8(key)
    out = _out_buf(out_len)
    _raise_rc(L.rsx_blake2b(pm, nm, pk, nk, out, out_len), "rsx_blake2b")
    return bytes(out)


def argon2id(password, salt, t: int, m_kib: int, p: int, out_len: int = 32) -> bytes:
    L = _get_lib()
    pw = password_bytearray(password)
    try:
        pp, np = _u8(pw)
        ps, ns = _u8(salt)
        out = _out_buf(out_len)
        _raise_rc(
            L.rsx_argon2id(pp, np, ps, ns, t, m_kib, p, out, out_len),
            "rsx_argon2id",
        )
        return bytes(out)
    finally:
        wipe_bytearray(pw)


def argon2id_ext(
    password,
    salt,
    t: int,
    m_kib: int,
    p: int,
    secret=b"",
    ad=b"",
    out_len: int = 32,
) -> bytes:
    L = _get_lib()
    pw = password_bytearray(password)
    try:
        pp, np = _u8(pw)
        ps, ns = _u8(salt)
        psec, nsec = _u8(secret)
        pad, nad = _u8(ad)
        out = _out_buf(out_len)
        _raise_rc(
            L.rsx_argon2id_ext(pp, np, ps, ns, psec, nsec, pad, nad, t, m_kib, p, out, out_len),
            "rsx_argon2id_ext",
        )
        return bytes(out)
    finally:
        wipe_bytearray(pw)


def chacha20(key, nonce, data, counter: int = 1) -> bytes:
    L = _get_lib()
    key = bytes(key)
    nonce = bytes(nonce)
    if len(key) != 32 or len(nonce) != 12:
        raise ParamError("bad key/nonce length")
    data = _bytes_like(data, "data")
    pk = (c_uint8 * 32).from_buffer_copy(key)
    pn = (c_uint8 * 12).from_buffer_copy(nonce)
    pin, n = _u8(data)
    out = _out_buf(n) if n else _out_buf(1)
    L.rsx_chacha20(pk, pn, c_uint32(counter), pin, out if n else None, n)
    # wipe key copy in ctypes buffer
    L.rsx_wipe(ctypes.cast(pk, c_void_p), 32)
    return bytes(out[:n]) if n else b""


def aead_encrypt(key, nonce, aad, plaintext) -> tuple[bytes, bytes]:
    L = _get_lib()
    key = bytes(key)
    nonce = bytes(nonce)
    if len(key) != 32 or len(nonce) != 12:
        raise ParamError("bad key/nonce length")
    pk = (c_uint8 * 32).from_buffer_copy(key)
    pn = (c_uint8 * 12).from_buffer_copy(nonce)
    pa, na = _u8(aad)
    pt = _bytes_like(plaintext, "plaintext")
    ppt, npt = _u8(pt)
    ct = _out_buf(npt) if npt else _out_buf(1)
    tag = _out_buf(16)
    _raise_rc(
        L.rsx_aead_encrypt(pk, pn, pa, na, ppt, npt, ct if npt else None, tag),
        "rsx_aead_encrypt",
    )
    L.rsx_wipe(ctypes.cast(pk, c_void_p), 32)
    return (bytes(ct[:npt]) if npt else b"", bytes(tag))


def aead_decrypt(key, nonce, aad, ciphertext, tag) -> bytes:
    L = _get_lib()
    key = bytes(key)
    nonce = bytes(nonce)
    tag = bytes(tag)
    if len(key) != 32 or len(nonce) != 12 or len(tag) != 16:
        raise ParamError("bad key/nonce/tag length")
    pk = (c_uint8 * 32).from_buffer_copy(key)
    pn = (c_uint8 * 12).from_buffer_copy(nonce)
    ptag = (c_uint8 * 16).from_buffer_copy(tag)
    pa, na = _u8(aad)
    ct = bytes(ciphertext)
    pct, nct = _u8(ct)
    pt = _out_buf(nct) if nct else _out_buf(1)
    rc = L.rsx_aead_decrypt(pk, pn, pa, na, pct, nct, ptag, pt if nct else None)
    L.rsx_wipe(ctypes.cast(pk, c_void_p), 32)
    _raise_rc(rc, "rsx_aead_decrypt")
    return bytes(pt[:nct]) if nct else b""


def open1(password, blob) -> bytes:
    """Legacy RSX1 via C (currently stub → InternalError)."""
    L = _get_lib()
    pw = password_bytearray(password)
    try:
        pp, np = _u8(pw)
        pb, nb = _u8(blob)
        out_ptr = POINTER(c_uint8)()
        out_len = c_size_t(0)
        rc = L.rsx_open1(pp, np, pb, nb, ctypes.byref(out_ptr), ctypes.byref(out_len))
        _raise_rc(rc, "rsx_open1")
        try:
            return ctypes.string_at(out_ptr, out_len.value)
        finally:
            L.rsx_free(out_ptr)
    finally:
        wipe_bytearray(pw)


def open2(password, server_key, blob) -> bytes:
    """Legacy RSX2 via C (currently stub → InternalError)."""
    L = _get_lib()
    pw = password_bytearray(password)
    try:
        sk = bytes(server_key)
        if len(sk) != 32:
            raise ParamError("server key must be 32 bytes")
        psk = (c_uint8 * 32).from_buffer_copy(sk)
        pp, np = _u8(pw)
        pb, nb = _u8(blob)
        out_ptr = POINTER(c_uint8)()
        out_len = c_size_t(0)
        rc = L.rsx_open2(
            pp, np, psk, pb, nb, ctypes.byref(out_ptr), ctypes.byref(out_len)
        )
        L.rsx_wipe(ctypes.cast(psk, c_void_p), 32)
        _raise_rc(rc, "rsx_open2")
        try:
            return ctypes.string_at(out_ptr, out_len.value)
        finally:
            L.rsx_free(out_ptr)
    finally:
        wipe_bytearray(pw)


# ---------------------------------------------------------------------------
# Session / STREAM (RSX3)
# ---------------------------------------------------------------------------
class Session:
    """Opaque librsx session. Holds only a C pointer — no raw keys in Python."""

    __slots__ = ("_ptr", "_path")

    def __init__(self, ptr, path: str):
        if not ptr:
            raise AuthError("null session")
        self._ptr = ptr
        self._path = path

    @property
    def path(self) -> str:
        return self._path

    def closed(self) -> bool:
        return self._ptr is None

    def close(self) -> None:
        if self._ptr is not None:
            _get_lib().rsx_session_close(self._ptr)
            self._ptr = None

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        self.close()
        return False

    def __del__(self):
        try:
            self.close()
        except Exception:
            pass

    def _require(self):
        if self._ptr is None:
            raise ParamError("session closed")
        return self._ptr

    def change_password(self, new_password, keymap_path: str | None = None) -> None:
        """Rewrap KEK under new password (KXAI v2: fresh salt+nonce)."""
        L = _get_lib()
        path = keymap_path or self._path
        pw = password_bytearray(new_password)
        try:
            pp, np = _u8(pw)
            _raise_rc(
                L.rsx_session_change_password(
                    self._require(), pp, np, os.fsencode(path)
                ),
                "rsx_session_change_password",
            )
        finally:
            wipe_bytearray(pw)

    def encrypt_to(self, out_path: str, data, aad=b"") -> None:
        """RSX3 STREAM encrypt bytes to out_path (.partial then rename)."""
        L = _get_lib()
        err = c_int(0)
        pa, na = _u8(aad)
        st = L.rsx_stream_encrypt_open(
            self._require(), out_path.encode("utf-8"), pa, na, ctypes.byref(err)
        )
        if not st:
            _raise_rc(err.value or RSX_E_INTERNAL, "rsx_stream_encrypt_open")
        try:
            data = _bytes_like(data, "data")
            # write in CHUNK-sized pieces
            view = memoryview(data)
            off = 0
            while off < len(view):
                chunk = view[off : off + RSX_CHUNK_SIZE]
                buf = (c_uint8 * len(chunk)).from_buffer_copy(chunk)
                _raise_rc(
                    L.rsx_stream_write(st, buf, len(chunk)),
                    "rsx_stream_write",
                )
                off += len(chunk)
            _raise_rc(L.rsx_stream_final(st), "rsx_stream_final")
            st = None
        finally:
            if st:
                L.rsx_stream_abort(st)

    def decrypt_from(self, in_path: str, aad=b"") -> bytes:
        """RSX3 STREAM decrypt entire file to bytes."""
        L = _get_lib()
        err = c_int(0)
        pa, na = _u8(aad)
        st = L.rsx_stream_decrypt_open(
            self._require(), in_path.encode("utf-8"), pa, na, ctypes.byref(err)
        )
        if not st:
            _raise_rc(err.value or RSX_E_INTERNAL, "rsx_stream_decrypt_open")
        parts = []
        try:
            buf = _out_buf(RSX_CHUNK_SIZE)
            got = c_size_t(0)
            while True:
                rc = L.rsx_stream_read(st, buf, RSX_CHUNK_SIZE, ctypes.byref(got))
                if rc != RSX_OK:
                    L.rsx_stream_abort(st)
                    st = None
                    _raise_rc(rc, "rsx_stream_read")
                if got.value == 0:
                    break
                parts.append(bytes(buf[: got.value]))
            _raise_rc(L.rsx_stream_final(st), "rsx_stream_final")
            st = None
        finally:
            if st:
                L.rsx_stream_abort(st)
        return b"".join(parts)

    def encrypt_file(self, in_path: str, out_path: str = None, aad=b"") -> str:
        return encrypt_file(self, in_path, out_path=out_path, aad=aad)

    def decrypt_file(
        self, in_path: str, out_dir: str = None, out_path: str = None, aad=b""
    ) -> str:
        return decrypt_file(self, in_path, out_dir=out_dir, out_path=out_path, aad=aad)


def session_open(password, keymap_path: str) -> Session:
    """Unlock (or create) a KXAI keymap file. Password wiped before return."""
    L = _get_lib()
    pw = password_bytearray(password)
    try:
        err = c_int(0)
        pp, np = _u8(pw)
        path_b = os.fsencode(keymap_path)
        ptr = L.rsx_session_open(pp, np, path_b, ctypes.byref(err))
        if not ptr:
            _raise_rc(err.value or RSX_E_INTERNAL, "rsx_session_open")
        return Session(ptr, keymap_path)
    finally:
        wipe_bytearray(pw)


def default_session_keymap(port_path: str | None = None) -> str:
    """Path to session.kxai inside a .red-xai-port (or sibling)."""
    if port_path is None:
        port_path = os.environ.get("RSX_PORT_PATH", os.path.join(".", ".red-xai-port"))
    if port_path.endswith(SESSION_KEYMAP_NAME):
        return port_path
    # If given a port directory
    if os.path.isdir(port_path) or port_path.rstrip("/").endswith(".red-xai-port"):
        return os.path.join(port_path, SESSION_KEYMAP_NAME)
    # parent/.red-xai-port/session.kxai
    return os.path.join(port_path, ".red-xai-port", SESSION_KEYMAP_NAME)


def seal(session: Session, plaintext, aad=b"") -> bytes:
    if plaintext is None:
        raise TypeError("plaintext must be bytes-like, not None")
    """Seal opaque bytes as RSX3 via rsx_seal3 (in-memory, no temp files)."""
    if not isinstance(session, Session):
        raise TypeError("seal(session, plaintext) requires a Session (RSX3)")
    L = _get_lib()
    pa, na = _u8(aad)
    pt = _bytes_like(plaintext, "plaintext")
    ppt, npt = _u8(pt)
    out_ptr = POINTER(c_uint8)()
    out_len = c_size_t(0)
    rc = L.rsx_seal3(
        session._require(), pa, na, ppt, npt, ctypes.byref(out_ptr), ctypes.byref(out_len)
    )
    _raise_rc(rc, "rsx_seal3")
    try:
        return ctypes.string_at(out_ptr, out_len.value)
    finally:
        L.rsx_free(out_ptr)


def open_(session: Session, blob, aad=b"") -> bytes:
    if blob is None:
        raise TypeError("blob must be bytes-like, not None")
    """Open an RSX3 blob via rsx_open3 (in-memory)."""
    if not isinstance(session, Session):
        raise TypeError("open_(session, blob) requires a Session (RSX3)")
    L = _get_lib()
    blob = _bytes_like(blob, "blob")
    if blob[:4] != b"RSX3":
        raise FormatError("not an RSX3 blob")
    pa, na = _u8(aad)
    pb, nb = _u8(blob)
    out_ptr = POINTER(c_uint8)()
    out_len = c_size_t(0)
    rc = L.rsx_open3(
        session._require(), pa, na, pb, nb, ctypes.byref(out_ptr), ctypes.byref(out_len)
    )
    _raise_rc(rc, "rsx_open3")
    try:
        return ctypes.string_at(out_ptr, out_len.value)
    finally:
        L.rsx_free(out_ptr)


def _pack_file_payload(filename: str, data: bytes) -> bytes:
    name = os.path.basename(filename.replace("\\", "/")).encode("utf-8")
    if not name or len(name) > 255:
        raise ParamError("bad filename")
    return struct.pack(">H", len(name)) + name + struct.pack(">Q", len(data)) + data


def _unpack_file_payload(p: bytes):
    if len(p) < 10:
        raise FormatError("bad file payload")
    nl = struct.unpack(">H", p[:2])[0]
    if nl > 255 or len(p) < 2 + nl + 8:
        raise FormatError("bad file payload")
    name = p[2 : 2 + nl].decode("utf-8")
    size = struct.unpack(">Q", p[2 + nl : 10 + nl])[0]
    data = p[10 + nl :]
    if size != len(data):
        raise FormatError("file size mismatch")
    name = os.path.basename(name.replace("\\", "/")).lstrip(".")
    if not name:
        raise FormatError("bad filename")
    return name, data



# ---------------------------------------------------------------------------
# Archive / outer (ABI 2.6–2.8)
# ---------------------------------------------------------------------------
def _progress_and_cancel(progress, cancel):
    """Keep callback alive; cancel is threading.Event (or any object with is_set())."""
    flag = c_int(0)
    keep = []

    def _tick(done, total, _ud):
        if cancel is not None and getattr(cancel, "is_set", lambda: False)():
            flag.value = 1
        if progress is not None:
            try:
                progress(int(done), int(total))
            except Exception:
                pass

    cb = PROGRESS_CB(_tick)
    keep.append(cb)  # prevent GC for the duration of the C call
    return cb, flag, keep


def session_open_readonly(password, keymap_path: str):
    """Read-only unlock (ABI 2.6): never creates or writes keymap/gen."""
    L = _get_lib()
    pw = password_bytearray(password)
    err = c_int(0)
    warn = c_uint32(0)
    try:
        arr = (c_uint8 * len(pw)).from_buffer(pw)
        s = L.rsx_session_open_readonly(
            ctypes.cast(arr, POINTER(c_uint8)), len(pw),
            keymap_path.encode() if isinstance(keymap_path, str) else keymap_path,
            ctypes.byref(warn), ctypes.byref(err),
        )
    finally:
        wipe_bytearray(pw)
    if not s:
        _raise_rc(err.value or RSX_E_AUTH, "session_open_readonly")
    return Session(s, keymap_path if isinstance(keymap_path, str) else os.fsdecode(keymap_path)), int(warn.value)


def outer_wrap(session: "Session", inner: bytes) -> bytes:
    L = _get_lib()
    pin, lin = _u8(inner)
    out = POINTER(c_uint8)()
    ol = c_size_t(0)
    rc = L.rsx_outer_wrap(session._ptr, pin, lin, ctypes.byref(out), ctypes.byref(ol))
    _raise_rc(rc, "outer_wrap")
    try:
        return bytes(bytearray(out[: ol.value]))
    finally:
        if out:
            L.rsx_free(out)


def outer_unwrap(session: "Session", blob: bytes) -> bytes:
    L = _get_lib()
    pin, lin = _u8(blob)
    out = POINTER(c_uint8)()
    ol = c_size_t(0)
    rc = L.rsx_outer_unwrap(session._ptr, pin, lin, ctypes.byref(out), ctypes.byref(ol))
    _raise_rc(rc, "outer_unwrap")
    try:
        return bytes(bytearray(out[: ol.value]))
    finally:
        if out:
            L.rsx_free(out)


def encrypt_folder(session: "Session", src_dir: str, out_path: str, *,
                   aad=b"", flags: int = RSX_ARCH_COMPRESS, progress=None, cancel=None) -> str:
    L = _get_lib()
    pa, la = _u8(aad)
    cb, flag, keep = _progress_and_cancel(progress, cancel)
    rc = L.rsx_encrypt_folder(
        session._ptr,
        src_dir.encode() if isinstance(src_dir, str) else src_dir,
        out_path.encode() if isinstance(out_path, str) else out_path,
        pa, la, c_uint32(flags),
        cb,
        None,
        ctypes.byref(flag),
    )
    _ = keep
    _raise_rc(rc, "encrypt_folder")
    return out_path


def decrypt_folder(session: "Session", archive_path: str, dest_dir: str, *,
                   aad=b"", flags: int = 0, progress=None, cancel=None) -> str:
    L = _get_lib()
    pa, la = _u8(aad)
    cb, flag, keep = _progress_and_cancel(progress, cancel)
    rc = L.rsx_decrypt_folder(
        session._ptr,
        archive_path.encode() if isinstance(archive_path, str) else archive_path,
        dest_dir.encode() if isinstance(dest_dir, str) else dest_dir,
        pa, la, c_uint32(flags),
        cb,
        None,
        ctypes.byref(flag),
    )
    _ = keep
    _raise_rc(rc, "decrypt_folder")
    return dest_dir


def encrypt_drive(session: "Session", device_or_image: str, out_path: str, *,
                  aad=b"", flags: int = RSX_ARCH_COMPRESS, progress=None, cancel=None) -> str:
    L = _get_lib()
    pa, la = _u8(aad)
    cb, flag, keep = _progress_and_cancel(progress, cancel)
    rc = L.rsx_encrypt_drive(
        session._ptr,
        device_or_image.encode() if isinstance(device_or_image, str) else device_or_image,
        out_path.encode() if isinstance(out_path, str) else out_path,
        pa, la, c_uint32(flags),
        cb,
        None,
        ctypes.byref(flag),
    )
    _ = keep
    _raise_rc(rc, "encrypt_drive")
    return out_path


def decrypt_drive(session: "Session", archive_path: str, dest_path: str, *,
                  aad=b"", flags: int = 0, confirm_device_name: str | None = None,
                  progress=None, cancel=None) -> str:
    L = _get_lib()
    pa, la = _u8(aad)
    cb, flag, keep = _progress_and_cancel(progress, cancel)
    conf = None
    if confirm_device_name is not None:
        conf = confirm_device_name.encode() if isinstance(confirm_device_name, str) else confirm_device_name
    rc = L.rsx_decrypt_drive(
        session._ptr,
        archive_path.encode() if isinstance(archive_path, str) else archive_path,
        dest_path.encode() if isinstance(dest_path, str) else dest_path,
        pa, la, c_uint32(flags),
        conf,
        cb,
        None,
        ctypes.byref(flag),
    )
    _ = keep
    _raise_rc(rc, "decrypt_drive")
    return dest_path



# ---------------------------------------------------------------------------
# ABI 2.9–2.11: HW-bound, duress, ratchet, archive preview
# ---------------------------------------------------------------------------
def hw_token() -> bytes:
    L = _get_lib()
    out = (c_uint8 * 32)()
    _raise_rc(L.rsx_hw_token(out), "hw_token")
    return bytes(out)

def hw_provider_strength() -> int:
    """RSX_HW_STRENGTH_* of the provider used by the last hw-token call.
    UIs must not claim copy protection below RSX_HW_STRENGTH_OS_SEALED."""
    return int(_get_lib().rsx_hw_provider_strength())


def argon2_mem_cap() -> int:
    return int(_get_lib().rsx_argon2_mem_cap())


def argon2_set_mem_cap(m_kib: int) -> None:
    """Explicit opt-in to accept Argon2 headers above 1 GiB (max RSX_ARGON2_M_MAX)."""
    _raise_rc(_get_lib().rsx_argon2_set_mem_cap(c_uint32(m_kib)), "argon2_set_mem_cap")


def hw_token_ex() -> tuple[bytes, int]:
    """Return (token, flags). flags are RSX_HW_FLAG_*; RSX_HW_FLAG_WEAK means the machine-id fallback was used."""
    L = _get_lib()
    out = (c_uint8 * 32)(); fl = c_uint32(0)
    _raise_rc(L.rsx_hw_token_ex(out, fl), "hw_token_ex")
    return bytes(out), int(fl.value)

def hw_provider_name() -> str:
    """Name of the provider that satisfied the last hardware-token request."""
    r = _get_lib().rsx_hw_provider_name()
    return r.decode("utf-8", "replace") if r else ""

def hw_provider_strength() -> int:
    """RSX_HW_STRENGTH_* of the provider that satisfied the last request."""
    return int(_get_lib().rsx_hw_provider_strength())

HW_WEAK_NOTE = "This hardware lock binds the file to this machine but adds no secrecy or copy protection."

def hw_strength_note(strength: int | None = None) -> str:
    """User-facing wording for the provider strength. Only OS-sealed and TPM providers protect the token."""
    st = hw_provider_strength() if strength is None else strength
    if st >= RSX_HW_STRENGTH_HARDWARE:
        return "Hardware lock: token held by the TPM."
    if st == RSX_HW_STRENGTH_OS_SEALED:
        return "Hardware lock: token sealed by the operating system for this user."
    if st in (RSX_HW_STRENGTH_BINDING, RSX_HW_STRENGTH_WEAK):
        return HW_WEAK_NOTE
    return "No hardware token obtained."

def session_create_hw(password, keymap_path: str, token: bytes | None = None):
    L = _get_lib()
    tok = token or hw_token()
    if len(tok) != 32:
        raise ParamError("hw token must be 32 bytes")
    pw = password_bytearray(password)
    err = c_int(0); warn = c_uint32(0)
    try:
        arr = (c_uint8 * len(pw)).from_buffer(pw)
        ta = (c_uint8 * 32).from_buffer_copy(tok)
        s = L.rsx_session_create_hw(
            ctypes.cast(arr, POINTER(c_uint8)), len(pw),
            os.fsencode(keymap_path), ta, ctypes.byref(warn), ctypes.byref(err))
    finally:
        wipe_bytearray(pw)
    if not s:
        _raise_rc(err.value or RSX_E_HW, "session_create_hw")
    return Session(s, keymap_path), int(warn.value)

def session_open_hw(password, keymap_path: str, token: bytes | None = None, min_gen: int = 0):
    L = _get_lib()
    tok = token or hw_token()
    pw = password_bytearray(password)
    err = c_int(0); warn = c_uint32(0)
    try:
        arr = (c_uint8 * len(pw)).from_buffer(pw)
        ta = (c_uint8 * 32).from_buffer_copy(tok)
        s = L.rsx_session_open_hw(
            ctypes.cast(arr, POINTER(c_uint8)), len(pw),
            os.fsencode(keymap_path), ta, c_uint64(min_gen),
            ctypes.byref(warn), ctypes.byref(err))
    finally:
        wipe_bytearray(pw)
    if not s:
        _raise_rc(err.value or RSX_E_HW, "session_open_hw")
    return Session(s, keymap_path), int(warn.value)

def duress_size(band: int, n_slots: int) -> int:
    return int(_get_lib().rsx_duress_size(c_uint32(band), c_uint32(n_slots)))

def duress_seal(passwords, plains, *, n_slots: int = RSX_DURESS_SLOTS, band: int = 0) -> bytes:
    """passwords/plains: parallel sequences of bytes-like. n_keys = len(passwords)."""
    L = _get_lib()
    n_keys = len(passwords)
    if n_keys != len(plains):
        raise ParamError("passwords/plains length mismatch")
    pw_bufs = [password_bytearray(p) if not isinstance(p, (bytes, bytearray)) else bytearray(p) for p in passwords]
    pl_bufs = [bytearray(x) for x in plains]
    try:
        pw_ptrs = (POINTER(c_uint8) * n_keys)()
        pw_lens = (c_size_t * n_keys)()
        pl_ptrs = (POINTER(c_uint8) * n_keys)()
        pl_lens = (c_size_t * n_keys)()
        keep = []
        for i in range(n_keys):
            a = (c_uint8 * len(pw_bufs[i])).from_buffer(pw_bufs[i]); keep.append(a)
            pw_ptrs[i] = ctypes.cast(a, POINTER(c_uint8)); pw_lens[i] = len(pw_bufs[i])
            b = (c_uint8 * len(pl_bufs[i])).from_buffer(pl_bufs[i]); keep.append(b)
            pl_ptrs[i] = ctypes.cast(b, POINTER(c_uint8)); pl_lens[i] = len(pl_bufs[i])
        out = POINTER(c_uint8)(); ol = c_size_t(0)
        rc = L.rsx_duress_seal(pw_ptrs, pw_lens, pl_ptrs, pl_lens,
                               c_uint32(n_keys), c_uint32(n_slots), c_uint32(band),
                               ctypes.byref(out), ctypes.byref(ol))
        _raise_rc(rc, "duress_seal")
        try:
            return bytes(bytearray(out[: ol.value]))
        finally:
            if out: L.rsx_free(out)
    finally:
        for b in pw_bufs: wipe_bytearray(b)

def duress_open(password, blob: bytes, *, n_slots: int = RSX_DURESS_SLOTS) -> bytes:
    L = _get_lib()
    pw = password_bytearray(password)
    try:
        pp, np = _u8(pw)
        pb, nb = _u8(blob)
        out = POINTER(c_uint8)(); ol = c_size_t(0)
        rc = L.rsx_duress_open(pp, np, pb, nb, c_uint32(n_slots), ctypes.byref(out), ctypes.byref(ol))
        _raise_rc(rc, "duress_open")
        try:
            return bytes(bytearray(out[: ol.value]))
        finally:
            if out: L.rsx_free(out)
    finally:
        wipe_bytearray(pw)

class Ratchet:
    """Forward-secure ratchet (ABI 2.11). Close explicitly or use as context manager."""
    __slots__ = ("_ptr",)
    def __init__(self, ptr):
        if not ptr: raise InternalError("null ratchet")
        self._ptr = ptr
    @classmethod
    def create(cls, master: bytes, salt: bytes | None = None) -> "Ratchet":
        if len(master) != 32: raise ParamError("master must be 32 bytes")
        L = _get_lib(); err = c_int(0)
        ma = (c_uint8 * 32).from_buffer_copy(master)
        sa = None
        if salt is not None:
            if len(salt) != 16: raise ParamError("salt must be 16 bytes")
            sa = (c_uint8 * 16).from_buffer_copy(salt)
        r = L.rsx_ratchet_create(ma, sa, ctypes.byref(err))
        if not r: _raise_rc(err.value or RSX_E_INTERNAL, "ratchet_create")
        return cls(r)
    def close(self):
        if self._ptr is not None:
            _get_lib().rsx_ratchet_close(self._ptr); self._ptr = None
    def __enter__(self): return self
    def __exit__(self, *exc): self.close(); return False
    def __del__(self):
        try: self.close()
        except Exception: pass
    def index(self) -> int:
        v = c_uint64(0)
        _raise_rc(_get_lib().rsx_ratchet_index(self._ptr, ctypes.byref(v)), "ratchet_index")
        return int(v.value)
    def next(self) -> bytes:
        mk = (c_uint8 * 32)()
        _raise_rc(_get_lib().rsx_ratchet_next(self._ptr, mk), "ratchet_next")
        return bytes(mk)
    def seal(self, plaintext, aad=b"") -> bytes:
        L = _get_lib(); pa, na = _u8(aad); pp, np = _u8(plaintext)
        out = POINTER(c_uint8)(); ol = c_size_t(0)
        _raise_rc(L.rsx_ratchet_seal(self._ptr, pa, na, pp, np, ctypes.byref(out), ctypes.byref(ol)), "ratchet_seal")
        try: return bytes(bytearray(out[: ol.value]))
        finally:
            if out: L.rsx_free(out)
    def open(self, blob, aad=b"") -> bytes:
        L = _get_lib(); pa, na = _u8(aad); pb, nb = _u8(blob)
        out = POINTER(c_uint8)(); ol = c_size_t(0)
        _raise_rc(L.rsx_ratchet_open(self._ptr, pa, na, pb, nb, ctypes.byref(out), ctypes.byref(ol)), "ratchet_open")
        try: return bytes(bytearray(out[: ol.value]))
        finally:
            if out: L.rsx_free(out)

def archive_preview(session: "Session", archive_path: str, *, aad=b"", cap: int = 4096):
    """Return (entries:list[dict], diag:dict). Entries with "rejected": True have an
    unsafe path (extract would refuse it); their path is blank. Never open preview paths directly."""
    if not (0 < cap <= RSX_PREVIEW_MAX_CAP):
        raise ValueError("cap must be 1..%d" % RSX_PREVIEW_MAX_CAP)
    L = _get_lib()
    pa, na = _u8(aad)
    entries = (_PreviewEntry * cap)()
    count = c_size_t(0)
    diag = _DiagReport()
    rc = L.rsx_archive_preview(
        session._ptr, os.fsencode(archive_path), pa, na,
        entries, c_size_t(cap), ctypes.byref(count), ctypes.byref(diag))
    _raise_rc(rc, "archive_preview")
    out = []
    for i in range(int(count.value)):
        e = entries[i]
        out.append({
            "path": bytes(e.path).split(b"\x00", 1)[0].decode("utf-8", "replace"),
            "type": int(e.type), "mode": int(e.mode),
            "size": int(e.size), "mtime": int(e.mtime),
            "rejected": int(e.type) == RSX_PREVIEW_REJECTED,
        })
    d = {
        "code": int(diag.code),
        "entries": int(diag.entries), "files": int(diag.files),
        "dirs": int(diag.dirs), "symlinks": int(diag.symlinks),
        "total_bytes": int(diag.total_bytes),
        "message": bytes(diag.message).split(b"\x00", 1)[0].decode("utf-8", "replace"),
    }
    return out, d


def encrypt_file(session: Session, in_path: str, out_path: str = None, aad=b"") -> str:
    """RSX3 STREAM encrypt a file (.partial + atomic rename). Packs basename+size."""
    if not isinstance(session, Session):
        raise TypeError("encrypt_file requires a Session")
    with open(in_path, "rb") as f:
        data = f.read()
    out_path = out_path or (in_path + FILE_EXT)
    if os.path.exists(out_path):
        raise FileExistsError(out_path)
    payload = _pack_file_payload(in_path, data)
    session.encrypt_to(out_path, payload, aad=aad)
    return out_path


def decrypt_file(
    session: Session,
    in_path: str,
    out_dir: str = None,
    out_path: str = None,
    aad=b"",
) -> str:
    """RSX3 STREAM decrypt; writes only after full auth."""
    if not isinstance(session, Session):
        raise TypeError("decrypt_file requires a Session")
    payload = session.decrypt_from(in_path, aad=aad)
    name, data = _unpack_file_payload(payload)
    if out_path is None:
        base = out_dir or os.path.dirname(os.path.abspath(in_path))
        out_path = os.path.join(base, name)
    if os.path.exists(out_path):
        raise FileExistsError(out_path)
    # write via temp + rename for atomicity
    d = os.path.dirname(out_path) or "."
    fd, tmp = tempfile.mkstemp(prefix=".rsx-dec-", dir=d)
    try:
        os.write(fd, data)
        os.close(fd)
        fd = -1
        os.chmod(tmp, 0o600)
        os.rename(tmp, out_path)
        tmp = None
    finally:
        if fd >= 0:
            try:
                os.close(fd)
            except OSError:
                pass
        if tmp and os.path.exists(tmp):
            try:
                os.unlink(tmp)
            except OSError:
                pass
    return out_path


# Eager availability check (non-fatal)
try:
    _get_lib()
except LibrsxUnavailable:
    pass


# ---------------------------------------------------------------------------
# ABI 2.13: Ed25519 (RFC 8032), SHA-512, SHA-1 / HMAC-SHA1, HOTP (RFC 4226),
# TOTP (RFC 6238) and Argon2id PHC strings.
# ---------------------------------------------------------------------------
_abi213_bound = False


def _lib213():
    """librsx with the 2.13 symbols bound; LibrsxUnavailable if the loaded lib is older."""
    global _abi213_bound
    L = _get_lib()
    if _abi213_bound:
        return L
    P8, I64 = POINTER(c_uint8), ctypes.c_int64
    try:
        L.rsx_sha512.argtypes = [P8, c_size_t, P8]; L.rsx_sha512.restype = None
        L.rsx_sha1.argtypes = [P8, c_size_t, P8]; L.rsx_sha1.restype = None
        L.rsx_hmac_sha1.argtypes = [P8, c_size_t, P8, c_size_t, P8]; L.rsx_hmac_sha1.restype = None
        L.rsx_ed25519_seed_keypair.argtypes = [P8, P8, P8]
        L.rsx_ed25519_keypair.argtypes = [P8, P8]
        L.rsx_ed25519_sign.argtypes = [P8, P8, c_size_t, P8]
        L.rsx_ed25519_verify.argtypes = [P8, P8, c_size_t, P8]
        L.rsx_hotp.argtypes = [P8, c_size_t, ctypes.c_uint64, c_uint32, POINTER(c_uint32)]
        L.rsx_totp.argtypes = [P8, c_size_t, I64, I64, I64, c_uint32, POINTER(c_uint32)]
        L.rsx_totp_verify.argtypes = [P8, c_size_t, c_uint32, I64, I64, I64, c_uint32, c_uint32]
        L.rsx_phc_encode.argtypes = [c_uint32, c_uint32, c_uint32, P8, c_size_t, P8, c_size_t,
                                     ctypes.c_char_p, c_size_t, POINTER(c_size_t)]
        L.rsx_phc_parse.argtypes = [ctypes.c_char_p, c_size_t, POINTER(c_uint32), POINTER(c_uint32),
                                    POINTER(c_uint32), P8, c_size_t, POINTER(c_size_t),
                                    P8, c_size_t, POINTER(c_size_t)]
        L.rsx_phc_hash_password.argtypes = [P8, c_size_t, c_uint32, c_uint32, c_uint32,
                                            ctypes.c_char_p, c_size_t, POINTER(c_size_t)]
        L.rsx_phc_verify_password.argtypes = [P8, c_size_t, ctypes.c_char_p, c_size_t]
        for n in ("rsx_ed25519_seed_keypair", "rsx_ed25519_keypair", "rsx_ed25519_sign",
                  "rsx_ed25519_verify", "rsx_hotp", "rsx_totp", "rsx_totp_verify", "rsx_phc_encode",
                  "rsx_phc_parse", "rsx_phc_hash_password", "rsx_phc_verify_password"):
            getattr(L, n).restype = c_int
    except AttributeError as e:
        raise LibrsxUnavailable("librsx is older than ABI 2.13 (missing %s)" % e)
    _abi213_bound = True
    return L


def _fixed(data, n: int, what: str) -> bytes:
    b = _bytes_like(data, what)
    if len(b) != n:
        raise ValueError("%s must be %d bytes, got %d" % (what, n, len(b)))
    return b


def _in(b: bytes):
    """Pointer to a copy of b, or None for empty."""
    if not b:
        return None
    arr = (c_uint8 * len(b)).from_buffer_copy(b)
    return ctypes.cast(arr, POINTER(c_uint8))


def sha512(msg) -> bytes:
    L = _lib213(); p, n = _u8(msg); out = _out_buf(64)
    L.rsx_sha512(p, n, out); return bytes(out)


def sha1(msg) -> bytes:
    """SHA-1, provided for HOTP/TOTP interoperability only."""
    L = _lib213(); p, n = _u8(msg); out = _out_buf(20)
    L.rsx_sha1(p, n, out); return bytes(out)


def hmac_sha1(key, msg) -> bytes:
    L = _lib213(); pk, nk = _u8(key); pm, nm = _u8(msg); out = _out_buf(20)
    L.rsx_hmac_sha1(pk, nk, pm, nm, out); return bytes(out)


def ed25519_seed_keypair(seed) -> tuple:
    """RFC 8032 key pair from a 32-byte seed. Returns (public 32 bytes, private 64 bytes = seed||public)."""
    L = _lib213(); s = _fixed(seed, 32, "seed"); pub = _out_buf(32); priv = _out_buf(64)
    try:
        _raise_rc(L.rsx_ed25519_seed_keypair(_in(s), pub, priv), "rsx_ed25519_seed_keypair")
        return bytes(pub), bytes(priv)
    finally:
        ctypes.memset(priv, 0, 64)


def ed25519_keypair() -> tuple:
    L = _lib213(); pub = _out_buf(32); priv = _out_buf(64)
    try:
        _raise_rc(L.rsx_ed25519_keypair(pub, priv), "rsx_ed25519_keypair")
        return bytes(pub), bytes(priv)
    finally:
        ctypes.memset(priv, 0, 64)


def ed25519_sign(private_key, msg) -> bytes:
    L = _lib213(); k = _fixed(private_key, 64, "private_key"); pm, nm = _u8(msg); sig = _out_buf(64)
    _raise_rc(L.rsx_ed25519_sign(_in(k), pm, nm, sig), "rsx_ed25519_sign")
    return bytes(sig)


def ed25519_verify(public_key, msg, sig) -> bool:
    """True for a valid signature, False otherwise (strict RFC 8032 checks)."""
    L = _lib213(); pk = _fixed(public_key, 32, "public_key"); s = _fixed(sig, 64, "sig")
    pm, nm = _u8(msg)
    rc = L.rsx_ed25519_verify(_in(pk), pm, nm, _in(s))
    if rc == RSX_E_AUTH:
        return False
    _raise_rc(rc, "rsx_ed25519_verify")
    return True


def _otp_args(key, digits):
    if not isinstance(digits, int) or not 6 <= digits <= 8:
        raise ValueError("digits must be 6, 7 or 8")
    return _u8(key)


def hotp(key, counter: int, digits: int = 6) -> int:
    """RFC 4226 HOTP (HMAC-SHA1)."""
    L = _lib213(); pk, nk = _otp_args(key, digits); code = c_uint32()
    _raise_rc(L.rsx_hotp(pk, nk, counter, digits, ctypes.byref(code)), "rsx_hotp")
    return code.value


def totp(key, unix_time: int, digits: int = 6, step: int = 30, t0: int = 0) -> int:
    """RFC 6238 TOTP (HMAC-SHA1). Format with str(code).zfill(digits)."""
    L = _lib213(); pk, nk = _otp_args(key, digits); code = c_uint32()
    _raise_rc(L.rsx_totp(pk, nk, unix_time, t0, step, digits, ctypes.byref(code)), "rsx_totp")
    return code.value


def totp_verify(key, code: int, unix_time: int, digits: int = 6, step: int = 30, t0: int = 0,
                skew: int = 1) -> bool:
    L = _lib213(); pk, nk = _otp_args(key, digits)
    rc = L.rsx_totp_verify(pk, nk, code, unix_time, t0, step, digits, skew)
    if rc == RSX_E_AUTH:
        return False
    _raise_rc(rc, "rsx_totp_verify")
    return True


_PHC_CAP = 512


def phc_encode(t: int, m_kib: int, p: int, salt, hash_) -> str:
    """Encode an Argon2id PHC string: $argon2id$v=19$m=..,t=..,p=..$salt$hash."""
    L = _lib213(); ps, ns = _u8(salt); ph, nh = _u8(hash_)
    out = ctypes.create_string_buffer(_PHC_CAP); n = c_size_t()
    _raise_rc(L.rsx_phc_encode(t, m_kib, p, ps, ns, ph, nh, out, _PHC_CAP, ctypes.byref(n)),
              "rsx_phc_encode")
    return out.raw[: n.value].decode("ascii")


def phc_parse(phc: str) -> dict:
    """Parse a PHC string. Returns {'t','m_kib','p','salt','hash'}; FormatError if malformed."""
    L = _lib213(); s = phc.encode("ascii") if isinstance(phc, str) else _bytes_like(phc, "phc")
    t, m, p = c_uint32(), c_uint32(), c_uint32()
    salt = _out_buf(256); h = _out_buf(256); ns = c_size_t(); nh = c_size_t()
    _raise_rc(L.rsx_phc_parse(s, len(s), ctypes.byref(t), ctypes.byref(m), ctypes.byref(p),
                              salt, 256, ctypes.byref(ns), h, 256, ctypes.byref(nh)), "rsx_phc_parse")
    return {"t": t.value, "m_kib": m.value, "p": p.value,
            "salt": bytes(salt)[: ns.value], "hash": bytes(h)[: nh.value]}


def phc_hash_password(password, t: int = 3, m_kib: int = 65536, p: int = 1) -> str:
    """Hash a password with Argon2id (random salt) and return its PHC string."""
    L = _lib213(); pw = password_bytearray(password)
    try:
        pp, npw = _u8(pw)
        out = ctypes.create_string_buffer(_PHC_CAP); n = c_size_t()
        _raise_rc(L.rsx_phc_hash_password(pp, npw, t, m_kib, p, out, _PHC_CAP, ctypes.byref(n)),
                  "rsx_phc_hash_password")
        return out.raw[: n.value].decode("ascii")
    finally:
        wipe_bytearray(pw)


def phc_verify_password(password, phc: str) -> bool:
    L = _lib213(); pw = password_bytearray(password)
    s = phc.encode("ascii") if isinstance(phc, str) else _bytes_like(phc, "phc")
    try:
        pp, npw = _u8(pw)
        rc = L.rsx_phc_verify_password(pp, npw, s, len(s))
        if rc == RSX_E_AUTH:
            return False
        _raise_rc(rc, "rsx_phc_verify_password")
        return True
    finally:
        wipe_bytearray(pw)

