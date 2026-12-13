"""Updates keep user data, setup reuses downloads, storage tiers offload/restore, cloud features default off."""
import hashlib
import json
import os
import re
import shutil
import subprocess
import time
from pathlib import Path

import pytest

from toxicai import models
from toxicai.storage.tiers import CATEGORIES, StorageTiers

ROOT = Path(__file__).resolve().parents[1]
node = shutil.which("node")


# ------------------------------------------------------------------ 1. updates never touch ~/LumiAI
def test_installer_and_app_never_delete_user_home():
    main = (ROOT / "desktop" / "main.js").read_text()
    assert 'path.join(os.homedir(), "LumiAI")' in main
    # no recursive deletes anywhere in the desktop shell
    assert not re.search(r"rmSync|rmdirSync|fs\.rm\(|rimraf|unlinkSync", main)
    pkg = json.loads((ROOT / "desktop" / "package.json").read_text())["build"]
    blob = json.dumps(pkg)
    assert "LumiAI/" not in blob and "homedir" not in blob
    # NSIS uninstaller (Windows) must not be told to wipe app data
    assert not (pkg.get("nsis") or {}).get("deleteAppDataOnUninstall")


@pytest.mark.skipif(not node, reason="node not installed")
def test_data_root_outside_bundle_and_torch_reuse():
    def js(expr):
        out = subprocess.run([node, "-e", f"const p=require({json.dumps(str(ROOT / 'desktop' / 'platform.js'))});"
                                          f"process.stdout.write(JSON.stringify({expr}))"],
                             capture_output=True, text=True, check=True)
        return json.loads(out.stdout)
    assert js('p.dataInsideBundle("/Users/g/LumiAI","/Applications/LumiAI.app/Contents/Resources")') is False
    assert js('p.dataInsideBundle("/Applications/LumiAI.app/Contents/LumiAI","/Applications/LumiAI.app/Contents/Resources")') is True
    assert js('p.torchSatisfied("2.7.1 0.22.1",{version:"2.7.1",vision:"0.22.1"})') is True
    assert js('p.torchSatisfied("2.6.0 0.21.0",{version:"2.7.1",vision:"0.22.1"})') is False
    assert js('p.torchSatisfied("",{version:"2.7.1",vision:"0.22.1"})') is False


def test_hotfix_bundle_replace_keeps_home(tmp_path):
    """Simulate an app replacement: the bundle is swapped, ~/LumiAI stays byte-identical."""
    home = tmp_path / "LumiAI"
    for rel in ("models/a--b/w.safetensors", "runtime/venv/bin/python", "data/vtuber/library/x/m.vrm"):
        p = home / rel
        p.parent.mkdir(parents=True)
        p.write_bytes(os.urandom(64))
    before = {p: p.read_bytes() for p in home.rglob("*") if p.is_file()}
    app = tmp_path / "Applications" / "LumiAI.app"
    (app / "Contents").mkdir(parents=True)
    shutil.rmtree(app)
    (app / "Contents" / "Resources").mkdir(parents=True)
    assert before == {p: p.read_bytes() for p in home.rglob("*") if p.is_file()}


# ------------------------------------------------------------------ 2. setup reuses downloads
class _P:
    def __call__(self, *a): pass
    def stage(self, *a): pass


def test_reuse_existing_by_size_and_hash(tmp_path):
    root = tmp_path / "models"
    d = models.local_dir(root, "org/repo")
    d.mkdir(parents=True)
    data = b"weights" * 1000
    (d / "w.safetensors").write_bytes(data)
    (d / "config.json").write_text("{}")
    files = [{"rfilename": "w.safetensors", "size": len(data), "sha256": hashlib.sha256(data).hexdigest()},
             {"rfilename": "config.json", "size": 2}]
    assert models.reuse_existing(root, "org/repo", files)
    assert models.is_downloaded(root, "org/repo")
    # wrong hash -> not reused
    (d / ".complete").unlink()
    bad = [dict(files[0], sha256="0" * 64), files[1]]
    assert not models.reuse_existing(root, "org/repo", bad)


def test_download_skips_network_when_files_present(tmp_path, monkeypatch):
    root = tmp_path / "models"
    d = models.local_dir(root, "org/repo")
    d.mkdir(parents=True)
    (d / "model.onnx").write_bytes(b"x" * 10)
    spec = models.ModelSpec("t", "tagger_model", "T", include=("model.onnx",))
    monkeypatch.setattr(models, "plan", lambda *a, **k: [{"rfilename": "model.onnx", "size": 10, "sha256": None}])

    class NoNet:
        def get(self, *a, **k):
            raise AssertionError("must not download")
    models.download(spec, "org/repo", root, _P(), session=NoNet())
    assert models.is_downloaded(root, "org/repo")


# ------------------------------------------------------------------ 3. storage tiers
class FakeBlob:
    def __init__(self):
        self.objs, self.uploads = {}, 0

    def stat(self, key):
        o = self.objs.get(key)
        return {"size": len(o["b"]), "metadata": {"sha256": o["sha"]}} if o else None

    def upload(self, key, path, sha, state):
        self.uploads += 1
        self.objs[key] = {"b": Path(path).read_bytes(), "sha": sha}

    def download(self, key, dest):
        dest.parent.mkdir(parents=True, exist_ok=True)
        dest.write_bytes(self.objs[key]["b"])


def _mk(p: Path, n: int, age: float):
    p.parent.mkdir(parents=True, exist_ok=True)
    p.write_bytes(os.urandom(n))
    t = time.time() - age
    os.utime(p, (t, t))


