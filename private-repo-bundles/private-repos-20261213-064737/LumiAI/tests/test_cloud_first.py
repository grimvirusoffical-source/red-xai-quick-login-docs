"""Cloud-first storage: bucket holds models; Mac keeps an LRU cache with pins; fetch on demand with progress;
move-everything only frees space after verification. Fake bucket only."""
import os
import time
from pathlib import Path

from toxicai.storage.tiers import StorageTiers


class FakeBucket:
    def __init__(self, corrupt=()):
        self.objs, self.corrupt = {}, set(corrupt)

    def stat(self, key):
        o = self.objs.get(key)
        return {"size": len(o["b"]), "metadata": {"sha256": o["sha"]}} if o else None

    def upload(self, key, path, sha, state):
        b = Path(path).read_bytes()
        if any(c in key for c in self.corrupt):
            b = b[:-1]                           # bucket copy doesn't verify
        self.objs[key] = {"b": b, "sha": sha}

    def download(self, key, dest, progress=None):
        dest.parent.mkdir(parents=True, exist_ok=True)
        b = self.objs[key]["b"]
        with open(dest, "wb") as f:
            for i in range(0, len(b), 1000):
                f.write(b[i:i + 1000])
                progress and progress(min(i + 1000, len(b)))


def _mk(p, n, age):
    p.parent.mkdir(parents=True, exist_ok=True)
    p.write_bytes(os.urandom(n))
    t = time.time() - age
    os.utime(p, (t, t))
    if "--" in p.parent.name:                       # finished HF downloads carry .complete
        c = p.parent / ".complete"
        c.write_text("")
        os.utime(c, (t, t))


def _setup(tmp_path, **kw):
    data = tmp_path / "data"
    m = data / "models"
    _mk(m / "old--llm" / "q4.gguf", 4000, 3000)
    _mk(m / "mid--sdxl" / "w.safetensors", 4000, 2000)
    _mk(m / "new--qwen" / "w.safetensors", 4000, 10)
    bucket = FakeBucket(**kw)
    t = StorageTiers(data, blob_factory=lambda: bucket)
    return t, bucket, m


def test_cache_cap_evicts_lru_but_never_pins(tmp_path):
    t, bucket, m = _setup(tmp_path)
    t.set_config({"cloud_first": True, "cache_cap_gb": 9000 / 1e9})
    t.pin("base_models/0/old--llm")
    r = t.evict()
    assert r["evicted"] == ["base_models/0/mid--sdxl"]           # oldest unpinned only
    assert (m / "old--llm").exists() and not (m / "mid--sdxl").exists() and (m / "new--qwen").exists()
    cat = {i["name"]: i for i in t.catalog()}
    assert cat["mid--sdxl"]["cloud_only"] and cat["mid--sdxl"]["download_bytes"] == 4000
    assert cat["old--llm"]["pinned"] and not cat["new--qwen"]["cloud_only"]


def test_fetch_on_demand_with_progress_and_checksum(tmp_path):
    t, bucket, m = _setup(tmp_path)
    t.set_config({"cloud_first": True, "cache_cap_gb": 9000 / 1e9})
    t.evict()
    seen = []
    assert not (m / "old--llm").exists()
    p = t.fetch("base_models", "base_models/0/old--llm", lambda d, tot: seen.append((d, tot)))
    assert p.exists() and seen[-1] == (4000, 4000) and len(seen) >= 4
    # fetching it made something else LRU -> evicted (the cap still holds), fetched one kept
    assert sum(1 for x in ("old--llm", "mid--sdxl", "new--qwen") if (m / x).exists()) == 2
    assert (m / "old--llm").exists() and not (m / "mid--sdxl").exists()
    # corrupt bucket bytes -> checksum error, nothing left half-written
    k = next(k for k in bucket.objs if "mid--sdxl" in k)
    bucket.objs[k]["b"] = b"x" * 4000
    ikey = next(i["key"] for i in t.catalog() if i["cloud_only"])
    try:
        t.fetch("base_models", ikey)
        raise AssertionError("should fail checksum")
    except IOError as e:
        assert "checksum" in str(e)


def test_move_all_frees_only_verified(tmp_path):
    t, bucket, m = _setup(tmp_path, corrupt=("mid--sdxl",))
    t.pin("base_models/0/new--qwen")
    r = t.move_all_to_cloud()
    assert r["moved"] == ["base_models/0/old--llm"] and r["kept"] == ["base_models/0/new--qwen"]
    assert r["errors"] and "mid--sdxl" in r["errors"][0]
    assert (m / "mid--sdxl").exists()                           # failed verify: local copy kept
    assert (m / "new--qwen").exists() and not (m / "old--llm").exists()
    assert r["freed_bytes"] == 4000


def test_after_download_copies_to_bucket_first(tmp_path):
    t, bucket, m = _setup(tmp_path)
    assert t.after_download("base_models", "new--qwen") is None    # off by default
    t.set_config({"cloud_first": True})
    meta = t.after_download("base_models", "new--qwen")
    assert meta["files"] and any("new--qwen" in k for k in bucket.objs)
    assert t.cloud_has("base_models", "new--qwen") == "base_models/0/new--qwen"
    assert (m / "new--qwen").exists()                            # no cap -> stays cached


def test_defaults_off(tmp_path):
    c = StorageTiers(tmp_path / "d").config()
    assert c["cloud_first"] is False and c["cache_cap_gb"] is None and c["pins"] == []


def test_sync_outputs_uploads_verifies_then_frees_over_cap(tmp_path):
    data = tmp_path / "data"
    rec = data / "vtuber" / "live" / "recordings"
    _mk(rec / "old.ts", 3000, 5000)
    _mk(rec / "mid.ts", 3000, 4000)
    _mk(rec / "now.ts", 3000, 5)                         # still being written: never touched
    _mk(data / "vtuber" / "backgrounds" / "abc123" / "scene.glb", 2000, 4000)
    _mk(data / "outputs" / "corrupt.png", 1000, 4000)
    bucket = FakeBucket(corrupt=("corrupt",))
    t = StorageTiers(data, blob_factory=lambda: bucket)
    t.set_config({"connection": "gcs-x"})
    import toxicai.storage.tiers as T
    T.OUTPUT_POLICY["recordings"] = {"mode": "cloud", "cap_gb": 4000 / 1e9}
    try:
        r = t.sync_outputs()
    finally:
        T.OUTPUT_POLICY["recordings"] = {"mode": "cloud", "cap_gb": 2.0}
    assert "recordings/0/old.ts" in r["offloaded"] and "recordings/0/mid.ts" in r["offloaded"]
    assert not (rec / "old.ts").exists() and (rec / "now.ts").exists()
    assert "backgrounds/0/abc123" in r["uploaded"] and (data / "vtuber/backgrounds/abc123/scene.glb").exists()
    assert (data / "outputs" / "corrupt.png").exists()      # failed verify keeps the local copy
    assert any("corrupt" in e for e in r["errors"]) or "reviews/2/corrupt.png" in r["uploaded"]
    again = t.sync_outputs()
    assert again["uploaded"] == [] or all("corrupt" in k for k in again["uploaded"])   # unchanged -> not re-sent
    assert t.sync_outputs(busy=lambda: True)["skipped"].startswith("busy")
    t.set_config({"categories": {"recordings": {"mode": "local"}}})
    assert t.config()["categories"]["recordings"]["user_set"]
    t.sync_outputs()
    assert t.config()["categories"]["recordings"]["mode"] == "local"   # user's choice wins
