import base64
import json

import pytest
from conftest import FakeProgress, FakeResp, FakeSession, png_bytes

from toxicai.cloud import CloudError, get_backend
from toxicai.cloud.replicate import ReplicateBackend
from toxicai.cloud.worker import RunPodBackend
from toxicai.config import Settings


def test_requires_user_key(monkeypatch):
    monkeypatch.delenv("TOXICAI_CLOUD_API_KEY", raising=False)
    with pytest.raises(CloudError, match="API key"):
        get_backend(Settings(cloud_endpoint="ep"))
    with pytest.raises(CloudError, match="endpoint"):
        get_backend(Settings(cloud_api_key="k"))


def test_env_key(monkeypatch):
    monkeypatch.setenv("TOXICAI_CLOUD_API_KEY", "envkey")
    b = get_backend(Settings(cloud_endpoint="ep", cloud_provider="runpod"), session=FakeSession({}))
    assert isinstance(b, RunPodBackend) and b.api_key == "envkey"


def test_runpod_roundtrip(tmp_path):
    states = iter([{"status": "IN_QUEUE"}, {"status": "IN_PROGRESS", "output": {"progress": 0.5}},
                   {"status": "COMPLETED", "output": {"outputs": [
                       {"name": "../../evil/out.png", "b64": base64.b64encode(png_bytes()).decode(),
                        "sidecar": {"schema": "toxicai.sidecar/v1", "seed": 7}}]}}])
    s = FakeSession({"POST https://api.runpod.ai/v2/EP/run": FakeResp(200, {"id": "job1"}),
                     "https://api.runpod.ai/v2/EP/status/job1": lambda u: FakeResp(200, next(states))})
    ref = tmp_path / "ref.png"
    ref.write_bytes(png_bytes(64, 64))
    b = RunPodBackend("KEY", "EP", session=s, sleep=lambda x: None)
    prog = FakeProgress()
    res = b.run("image", {"prompt": "1girl"}, [ref], {"image_model": "m"}, tmp_path / "out", prog)
    out = tmp_path / "out" / "out.png"          # remote path components stripped
    assert res["outputs"] == [str(out)] and out.exists()
    assert json.loads((tmp_path / "out" / "out.png.json").read_text())["compute"] == "cloud"
    method, url, kw = s.calls[0]
    assert kw["headers"]["Authorization"] == "Bearer KEY"
    body = kw["json"]["input"]
    assert body["task"] == "image" and body["files"][0]["name"] == "ref.png"
    assert 500 in prog.updates and prog.updates[-1] == 1000


def test_runpod_failure(tmp_path):
    s = FakeSession({"POST https://api.runpod.ai/v2/EP/run": FakeResp(200, {"id": "j"}),
                     "https://api.runpod.ai/v2/EP/status/j": FakeResp(200, {"status": "FAILED", "error": "OOM"})})
    with pytest.raises(CloudError, match="OOM"):
        RunPodBackend("K", "EP", session=s, sleep=lambda x: None).run("train", {}, [], {}, tmp_path, FakeProgress())


def test_replicate_input_and_collect(tmp_path):
    s = FakeSession({"POST https://api.replicate.com/v1/predictions": FakeResp(201, {"id": "p1"}),
                     "https://api.replicate.com/v1/predictions/p1": FakeResp(200, {"status": "succeeded",
                                                                                 "output": ["https://r.test/o.png"]}),
                     "https://r.test/o.png": FakeResp(200, png_bytes(), "image/png")})
    b = ReplicateBackend("K", "owner/model:abc123", session=s, sleep=lambda x: None)
    res = b.run("image", {"prompt": "p", "steps": 20, "seed": -1}, [], {}, tmp_path, FakeProgress())
    body = s.calls[0][2]["json"]
    assert body["version"] == "abc123" and body["input"]["num_inference_steps"] == 20 and "seed" not in body["input"]
    assert len(res["outputs"]) == 1
    with pytest.raises(CloudError, match="does not support"):
        b.run("train", {}, [], {}, tmp_path, FakeProgress())
