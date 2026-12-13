"""Red-SecretsXAI format conversion helpers (PNG visual carrier <-> binary blob).

Copyright Red-XAI LLC / the Red-XAI team.

Pure functions over the public ``redsecretsxai.encode_image`` /
``redsecretsxai.decode_image`` API.  The image layer only ever moves *opaque*
ciphertext bytes — this module never decrypts and never touches passwords or
keys.

Public API
----------
rerender, to_image, to_binary, convert,
is_png, is_rsx_blob, BINARY_EXT, PNG_MAGIC, RSX_PREFIXES
"""
from __future__ import annotations

from pathlib import Path
from typing import Any, Union

from ._image import decode_image, encode_image

__all__ = [
    "BINARY_EXT", "PNG_MAGIC", "RSX_PREFIXES",
    "is_png", "is_rsx_blob",
    "rerender", "to_image", "to_binary", "convert",
]

BINARY_EXT = ".Red_SecretXAI"
PNG_MAGIC = b"\x89PNG\r\n\x1a\n"
RSX_PREFIXES = (b"RSX1", b"RSX2", b"RSX3")

PathLike = Union[str, Path]
BytesOrPath = Union[bytes, bytearray, memoryview, PathLike]


def _read_bytes(src: BytesOrPath) -> bytes:
    if isinstance(src, (bytes, bytearray, memoryview)):
        return bytes(src)
    return Path(src).read_bytes()


def is_png(data: bytes) -> bool:
    """True if ``data`` starts with the PNG signature."""
    return bytes(data[:8]) == PNG_MAGIC


def is_rsx_blob(data: bytes) -> bool:
    """True if ``data`` looks like an RSX1/RSX2/RSX3 ciphertext blob (magic)."""
    b = bytes(data)
    if len(b) < 4:
        return False
    return b[:4] in RSX_PREFIXES or b[:3] == b"RSX"


def _detect_kind(src: BytesOrPath, data: bytes | None = None) -> str:
    """Return ``'png'`` or ``'binary'`` from magic, else extension hint."""
    raw = data if data is not None else (
        bytes(src) if isinstance(src, (bytes, bytearray, memoryview)) else None
    )
    if raw is not None:
        if is_png(raw):
            return "png"
        if is_rsx_blob(raw):
            return "binary"
    if not isinstance(src, (bytes, bytearray, memoryview)):
        name = Path(src).name
        lower = name.lower()
        if lower.endswith(".png"):
            return "png"
        if lower.endswith(".red_secretxai") or name.endswith(BINARY_EXT):
            return "binary"
    raise ValueError("cannot detect format (not PNG magic, not RSX magic, no known extension)")


def rerender(
    png_in: BytesOrPath,
    png_out: PathLike | None = None,
    **params: Any,
) -> bytes:
    """Re-encode a visual carrier PNG with new visual params and/or seed.

    Decodes the opaque ciphertext blob from ``png_in``, then calls
    ``encode_image(blob, ...)`` — never decrypts.  Returns PNG bytes; also
    writes ``png_out`` when given.
    """
    data = _read_bytes(png_in)
    if not is_png(data):
        raise ValueError("rerender input is not a PNG")
    blob = decode_image(data)
    out_path = str(png_out) if png_out is not None else None
    return encode_image(blob, path=out_path, **params)


def to_image(
    red_secretxai_path_or_bytes: BytesOrPath,
    png_out: PathLike | None = None,
    **encode_params: Any,
) -> bytes:
    """Wrap a ``.Red_SecretXAI`` (or raw RSX blob) as a visual carrier PNG.

    The entire file/bytes are treated as the opaque blob for ``encode_image``.
    No decrypt / no password.  Returns PNG bytes; writes ``png_out`` if given.
    """
    blob = _read_bytes(red_secretxai_path_or_bytes)
    if is_png(blob):
        raise ValueError("to_image requires an RSX / .Red_SecretXAI blob, got PNG")
    out_path = str(png_out) if png_out is not None else None
    return encode_image(blob, path=out_path, **encode_params)


def to_binary(
    png_path_or_bytes: BytesOrPath,
    out_path: PathLike | None = None,
) -> bytes:
    """Extract the opaque ``.Red_SecretXAI`` payload bytes from a carrier PNG.

    Returns the ciphertext blob from ``decode_image``.  When ``out_path`` is
    given, writes those bytes there (caller chooses the name; ``.Red_SecretXAI``
    is the conventional extension).
    """
    data = _read_bytes(png_path_or_bytes)
    if not is_png(data):
        raise ValueError("to_binary requires a PNG visual carrier")
    blob = decode_image(data)
    if out_path is not None:
        Path(out_path).write_bytes(blob)
    return blob


def convert(
    src: BytesOrPath,
    dst: PathLike | None = None,
    fmt: str = "auto",
    **params: Any,
) -> Path | bytes:
    """CLI-shaped converter between PNG carriers and ``.Red_SecretXAI`` blobs.

    Parameters
    ----------
    src : path or bytes
        Source PNG or RSX blob (magic and/or extension).
    dst : path or None
        Destination path.  When None, returns the result bytes instead of a Path.
    fmt : ``auto`` | ``png`` | ``binary`` | ``redxai``
        Target format.  ``auto`` infers from ``dst`` extension when present,
        else flips the source kind (png→binary, binary→png).  png→png with
        ``params`` is a rerender.
    **params :
        Forwarded to ``encode_image`` / ``rerender`` when producing a PNG.

    Returns
    -------
    pathlib.Path
        When ``dst`` is set (after writing).
    bytes
        When ``dst`` is None (PNG or blob bytes).
    """
    fmt_l = str(fmt).lower().strip()
    if fmt_l in ("redxai", "red_secretxai", "bin", "blob"):
        fmt_l = "binary"
    if fmt_l not in ("auto", "png", "binary"):
        raise ValueError("fmt must be auto|png|binary|redxai")

    raw = _read_bytes(src)
    src_kind = _detect_kind(src, raw)

    if fmt_l == "auto":
        if dst is not None:
            dname = Path(dst).name
            dlower = dname.lower()
            if dlower.endswith(".png"):
                fmt_l = "png"
            elif dlower.endswith(".red_secretxai") or dname.endswith(BINARY_EXT):
                fmt_l = "binary"
            else:
                fmt_l = "binary" if src_kind == "png" else "png"
        else:
            fmt_l = "binary" if src_kind == "png" else "png"

    if src_kind == "png" and fmt_l == "png":
        result = rerender(raw, png_out=dst, **params)
        return Path(dst) if dst is not None else result
    if src_kind == "png" and fmt_l == "binary":
        result = to_binary(raw, out_path=dst)
        return Path(dst) if dst is not None else result
    if src_kind == "binary" and fmt_l == "png":
        result = to_image(raw, png_out=dst, **params)
        return Path(dst) if dst is not None else result
    if src_kind == "binary" and fmt_l == "binary":
        # Identity copy (optional write).
        if dst is not None:
            Path(dst).write_bytes(raw)
            return Path(dst)
        return raw
    raise ValueError("unsupported conversion %s -> %s" % (src_kind, fmt_l))
