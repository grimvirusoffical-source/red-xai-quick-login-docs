"""Automatic updates: check, checksum, wait until idle, rollback."""
import io
import json
import subprocess
import sys
import tarfile
import threading
from pathlib import Path

from fastapi.testclient import TestClient

from toxicai import __version__
from toxicai.server import create_app
from toxicai.updater.bundle import build_bundle
from toxicai.updater.engine import REPO, UnsafePath, Updater, version_gt
from toxicai.updater.relaunch import ELECTRON_CACHES, clear_electron_caches, ensure_single
from toxicai.updater.secrets import TokenStore

ROOT = Path(__file__).resolve().parents[1]
TOKEN = "github_pat_" + ("a" * 40)
LATEST = f"https://api.github.com/repos/{REPO}/releases/latest"
MANIFEST_URL = f"https://github.com/{REPO}/releases/download/v0.9.0/lumi-update.json"
TAR_URL = f"https://github.com/{REPO}/releases/download/v0.9.0/LumiAI-0.9.0-resources.tar.gz"


class MemoryKeyring:
    def __init__(self):
        self.store = {}

    def set_password(self, service, user, password):
        self.store[(service, user)] = password

    def get_password(self, service, user):
        return self.store.get((service, user))

    def delete_password(self, service, user):
        self.store.pop((service, user), None)


class Resp:
    def __init__(self, status, body, headers=None):
        self.status_code = status
        self.content = body if isinstance(body, bytes) else body.encode()
        self.headers = {"Content-Type": "application/json", **(headers or {})}
        self.text = self.content.decode("utf-8", "replace")

    def json(self):
        return json.loads(self.content)

    def iter_content(self, n=1024):
        for i in range(0, len(self.content), n):
            yield self.content[i:i + n]

    def close(self):
        return None


class FakeHttp:
    def __init__(self, routes):
        self.routes = routes
        self.calls = []

    def get(self, url, headers, stream=False, timeout=60):
        self.calls.append({"url": url, "headers": dict(headers)})
        route = self.routes[url]
        if isinstance(route, Exception):
            raise route
        return route() if callable(route) else route


class FakeHost:
    deferred_restart = False

    def __init__(self, health, cache_root=None):
        self._health = list(health)
        self.events = []
        self.cache_root = cache_root

    def quit(self):
        self.events.append("quit")

    def launch(self):
        self.events.append("launch")

    def health_check(self):
        self.events.append("health")
        if not self._health:
            return False
        return self._health.pop(0)

    def clear_caches(self):
        self.events.append("caches")
        if self.cache_root:
            clear_electron_caches(self.cache_root)

    def codesign(self, root):
        self.events.append("sign")

    def backend_pids(self):
        return []

    def kill_pid(self, pid):
        self.events.append(("kill", pid))


class Live:
    def __init__(self, live=False, pending=0):
        self._live = live
        self._pending = pending

    def golive(self):
        return self

    def status(self):
        return {"live": self._live}

    def library(self):
        return self

    def generations(self):
        return {"pending": [{"id": str(i)} for i in range(self._pending)]}


def make_tar(path: Path, files: dict) -> bytes:
    dirs = set()
    for name in files:
        parent = Path(name).parent
        while parent.parts:
            dirs.add(parent.as_posix())
            parent = parent.parent
    path.parent.mkdir(parents=True, exist_ok=True)
    with tarfile.open(path, "w:gz") as archive:
        for directory in sorted(dirs, key=len):
            info = tarfile.TarInfo(directory)
            info.type = tarfile.DIRTYPE
            info.mode = 0o755
            archive.addfile(info)
        for name, content in files.items():
            data = content.encode()
            info = tarfile.TarInfo(name)
            info.size = len(data)
            info.mode = 0o644
            archive.addfile(info, io.BytesIO(data))
    return path.read_bytes()


def install_root(tmp_path: Path) -> Path:
    root = tmp_path / "Applications" / "LumiAI.app" / "Contents" / "Resources"
    marker = root / "backend" / "toxicai" / "web" / "marker.txt"
    marker.parent.mkdir(parents=True)
    marker.write_text("old")
    return root


def user_data(ctx) -> Path:
    path = ctx.paths.root / "learning" / "memory.sqlite"
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text("keep-me")
    (ctx.paths.root / "models").mkdir(exist_ok=True)
    (ctx.paths.root / "models" / "weights.bin").write_text("model")
    return path


