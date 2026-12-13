"""Canonical PNG writer (Python reference for librsx_image rsxi_png_write_stored).
8-bit RGB, one IHDR, one IDAT, IEND. Filter 0 on every row. zlib header 0x78 0x01,
stored deflate blocks of at most 65535 bytes, adler32 trailer. Fully deterministic,
so any two conforming implementations produce identical bytes."""
from __future__ import annotations
import struct
import zlib


def _chunk(t: bytes, d: bytes) -> bytes:
    return struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xFFFFFFFF)


def write_png_rgb_stored(rgb: bytes, w: int, h: int) -> bytes:
    if w <= 0 or h <= 0 or len(rgb) != w * h * 3:
        raise ValueError("bad geometry")
    row = w * 3
    raw = b"".join(b"\0" + rgb[y * row:(y + 1) * row] for y in range(h))
    z = bytearray(b"\x78\x01")
    pos = 0
    while True:
        n = min(65535, len(raw) - pos)
        last = pos + n == len(raw)
        z += bytes([1 if last else 0]) + struct.pack("<HH", n, n ^ 0xFFFF) + raw[pos:pos + n]
        pos += n
        if last:
            break
    z += struct.pack(">I", zlib.adler32(raw) & 0xFFFFFFFF)
    return (b"\x89PNG\r\n\x1a\n" + _chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0))
            + _chunk(b"IDAT", bytes(z)) + _chunk(b"IEND", b""))
