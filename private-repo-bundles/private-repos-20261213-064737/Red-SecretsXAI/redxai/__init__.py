"""red-xai-encrypt — beginner-easy file/text encryption (Red-XAI LLC).

Quickstart::

    from redxai import encrypt_file,
    decrypt_drive,
    encrypt_drive,
    decrypt_folder,
    encrypt_folder, decrypt_file, encrypt_text, decrypt_text
    out = encrypt_file("notes.txt", "password")          # uses .red-xai-port (prompts once)
    decrypt_file(out, "password")
    blob = encrypt_text("hello", "password")
    assert decrypt_text(blob, "password") == "hello"

    # Self-contained (no keymap port):
    out = encrypt_file("notes.txt", "password", mode="password")
"""
from __future__ import annotations

from redxai._easy import (
    encrypt_file,
    decrypt_drive,
    encrypt_drive,
    decrypt_folder,
    encrypt_folder,
    decrypt_file,
    encrypt_text,
    decrypt_text,
    RedXAIError,
    WrongPasswordError,
    NotRedSecretError,
    NativeLibraryError,
    SetupDeclinedError,
    NoKeymapError,
    UnsafeFilenameError,
    FileExistsRedXAIError,
    FILE_EXT,
    TEXT_PREFIX,
)

__all__ = [
    "encrypt_file",
    "decrypt_file",
    "encrypt_text",
    "decrypt_text",
    "RedXAIError",
    "WrongPasswordError",
    "NotRedSecretError",
    "NativeLibraryError",
    "SetupDeclinedError",
    "NoKeymapError",
    "UnsafeFilenameError",
    "FileExistsRedXAIError",
    "FILE_EXT",
    "TEXT_PREFIX",
]
__version__ = "0.3.1"
__author__ = "Red-XAI LLC"
