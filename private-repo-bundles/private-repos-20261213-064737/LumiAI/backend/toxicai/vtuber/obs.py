"""Streamlabs / OBS output mode.

* Browser source: OBS/Streamlabs add a Browser Source pointing at /ui/stage.html?obs=1 - her real 3D avatar on a
  transparent background (lip-sync + expressions follow her voice). Her voice: either the app's local monitor
  (Desktop Audio capture) or the audio page /ui/stage.html?obs=1&audio=1 with "Control audio via OBS" ticked, so it
  becomes its own mixer track.
* Control (optional):
  - OBS: obs-websocket v5 (OBS 28+, Tools > WebSocket Server Settings), ws://127.0.0.1:4455 + password.
  - Streamlabs Desktop: Settings > Remote Control > API token, ws://127.0.0.1:59650/api/websocket (JSON-RPC).
  Start/stop streaming, list scenes, switch scene. Password/token live in the Keychain only.
"""
from __future__ import annotations

import base64
import hashlib
import json
import time
import uuid

from .vts import MiniWS

OBS_URL = "ws://127.0.0.1:4455"
SLD_URL = "ws://127.0.0.1:59650/api/websocket"


def obs_auth(password: str, salt: str, challenge: str) -> str:
    secret = base64.b64encode(hashlib.sha256((password + salt).encode()).digest()).decode()
    return base64.b64encode(hashlib.sha256((secret + challenge).encode()).digest()).decode()


class OBSClient:
    """obs-websocket 5.x."""

    def __init__(self, url: str = OBS_URL, password: str = "", ws_factory=MiniWS, timeout: float = 5.0):
        self.url, self.password, self.wsf, self.timeout = url or OBS_URL, password or "", ws_factory, timeout
        self.ws = None
        self.info = {}

    def connect(self):
        self.ws = self.wsf(self.url, timeout=self.timeout)
        hello = json.loads(self.ws.recv())
        if hello.get("op") != 0:
            raise ConnectionError("not an obs-websocket v5 server")
        d = hello.get("d") or {}
        ident = {"rpcVersion": 1}
        auth = d.get("authentication")
        if auth:
            if not self.password:
                raise PermissionError("OBS asks for a WebSocket password - save it first")
            ident["authentication"] = obs_auth(self.password, auth["salt"], auth["challenge"])
        self.ws.send(json.dumps({"op": 1, "d": ident}))
        r = json.loads(self.ws.recv())
        if r.get("op") != 2:
            raise PermissionError("OBS refused the password")
        self.info = {"obs_websocket": d.get("obsWebSocketVersion", ""), "rpc": (r.get("d") or {}).get("negotiatedRpcVersion")}
        return self.info

    def request(self, rtype: str, data: dict | None = None) -> dict:
        rid = uuid.uuid4().hex[:8]
        self.ws.send(json.dumps({"op": 6, "d": {"requestType": rtype, "requestId": rid, "requestData": data or {}}}))
        t0 = time.time()
        while time.time() - t0 < self.timeout:
            m = json.loads(self.ws.recv())
            if m.get("op") == 7 and (m.get("d") or {}).get("requestId") == rid:
                d = m["d"]
                st = d.get("requestStatus") or {}
                if not st.get("result"):
                    raise RuntimeError(f"OBS {rtype}: {st.get('comment') or st.get('code')}")
                return d.get("responseData") or {}
        raise TimeoutError(f"OBS {rtype}: no answer")

    def scenes(self) -> dict:
        r = self.request("GetSceneList")
        return {"current": r.get("currentProgramSceneName", ""), "scenes": [s.get("sceneName") for s in r.get("scenes", [])]}

    def set_scene(self, name: str):
        self.request("SetCurrentProgramScene", {"sceneName": name})

    def streaming(self) -> bool:
        return bool(self.request("GetStreamStatus").get("outputActive"))

    def start(self):
        self.request("StartStream")

    def stop(self):
        self.request("StopStream")

    def close(self):
        try:
            self.ws and self.ws.close()
        except Exception:
            pass


