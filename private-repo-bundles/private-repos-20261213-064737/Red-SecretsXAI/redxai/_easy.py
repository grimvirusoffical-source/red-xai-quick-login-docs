"""Beginner API: four calls, sane defaults.

Default (mode="port"): uses the offline .red-xai-port keymap session
(<port>/session.kxai, librsx KXAI). The first call with no port shows the
GetMap setup prompt (Tk dialog when a display exists, else a CLI yes/no).
mode="password": self-contained, password-only file (embeds an ephemeral KXAI).

Default file output (output="image"): a red-X PNG saved as *.Red_SecretXAI
via redsecretsxai._image.encode_image. output="binary" writes the raw container.

Container (RXAI v2, shared by every SDK):
  "RXAI" | ver=2 | flags(1) | kxai_len(u16 BE) | name_len(u16 BE) | kxai | name | RSX3
  flags bit0 = password mode (kxai embedded), bit1 = text payload.
  The RSX3 AAD is every byte before the RSX3 blob (header + kxai + name).
"""
from __future__ import annotations

import base64
import os
import struct
import tempfile
from typing import Callable, Optional, Union

from redsecretsxai.safe_names import (
    UnsafeNameError,
    OutputExistsError,
    resolve_output,
    write_output,
)

FILE_EXT = ".Red_SecretXAI"
TEXT_PREFIX = "RXAI2."
_MAGIC = b"RXAI"
_VER = 2
_F_PASSWORD = 1
_F_TEXT = 2
_PNG_SIG = b"\x89PNG\r\n\x1a\n"
_HDR = struct.Struct(">4sBBHH")  # 10 bytes

Password = Union[str, bytes, bytearray]


class RedXAIError(Exception):
    """User-facing Red-XAI error (all errors below subclass this)."""


class WrongPasswordError(RedXAIError):
    def __init__(self, msg: str = "Wrong password or the file was changed"):
        super().__init__(msg)


class NotRedSecretError(RedXAIError):
    def __init__(self, msg: str = "Not a Red-SecretXAI file"):
        super().__init__(msg)


class NativeLibraryError(RedXAIError):
    def __init__(self, msg: str = "Red-XAI native library (librsx) is missing or failed to load"):
        super().__init__(msg)


class SetupDeclinedError(RedXAIError):
    def __init__(self, msg: str = ("Keymap setup was declined, so nothing was encrypted. "
                                    "Run again and accept, or use mode='password'.")):
        super().__init__(msg)


class NoKeymapError(RedXAIError):
    pass


class UnsafeFilenameError(RedXAIError):
    pass


class FileExistsRedXAIError(RedXAIError, FileExistsError):
    pass


def _native():
    try:
        try:
            from redxai import _librsx as N
        except ImportError:  # pragma: no cover
            from redsecretsxai import _librsx as N
        if not N.available():
            raise NativeLibraryError()
        return N
    except NativeLibraryError:
        raise
    except Exception as e:
        raise NativeLibraryError(
            "Red-XAI native library (librsx) is missing or failed to load: %s" % e
        ) from e


def _pw(password: Password) -> bytes:
    if password is None:
        raise RedXAIError("A password is required")
    return password.encode("utf-8") if isinstance(password, str) else bytes(password)


def _map(e: BaseException) -> BaseException:
    if isinstance(e, RedXAIError):
        return e
    if isinstance(e, UnsafeNameError):
        return UnsafeFilenameError(str(e))
    if isinstance(e, OutputExistsError):
        return FileExistsRedXAIError(str(e))
    try:
        N = _native()
        if isinstance(e, N.AuthError):
            return WrongPasswordError()
        if isinstance(e, N.FormatError):
            return NotRedSecretError()
    except NativeLibraryError as ne:
        return ne
    return RedXAIError(str(e) or e.__class__.__name__)


def _pack(flags: int, kxai: bytes, name: str) -> bytes:
    nb = name.encode("utf-8")
    if len(nb) > 255:
        raise RedXAIError("Filename is too long (max 255 bytes)")
    return _HDR.pack(_MAGIC, _VER, flags, len(kxai), len(nb)) + kxai + nb


