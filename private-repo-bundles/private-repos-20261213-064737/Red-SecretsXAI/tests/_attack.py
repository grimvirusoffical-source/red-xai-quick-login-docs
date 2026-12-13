"""Craft attacker-controlled RSX1 blobs byte-by-byte (no library floor changes)."""
import os

def craft_rsx1(C, password: bytes, plaintext: bytes, iters: int) -> bytes:
    salt, nonce = os.urandom(16), os.urandom(12)
    ek, mk = C.derive_keys(password, salt, iters)
    ct = C.chacha20(ek, nonce, plaintext)
    hdr = C._HDR.pack(C.MAGIC, C.VERSION, iters, salt, nonce, len(ct))
    return hdr + ct + C.hmac_sha256(mk, hdr + ct)
