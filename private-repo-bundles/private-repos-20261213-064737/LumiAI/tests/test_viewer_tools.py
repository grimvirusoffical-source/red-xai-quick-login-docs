"""Re-rig (mocked Tripo v3), props parser/undo, tunnel gate (real sockets) + tunnel lifecycle (mocked processes)."""
import http.client
import http.server
import io
import json
import threading
import time
import types

import pytest

from toxicai.vtuber.library import Library, Tripo
from toxicai.vtuber.props import Props, guess, parse, parse_rules
from toxicai.vtuber.tunnel import Tunnel, make_gate

GLB = b"glTF" + b"\x02\x00\x00\x00" + b"\x00" * 100


class R:
    def __init__(self, js=None, code=200, content=b""):
        self._js, self.status_code, self._c = js, code, content
    def json(self): return self._js
    def iter_content(self, n): yield self._c
    def __enter__(self): return self
    def __exit__(self, *a): pass


class V3Http:
    def __init__(self, riggable=True, rig_type="biped"):
        self.posts, self.riggable, self.rig_type = [], riggable, rig_type
    def post(self, url, **kw):
        self.posts.append((url, kw.get("json"), "files" in kw))
        if url.endswith("/files"):
            return R({"code": 0, "data": {"file_token": "file_abc"}})
        if url.endswith("/rig-check"):
            return R({"code": 0, "data": {"task_id": "task_chk"}})
        if url.endswith("/animations/rig"):
            return R({"code": 0, "data": {"task_id": "task_rig"}})
        return R({}, 404)
    def get(self, url, **kw):
        if url.endswith("/tasks/task_chk"):
            return R({"data": {"status": "success", "output": {"riggable": self.riggable, "rig_type": self.rig_type}}})
        if url.endswith("/tasks/task_rig"):
            return R({"data": {"status": "success", "progress": 100, "output": {"model_url": "https://cdn/x.glb"}}})
        if url == "https://cdn/x.glb":
            return R(content=GLB + b"rigged")
        return R({}, 404)


class Sec:
    def __init__(self): self.d = {("tripo", "api_key"): "tsk_x", ("tripo", "key"): "tsk_x"}
    def get(self, s, f): return self.d.get((s, f))
    def set(self, s, f, v): self.d[(s, f)] = v


def test_rerig_flow_mocked(tmp_path):
    t = Tripo(secrets=Sec(), http=V3Http())
    t.key = lambda: "tsk_x"
    lib = Library(tmp_path / "lib", tmp_path / "models", tripo=t)
    lib._to_bucket = lambda *a: False
    job = lib.rerig(GLB, "My upload", thumb=b"\x89PNG....", source="me.fbx", wait=True)
    assert job["status"] == "done" and job["step"] == "Loaded ready to use"
    body = next(j for u, j, f in t.http.posts if u.endswith("/animations/rig"))
    assert body == {"input": "file_abc", "model": "v1.0-20240301", "rig_type": "biped", "spec": "tripo", "out_format": "glb"}
    look = next(l for l in lib.list() if l["id"] == job["look"])
    assert look["name"] == "My upload" and look.get("rerig") and look.get("thumb") == "thumb.png"
    assert any(g["type"] == "re-rig" for g in lib.generations()["items"])
    with pytest.raises(ValueError):
        lib.rerig(b"not a glb", "x", wait=True)


def test_rerig_refuses_non_humanoid(tmp_path):
    t = Tripo(secrets=Sec(), http=V3Http(rig_type="quadruped")); t.key = lambda: "tsk_x"
    lib = Library(tmp_path / "lib", tmp_path / "models", tripo=t)
    job = lib.rerig(GLB, "dog", wait=True)
    assert job["status"] == "error" and "not a humanoid" in job["error"] and job["step"].startswith("Failed:")


def test_props_parser_and_sizes():
    assert parse_rules("make it smaller") == [{"op": "scale", "factor": 0.8}]
    assert parse_rules("put it in her left hand") == [{"op": "attach", "slot": "held", "side": "left"}]
    assert parse_rules("move it behind her") == [{"op": "place", "slot": "behind"}]
    assert parse_rules("rotate 90") == [{"op": "rotate", "axis": "y", "deg": 90.0}]
    assert parse_rules("make it 30cm tall") == [{"op": "size", "height_m": 0.3}]
    assert guess("witch hat")["slot"] == "head" and guess("katana")["slot"] == "held" and guess("gaming chair")["slot"] == "beside"
    # rules miss -> LumiChat parses; junk from the model is filtered
    out = parse("make it sparkle and float like a balloon", llm=lambda m: 'sure: [{"op":"move","axis":"y","metres":0.3},{"op":"rm -rf"}]')
    assert out == {"actions": [{"op": "move", "axis": "y", "metres": 0.3}], "via": "lumichat"}


def test_props_scene_persist_and_undo(tmp_path):
    p = Props(tmp_path)
    m = p.add(GLB, "witch hat")
    assert m["slot"] == "head" and p.file(m["id"]).exists()
    a = [{"prop": m["id"], "uid": "u1", "slot": "head", "position": [0, 0.1, 0], "rotation": [0, 0, 0], "scale": 1}]
    b = [{**a[0], "scale": 0.8}]
    p.save_scene("looks", a); p.save_scene("looks", b)
    assert p.scene("looks")["items"][0]["scale"] == 0.8
    assert p.undo("looks")["items"][0]["scale"] == 1
    with pytest.raises(ValueError):
        p.save_scene("../x", a)


