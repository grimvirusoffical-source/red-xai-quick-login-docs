#!/usr/bin/env python3
"""Shared vectors/*.json runner — Python / ctypes (ABI v2).

Runs every vector in vectors/*.json. Exit 0 iff all pass.
"""
from __future__ import annotations

import json
import os
import sys
import tempfile

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
sys.path.insert(0, ROOT)
VEC = os.path.join(ROOT, "vectors")

os.environ.setdefault("RSX_ARGON2_M_KIB", "32")
os.environ.setdefault("RSX_ARGON2_T", "1")
os.environ.setdefault("RSX_ARGON2_P", "1")

from redsecretsxai import _librsx as N  # noqa: E402

H = bytes.fromhex


def load(name):
    with open(os.path.join(VEC, name), encoding="utf-8") as f:
        return json.load(f)


def pt_rule(n: int) -> bytes:
    return bytes((i * 31 + 7) & 0xFF for i in range(n))


def main() -> int:
    if not N.available():
        print("FAIL librsx unavailable")
        return 1
    ver = N.abi_version()
    print("abi", ver)
    if ver != 2:
        print("FAIL abi want 2 got", ver)
        return 1
    fails = 0

    def check(name, cond, detail=""):
        nonlocal fails
        if cond:
            print("PASS", name)
        else:
            print("FAIL", name, detail)
            fails += 1

    for v in load("sha256.json")["vectors"]:
        msg = H(v["msg_hex"]) if "msg_hex" in v else (b"" if v.get("msg") == "" else v["msg"].encode())
        check("sha256/" + v["name"], N.sha256(msg) == H(v["hash"]))

    for v in load("hmac_sha256.json")["vectors"]:
        check("hmac/" + v["name"], N.hmac_sha256(H(v["key_hex"]), H(v["msg_hex"])) == H(v["mac"]))

    for v in load("hkdf_sha256.json")["vectors"]:
        okm = N.hkdf_sha256(
            H(v["ikm"]), H(v["salt"]) if v["salt"] else b"", H(v["info"]) if v["info"] else b"", int(v["L"])
        )
        check("hkdf/" + v["name"], okm == H(v["okm"]))

    for v in load("chacha20_poly1305.json")["vectors"]:
        key, nonce, aad = H(v["key"]), H(v["nonce"]), H(v["aad"])
        pt = v["plaintext_ascii"].encode() if "plaintext_ascii" in v else H(v["plaintext"])
        ct, tag = N.aead_encrypt(key, nonce, aad, pt)
        check("aead/" + v["name"], ct == H(v["ciphertext"]) and tag == H(v["tag"]))

    for v in load("argon2id.json")["vectors"]:
        got = N.argon2id_ext(
            H(v["password_hex"]), H(v["salt_hex"]), int(v["t"]), int(v["m_kib"]), int(v["p"]),
            secret=H(v["secret_hex"]), ad=H(v["ad_hex"]), out_len=len(H(v["tag"])),
        )
        check("argon2id/" + v["name"], got == H(v["tag"]))

    # --- RSX1 ---
    r1 = load("rsx1.json")
    for v in r1["vectors"]:
        name = "rsx1/" + v["name"]
        blob = H(v["blob_hex"])
        pw = v.get("password", "vector-password").encode()
        exp = v.get("expect", "OK")
        try:
            out = N.open1(pw, blob)
            if exp == "OK":
                check(name, out == H(v["plaintext_hex"]))
            else:
                check(name, False, "expected REJECT")
        except N.LibrsxError as e:
            check(name, exp == "REJECT", type(e).__name__ if exp != "REJECT" else "")

    # --- RSX2 ---
    r2 = load("rsx2.json")
    for v in r2["vectors"]:
        name = "rsx2/" + v["name"]
        blob = H(v["blob_hex"])
        sk = H(v.get("server_key_hex", "20" * 32))
        pw = v.get("password", "vector-password").encode()
        exp = v.get("expect", "OK")
        try:
            out = N.open2(pw, sk, blob)
            if exp == "OK":
                check(name, out == H(v["plaintext_hex"]))
            else:
                check(name, False, "expected REJECT")
        except N.LibrsxError as e:
            check(name, exp == "REJECT", type(e).__name__ if exp != "REJECT" else "")

    # --- RSX3 (ABI v2 / ver=4) ---
    r3 = load("rsx3.json")
    d = tempfile.mkdtemp()
    km = os.path.join(d, "k.kxai")
    with open(km, "wb") as f:
        f.write(H(r3["session"]["kxai_hex"]))
    check("rsx3/kxai_v2_size", os.path.getsize(km) == 87)
    aad = r3["user_aad"].encode()
    with N.session_open(r3["session"]["password"].encode(), km) as s:
        for v in r3["vectors"]:
            name = "rsx3/" + v["name"]
            blob = H(v["blob_hex"])
            exp = v["expect"]
            try:
                out = N.open_(s, blob, aad=aad)
                if exp == "OK":
                    check(name, out == pt_rule(int(v["plaintext_len"])))
                else:
                    check(name, False, "expected REJECT")
            except N.LibrsxError as e:
                check(name, exp == "REJECT", type(e).__name__ if exp != "REJECT" else "")

    # Raw drive/image mode: round-trip an image file. Skipped (not failed) where the
    # platform or build does not provide drive mode (e.g. Windows).
    if N.drive_supported():
        with N.session_open(r3["session"]["password"].encode(), km) as s:
            img = os.path.join(d, "disk.img")
            with open(img, "wb") as f:
                f.write(pt_rule(70000))
            enc = os.path.join(d, "disk.rsxa")
            back = os.path.join(d, "disk.out")
            try:
                N.encrypt_drive(s, img, enc)
                N.decrypt_drive(s, enc, back)
                with open(back, "rb") as f:
                    check("drive/image_roundtrip", f.read() == pt_rule(70000))
            except N.LibrsxError as e:
                check("drive/image_roundtrip", False, type(e).__name__)
    else:
        print("SKIP drive/image_roundtrip (drive mode unsupported on this platform)")

    # GetMap setup copy + decline smoke
    from rsx_keymap import setup_dialog_copy

    copy = setup_dialog_copy()
    check("getmap/setup_copy", "title" in copy and "body" in copy)

    print("%d failures" % fails)
    return 1 if fails else 0


if __name__ == "__main__":
    sys.exit(main())