def _unpack(data: bytes):
    if data[:8] == _PNG_SIG:
        raise NotRedSecretError("PNG passed where a container was expected")
    if len(data) < _HDR.size or data[:4] != _MAGIC:
        raise NotRedSecretError()
    magic, ver, flags, klen, nlen = _HDR.unpack_from(data)
    if ver != _VER:
        raise NotRedSecretError("Unsupported Red-SecretXAI container version %d" % ver)
    off = _HDR.size
    if len(data) < off + klen + nlen + 4:
        raise NotRedSecretError()
    kxai = data[off:off + klen]
    off += klen
    try:
        name = data[off:off + nlen].decode("utf-8")
    except UnicodeDecodeError:
        raise NotRedSecretError("Corrupt filename field")
    off += nlen
    aad, rsx3 = data[:off], data[off:]
    if rsx3[:4] != b"RSX3":
        raise NotRedSecretError()
    return flags, kxai, name, aad, rsx3


def _rm(td: str) -> None:
    import shutil
    shutil.rmtree(td, ignore_errors=True)


def _port_session(password: Password, port_path, on_setup_prompt, create: bool):
    from redsecretsxai import rsx_keymap as K
    N = _native()
    port = K.default_port_path(port_path)
    kxai = os.path.join(port, K.PORT_SESSION_KXAI)
    if os.path.isfile(kxai):
        try:
            return N.session_open(_pw(password), kxai), None, b""
        except Exception as e:
            raise _map(e) from e
    if not create:
        raise NoKeymapError(
            "No .red-xai-port keymap here yet. Encrypt once to create it "
            "(you'll be asked), or use mode='password'."
        )
    prompt = on_setup_prompt if on_setup_prompt is not None else K.default_setup_prompt
    try:
        decision = K._normalize_decision(prompt())
    except Exception as e:
        raise RedXAIError("Setup prompt failed: %s" % e) from e
    if decision != "accept":
        raise SetupDeclinedError()
    os.makedirs(port, exist_ok=True)
    try:
        sess = N.session_open(_pw(password), kxai)
    except Exception as e:
        raise _map(e) from e
    try:
        os.chmod(kxai, 0o600)
    except OSError:
        pass
    return sess, None, b""


def _password_session(password: Password):
    N = _native()
    td = tempfile.mkdtemp(prefix="redxai-")
    km = os.path.join(td, "session.kxai")
    try:
        sess = N.session_open(_pw(password), km)
        with open(km, "rb") as f:
            kxai = f.read()
        return sess, td, kxai
    except Exception:
        _rm(td)
        raise


def _open_with(password, flags, kxai, create_port=False, port_path=None, on_setup_prompt=None):
    N = _native()
    if flags & _F_PASSWORD:
        if not kxai:
            raise NotRedSecretError("Password-mode file is missing its key material")
        td = tempfile.mkdtemp(prefix="redxai-")
        km = os.path.join(td, "session.kxai")
        with open(km, "wb") as f:
            f.write(kxai)
        try:
            return N.session_open(_pw(password), km), td
        except Exception as e:
            _rm(td)
            raise _map(e) from e
    sess, td, _ = _port_session(password, port_path, on_setup_prompt, create=create_port)
    return sess, td


def _wrap_image(container: bytes) -> bytes:
    from redsecretsxai._image import encode_image
    return encode_image(container)


def _unwrap_image(data: bytes) -> bytes:
    if data[:8] != _PNG_SIG:
        return data
    try:
        from redsecretsxai._image import decode_image
    except Exception as e:  # pragma: no cover
        raise NotRedSecretError(
            "This is a red-X image .Red_SecretXAI; the image decoder failed to load: %s" % e
        ) from e
    try:
        return decode_image(data)
    except Exception as e:
        raise NotRedSecretError("Not a Red-SecretXAI image (or the image is damaged)") from e


