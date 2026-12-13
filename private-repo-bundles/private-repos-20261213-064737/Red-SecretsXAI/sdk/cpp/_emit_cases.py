#!/usr/bin/env python3
"""Emit TSV cases from vectors/*.json for C++/Java runners (ABI v2)."""
import json, os, sys
VEC = sys.argv[1] if len(sys.argv) > 1 else "vectors"

def load(n):
    with open(os.path.join(VEC, n)) as f:
        return json.load(f)

for v in load("sha256.json")["vectors"]:
    msg = v["msg_hex"] if "msg_hex" in v else ("" if v.get("msg") == "" else v["msg"].encode().hex())
    print(f"sha256\tsha256/{v['name']}\tmsg={msg}\thash={v['hash']}")

for v in load("hmac_sha256.json")["vectors"]:
    print(f"hmac\thmac/{v['name']}\tkey={v['key_hex']}\tmsg={v['msg_hex']}\tmac={v['mac']}")

for v in load("hkdf_sha256.json")["vectors"]:
    print(f"hkdf\thkdf/{v['name']}\tikm={v['ikm']}\tsalt={v['salt']}\tinfo={v['info']}\tL={v['L']}\tokm={v['okm']}")

for v in load("chacha20_poly1305.json")["vectors"]:
    pt = v["plaintext_ascii"].encode().hex() if "plaintext_ascii" in v else v["plaintext"]
    print(f"aead\taead/{v['name']}\tkey={v['key']}\tnonce={v['nonce']}\taad={v['aad']}\tpt={pt}\tct={v['ciphertext']}\ttag={v['tag']}")

for v in load("argon2id.json")["vectors"]:
    print(f"argon2\targon2/{v['name']}\tpw={v['password_hex']}\tsalt={v['salt_hex']}\tsecret={v['secret_hex']}\tad={v['ad_hex']}\tt={v['t']}\tm={v['m_kib']}\tp={v['p']}\ttag={v['tag']}")

r1 = load("rsx1.json")
for v in r1["vectors"]:
    pw = v.get("password", "vector-password")
    exp = v.get("expect", "OK")
    pt = v.get("plaintext_hex", "")
    print(f"rsx1\trsx1/{v['name']}\texpect={exp}\tpassword={pw}\tblob={v['blob_hex']}\tpt={pt}")

r2 = load("rsx2.json")
for v in r2["vectors"]:
    pw = v.get("password", "vector-password")
    sk = v.get("server_key_hex", "20" * 32)
    exp = v.get("expect", "OK")
    pt = v.get("plaintext_hex", "")
    print(f"rsx2\trsx2/{v['name']}\texpect={exp}\tpassword={pw}\tsk={sk}\tblob={v['blob_hex']}\tpt={pt}")

r3 = load("rsx3.json")
# session line once
print(f"rsx3_session\trsx3/session\tkxai={r3['session']['kxai_hex']}\tpassword={r3['session']['password']}\taad={r3['user_aad'].encode().hex()}")
for v in r3["vectors"]:
    exp = v["expect"]
    # blobs can be large — write to sidecar files
    blob_path = os.path.join(os.environ.get("RSX_VEC_TMP", "/tmp"), "rsx3_" + v["name"] + ".bin")
    open(blob_path, "wb").write(bytes.fromhex(v["blob_hex"]))
    pl = v.get("plaintext_len", "")
    print(f"rsx3\trsx3/{v['name']}\texpect={exp}\tblob_path={blob_path}\tpt_len={pl}")

print("getmap_hook\tgetmap/setup_decline")
