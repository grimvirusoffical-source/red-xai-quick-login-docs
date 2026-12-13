"""Live check on the Mac backend with a simulated paired phone (real LumiChat, Whisper, Kokoro). No SMS/calls."""
import base64, json, os, sys, threading, time, wave
import requests
from cryptography.hazmat.primitives.asymmetric.x25519 import X25519PrivateKey, X25519PublicKey
from cryptography.hazmat.primitives import hashes, serialization as ser
from cryptography.hazmat.primitives.kdf.hkdf import HKDF
from cryptography.hazmat.primitives.ciphers.aead import ChaCha20Poly1305
L = "http://127.0.0.1:7860"; B = sys.argv[1] if len(sys.argv) > 1 else L
b64e = lambda b: base64.urlsafe_b64encode(b).rstrip(b"=").decode()
b64d = lambda s: base64.urlsafe_b64decode(s + "=" * (-len(s) % 4))
sk = X25519PrivateKey.generate(); pk = sk.public_key().public_bytes(ser.Encoding.Raw, ser.PublicFormat.Raw)
p = requests.post(L + "/api/private/admin/pair").json()
j = requests.post(B + "/api/private/pair/claim", json={"token": p["token"], "device_pk": b64e(pk), "name": "TEST (simulated phone)"}).json()
did = j["device_id"]; mac = b64d(p["mac_pk"]); assert j["mac_pk"] == p["mac_pk"]
k = HKDF(hashes.SHA256(), 64, b"lumi-private-v1", b"c2s|s2c|" + pk + mac).derive(sk.exchange(X25519PublicKey.from_public_bytes(mac)))
tx, rx = ChaCha20Poly1305(k[:32]), ChaCha20Poly1305(k[32:])
def seal(o):
    n = os.urandom(12); return {"n": b64e(n), "c": b64e(tx.encrypt(n, json.dumps({"ts": time.time(), "p": o}).encode(), None))}
def op(e): return json.loads(rx.decrypt(b64d(e["n"]), b64d(e["c"]), None))["p"]
def rpc(o, t=180):
    r = requests.post(B + "/api/private/rpc", json={"d": did, **seal(o)}, timeout=t); r.raise_for_status(); return op(r.json())
print("paired via", B, "proof ok:", op(j["proof"])["paired"] == did)
evs = []
def lis():
    while True:
        try: evs.extend(rpc({"t": "poll", "cid": "live", "wait": 20})["events"])
        except Exception as e: time.sleep(1)
threading.Thread(target=lis, daemon=True).start(); time.sleep(1)
t = time.time(); r = rpc({"t": "send", "sync": True, "text": "hey lumi, quick test from the private app. how are you?"})
print("TEXT reply (%.1fs): %s" % (time.time() - t, r["reply"]["text"]))
wav = open(sys.argv[2] if len(sys.argv) > 2 else "hi.wav", "rb").read()
t = time.time(); r = rpc({"t": "voice", "sync": True, "mime": "audio/wav", "data": b64e(wav)})
print("VOICE heard (%.1fs): %r -> she replied %s (%s, %s bytes)" % (time.time() - t, r["m"]["text"], r["reply"]["kind"], r["reply"]["text"][:120], r["reply"].get("size")))
evs.clear(); rpc({"t": "call_start"})
end = time.time() + 90
while time.time() < end and not any(e.get("t") == "call_audio" for e in evs): time.sleep(0.2)
print("CALL pickup:", [e.get("text") for e in evs if e.get("t") == "call_text"], "audio:", any(e.get("t") == "call_audio" for e in evs))
with wave.open(sys.argv[2] if len(sys.argv) > 2 else "hi.wav") as w: pcm = w.readframes(w.getnframes())
pcm += b"\0" * 32000
evs.clear()
for i in range(0, len(pcm), 8000): rpc({"t": "audio", "pcm": b64e(pcm[i:i + 8000])}); time.sleep(0.2)
end = time.time() + 120
while time.time() < end and not any(e.get("t") == "call_audio" for e in evs): time.sleep(0.2)
print("CALL turn:", [(e["who"], e["text"]) for e in evs if e.get("t") == "call_text"], "audio back:", any(e.get("t") == "call_audio" for e in evs))
rpc({"t": "call_end"}); time.sleep(1)
print("revoke test device:", requests.post(L + f"/api/private/admin/revoke/{did}").json()["revoked"])