class StreamlabsClient:
    """Streamlabs Desktop remote-control API (JSON-RPC over its websocket)."""

    def __init__(self, url: str = SLD_URL, token: str = "", ws_factory=MiniWS, timeout: float = 5.0):
        self.url, self.token, self.wsf, self.timeout = url or SLD_URL, token or "", ws_factory, timeout
        self.ws = None
        self._id = 0

    def call(self, resource: str, method: str, *args):
        self._id += 1
        mid = self._id
        self.ws.send(json.dumps({"jsonrpc": "2.0", "id": mid, "method": method,
                                 "params": {"resource": resource, "args": list(args)}}))
        t0 = time.time()
        while time.time() - t0 < self.timeout:
            m = json.loads(self.ws.recv())
            if m.get("id") == mid:
                if m.get("error"):
                    raise RuntimeError(f"Streamlabs {method}: {m['error'].get('message', m['error'])}")
                return m.get("result")
        raise TimeoutError(f"Streamlabs {method}: no answer")

    def connect(self):
        if not self.token:
            raise PermissionError("Streamlabs Desktop needs its API token (Settings > Remote Control) - save it first")
        self.ws = self.wsf(self.url, timeout=self.timeout)
        self.call("TcpServerService", "auth", self.token)
        return {"streamlabs": True}

    def scenes(self) -> dict:
        sc = self.call("ScenesService", "getScenes") or []
        act = self.call("ScenesService", "activeSceneId")
        cur = next((s.get("name") for s in sc if s.get("id") == act), "")
        self._scene_ids = {s.get("name"): s.get("id") for s in sc}
        return {"current": cur, "scenes": [s.get("name") for s in sc]}

    def set_scene(self, name: str):
        ids = getattr(self, "_scene_ids", None) or (self.scenes() and self._scene_ids)
        if name not in ids:
            raise ValueError(f"no scene named {name!r}")
        self.call("ScenesService", "makeSceneActive", ids[name])

    def streaming(self) -> bool:
        m = self.call("StreamingService", "getModel") or {}
        return m.get("streamingStatus") not in (None, "offline")

    def start(self):
        if not self.streaming():
            self.call("StreamingService", "toggleStreaming")

    def stop(self):
        if self.streaming():
            self.call("StreamingService", "toggleStreaming")

    def close(self):
        try:
            self.ws and self.ws.close()
        except Exception:
            pass


class ExternalOutput:
    """App-facing wrapper: secrets from the Keychain, step-by-step progress for the Live page."""

    def __init__(self, secrets=None, ws_factory=MiniWS):
        if secrets is None:
            from ..cloudsync.secrets import SecretStore
            secrets = SecretStore()
        self.secrets, self.wsf = secrets, ws_factory
        self.steps: list[dict] = []

    def _step(self, text, pct, error=""):
        self.steps.append({"t": time.time(), "text": text, "pct": pct, "error": error})

    def save_secret(self, app: str, value: str):
        self.secrets.set(app, "remote", value)

    def has_secret(self, app: str) -> bool:
        try:
            return bool(self.secrets.get(app, "remote"))
        except Exception:
            return False

    def client(self, app: str, url: str = ""):
        sec = ""
        try:
            sec = self.secrets.get(app, "remote") or ""
        except Exception:
            pass
        if app == "obs":
            return OBSClient(url, sec, self.wsf)
        if app == "streamlabs":
            return StreamlabsClient(url, sec, self.wsf)
        raise ValueError("app must be obs or streamlabs")

    def test(self, app: str, url: str = "") -> dict:
        self.steps = []
        self._step(f"Connecting to {app}", 15)
        c = self.client(app, url)
        try:
            info = c.connect()
            self._step("Signed in", 55)
            sc = c.scenes()
            self._step(f"Found {len(sc['scenes'])} scene(s)", 85)
            live = c.streaming()
            self._step("Connected - ready to use", 100)
            return {"ok": True, "app": app, **info, **sc, "streaming": live, "steps": self.steps}
        except Exception as e:
            self._step(f"Failed: {str(e)[:160]}", 100, error=str(e)[:200])
            return {"ok": False, "app": app, "error": str(e)[:300], "steps": self.steps}
        finally:
            c.close()

    def control(self, app: str, action: str, scene: str = "", url: str = "") -> dict:
        c = self.client(app, url)
        try:
            c.connect()
            if action == "start":
                c.start()
            elif action == "stop":
                c.stop()
            elif action == "scene":
                c.set_scene(scene)
            else:
                raise ValueError("action must be start, stop or scene")
            return {"ok": True, "streaming": c.streaming(), **c.scenes()}
        finally:
            c.close()