def routes_for(tar: bytes, notes="What's new\nChecksums are checked.", version="0.9.0", sha=None, boom=None):
    import hashlib
    digest = sha if sha is not None else hashlib.sha256(tar).hexdigest()
    manifest = {"version": version, "url": TAR_URL, "sha256": digest, "notes": notes}
    release = {"tag_name": "v" + version, "body": notes, "assets": [
        {"name": "lumi-update.json", "browser_download_url": MANIFEST_URL},
        {"name": f"LumiAI-{version}-resources.tar.gz", "browser_download_url": TAR_URL},
    ]}
    routes = {LATEST: Resp(200, json.dumps(release)), MANIFEST_URL: Resp(200, json.dumps(manifest))}
    if boom is not None:
        routes[LATEST] = boom
    else:
        routes[TAR_URL] = Resp(200, tar, {"Content-Length": str(len(tar))})
    return routes


def wire(ctx, tmp_path, *, health=(True,), tar=None, sha=None, version="0.9.0", notes="What's new\nChecksums are checked.", boom=None, cache=None):
    if tar is None:
        blob = tmp_path / "rel.tar.gz"
        tar = make_tar(blob, {"backend/toxicai/web/marker.txt": "new"})
    root = install_root(tmp_path)
    host = FakeHost(health, cache_root=cache)
    secrets = TokenStore(MemoryKeyring())
    ctx.update_http = FakeHttp(routes_for(tar, notes=notes, version=version, sha=sha, boom=boom))
    ctx.update_host = host
    ctx.update_secrets = secrets
    ctx.update_root = root
    client = TestClient(create_app(ctx), client=("testclient", 5000))
    return client, host, secrets, root


def assert_token_absent(ctx, token):
    for folder in (ctx.paths.root, ctx.paths.root.parent / "runtime", ctx.paths.root.parent / "hotfix_backup"):
        if not folder.exists():
            continue
        for path in folder.rglob("*"):
            if path.is_file():
                blob = path.read_bytes()
                assert token.encode() not in blob, path


def test_version_order():
    assert version_gt("0.9.0", "0.3.0")
    assert version_gt("0.10.0", "0.9.0")
    assert not version_gt("0.3.0", "v0.3.0")
    assert not version_gt("0.3.0", "0.4.0")


def test_check_reports_update_and_never_stores_token(ctx, tmp_path):
    client, _host, secrets, _root = wire(ctx, tmp_path, notes="Notes for 0.9.0\n- safer restarts")
    assert client.get("/api/updates").json()["token_set"] is False
    assert client.get("/api/updates").json()["error"] == ""
    missing = client.put("/api/updates/token", json={"token": "ghp_this_should_not_leak"})
    assert missing.status_code == 400
    assert "ghp_this_should_not_leak" not in missing.text
    saved = client.put("/api/updates/token", json={"token": TOKEN})
    assert saved.status_code == 200 and saved.json() == {"token_set": True}
    assert TOKEN not in saved.text
    status = client.post("/api/updates/check").json()
    assert status["update_available"] is True
    assert status["latest"]["version"] == "0.9.0"
    assert "safer restarts" in status["latest"]["notes"]
    assert status["current"] == __version__
    assert status["status"].startswith("Downloading v0.9.0")
    assert TOKEN not in json.dumps(status)
    missing_apply = client.post("/api/updates/apply", json={})
    assert missing_apply.status_code == 404
    auth = [call["headers"].get("Authorization") for call in ctx.update_http.calls]
    assert f"Bearer {TOKEN}" in auth
    same_client, _same_host, same_secrets, _same_root = wire(ctx, tmp_path / "same", version=__version__)
    same_secrets.set(TOKEN)
    same = same_client.post("/api/updates/check").json()
    assert same["update_available"] is False
    assert same["status"] == "Up to date"
    boom_client, _boom_host, boom_secrets, _boom_root = wire(
        ctx, tmp_path / "boom", boom=RuntimeError("connection failed " + TOKEN))
    boom_secrets.set(TOKEN)
    blown = boom_client.post("/api/updates/check").json()
    assert TOKEN not in json.dumps(blown)
    assert "connection failed" in blown["error"]
    assert_token_absent(ctx, TOKEN)
    remote = TestClient(create_app(ctx), client=("192.168.1.40", 5000))
    denied = remote.get("/api/updates", headers={"X-Lumi-Token": ctx.settings.access_token})
    assert denied.status_code == 401
    assert TOKEN not in denied.text


