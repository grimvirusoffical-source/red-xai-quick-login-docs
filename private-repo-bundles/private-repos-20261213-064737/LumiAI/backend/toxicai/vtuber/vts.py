"""VTube Studio hookup (public plugin API, ws://127.0.0.1:8001). Lets Lumi AI's brain drive ANY VTS model:
lip sync via InjectParameterDataRequest (MouthOpen / MouthSmile) from the viseme timeline, and expressions via
hotkeys whose name contains the expression (or an explicit mapping). Plugin auth: the first connect asks VTS for a
token (accept the popup inside VTube Studio); the token is stored in <home>/vtuber/vts.json.
Includes a tiny stdlib WebSocket client so no extra dependency is needed."""
from __future__ import annotations

import base64
import json
import os
import socket
import struct
import threading
import time
import uuid
from pathlib import Path
from urllib.parse import urlparse

PLUGIN = {"pluginName": "LumiAI", "pluginDeveloper": "grim"}
SMILE = {"happy": 1.0, "fun": 0.8, "relaxed": 0.4, "surprised": 0.2, "neutral": 0.3, "sad": -0.4, "angry": -0.6}


class MiniWS:
    """Minimal RFC 6455 client: text frames, client masking, ping/pong, close. Enough for the VTS API."""

    def __init__(self, url: str, timeout: float = 5.0):
        u = urlparse(url)
        self.sock = socket.create_connection((u.hostname, u.port or 80), timeout=timeout)
        key = base64.b64encode(os.urandom(16)).decode()
        req = (f"GET {u.path or '/'} HTTP/1.1\r\nHost: {u.hostname}:{u.port or 80}\r\nUpgrade: websocket\r\n"
               f"Connection: Upgrade\r\nSec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\n\r\n")
        self.sock.sendall(req.encode())
        resp = b""
        while b"\r\n\r\n" not in resp:
            chunk = self.sock.recv(1024)
            if not chunk:
                raise ConnectionError("websocket handshake failed")
            resp += chunk
        head, self._buf = resp.split(b"\r\n\r\n", 1)
        if b" 101 " not in head.split(b"\r\n")[0]:
            raise ConnectionError("websocket upgrade refused: " + head.split(b"\r\n")[0].decode(errors="replace"))

    def send(self, text: str, opcode: int = 1):
        data = text.encode() if isinstance(text, str) else text
        hdr = bytes([0x80 | opcode])
        n = len(data)
        hdr += bytes([0x80 | n]) if n < 126 else (bytes([0x80 | 126]) + struct.pack(">H", n) if n < 65536
                                                  else bytes([0x80 | 127]) + struct.pack(">Q", n))
        mask = os.urandom(4)
        self.sock.sendall(hdr + mask + bytes(b ^ mask[i % 4] for i, b in enumerate(data)))

    def _read(self, n: int) -> bytes:
        while len(self._buf) < n:
            chunk = self.sock.recv(65536)
            if not chunk:
                raise ConnectionError("websocket closed")
            self._buf += chunk
        out, self._buf = self._buf[:n], self._buf[n:]
        return out

    def recv(self) -> str:
        msg = b""
        while True:
            b0, b1 = self._read(2)
            op, n = b0 & 0x0F, b1 & 0x7F
            if n == 126:
                n = struct.unpack(">H", self._read(2))[0]
            elif n == 127:
                n = struct.unpack(">Q", self._read(8))[0]
            mask = self._read(4) if b1 & 0x80 else None
            data = self._read(n)
            if mask:
                data = bytes(b ^ mask[i % 4] for i, b in enumerate(data))
            if op == 9:
                self.send(data, 10)
                continue
            if op == 8:
                raise ConnectionError("websocket closed by server")
            msg += data
            if b0 & 0x80:
                return msg.decode("utf-8", "replace")

    def close(self):
        try:
            self.send(b"", 8)
        except Exception:
            pass
        self.sock.close()


