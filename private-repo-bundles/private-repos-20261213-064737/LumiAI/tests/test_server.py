import json
import time

from conftest import png_bytes
from fastapi.testclient import TestClient

from toxicai.server import create_app


def client(ctx, host="testclient"):
    return TestClient(create_app(ctx), client=(host, 5000))


def test_health_ui_and_settings(ctx):
    c = client(ctx)
    assert c.get("/api/health").json()["ok"]
    body = c.get("/").text
    assert "LumiAI" in body and "Lumi AI" in body and c.get("/ui/app.js").status_code == 200 and c.get("/ui/shell.js").status_code == 200
    assert c.get("/manifest.webmanifest").json()["short_name"] == "LumiAI"
    assert c.get("/api/health").json()["app"] == "lumiai"
    r = c.put("/api/settings", json={"steps": "30", "cloud_api_key": "secret", "crawl_queries": "a\nb"})
    d = r.json()
    assert d["steps"] == 30 and d["cloud_api_key"] == "********" and d["crawl_queries"] == ["a", "b"]
    assert ctx.settings.cloud_api_key == "secret"
    c.put("/api/settings", json={"cloud_api_key": "********"})        # masked echo keeps secret
    assert ctx.settings.cloud_api_key == "secret"
    assert c.put("/api/settings", json={"nope": 1}).status_code == 400
    assert c.put("/api/settings", json={"compute_backend": "mars"}).status_code == 400


def test_lan_requires_token(ctx):
    """The backend is not on the LAN. A non-local request needs Cloudflare Access, not the old token."""
    remote = client(ctx, host="192.168.1.50")
    assert remote.get("/api/health").status_code == 401
    assert remote.get("/api/system").status_code == 401
    refused = remote.get("/api/system", headers={"X-Lumi-Token": ctx.settings.access_token})
    assert refused.status_code == 401
    assert ctx.settings.access_token not in refused.text
    local = client(ctx)
    assert local.get("/api/health").status_code == 200
    assert local.get("/api/system").status_code == 200


def test_generate_validates_and_creates_job(ctx):
    c = client(ctx)
    assert c.post("/api/generate/image", data={"params": "{}"}).status_code == 400
    files = [("files", (f"r{i}.png", png_bytes(32, 32), "image/png")) for i in range(21)]
    assert c.post("/api/generate/image", data={"params": json.dumps({"prompt": "x"})}, files=files).status_code == 400
    bad = [("files", ("a.exe", b"MZ", "application/octet-stream"))]
    assert c.post("/api/generate/image", data={"params": json.dumps({"prompt": "x"})}, files=bad).status_code == 400
    # real job: models are not downloaded on the test box, so it must fail with a clear message (no fake output)
    r = c.post("/api/generate/image", data={"params": json.dumps({"prompt": "1girl"})},
               files=[("files", ("ref.png", png_bytes(64, 64), "image/png"))])
    assert r.status_code == 200
    jid = r.json()["id"]
    for _ in range(100):
        j = c.get(f"/api/jobs/{jid}").json()
        if j["status"] not in ("queued", "running"):
            break
        time.sleep(0.05)
    assert j["status"] == "error"
    assert "not downloaded" in j["error"] or "No module named" in j["error"]
    assert c.get("/api/library").json() == []


def test_cloud_dispatch_without_key_errors(ctx, monkeypatch):
    monkeypatch.delenv("TOXICAI_CLOUD_API_KEY", raising=False)
    c = client(ctx)
    c.put("/api/settings", json={"compute_backend": "cloud", "cloud_jobs": ["image"]})
    jid = c.post("/api/generate/image", data={"params": json.dumps({"prompt": "1girl"})}).json()["id"]
    for _ in range(100):
        j = c.get(f"/api/jobs/{jid}").json()
        if j["status"] not in ("queued", "running"):
            break
        time.sleep(0.05)
    assert j["status"] == "error" and "API key" in j["error"]


def test_file_serving_blocks_traversal(ctx):
    c = client(ctx)
    (ctx.paths.outputs / "a.png").write_bytes(png_bytes(8, 8))
    assert c.get("/files/outputs/a.png").status_code == 200
    assert c.get("/files/outputs/../settings.json").status_code == 404


def test_user_training_upload_and_crawl_not_training(ctx):
    c = client(ctx)
    files = [("files", (f"me{i}.png", png_bytes(300, 300, (i, 50, 50)), "image/png")) for i in range(3)]
    r = c.post("/api/dataset/upload", files=files).json()
    assert r["added"] == 3
    rows = c.get("/api/dataset?source=user").json()["items"]
    assert len(rows) == 3 and all(x["use_for_training"] == 1 for x in rows)
    assert c.get(rows[0]["url"]).status_code == 200
    c.post(f"/api/dataset/{rows[0]['id']}/training", json={"use": False})
    assert ctx.db.count_images(training_only=True) == 2