def test_checksum_failure_does_not_touch_install(ctx, tmp_path):
    client, host, secrets, root = wire(ctx, tmp_path, sha="0" * 64)
    memory = user_data(ctx)
    secrets.set(TOKEN)
    client.post("/api/updates/check")
    service = client.app.state.updates
    service.finish()
    status = client.get("/api/updates").json()
    assert "Checksum" in status["status"]
    assert "nothing was installed" in status["status"]
    assert TOKEN not in status["status"]
    assert (root / "backend" / "toxicai" / "web" / "marker.txt").read_text() == "old"
    assert memory.read_text() == "keep-me"
    assert host.events == []
    downloads = list((ctx.paths.root.parent / "runtime" / "updates").glob("*"))
    assert downloads == []
    service.pursue()
    assert (root / "backend" / "toxicai" / "web" / "marker.txt").read_text() == "old"
    assert_token_absent(ctx, TOKEN)


def test_busy_refuses_and_waits_until_idle(ctx, tmp_path):
    cache = tmp_path / "Application Support" / "LumiAI"
    for name in ELECTRON_CACHES:
        (cache / name).mkdir(parents=True)
        (cache / name / "junk").write_text("x")
    (cache / "Local Storage").mkdir()
    (cache / "Local Storage" / "keep").write_text("k")
    client, host, secrets, root = wire(ctx, tmp_path, health=[True], cache=cache)
    memory = user_data(ctx)
    secrets.set(TOKEN)
    started, release = threading.Event(), threading.Event()

    def train(_reporter):
        started.set()
        release.wait(5)
        return {}

    download_started = threading.Event()

    def download(_reporter):
        download_started.set()
        release.wait(5)
        return {}

    ctx.jobs.submit("download", "Model download", download)
    ctx.jobs.submit("train", "Train LumiChat", train)
    assert started.wait(2) and download_started.wait(2)
    client.post("/api/updates/check")
    service = client.app.state.updates
    service.finish()
    status = client.get("/api/updates").json()
    assert status["busy"] is True
    assert status["status"] == "Will restart when idle"
    assert status["ready"] is True
    assert any("Train LumiChat" in reason for reason in status["busy_reasons"])
    assert not any("Model download" in reason for reason in status["busy_reasons"])
    assert (root / "backend" / "toxicai" / "web" / "marker.txt").read_text() == "old"

    ctx._vtuber = Live(live=True)
    service.pursue()
    assert any("live streaming" in reason for reason in service.busy_reasons())
    assert (root / "backend" / "toxicai" / "web" / "marker.txt").read_text() == "old"
    ctx._vtuber = Live(pending=2)
    service.pursue()
    assert any("generation" in reason for reason in service.busy_reasons())
    assert (root / "backend" / "toxicai" / "web" / "marker.txt").read_text() == "old"
    ctx._vtuber = None

    release.set()
    for job in list(ctx.jobs.jobs.values()):
        ctx.jobs.wait(job.id, timeout=3)
    service.pursue()
    assert (root / "backend" / "toxicai" / "web" / "marker.txt").read_text() == "new"
    assert client.get("/api/updates").json()["status"] == "Up to date"
    assert memory.read_text() == "keep-me"
    assert (ctx.paths.root / "models" / "weights.bin").read_text() == "model"
    assert "caches" in host.events and "launch" in host.events
    for name in ELECTRON_CACHES:
        assert not (cache / name).exists()
    assert (cache / "Local Storage" / "keep").read_text() == "k"
    assert_token_absent(ctx, TOKEN)


def test_rollback_restores_install_and_keeps_user_data(ctx, tmp_path):
    client, host, secrets, root = wire(ctx, tmp_path, health=[False, True])
    memory = user_data(ctx)
    secrets.set(TOKEN)
    client.post("/api/updates/check")
    service = client.app.state.updates
    service.finish()
    status = client.get("/api/updates").json()
    assert "rolled back" in status["status"]
    assert TOKEN not in status["status"]
    assert (root / "backend" / "toxicai" / "web" / "marker.txt").read_text() == "old"
    assert memory.read_text() == "keep-me"
    assert (ctx.paths.root / "models" / "weights.bin").read_text() == "model"
    assert host.events.count("launch") == 2
    assert host.events.count("health") == 2
    backups = list((ctx.paths.root.parent / "hotfix_backup").glob("*"))
    assert backups
    # The copied supervisor entry point restores the same backup without importing the app bundle.
    swapped = root / "backend" / "toxicai" / "web" / "marker.txt"
    swapped.write_text("broken-new")
    env = dict(**{k: v for k, v in __import__("os").environ.items()})
    env["PYTHONPATH"] = str(ROOT / "backend")
    proc = subprocess.run(
        [sys.executable, "-m", "toxicai.updater.relaunch", "--rollback-only", "--root", str(root), "--backup", str(backups[0])],
        cwd=ROOT, env=env, capture_output=True, text=True, check=False,
    )
    assert proc.returncode == 0, proc.stderr
    assert swapped.read_text() == "old"
    assert memory.read_text() == "keep-me"
    assert_token_absent(ctx, TOKEN)