def test_tiers_lru_offload_restore_no_duplicates(tmp_path):
    data = tmp_path / "data"
    lib = data / "vtuber" / "library"
    _mk(lib / "old" / "m.vrm", 3000, 3000)
    _mk(lib / "mid" / "m.vrm", 3000, 2000)
    _mk(lib / "new" / "m.vrm", 3000, 10)
    blob = FakeBlob()
    t = StorageTiers(data, blob_factory=lambda: blob)
    assert {c.key for c in CATEGORIES} >= {"base_models", "lumi_models", "datasets", "voices", "looks", "reviews",
                                           "runtime_cache"}
    # default local: nothing planned
    assert t.plan("looks") == []
    t.set_config({"categories": {"looks": {"mode": "both", "cap_gb": 5000 / 1e9}}})
    assert [i["name"] for i in t.plan("looks")] == ["old", "mid"]
    res = t.enforce("looks")
    assert sorted(res["offloaded"]) == ["looks/0/mid", "looks/0/old"] and res["uploaded"] == ["looks/0/new"]
    assert not (lib / "old").exists() and (lib / "new").exists()
    assert all(k.startswith("looks/vtuber_library/") for k in blob.objs)
    n = blob.uploads
    t.upload_item("looks", "looks/0/new")          # same content -> no re-upload (dedupe by sha256)
    assert blob.uploads == n
    u = {c["key"]: c for c in t.usage()["categories"]}["looks"]
    assert u["offloaded"] == 2 and u["local_bytes"] == 3000
    # on-demand pull-back
    p = t.ensure_local("looks", "old")
    assert p and (p / "m.vrm").stat().st_size == 3000
    assert not (lib / "old.lumi-offloaded.json").exists()


def test_tiers_restore_rejects_bad_checksum(tmp_path):
    data = tmp_path / "data"
    _mk(data / "vtuber" / "voices" / "v1.wav", 100, 100)
    blob = FakeBlob()
    t = StorageTiers(data, blob_factory=lambda: blob)
    t.set_config({"categories": {"voices": {"mode": "cloud"}}})
    t.enforce("voices")
    assert not (data / "vtuber" / "voices" / "v1.wav").exists()
    for o in blob.objs.values():
        o["b"] = b"corrupt"
    with pytest.raises(IOError):
        t.restore_item("voices", "voices/0/v1.wav")
    assert not (data / "vtuber" / "voices" / "v1.wav").exists()


def test_tiers_failed_upload_keeps_local(tmp_path):
    data = tmp_path / "data"
    _mk(data / "vtuber" / "reviews" / "r1" / "v.mp4", 100, 100)

    class Broken(FakeBlob):
        def upload(self, *a):
            raise IOError("network down")
    t = StorageTiers(data, blob_factory=Broken)
    t.set_config({"categories": {"reviews": {"mode": "cloud"}}})
    res = t.enforce("reviews")
    assert res["errors"] and (data / "vtuber" / "reviews" / "r1" / "v.mp4").exists()


def test_tiers_bad_config(tmp_path):
    t = StorageTiers(tmp_path)
    with pytest.raises(ValueError):
        t.set_config({"categories": {"looks": {"mode": "space"}}})
    with pytest.raises(ValueError):
        t.set_config({"categories": {"nope": {"mode": "local"}}})


# ------------------------------------------------------------------ 4. Google Cloud features
def test_gcp_features_default_off(tmp_path):
    from toxicai.gcp.features import FEATURES, FeatureStore, gemini_chat, vertex_job_spec
    fs = FeatureStore(tmp_path)
    d = fs.describe()
    assert all(not f["enabled"] for f in d["features"]) and len(d["features"]) == len(FEATURES)
    assert all(f["cost"] and f["apis"] for f in d["features"])
    with pytest.raises(PermissionError):
        gemini_chat(fs, [{"role": "user", "content": "hi"}], token=lambda: "t", session=object())
    fs.update({"features": {"gemini_chat": {"enabled": True, "settings": {"model": "gemini-x", "evil": 1}}}})
    st = fs.state()["features"]["gemini_chat"]
    assert st["enabled"] and st["settings"]["model"] == "gemini-x" and "evil" not in st["settings"]

    from conftest import FakeResp

    class S:
        def post(self, url, json=None, headers=None, timeout=None):
            assert "gemini-x:generateContent" in url and headers["Authorization"] == "Bearer t"
            r = FakeResp(200, {"candidates": [{"content": {"parts": [{"text": "hey grim"}]}}]})
            r.raise_for_status = lambda: None
            return r
    assert gemini_chat(fs, [{"role": "user", "content": "hi"}], token=lambda: "t", session=S()) == "hey grim"
    spec = vertex_job_spec("lumi", FEATURES["vertex_training"]["settings"], "gs://b/d.zip", "gs://b/out/", [])
    wp = spec["jobSpec"]["workerPoolSpecs"][0]
    assert wp["machineSpec"]["acceleratorType"] == "NVIDIA_L4" and spec["jobSpec"]["scheduling"]["strategy"] == "SPOT"


def test_storage_api(tmp_path):
    from fastapi.testclient import TestClient
    from toxicai.context import AppContext
    from toxicai.server import create_app
    c = TestClient(create_app(AppContext(tmp_path)))
    u = c.get("/api/storage").json()
    assert {x["key"] for x in u["categories"]} >= {"looks", "reviews"}
    assert c.put("/api/storage", json={"categories": {"looks": {"mode": "both", "cap_gb": 2}}}).status_code == 200
    assert c.get("/api/storage").json()["categories"][4]["cap_gb"] == 2
    assert c.put("/api/storage", json={"categories": {"looks": {"mode": "x"}}}).status_code == 400
    f = c.get("/api/storage/gcp/features").json()
    assert not any(x["enabled"] for x in f["features"])
