"""Real-time calls over a SIMULATED Twilio Media Streams websocket (through the tunnel gate, Twilio-signed):
disclosure first, callee audio routed (app events + level), streaming partials, reply streamed back as mu-law,
barge-in -> clear, stop -> goodbye + DNC + hang up. No network, no real call."""
import base64
import json
import os
import socket
import threading
import time
import types

import numpy as np
import pytest

from toxicai.vtuber import media_call as M
from toxicai.vtuber.calls import Calls, twilio_signature
from toxicai.vtuber.tunnel import make_gate
from test_calls_mock import Sec, Http


class Brain:
    def __init__(self, root):
        self.root = root
        self.events = []
        self.config = types.SimpleNamespace(get=lambda: {"creatorName": "grim"})
        self.replies = iter(["Great question, my fridge is definitely running. Want me to go catch it for you?"] * 20)

    def system_prompt(self, _):
        return "You are Lumi."

    def _generate(self, msgs, n):
        return (next(self.replies), None)

    def publish(self, ev):
        self.events.append(ev)

    def monitor_settings(self):
        return {"hear_locally": True}


def tone(sec, amp=6000, f=220):
    t = np.arange(int(M.RATE * sec)) / M.RATE
    return (amp * np.sin(2 * np.pi * f * t)).astype(np.int16)


def test_mulaw_roundtrip():
    a = (np.linspace(-30000, 30000, 4000)).astype(np.int16)
    b = M.ulaw_decode(M.ulaw_encode(a)).astype(np.int32)
    assert np.max(np.abs(b - a) / (np.abs(a) + 64)) < 0.07


class Client:
    """Minimal Twilio-side websocket client (masked frames, like a real client)."""

    def __init__(self, port, path, sig):
        self.s = socket.create_connection(("127.0.0.1", port))
        key = base64.b64encode(os.urandom(16)).decode()
        self.s.sendall((f"GET {path} HTTP/1.1\r\nHost: x\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
                        f"Sec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\nX-Twilio-Signature: {sig}\r\n\r\n").encode())
        self.f = self.s.makefile("rb")
        line = self.f.readline()
        self.status = int(line.split()[1])
        while self.f.readline() not in (b"\r\n", b""):
            pass
        self.got, self.lock = [], threading.Lock()
        if self.status == 101:
            threading.Thread(target=self._rx, daemon=True).start()

    def _rx(self):
        try:
            while True:
                op, p = M.ws_recv(self.f)
                if op == 8:
                    break
                if op == 1:
                    with self.lock:
                        self.got.append(json.loads(p))
        except Exception:
            pass

    def send(self, m):
        data = json.dumps(m).encode()
        mask = os.urandom(4)
        n = len(data)
        hdr = bytes([0x81]) + (bytes([0x80 | n]) if n < 126 else bytes([0x80 | 126]) + n.to_bytes(2, "big"))
        self.s.sendall(hdr + mask + bytes(c ^ mask[i % 4] for i, c in enumerate(data)))

    def audio(self, pcm, realtime=False):
        mu = M.ulaw_encode(pcm)
        for i in range(0, len(mu), 160):
            self.send({"event": "media", "streamSid": "MZ1", "media": {"track": "inbound",
                                                                       "payload": base64.b64encode(mu[i:i + 160]).decode()}})
            if realtime:
                time.sleep(0.02)

    def wait(self, pred, t=10):
        end = time.time() + t
        while time.time() < end:
            with self.lock:
                if pred(self.got):
                    return True
            time.sleep(0.02)
        return False


@pytest.fixture
def setup(tmp_path, monkeypatch):
    brain = Brain(tmp_path)
    calls = Calls(brain, secrets=Sec(), http=Http())
    calls.save_settings({"account_sid": "AC" + "a" * 32, "auth_token": "tok123", "from_number": "+15550001111",
                         "public_url": "https://lumi.example.com"})
    c = calls.start("+15557654321", "fridge")
    heard = iter(["hello who is this", "wait hold on a second", "please stop calling me"])
    played = []
    RealMC = M.MediaCall

    class FakeProc:                                  # stands in for ffmpeg -> AudioToolbox (Mac speakers)
        stdin = types.SimpleNamespace(write=lambda b: played.append(len(b)), flush=lambda: None, close=lambda: None)
        terminate = lambda self: None               # noqa: E731

    def session(send):
        s = RealMC(calls, calls.calls[c["id"]], send,
                        stt=lambda a: next(heard) if threading.current_thread().name.startswith("call-") else "partial words",
                        speak=lambda text: tone(0.08 * len(text.split()), 3000, 440).astype(np.float32),
                        audio=M.CalleeAudio(brain, c["id"], player=lambda: FakeProc()))
        sessions.append(s)
        return s
    sessions = []
    monkeypatch.setattr(M, "MediaCall", lambda calls_, c_, send, **kw: session(send))
    g = make_gate(1, calls)
    threading.Thread(target=g.serve_forever, daemon=True).start()
    yield types.SimpleNamespace(calls=calls, c=c, brain=brain, port=g.server_address[1], played=played,
                                sessions=sessions)
    g.shutdown()


