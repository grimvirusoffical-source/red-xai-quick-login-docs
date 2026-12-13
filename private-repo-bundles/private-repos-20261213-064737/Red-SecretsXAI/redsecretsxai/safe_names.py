"""Output-filename hardening for decrypt_file (shared by redsecretsxai and redxai).

The original filename stored inside an encrypted file is attacker-controlled
(anyone can craft a .Red_SecretXAI). Before using it we:
  * reduce it to a single path component (no directories at all),
  * reject '.', '..', anything with / or \\, NUL / control chars,
  * reject absolute paths, drive letters ("C:"), UNC ("\\\\server"),
  * reject Windows reserved device names (CON, PRN, AUX, NUL, COM1-9, LPT1-9,
    with or without an extension, case-insensitive) and trailing dot/space,
  * dotfiles (.env) are allowed both ways; dot-only names are refused. Output is
    confined to the chosen folder and never replaces an existing file.
"""
from __future__ import annotations

import os

_RESERVED = {"CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$"} | \
    {"COM%d" % i for i in range(1, 10)} | {"LPT%d" % i for i in range(1, 10)} | \
    {"COM\u00b9", "COM\u00b2", "COM\u00b3", "LPT\u00b9", "LPT\u00b2", "LPT\u00b3"}
MAX_NAME = 255


class UnsafeNameError(ValueError):
    """The encrypted file carries a filename that is not safe to write."""

    def __init__(self, name, why):
        super().__init__("Refusing unsafe filename stored in the encrypted file (%s): %r" % (why, name))
        self.name = name
        self.why = why


def safe_output_name(name) -> str:
    if isinstance(name, bytes):
        try:
            name = name.decode("utf-8")
        except UnicodeDecodeError:
            raise UnsafeNameError(name, "not UTF-8")
    if not isinstance(name, str) or name == "":
        raise UnsafeNameError(name, "empty")
    if any(ord(c) < 32 or ord(c) == 127 for c in name):
        raise UnsafeNameError(name, "NUL/control character")
    if "/" in name or "\\" in name:
        raise UnsafeNameError(name, "path separator")
    if name in (".", "..") or ".." in name:
        raise UnsafeNameError(name, "'..'")
    if ":" in name:
        raise UnsafeNameError(name, "drive letter / stream ':'")
    if os.path.isabs(name):
        raise UnsafeNameError(name, "absolute path")
    if name in (".", "..") or set(name) == {"."}:
        raise UnsafeNameError(name, "dot-only name")
    if name.endswith((".", " ")):
        raise UnsafeNameError(name, "trailing dot/space")
    stem = name.split(".", 1)[0].rstrip(" ").upper()
    if stem in _RESERVED:
        raise UnsafeNameError(name, "Windows reserved name")
    if len(name.encode("utf-8")) > MAX_NAME:
        raise UnsafeNameError(name, "too long")
    return name


class OutputExistsError(FileExistsError):
    def __init__(self, path):
        super().__init__("%s already exists — not overwriting. Move it away or pass overwrite=True." % path)
        self.path = path


def resolve_output(out_dir, name, overwrite=False) -> str:
    """Join a sanitized name onto out_dir and check collisions. Returns the path."""
    safe = safe_output_name(name)
    out_dir = os.path.abspath(out_dir or ".")
    path = os.path.join(out_dir, safe)
    # belt and braces: result must stay directly inside out_dir
    if os.path.dirname(os.path.abspath(path)) != out_dir:
        raise UnsafeNameError(name, "escapes output directory")
    if os.path.lexists(path) and not overwrite:
        raise OutputExistsError(path)
    if os.path.islink(path):
        raise UnsafeNameError(name, "output path is a symlink")
    return path


def write_output(path, data: bytes, overwrite=False) -> None:
    if overwrite and os.path.isfile(path) and not os.path.islink(path):
        tmp = path + ".rsx-tmp"
        with open(tmp, "xb") as f:
            f.write(data)
        os.replace(tmp, path)
        return
    try:
        with open(path, "xb") as f:
            f.write(data)
    except FileExistsError:
        raise OutputExistsError(path)
