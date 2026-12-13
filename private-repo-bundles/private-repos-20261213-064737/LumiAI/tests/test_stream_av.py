import base64, hashlib, io, json, time
from pathlib import Path

from toxicai.vtuber.obs import OBSClient, StreamlabsClient, obs_auth, ExternalOutput
from toxicai.vtuber.golive import Compositor


class FakeWS:
    def __init__(self, script):
        self.script, self.sent = script, []
    def send(self, t, opcode=1):
        self.sent.append(json.loads(t))
    def recv(self):
        return json.dumps(self.script(self.sent))
    def close(self):
        pass


def test_obs_v5_auth_and_scene():
    pw, salt, ch = "pw", "s4lt", "ch4l"
    def script(sent):
        if not sent:
            return {"op": 0, "d": {"obsWebSocketVersion": "5.4", "authentication": {"salt": salt, "challenge": ch}}}
        m = sent[-1]
        if m["op"] == 1:
            exp = base64.b64encode(hashlib.sha256((base64.b64encode(hashlib.sha256((pw + salt).encode()).digest()).decode() + ch).encode()).digest()).decode()
            assert m["d"]["authentication"] == exp
            return {"op": 2, "d": {"negotiatedRpcVersion": 1}}
        rid, rt = m["d"]["requestId"], m["d"]["requestType"]
        data = {"GetSceneList": {"currentProgramSceneName": "Lumi", "scenes": [{"sceneName": "Lumi"}, {"sceneName": "BRB"}]},
                "GetStreamStatus": {"outputActive": False}}.get(rt, {})
        return {"op": 7, "d": {"requestId": rid, "requestStatus": {"result": True}, "responseData": data}}
    c = OBSClient(password=pw, ws_factory=lambda u, timeout=5: FakeWS(script))
    assert c.connect()["rpc"] == 1
    assert c.scenes() == {"current": "Lumi", "scenes": ["Lumi", "BRB"]}
    c.set_scene("BRB")
    assert c.ws.sent[-1]["d"] == {"requestType": "SetCurrentProgramScene", "requestId": c.ws.sent[-1]["d"]["requestId"], "requestData": {"sceneName": "BRB"}}


def test_obs_password_required():
    c = OBSClient(ws_factory=lambda u, timeout=5: FakeWS(lambda s: {"op": 0, "d": {"authentication": {"salt": "a", "challenge": "b"}}}))
    try:
        c.connect(); assert False
    except PermissionError:
        pass


def test_streamlabs_rpc_and_external_test():
    def script(sent):
        m = sent[-1]
        res = {"auth": True, "getScenes": [{"id": "1", "name": "Main"}], "activeSceneId": "1",
               "getModel": {"streamingStatus": "offline"}}.get(m["method"])
        return {"jsonrpc": "2.0", "id": m["id"], "result": res}
    class Sec:
        d = {}
        def set(self, a, f, v): self.d[(a, f)] = v
        def get(self, a, f): return self.d.get((a, f))
    e = ExternalOutput(Sec(), ws_factory=lambda u, timeout=5: FakeWS(script))
    assert e.test("streamlabs")["ok"] is False          # no token yet
    e.save_secret("streamlabs", "tok")
    r = e.test("streamlabs")
    assert r["ok"] and r["scenes"] == ["Main"] and r["steps"][-1]["pct"] == 100 and "tok" not in json.dumps(r)


def test_compositor_uses_3d_stage_frames():
    from PIL import Image
    c = Compositor(None)
    plain = Image.open(io.BytesIO(c.render())).convert("RGB")
    av = Image.new("RGBA", (360, 480), (0, 0, 0, 0))
    for x in range(100, 260):
        for y in range(50, 470):
            av.putpixel((x, y), (255, 0, 200, 255))
    b = io.BytesIO(); av.save(b, "PNG")
    c.set_avatar(b.getvalue())
    assert c.avatar_live()
    out = Image.open(io.BytesIO(c.render())).convert("RGB")
    px = out.getpixel((1280 - 6 - int(360 * 619 / 480) // 2, 500))
    assert px[0] > 200 and px[2] > 150 and plain.getpixel((1000, 500)) != px


def test_justchat_resumes_and_say_never_says_press_start(tmp_path):
    from toxicai.vtuber.just_chat import JustChatting
    class GL: state = {"live": True}
    class B:
        root = tmp_path; chat_paused = False; _golive = GL()
        def publish(self, e): pass
    jc = JustChatting(B())
    started = []
    jc._start = lambda live, pf, url, greet: (started.append((live, url, greet)), setattr(jc, "running", True))[1] or jc.status()
    jc._save_state(True, "https://example.com", True)
    jc2 = JustChatting(B())
    jc2._start = lambda live, pf, url, greet: (started.append((live, url, greet)), setattr(jc2, "running", True), {})[-1]
    jc2.ensure()
    assert jc2.running and started[-1] == (False, "https://example.com", False)
    jc3 = JustChatting(B()); jc3._save_state(False)
    jc3._start = lambda live, pf, url, greet: (started.append(("live-stream", greet)), setattr(jc3, "running", True), {})[-1]
    jc3.ensure()                                   # no saved session but the stream is live: start on it
    assert jc3.running and started[-1] == ("live-stream", False)