def test_tunnel_gate_only_forwards_twilio_routes():
    hits = []

    class B(http.server.BaseHTTPRequestHandler):
        def log_message(self, *a): pass
        def do_GET(self):
            hits.append((self.path, self.headers.get("X-Lumi-Public")))
            self.send_response(200); self.send_header("Content-Length", "2"); self.end_headers(); self.wfile.write(b"ok")
        do_POST = do_GET
    be = http.server.HTTPServer(("127.0.0.1", 0), B)
    threading.Thread(target=be.serve_forever, daemon=True).start()
    g = make_gate(be.server_address[1]); threading.Thread(target=g.serve_forever, daemon=True).start()

    def get(path, method="GET"):
        c = http.client.HTTPConnection("127.0.0.1", g.server_address[1], timeout=5)
        c.request(method, path, body=b"" if method == "POST" else None); return c.getresponse().status
    assert get("/api/vtuber/calls/ping") == 200
    assert get("/api/vtuber/calls/turn/abc123?k=tok", "POST") == 200
    for bad in ("/api/vtuber/calls", "/api/vtuber/calls/settings", "/api/health", "/api/vtuber/live/start",
                "/vtuber/reviews", "/api/vtuber/calls/../live/start", "/api/vtuber/calls/tunnel/stop"):
        assert get(bad) == 404, bad
    assert all(h[1] == "1" for h in hits) and len(hits) == 2
    g.shutdown(); be.shutdown()


class FakeCalls:
    def __init__(self): self.secrets = Sec(); self.secrets.set("twilio", "account_sid", "AC" + "a" * 32)
    def _get(self, f): return self.secrets.get("twilio", f) or ""
    def _auth(self): return ("AC", "tok")


class FakeProc:
    def __init__(self, lines): self.stdout = io.BytesIO(b"".join(lines)); self.dead = False
    def poll(self): return 0 if self.dead else None
    def terminate(self): self.dead = True
    kill = terminate
    def wait(self, timeout=None): return 0


def test_tunnel_start_health_webhook_stop(tmp_path):
    calls = FakeCalls()
    calls.secrets.set("twilio", "from_number", "+15550001111"); calls.secrets.set("twilio", "auth_token", "t")
    (tmp_path / "cloudflared").write_text("#!/bin/sh\n"); (tmp_path / "cloudflared").chmod(0o755)
    seen = []

    class H:
        def get(self, url, **kw):
            seen.append(("GET", url))
            if url.endswith("/calls/ping"): return R({"ok": True})
            if url.endswith("/api/vtuber/calls"): return R({}, 404)
            if "IncomingPhoneNumbers.json" in url: return R({"incoming_phone_numbers": [{"sid": "PN1"}]})
            return R({}, 404)
        def post(self, url, **kw):
            seen.append(("POST", url, kw.get("data"))); return R({}, 200)
    procs = []
    t = Tunnel(calls, tmp_path, backend_port=1, http=H(),
               popen=lambda cmd, **kw: procs.append((cmd, FakeProc([b"INF starting\n", b"INF +  https://lumi-test-abc.trycloudflare.com  +\n"]))) or procs[-1][1])
    steps = []
    st = t.start(step=lambda txt, p=None: steps.append(txt))
    assert st["status"] == "up" and st["url"] == "https://lumi-test-abc.trycloudflare.com" and st["webhook"] == "SMS webhook updated + voice"
    assert calls.secrets.get("twilio", "public_url") == st["url"]
    assert procs[0][0][1:4] == ["tunnel", "--no-autoupdate", "--url"] and procs[0][0][4].startswith("http://127.0.0.1:")
    hook = next(x for x in seen if x[0] == "POST")
    assert {k: hook[2][k] for k in ("VoiceUrl", "VoiceMethod")} == {"VoiceUrl": st["url"] + "/api/vtuber/calls/inbound", "VoiceMethod": "POST"}
    assert hook[2]["SmsUrl"] == st["url"] + "/api/vtuber/calls/sms"
    # drop -> supervisor restarts it
    procs[-1][1].dead = True
    for _ in range(40):
        if t.state["restarts"]: break
        time.sleep(0.25)
    assert t.state["restarts"] >= 1
    out = t.stop()
    assert out["status"] == "off" and not out["running"]


def test_tunnel_refuses_if_api_exposed(tmp_path):
    calls = FakeCalls()
    (tmp_path / "cloudflared").write_text("x")
    class H:
        def get(self, url, **kw): return R({"ok": True}, 200)     # everything answers 200 = API exposed
        def post(self, *a, **k): return R({}, 200)
    t = Tunnel(calls, tmp_path, backend_port=1, http=H(),
               popen=lambda cmd, **kw: FakeProc([b"https://x-y.trycloudflare.com\n"]))
    with pytest.raises(RuntimeError, match="exposes the app API"):
        t.start()
    assert t.state["status"] == "failed"
