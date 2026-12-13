"""Rotten Apple in-app SDK for Python 3.8+ (standard library only).

Newline-delimited JSON-RPC 2.0 over the Unix socket in RA_LAUNCHER_SOCK; the first call is ra.hello with
the one-launch token in RA_LAUNCH_TOKEN. Calls are synchronous; pushed events are handed to on_event.
"""
import itertools
import json
import os
import socket
import threading

NOT_DECLARED, BAD_TOKEN, FORBIDDEN, NOT_IMPLEMENTED = -32001, -32002, -32003, -32004
RATE, NOT_AVAILABLE, REFUSED = -32005, -32006, -32007


class LauncherError(Exception):
    def __init__(self, code, message):
        super().__init__("launcher error %d: %s" % (code, message))
        self.code = code


class NotLaunched(Exception):
    pass


class Launcher:
    def __init__(self, path, token, on_event=None, timeout=30.0):
        self._sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self._sock.settimeout(timeout)
        self._sock.connect(path)
        self._file = self._sock.makefile("rb")
        self._ids = itertools.count(1)
        self._lock = threading.Lock()
        self.on_event = on_event
        try:
            self.hello = self.call("ra.hello", {"token": token})
        except Exception:
            self.close()
            raise

    @classmethod
    def connect(cls, **kw):
        path, token = os.environ.get("RA_LAUNCHER_SOCK"), os.environ.get("RA_LAUNCH_TOKEN")
        if not path or not token:
            raise NotLaunched("not started by the Rotten Apple launcher (RA_LAUNCHER_SOCK is not set)")
        return cls(path, token, **kw)

    def call(self, method, params=None):
        with self._lock:
            mid = str(next(self._ids))
            msg = {"jsonrpc": "2.0", "id": mid, "method": method}
            if params is not None:
                msg["params"] = params
            self._sock.sendall((json.dumps(msg) + "\n").encode())
            while True:
                line = self._file.readline(4 << 20)
                if not line:
                    raise ConnectionError("launcher connection closed")
                m = json.loads(line)
                if m.get("id") is None:
                    if self.on_event:
                        self.on_event(m.get("method"), m.get("params"))
                    continue
                if str(m["id"]) != mid:
                    continue
                if m.get("error"):
                    raise LauncherError(m["error"].get("code", 0), m["error"].get("message", ""))
                return m.get("result")

    def close(self):
        try:
            self._sock.close()
        except OSError:
            pass

    # settings / listing / license / updates
    def settings(self): return self.call("settings.list")
    def setting(self, id): return self.call("settings.get", {"id": id})["value"]
    def set_setting(self, id, value): return self.call("settings.set", {"id": id, "value": value})
    def listing(self): return self.call("store.listing")
    def licensed(self): return self.call("license.check")["licensed"]
    def updates(self): return self.call("updates.status")
    # crash / analytics (off until the person allows them)
    def crash(self, exception, message, stack=()): return self.call("crash.report", {"exception": exception, "message": message, "stack": list(stack)})
    def event(self, name, props=None): return self.call("analytics.event", {"name": name, "props": props or {}})
    # notifications (off by default)
    def request_notifications(self): return self.call("notifications.request")["granted"]
    def notify(self, id, title, body, at_ms=0): return self.call("notifications.schedule", {"id": id, "title": title, "body": body, "atMs": at_ms})
    # data link / Core Pay / Core Players
    def data_get(self, key): return self.call("data.get", {"key": key})
    def data_put(self, key, value): return self.call("data.put", {"key": key, "value": value})
    def purchase(self, product): return self.call("pay.purchase", {"product": product})
    def restore(self): return self.call("pay.restore")
    def player(self): return self.call("coreplayers.profile")