def test_twiml_connects_media_stream(setup):
    xml = setup.calls.opening(setup.calls.calls[setup.c["id"]])
    assert "<Connect><Stream url=\"wss://lumi.example.com/api/vtuber/calls/media/" in xml and 'name="k"' in xml
    assert "<Gather" not in xml


def test_unsigned_websocket_rejected(setup):
    cl = Client(setup.port, f"/api/vtuber/calls/media/{setup.c['id']}", "bad")
    assert cl.status == 403


def test_full_duplex_call_disclosure_reply_bargein_stop(setup):
    cid = setup.c["id"]
    path = f"/api/vtuber/calls/media/{cid}"
    cl = Client(setup.port, path, twilio_signature(f"wss://lumi.example.com{path}", {}, "tok123"))
    assert cl.status == 101
    tok = setup.calls.calls[cid]["token"]
    cl.send({"event": "connected"})
    cl.send({"event": "start", "streamSid": "MZ1", "start": {"streamSid": "MZ1", "customParameters": {"k": tok}}})
    # 1) disclosure is the first thing she says, streamed back as mu-law media + marks
    assert cl.wait(lambda g: any(m["event"] == "mark" for m in g))
    s = setup.sessions[0]
    tx = setup.calls.calls[cid]["transcript"]
    assert tx[0]["who"] == "lumi" and "AI assistant" in tx[0]["text"]
    assert any(m["event"] == "media" and m["streamSid"] == "MZ1" for m in cl.got)
    s.speaking_until = 0
    # 2) callee speaks (1.5 s) then pauses: audio routed live (speakers + app with level), partial, final, reply
    t0 = time.time()
    cl.audio(np.concatenate([tone(1.5), np.zeros(int(M.RATE * 0.8), np.int16)]), realtime=True)
    assert cl.wait(lambda g: any(t["who"] == "them" for t in tx), 15)
    assert any(t["who"] == "them" and t["text"] == "hello who is this" for t in tx)
    assert cl.wait(lambda g: tx[-1]["who"] == "lumi" and "fridge" in tx[-1]["text"], 15)
    ev = setup.brain.events
    lv = [e["level"] for e in ev if e.get("type") == "call_audio"]
    assert lv and max(lv) > 0.5 and all(e["call"] == cid for e in ev if e.get("type") == "call_audio")
    assert sum(setup.played) >= 2 * int(M.RATE * 1.5)            # every callee sample went to the speakers
    assert any(e.get("type") == "call_partial" for e in ev)
    assert any(e.get("type") == "call_state" and e["state"] == "answered" for e in ev)
    assert s.metrics["latency_ms"] and s.metrics["latency_ms"][-1] < 1000   # end of speech -> her reply sent
    # 3) barge-in: she's talking, callee talks over her for >240 ms -> clear sent, reply cancelled
    s.speaking_until = s.clock() + 5
    n_media = sum(m["event"] == "media" for m in cl.got)
    cl.audio(tone(0.4))
    assert cl.wait(lambda g: any(m["event"] == "clear" for m in g))
    assert s.metrics["barge_ins"] == 1 and any(e.get("state") == "barge_in" for e in ev)
    cl.audio(np.zeros(int(M.RATE * 0.8), np.int16))
    assert cl.wait(lambda g: sum(m["event"] == "media" for m in g) > n_media, 15)    # answers the interruption
    s.speaking_until = 0
    time.sleep(0.3)
    s.speaking_until = 0
    # 4) "please stop calling me" -> goodbye, DNC, REST hang-up, ended
    cl.audio(np.concatenate([tone(1.0), np.zeros(int(M.RATE * 0.8), np.int16)]))
    assert cl.wait(lambda g: setup.calls.calls[cid]["status"] == "ended", 15)
    assert "+15557654321" in setup.calls.dnc()
    assert "do-not-call" in setup.calls.calls[cid]["end_reason"]
    assert any(t["who"] == "lumi" and "won't call again" in t["text"] for t in tx)
    assert any("Calls/CA" in u and kw["data"] == {"Status": "completed"} for u, kw in setup.calls._http().posts)
    assert any(e.get("type") == "call_state" and e["state"] == "ended" for e in ev)
    with pytest.raises(ValueError):
        setup.calls.start("+15557654321")                         # DNC now blocks redialing
