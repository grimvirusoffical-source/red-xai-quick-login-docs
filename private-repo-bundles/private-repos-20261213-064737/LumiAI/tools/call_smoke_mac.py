"""Mac smoke: simulated Twilio Media Stream -> tunnel gate WS -> MediaCall with REAL faster-whisper STT on speech made
by macOS `say` (8 kHz mu-law, real time). LLM/TTS are fakes; no Twilio, no real number, the app is untouched."""
import base64, json, os, socket, subprocess, sys, tempfile, threading, time, types, wave
sys.path.insert(0, "/Applications/LumiAI.app/Contents/Resources/backend")
import numpy as np
from pathlib import Path
from toxicai.vtuber import media_call as M
from toxicai.vtuber.calls import Calls, twilio_signature
from toxicai.vtuber.tunnel import make_gate
from toxicai.vtuber.stt import STT

def say(text):
    d = tempfile.mkdtemp(); a = Path(d) / "s.aiff"; w = Path(d) / "s.wav"
    subprocess.run(["say", "-o", str(a), text], check=True)
    subprocess.run(["afconvert", "-f", "WAVE", "-d", "LEI16@8000", "-c", "1", str(a), str(w)], check=True)
    with wave.open(str(w)) as f:
        return np.frombuffer(f.readframes(f.getnframes()), np.int16)

class Sec:
    def __init__(s): s.d = {}
    def get(s, a, b): return s.d.get((a, b))
    def set(s, a, b, v): s.d[(a, b)] = v
class Http:
    def __init__(s): s.posts = []
    def post(s, url, **kw):
        s.posts.append((url, kw)); return types.SimpleNamespace(status_code=201, json=lambda: {"sid": "CA" + "0" * 32})
tmp = Path(tempfile.mkdtemp())
ev = []
brain = types.SimpleNamespace(root=tmp, config=types.SimpleNamespace(get=lambda: {"creatorName": "grim"}),
                              system_prompt=lambda m: "You are Lumi.", publish=ev.append,
                              _generate=lambda m, n: ("Ha, nice to meet you! Is your fridge running?", None),
                              monitor_settings=lambda: {"hear_locally": False})
calls = Calls(brain, secrets=Sec(), http=Http())
calls.save_settings({"account_sid": "AC" + "a" * 32, "auth_token": "tok123", "from_number": "+15550001111",
                     "public_url": "https://lumi.example.com"})
c = calls.start("+15557654321", "fridge")
stt = STT(Path.home() / "LumiAI/data/models")
t0 = time.time(); stt.transcribe  # warm
w = say("warm up"); 
real = M.MediaCall
heard = []
def sttf(a):
    with tempfile.NamedTemporaryFile(suffix=".wav", delete=False) as f: p = Path(f.name)
    with wave.open(str(p), "wb") as ww:
        ww.setnchannels(1); ww.setsampwidth(2); ww.setframerate(8000); ww.writeframes(a.astype(np.int16).tobytes())
    t = time.time(); r = stt.transcribe(p); heard.append((r, round(time.time() - t, 2))); p.unlink(); return r
sttf(w)
M.MediaCall = lambda cl, cc, send, **kw: real(cl, cc, send, stt=sttf, speak=lambda t: np.zeros(int(8000 * 0.05 * len(t.split())), np.float32), audio=M.CalleeAudio(brain, cc["id"], player=lambda: None))
g = make_gate(1, calls); threading.Thread(target=g.serve_forever, daemon=True).start()
path = f"/api/vtuber/calls/media/{c['id']}"
s = socket.create_connection(("127.0.0.1", g.server_address[1])); key = base64.b64encode(os.urandom(16)).decode()
s.sendall((f"GET {path} HTTP/1.1\r\nHost: x\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: {key}\r\n"
           f"Sec-WebSocket-Version: 13\r\nX-Twilio-Signature: {twilio_signature('wss://lumi.example.com' + path, {}, 'tok123')}\r\n\r\n").encode())
f = s.makefile("rb"); print("handshake", f.readline().decode().strip())
while f.readline() not in (b"\r\n", b""): pass
got = []
threading.Thread(target=lambda: [got.append(json.loads(M.ws_recv(f)[1])) for _ in iter(int, 1)], daemon=True).start()
def send(m):
    d = json.dumps(m).encode(); mk = os.urandom(4); n = len(d)
    h = bytes([0x81]) + (bytes([0x80 | n]) if n < 126 else bytes([0xFE]) + n.to_bytes(2, "big"))
    s.sendall(h + mk + bytes(b ^ mk[i % 4] for i, b in enumerate(d)))
send({"event": "start", "streamSid": "MZ1", "start": {"customParameters": {"k": calls.calls[c["id"]]["token"]}}})
time.sleep(1.0)
sess = calls.media[c["id"]]; sess.speaking_until = 0
speech = np.concatenate([say("Hello? Who is this? Why are you calling me so late?"), np.zeros(8000, np.int16)])
mu = M.ulaw_encode(speech); n0 = len([m for m in got if m["event"] == "mark"])
for i in range(0, len(mu), 160):
    send({"event": "media", "streamSid": "MZ1", "media": {"track": "inbound", "payload": base64.b64encode(mu[i:i + 160]).decode()}}); time.sleep(0.02)
end = time.time()
while time.time() - end < 15 and len([m for m in got if m["event"] == "mark"]) <= n0: time.sleep(0.02)
tx = calls.calls[c["id"]]["transcript"]
print("disclosure:", tx[0]["text"][:80])
print("heard:", [t["text"] for t in tx if t["who"] == "them"])
print("stt runs (text, seconds):", heard[1:])
print("partials:", [e["text"] for e in ev if e.get("type") == "call_partial"][:3])
print("end-of-speech -> reply sent ms:", sess.metrics["latency_ms"])
print("app call_audio events:", sum(e.get("type") == "call_audio" for e in ev), "max level", max([e["level"] for e in ev if e.get("type") == "call_audio"] or [0]))
send({"event": "media", "streamSid": "MZ1", "media": {"track": "inbound", "payload": base64.b64encode(M.ulaw_encode(np.concatenate([say("Please stop calling me."), np.zeros(8000, np.int16)]))).decode()}})
t = time.time()
while time.time() - t < 20 and calls.calls[c["id"]]["status"] != "ended": time.sleep(0.1)
print("after 'stop':", calls.calls[c["id"]]["status"], "|", calls.calls[c["id"]].get("end_reason"), "| DNC:", calls.dnc(), "| REST hangup:", any(kw["data"] == {"Status": "completed"} for u, kw in calls._http().posts))