# --------------------------------------------------------------------------- public API
def encrypt_file(
    path: str,
    password: Password,
    *,
    mode: str = "port",
    output: str = "image",
    port_path: Optional[str] = None,
    on_setup_prompt: Optional[Callable[[], object]] = None,
    overwrite: bool = False,
) -> str:
    """Encrypt a file. Returns the path to ``*.Red_SecretXAI``.

    mode="port" (default): uses .red-xai-port; first call shows the GetMap setup prompt.
    mode="password": self-contained (embeds an ephemeral KXAI; no port).
    output="image" (default): red-X PNG. output="binary": raw RXAI container.
    """
    N = _native()
    if not os.path.isfile(path):
        raise RedXAIError("File not found: %s" % path)
    if mode not in ("port", "password"):
        raise RedXAIError("mode must be 'port' or 'password'")
    if output not in ("image", "binary"):
        raise RedXAIError("output must be 'image' or 'binary'")
    out = path + FILE_EXT
    if os.path.lexists(out) and not overwrite:
        raise FileExistsRedXAIError("%s already exists — not overwriting. "
                                    "Move it away or pass overwrite=True." % out)
    name = os.path.basename(path)
    try:
        with open(path, "rb") as f:
            data = f.read()
        if mode == "password":
            sess, td, kxai = _password_session(password)
            flags = _F_PASSWORD
        else:
            sess, td, kxai = _port_session(password, port_path, on_setup_prompt, create=True)
            flags = 0
        try:
            hdr = _pack(flags, kxai, name)
            blob = N.seal(sess, data, aad=hdr)
            container = hdr + blob
            payload = _wrap_image(container) if output == "image" else container
            write_output(out, payload, overwrite=overwrite)
            return out
        finally:
            try:
                sess.close()
            except Exception:
                pass
            if td:
                _rm(td)
    except RedXAIError:
        raise
    except Exception as e:
        raise _map(e) from e


def decrypt_file(
    path: str,
    password: Password,
    *,
    out_dir: Optional[str] = None,
    mode: Optional[str] = None,
    port_path: Optional[str] = None,
    on_setup_prompt: Optional[Callable[[], object]] = None,
    overwrite: bool = False,
) -> str:
    """Decrypt a ``.Red_SecretXAI``. Returns the path of the restored file.

    The stored filename is sanitized (basename only; ``..``, absolute paths, drive
    letters, UNC, NUL, separators, Windows reserved names and leading dots are
    rejected). Existing files are never overwritten unless overwrite=True.
    """
    N = _native()
    if not os.path.isfile(path):
        raise RedXAIError("File not found: %s" % path)
    try:
        with open(path, "rb") as f:
            raw = f.read()
        container = _unwrap_image(raw)
        flags, kxai, name, aad, rsx3 = _unpack(container)
        if mode == "password" and not (flags & _F_PASSWORD):
            raise RedXAIError("This file was encrypted with the port keymap; omit mode='password'.")
        if mode == "port" and (flags & _F_PASSWORD):
            raise RedXAIError("This file is password-only; use mode='password'.")
        dest_dir = out_dir or os.path.dirname(os.path.abspath(path)) or "."
        out_path = resolve_output(dest_dir, name, overwrite=overwrite)
        sess, td = _open_with(password, flags, kxai, create_port=False,
                              port_path=port_path, on_setup_prompt=on_setup_prompt)
        try:
            plain = N.open_(sess, rsx3, aad=aad)
            write_output(out_path, plain, overwrite=overwrite)
            return out_path
        finally:
            try:
                sess.close()
            except Exception:
                pass
            if td:
                _rm(td)
    except RedXAIError:
        raise
    except Exception as e:
        raise _map(e) from e


def encrypt_text(
    text: str,
    password: Password,
    *,
    mode: str = "port",
    port_path: Optional[str] = None,
    on_setup_prompt: Optional[Callable[[], object]] = None,
) -> str:
    """Encrypt a string; returns armored text (``RXAI2.`` + base64)."""
    N = _native()
    if not isinstance(text, str):
        raise RedXAIError("text must be a string")
    if mode not in ("port", "password"):
        raise RedXAIError("mode must be 'port' or 'password'")
    try:
        if mode == "password":
            sess, td, kxai = _password_session(password)
            flags = _F_PASSWORD | _F_TEXT
        else:
            sess, td, kxai = _port_session(password, port_path, on_setup_prompt, create=True)
            flags = _F_TEXT
        try:
            hdr = _pack(flags, kxai, "text")
            blob = N.seal(sess, text.encode("utf-8"), aad=hdr)
            return TEXT_PREFIX + base64.b64encode(hdr + blob).decode("ascii")
        finally:
            try:
                sess.close()
            except Exception:
                pass
            if td:
                _rm(td)
    except RedXAIError:
        raise
    except Exception as e:
        raise _map(e) from e