def test_archive_cannot_escape_or_replace_user_data(ctx, tmp_path):
    root = install_root(tmp_path)
    memory = user_data(ctx)
    updater = Updater(http=FakeHttp({}))
    blob = tmp_path / "bad.tar.gz"
    make_tar(blob, {"backend/../../memory.sqlite": "pwned", "backend/toxicai/web/marker.txt": "new"})
    backup = tmp_path / "backup-escape"
    try:
        updater.apply(blob, root, backup, data_root=ctx.paths.root, trust_root=False)
        raise AssertionError("path escape should fail")
    except UnsafePath:
        pass
    assert memory.read_text() == "keep-me"
    assert (root / "backend" / "toxicai" / "web" / "marker.txt").read_text() == "old"
    blob2 = tmp_path / "data.tar.gz"
    make_tar(blob2, {"data/learning/memory.sqlite": "pwned"})
    try:
        updater.apply(blob2, root, tmp_path / "backup-data", data_root=ctx.paths.root, trust_root=False)
        raise AssertionError("data entry should fail")
    except UnsafePath:
        pass
    assert memory.read_text() == "keep-me"


def test_single_backend_and_cache_list():
    killed = []
    assert ensure_single([3, 8, 5], killed.append) == 1
    assert sorted(killed) == [3, 5]
    assert ensure_single([4], killed.append) == 1
    assert ELECTRON_CACHES == ("Cache", "Code Cache", "Service Worker", "GPUCache")


def test_release_bundle_manifest(tmp_path):
    src = tmp_path / "src"
    (src / "backend" / "toxicai" / "web").mkdir(parents=True)
    (src / "backend" / "toxicai" / "__init__.py").write_text('__version__ = "1.2.3"\n')
    (src / "backend" / "toxicai" / "web" / "index.html").write_text("<p>Lumi</p>")
    (src / "requirements.txt").write_text("fastapi\n")
    url = "https://github.com/grimvirusoffical-source/LumiAI/releases/download/v1.2.3/LumiAI-1.2.3-resources.tar.gz"
    manifest = build_bundle(src, tmp_path / "out", version="1.2.3", notes="hello", url=url)
    assert set(manifest) >= {"version", "url", "sha256", "notes"}
    assert len(manifest["sha256"]) == 64
    disk = json.loads((tmp_path / "out" / "lumi-update.json").read_text())
    assert disk["sha256"] == manifest["sha256"]
    with tarfile.open(tmp_path / "out" / "LumiAI-1.2.3-resources.tar.gz") as archive:
        names = set(archive.getnames())
    assert "backend/toxicai/web/index.html" in names
    assert "requirements.txt" in names
    try:
        build_bundle(src, tmp_path / "out2", version="9.9.9", notes="", url=url)
        raise AssertionError("version mismatch should fail")
    except SystemExit as exc:
        assert "9.9.9" in str(exc)


def test_settings_update_ui_and_workflow():
    html = (ROOT / "backend" / "toxicai" / "web" / "index.html").read_text()
    js = (ROOT / "backend" / "toxicai" / "web" / "updates.js").read_text()
    css = (ROOT / "backend" / "toxicai" / "web" / "updates.css").read_text()
    workflow = (ROOT / ".github" / "workflows" / "release.yml").read_text()
    assert 'id="lumiUpdate"' in html
    assert 'id="updStatusLine"' in html
    assert 'id="updCheck"' in html and "Check now" in html
    assert "No GitHub token set" in html
    assert "Update &amp; Restart" not in html
    assert "Update when idle" not in html
    assert 'id="updApply"' not in html and 'id="updIdle"' not in html
    assert "button.upd-link" in css
    assert "/api/updates/check" in js
    assert "when_idle" not in js and "updApply" not in js
    assert 'tags:' in workflow and '"v*"' in workflow
    assert "lumi-update.json" in workflow and "sha256" in workflow
    ids = __import__("re").findall(r'\bid="([^"]+)"', html)
    assert len(ids) == len(set(ids))
