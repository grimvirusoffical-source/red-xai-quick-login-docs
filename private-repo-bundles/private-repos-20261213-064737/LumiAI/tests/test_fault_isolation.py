"""One broken feature must not take the app down."""
import sys
import threading
import time
import types

from fastapi.testclient import TestClient

from toxicai import feature_guard as fg
from toxicai.context import AppContext


def test_broken_reviews_module_leaves_rest_working(tmp_path, monkeypatch):
    broken = types.ModuleType("toxicai.vtuber.reviews_api")
    def boom(ctx): raise RuntimeError("deliberately broken for the test")
    broken.router = boom
    monkeypatch.setitem(sys.modules, "toxicai.vtuber.reviews_api", broken)
    fg.MODULES.clear()
    from toxicai.server import create_app
    c = TestClient(create_app(AppContext(tmp_path / "h")))
    h = c.get("/api/health").json()
    feats = {f["name"]: f for f in h["features"]}
    assert h["ok"] and h["degraded"] and feats["reviews"]["status"] == "failed"
    assert "deliberately broken" in feats["reviews"]["error"]
    assert all(feats[n]["status"] == "ok" for n in ("vtuber", "social", "lumi", "storage"))
    r = c.get("/api/vtuber/site/abc")                     # the broken feature answers 503 with the reason
    assert r.status_code == 503 and "deliberately broken" in r.json()["detail"]
    assert c.get("/vtuber/looks").status_code == 200      # other pages still served
    assert c.get("/api/system").status_code == 200
    assert c.get("/api/vtuber/viewport/looks").status_code == 200


def test_supervised_task_restarts():
    runs = []
    def flaky():
        runs.append(1)
        if len(runs) < 2:
            raise ValueError("crash")
    t = fg.supervise("flaky-test", flaky, max_backoff=0.1)
    t.join(5)
    assert len(runs) == 2 and fg.MODULES["flaky-test"]["errors"] == 1 and fg.MODULES["flaky-test"]["status"] == "ok"


def test_llm_calls_are_serialized(monkeypatch):
    from toxicai.pipelines import chat as ch
    active, peak = [0], [0]

    class FakeLlm:
        def create_chat_completion(self, **kw):
            active[0] += 1; peak[0] = max(peak[0], active[0])
            try:
                for i in range(5):
                    time.sleep(0.01)
                    yield {"choices": [{"delta": {"content": "x"}}]}
            finally:
                active[0] -= 1

    eng = ch.ChatEngine(types.SimpleNamespace())
    monkeypatch.setattr(eng, "_load", lambda g: FakeLlm())
    P = types.SimpleNamespace(stage=lambda *a: None, log=lambda *a: None, check=lambda: None)
    prog = type("P", (), {"__call__": lambda s, *a: None, "stage": lambda s, *a: None, "log": lambda s, *a: None, "check": lambda s: None})()
    ts = [threading.Thread(target=eng.chat, args=(prog, [{"role": "user", "content": "hi"}]),
                           kwargs={"use_rag": False, "gguf": "m.gguf", "persona": False}) for _ in range(4)]
    [t.start() for t in ts]; [t.join() for t in ts]
    assert peak[0] == 1