def decrypt_text(
    blob_or_str: Union[str, bytes],
    password: Password,
    *,
    mode: Optional[str] = None,
    port_path: Optional[str] = None,
    on_setup_prompt: Optional[Callable[[], object]] = None,
) -> str:
    """Decrypt armored text from :func:`encrypt_text`."""
    N = _native()
    try:
        if isinstance(blob_or_str, bytes):
            s = blob_or_str.decode("ascii", "ignore").strip()
        else:
            s = blob_or_str.strip()
        if s.startswith(TEXT_PREFIX):
            raw = base64.b64decode(s[len(TEXT_PREFIX):])
        elif s.startswith("RXAI1."):
            # v1 (password-only) from earlier 0.3.1 preview builds
            raw = base64.b64decode(s[6:])
            # upgrade-read: v1 used a different layout; reject clearly
            raise NotRedSecretError(
                "This text was encrypted with an older preview format (RXAI1). "
                "Re-encrypt with red-xai-encrypt 0.3.1+."
            )
        else:
            try:
                raw = base64.b64decode(s)
            except Exception:
                raise NotRedSecretError()
        flags, kxai, name, aad, rsx3 = _unpack(raw)
        sess, td = _open_with(password, flags, kxai, create_port=False,
                              port_path=port_path, on_setup_prompt=on_setup_prompt)
        try:
            return N.open_(sess, rsx3, aad=aad).decode("utf-8")
        finally:
            try:
                sess.close()
            except Exception:
                pass
            if td:
                _rm(td)
    except RedXAIError:
        raise
    except Exception as e:
        raise _map(e) from e


# ---------------------------------------------------------------------------
# Folder / drive archives (ABI 2.7) + outer wrap (ABI 2.8)
# ---------------------------------------------------------------------------
def encrypt_folder(
    src_dir: str,
    password: Password,
    out_path: str,
    *,
    mode: str = "port",
    port_path: Optional[str] = None,
    on_setup_prompt: Optional[Callable[[], object]] = None,
    flags: int = 0x01,  # RSX_ARCH_COMPRESS
    progress: Optional[Callable[[int, int], None]] = None,
    cancel=None,
    output: str = "binary",
) -> str:
    """Encrypt a directory tree to a .Red_SecretXAI archive (RSXA).

    output="binary" (default). output="image" (red-X PNG) is Python-only.
    cancel: threading.Event; when set, raises CancelledError.
    """
    N = _native()
    if output == "image":
        # D6: PNG carrier available in Python only — seal archive then wrap
        pass
    elif output != "binary":
        raise RedXAIError("output must be 'binary' or 'image'")
    if mode == "password":
        sess, td, _kx = _password_session(password)
    else:
        sess, td, _kx = _port_session(password, port_path, on_setup_prompt, create=True)
    try:
        flags_eff = flags if flags else N.RSX_ARCH_COMPRESS
        if output == "binary":
            return N.encrypt_folder(sess, src_dir, out_path, flags=flags_eff,
                                    progress=progress, cancel=cancel)
        # image: encrypt to temp binary then wrap
        import tempfile, os
        # The core never replaces an existing output (RSX_E_EXISTS), so give it a fresh path
        # inside a private temp dir instead of a pre-created mkstemp file.
        tdir = tempfile.mkdtemp(prefix="rsx-img-"); tmp = os.path.join(tdir, "inner.Red_SecretXAI")
        try:
            N.encrypt_folder(sess, src_dir, tmp, flags=flags_eff,
                             progress=progress, cancel=cancel)
            with open(tmp, "rb") as f:
                container = f.read()
            write_output(out_path, _wrap_image(container), overwrite=True)
            return out_path
        finally:
            import shutil; shutil.rmtree(tdir, ignore_errors=True)
    except Exception as e:
        raise _map(e) from e
    finally:
        try: sess.close()
        except Exception: pass
        if td: _rm(td)