class VTSClient:
    def __init__(self, root: Path, url: str = "ws://127.0.0.1:8001", ws_factory=MiniWS):
        self.file = Path(root) / "vts.json"
        self.url = url
        self.ws_factory = ws_factory
        self.ws = None
        self.authenticated = False
        self.error = ""
        self._lock = threading.Lock()
        self._thread = None
        self._q = None
        self.hotkeys: list[dict] = []

    def _cfg(self) -> dict:
        try:
            return json.loads(self.file.read_text("utf-8"))
        except Exception:
            return {}

    def _save(self, **kw):
        c = self._cfg()
        c.update(kw)
        self.file.parent.mkdir(parents=True, exist_ok=True)
        self.file.write_text(json.dumps(c, indent=2), "utf-8")

    def request(self, mtype: str, data: dict | None = None) -> dict:
        rid = uuid.uuid4().hex[:16]
        msg = {"apiName": "VTubeStudioPublicAPI", "apiVersion": "1.0", "requestID": rid, "messageType": mtype}
        if data is not None:
            msg["data"] = data
        with self._lock:
            self.ws.send(json.dumps(msg))
            while True:
                r = json.loads(self.ws.recv())
                if r.get("requestID") == rid:
                    if r.get("messageType") == "APIError":
                        raise RuntimeError(f"VTS error {r['data'].get('errorID')}: {r['data'].get('message')}")
                    return r.get("data", {})

    def connect(self, url: str = "") -> dict:
        if url:
            self.url = url
        self.disconnect()
        try:
            self.ws = self.ws_factory(self.url)
            token = self._cfg().get("token")
            for attempt in range(2):
                if not token:
                    token = self.request("AuthenticationTokenRequest", dict(PLUGIN))["authenticationToken"]
                    self._save(token=token)
                ok = self.request("AuthenticationRequest", {**PLUGIN, "authenticationToken": token})
                if ok.get("authenticated"):
                    self.authenticated = True
                    break
                token = None                    # revoked -> ask again once
            if not self.authenticated:
                raise RuntimeError("VTube Studio refused the plugin (click Allow in VTS and retry)")
            self.refresh_hotkeys()
            self.error = ""
        except Exception as e:
            self.error = str(e)[:300]
            self.disconnect()
        return self.status()

    def disconnect(self):
        self.authenticated = False
        if self.ws:
            try:
                self.ws.close()
            except Exception:
                pass
        self.ws = None

    def refresh_hotkeys(self) -> list[dict]:
        self.hotkeys = self.request("HotkeysInCurrentModelRequest", {}).get("availableHotkeys", [])
        return self.hotkeys

    def set_params(self, values: dict[str, float]):
        self.request("InjectParameterDataRequest", {"faceFound": False, "mode": "set",
                     "parameterValues": [{"id": k, "value": float(v)} for k, v in values.items()]})

    def trigger_expression(self, expression: str) -> str | None:
        mapping = self._cfg().get("expression_hotkeys", {})
        name = mapping.get(expression, expression).lower()
        for h in self.hotkeys:
            if name and name in (h.get("name", "") + " " + h.get("file", "")).lower():
                self.request("HotkeyTriggerRequest", {"hotkeyID": h["hotkeyID"]})
                return h["hotkeyID"]
        return None

    def play_say(self, ev: dict, fps: int = 30, sleep=time.sleep):
        """Drive MouthOpen/MouthSmile from a 'say' event's viseme frames (aa, ih, ou, ee, oh)."""
        if not self.authenticated:
            return 0
        self.trigger_expression(ev.get("expression", ""))
        vis = ev.get("visemes") or {}
        frames, src_fps = vis.get("frames") or [], vis.get("fps", 60)
        smile = SMILE.get(ev.get("expression", "neutral"), 0.3)
        step = max(1, int(round(src_fps / fps)))
        sent = 0
        for f in frames[::step]:
            aa, ih, ou, ee, oh = (list(f) + [0] * 5)[:5]
            self.set_params({"MouthOpen": min(1.0, aa + 0.6 * oh + 0.4 * ou + 0.3 * ih + 0.3 * ee),
                             "MouthSmile": max(-1.0, min(1.0, smile + 0.3 * ee - 0.3 * ou))})
            sent += 1
            sleep(1.0 / fps)
        self.set_params({"MouthOpen": 0.0, "MouthSmile": smile * 0.5})
        return sent

    def attach(self, brain):
        """Follow the brain's event bus in a background thread."""
        if self._thread and self._thread.is_alive():
            return
        self._q = brain.subscribe()

        def loop():
            while self.authenticated:
                try:
                    ev = self._q.get(timeout=1)
                except Exception:
                    continue
                if ev.get("type") == "say":
                    try:
                        self.play_say(ev)
                    except Exception as e:
                        self.error = str(e)[:300]
            brain.unsubscribe(self._q)
        self._thread = threading.Thread(target=loop, daemon=True, name="vts-driver")
        self._thread.start()

    def status(self) -> dict:
        return {"url": self.url, "authenticated": self.authenticated, "error": self.error,
                "hotkeys": [h.get("name") for h in self.hotkeys], "has_token": bool(self._cfg().get("token"))}