def decrypt_folder(
    archive_path: str,
    password: Password,
    dest_dir: str,
    *,
    port_path: Optional[str] = None,
    on_setup_prompt: Optional[Callable[[], object]] = None,
    flags: int = 0,
    progress: Optional[Callable[[int, int], None]] = None,
    cancel=None,
) -> str:
    """Extract an RSXA archive into dest_dir. Symlinks/setuid refused unless flags allow."""
    N = _native()
    path_use = archive_path
    tmp = None
    os.makedirs(dest_dir, exist_ok=True)   # the core extracts into an existing directory
    try:
        with open(archive_path, "rb") as f:
            raw = f.read()
        if len(raw) >= 8 and raw[:8] == bytes([0x89,80,78,71,13,10,26,10]):
            import tempfile, os as _os
            container = _unwrap_image(raw)
            fd, tmp = tempfile.mkstemp(suffix=".bin"); _os.close(fd)
            with open(tmp, "wb") as f:
                f.write(container)
            path_use = tmp
        sess, td, _ = _port_session(password, port_path, on_setup_prompt, create=False)
        try:
            return N.decrypt_folder(sess, path_use, dest_dir, flags=flags,
                                    progress=progress, cancel=cancel)
        finally:
            try: sess.close()
            except Exception: pass
            if td: _rm(td)
            if tmp:
                try: os.unlink(tmp)
                except OSError: pass
    except Exception as e:
        raise _map(e) from e
    finally:
        if tmp:
            try:
                import os as _os; _os.unlink(tmp)
            except OSError:
                pass


def encrypt_drive(
    device_or_image: str,
    password: Password,
    out_path: str,
    *,
    port_path: Optional[str] = None,
    on_setup_prompt: Optional[Callable[[], object]] = None,
    flags: int = 0x01,
    progress: Optional[Callable[[int, int], None]] = None,
    cancel=None,
    output: str = "binary",
) -> str:
    if output == "image":
        pass  # python-only path below
    elif output != "binary":
        raise RedXAIError("output must be 'binary' or 'image'")
    N = _native()
    sess, td, _ = _port_session(password, port_path, on_setup_prompt, create=True)
    try:
        if output == "binary":
            return N.encrypt_drive(sess, device_or_image, out_path, flags=flags or N.RSX_ARCH_COMPRESS,
                                   progress=progress, cancel=cancel)
        import tempfile, os
        tdir = tempfile.mkdtemp(prefix="rsx-img-"); tmp = os.path.join(tdir, "inner.bin")
        try:
            N.encrypt_drive(sess, device_or_image, tmp, flags=flags or N.RSX_ARCH_COMPRESS,
                            progress=progress, cancel=cancel)
            with open(tmp, "rb") as f:
                write_output(out_path, _wrap_image(f.read()), overwrite=True)
            return out_path
        finally:
            import shutil; shutil.rmtree(tdir, ignore_errors=True)
    except Exception as e:
        raise _map(e) from e
    finally:
        try: sess.close()
        except Exception: pass
        if td: _rm(td)


def decrypt_drive(
    archive_path: str,
    password: Password,
    dest_path: str,
    *,
    port_path: Optional[str] = None,
    on_setup_prompt: Optional[Callable[[], object]] = None,
    flags: int = 0,
    confirm_device_name: Optional[str] = None,
    progress: Optional[Callable[[int, int], None]] = None,
    cancel=None,
) -> str:
    N = _native()
    sess, td, _ = _port_session(password, port_path, on_setup_prompt, create=False)
    try:
        return N.decrypt_drive(sess, archive_path, dest_path, flags=flags,
                               confirm_device_name=confirm_device_name,
                               progress=progress, cancel=cancel)
    except Exception as e:
        raise _map(e) from e
    finally:
        try: sess.close()
        except Exception: pass
        if td: _rm(td)
