"""Local / Cloud / Both storage tiers per data category.

* data/lumi/storage.json  - policy per category: {"mode": local|cloud|both, "cap_gb": float|None} + connection id
* data/lumi/offload.json  - manifest of every item that has a cloud copy: files with size + sha256, offloaded flag

An *item* is one direct child (file or folder) of a category root, e.g. one HF repo folder, one look, one review.
Offload = upload every file (resumable, skipped when the cloud already has the same sha256) -> verify -> remove local.
Restore = download with HTTP Range resume -> verify sha256 -> atomically move in place.
Nothing is ever deleted locally before every file of the item is verified in the bucket.
"""
from __future__ import annotations

import hashlib
import json
import os
import shutil
import threading
import time
import urllib.parse
from dataclasses import dataclass
from pathlib import Path

MODES = ("local", "cloud", "both")
CHUNK = 8 * 1024 * 1024          # GCS resumable chunks must be multiples of 256 KiB
SKIP_NAMES = {".DS_Store", ".lumi-offloaded.json"}


def _is_live_db(ikey: str) -> bool:
    """SQLite/DB files must stay local forever (learning memory, indexes). Backup via upload only."""
    return ikey.endswith((".sqlite", ".sqlite3", "-wal", "-shm", ".db"))


@dataclass(frozen=True)
class Category:
    key: str
    label: str
    prefix: str                  # bucket prefix
    rel: tuple[str, ...]         # roots relative to the data folder ("../runtime/x" allowed)
    default_mode: str = "local"
    note: str = ""


CATEGORIES = (
    Category("base_models", "Base models", "models/base/", ("models",),
             note="Hugging Face weights (SDXL, MusicGen, Qwen…). Offloaded ones restore before use."),
    Category("lumi_models", "Lumi model versions", "models/lumi/", ("lumi/models", "loras")),
    Category("datasets", "Datasets & crawls", "datasets/", ("dataset", "hunt", "lumi/datasets", "vtuber/learning", "vtuber/motions")),
    Category("voices", "Voices", "voices/", ("vtuber/voices",)),
    Category("looks", "Looks / VRM", "looks/", ("vtuber/library",)),
    Category("backgrounds", "3D backgrounds", "backgrounds/", ("vtuber/backgrounds",)),
    Category("reviews", "Reviews & videos", "reviews/", ("vtuber/reviews", "vtuber/site_reviews", "outputs")),
    Category("recordings", "Stream recordings", "recordings/", ("vtuber/live/recordings",)),
    Category("checkpoints", "Training checkpoints", "checkpoints/", ("lumi/runs", "lumi/checkpoints")),
    Category("runtime_cache", "Runtime cache", "cache/", ("../runtime/uv-cache",),
             note="Package download cache. Safe to keep local only; uv rebuilds it when needed."),
)
CAT = {c.key: c for c in CATEGORIES}
# Outputs auto-sync to the bucket once a connection is set. "both" = copy up, keep local (she renders these);
# "cloud" + cap = copy up, verify size+sha256, then free the least-recently-used local copies above the cap.
OUTPUT_POLICY = {
    "looks": {"mode": "both", "cap_gb": None},
    "backgrounds": {"mode": "both", "cap_gb": None},
    "reviews": {"mode": "cloud", "cap_gb": 2.0},
    "recordings": {"mode": "cloud", "cap_gb": 2.0},
    "datasets": {"mode": "cloud", "cap_gb": 5.0},
    "checkpoints": {"mode": "cloud", "cap_gb": 5.0},
}
SYNC_MIN_AGE_S = 600             # never touch something written in the last 10 min (a recording in progress)
# Cloud-first: these live in the bucket; the Mac keeps an LRU cache (models must be local to run).
CLOUD_FIRST_CATS = ("base_models", "lumi_models", "voices", "runtime_cache")


def sha256_file(p: Path) -> str:
    h = hashlib.sha256()
    with open(p, "rb") as fh:
        for b in iter(lambda: fh.read(1 << 20), b""):
            h.update(b)
    return h.hexdigest()


def _files(p: Path):
    if p.is_file():
        yield p
        return
    for dp, _dn, fn in os.walk(p):
        for n in fn:
            if n not in SKIP_NAMES and not n.endswith((".part", ".lumi-dl")):
                yield Path(dp) / n


def _size_and_atime(p: Path) -> tuple[int, float]:
    size, last = 0, 0.0
    for f in _files(p):
        try:
            st = f.stat()
        except OSError:
            continue
        size += st.st_size
        last = max(last, st.st_atime, st.st_mtime)
    return size, last


class GCSBlob:
    """Minimal resumable GCS client on top of a cloudsync GCSConnector (reuses its bearer + session)."""

    def __init__(self, gcs):
        self.g = gcs
        self.API = gcs.API
        self.bucket = gcs.bucket

    def h(self, extra=None):
        return self.g.h(extra)

    def stat(self, key: str) -> dict | None:
        r = self.g.c.s.get(f"{self.API}/storage/v1/b/{self.bucket}/o/{urllib.parse.quote(key, safe='')}",
                           params={"fields": "name,size,metadata"}, headers=self.h(), timeout=60)
        if r.status_code == 404:
            return None
        r.raise_for_status()
        return r.json()

    def upload(self, key: str, path: Path, sha: str, state: dict) -> None:
        size = path.stat().st_size
        sess = state.get(key)
        s = self.g.c.s
        if not sess:
            r = s.post(f"{self.API}/upload/storage/v1/b/{self.bucket}/o?uploadType=resumable",
                       json={"name": key, "metadata": {"sha256": sha}},
                       headers=self.h({"X-Upload-Content-Length": str(size), "Content-Type": "application/json"}),
                       timeout=60)
            r.raise_for_status()
            sess = state[key] = r.headers["Location"]
        # ask the server where we are (resume after a crash or network drop)
        r = s.put(sess, headers={"Content-Range": f"bytes */{size}", "Content-Length": "0"}, timeout=60)
        if r.status_code in (200, 201):
            state.pop(key, None)
            return
        if r.status_code == 404 or r.status_code == 410:      # session expired: start a new one
            state.pop(key, None)
            return self.upload(key, path, sha, state)
        off = int(r.headers["Range"].split("-")[1]) + 1 if "Range" in r.headers else 0
        with open(path, "rb") as fh:
            while True:
                fh.seek(off)
                buf = fh.read(CHUNK)
                end = off + len(buf) - 1
                hdr = {"Content-Range": f"bytes {off}-{end}/{size}" if buf else f"bytes */{size}"}
                r = s.put(sess, data=buf, headers=hdr, timeout=600)
                if r.status_code in (200, 201):
                    state.pop(key, None)
                    return
                if r.status_code != 308:
                    r.raise_for_status()
                off = int(r.headers["Range"].split("-")[1]) + 1 if "Range" in r.headers else 0

    def download(self, key: str, dest: Path, progress=None) -> None:
        part = dest.with_name(dest.name + ".lumi-dl")
        have = part.stat().st_size if part.exists() else 0
        hdr = self.h({"Range": f"bytes={have}-"} if have else None)
        url = f"{self.API}/storage/v1/b/{self.bucket}/o/{urllib.parse.quote(key, safe='')}?alt=media"
        with self.g.c.s.get(url, headers=hdr, stream=True, timeout=3600) as r:
            if r.status_code == 416:
                part.unlink(missing_ok=True)
                return self.download(key, dest)
            if r.status_code == 200 and have:
                have = 0
            elif r.status_code not in (200, 206):
                r.raise_for_status()
            dest.parent.mkdir(parents=True, exist_ok=True)
            with open(part, "ab" if have else "wb") as out:
                got = have
                for b in r.iter_content(1 << 20):
                    out.write(b)
                    got += len(b)
                    if progress:
                        progress(got)
        part.replace(dest)


class StorageTiers:
    def __init__(self, data_root: Path, cloud=None, blob_factory=None):
        self.root = Path(data_root)
        self.cloud = cloud
        self._blob_factory = blob_factory
        self.dir = self.root / "lumi"
        self.dir.mkdir(parents=True, exist_ok=True)
        self.cfg_file = self.dir / "storage.json"
        self.man_file = self.dir / "offload.json"
        self.up_file = self.dir / "upload_sessions.json"
        self._lock = threading.RLock()

    # ------------------------------------------------------------ config + manifest
    def config(self) -> dict:
        d = json.loads(self.cfg_file.read_text("utf-8")) if self.cfg_file.exists() else {}
        d.setdefault("connection", "")
        d.setdefault("cloud_first", False)
        d.setdefault("cache_cap_gb", None)
        d.setdefault("pins", [])
        cats = d.setdefault("categories", {})
        for c in CATEGORIES:
            cats.setdefault(c.key, {"mode": c.default_mode, "cap_gb": None})
        return d

    def set_config(self, patch: dict) -> dict:
        with self._lock:
            d = self.config()
            if "cloud_first" in patch:
                d["cloud_first"] = bool(patch["cloud_first"])
            if "cache_cap_gb" in patch:
                cap = patch["cache_cap_gb"]
                d["cache_cap_gb"] = None if cap in (None, "") else max(0.0, float(cap))
            if "connection" in patch:
                d["connection"] = str(patch["connection"] or "")
            for k, v in (patch.get("categories") or {}).items():
                if k not in CAT:
                    raise ValueError(f"unknown category {k}")
                cur = d["categories"][k]
                cur["user_set"] = True             # auto-sync (OUTPUT_POLICY) never overrides the user's choice
                if "mode" in v:
                    if v["mode"] not in MODES:
                        raise ValueError("mode must be local, cloud or both")
                    cur["mode"] = v["mode"]
                if "cap_gb" in v:
                    cap = v["cap_gb"]
                    cur["cap_gb"] = None if cap in (None, "", 0) else max(0.0, float(cap))
            self._atomic(self.cfg_file, d)
            return d

    def manifest(self) -> dict:
        return json.loads(self.man_file.read_text("utf-8")) if self.man_file.exists() else {"items": {}}

    def _atomic(self, f: Path, d: dict) -> None:
        tmp = f.with_suffix(".tmp")
        tmp.write_text(json.dumps(d, indent=2), "utf-8")
        tmp.replace(f)

    def roots(self, cat: str) -> list[Path]:
        return [(self.root / r).resolve() for r in CAT[cat].rel]

    def _item_key(self, cat: str, root: Path, item: Path) -> str:
        i = self.roots(cat).index(root)
        return f"{cat}/{i}/{item.name}"

    def _object_key(self, cat: str, ikey: str, rel: str | None) -> str:
        _, i, name = ikey.split("/", 2)
        sub = CAT[cat].rel[int(i)].replace("../", "").strip("/").replace("/", "_")
        return f"{CAT[cat].prefix}{sub}/{name}" + (f"/{rel}" if rel else "")

    # ------------------------------------------------------------ inventory
    def items(self, cat: str) -> list[dict]:
        man = self.manifest()["items"]
        out, seen = [], set()
        for root in self.roots(cat):
            if not root.exists():
                continue
            for p in root.iterdir():
                if p.name in SKIP_NAMES or p.name.startswith(".") or p.name.endswith((".lumi-offloaded.json",)):
                    continue
                k = self._item_key(cat, root, p)
                size, last = _size_and_atime(p)
                m = man.get(k) or {}
                out.append({"key": k, "name": p.name, "path": str(p), "size": size, "last_used": last,
                            "local": True, "cloud": bool(m.get("files")), "offloaded": False})
                seen.add(k)
        for k, m in man.items():
            if k.startswith(cat + "/") and k not in seen:
                out.append({"key": k, "name": k.split("/", 2)[2], "path": m.get("path", ""),
                            "size": sum(f["size"] for f in m.get("files", [])), "last_used": m.get("last_used", 0),
                            "local": False, "cloud": True, "offloaded": True})
        return out

    def usage(self) -> dict:
        cfg = self.config()
        cats = []
        for c in CATEGORIES:
            its = self.items(c.key)
            local = sum(i["size"] for i in its if i["local"])
            cloud = sum(i["size"] for i in its if i["cloud"])
            pol = cfg["categories"][c.key]
            cats.append({"key": c.key, "label": c.label, "prefix": c.prefix, "note": c.note, **pol,
                         "local_bytes": local, "cloud_bytes": cloud, "items": len(its),
                         "offloaded": sum(1 for i in its if i["offloaded"]),
                         "over_cap": bool(pol["cap_gb"] is not None and local > pol["cap_gb"] * 1e9)})
        try:
            du = shutil.disk_usage(self.root)
            disk = {"total": du.total, "free": du.free}
        except OSError:
            disk = {}
        return {"connection": cfg["connection"], "categories": cats, "disk": disk}

    # ------------------------------------------------------------ cloud
    def blob(self) -> GCSBlob:
        if self._blob_factory:
            return self._blob_factory()
        cid = self.config()["connection"]
        if not cid or not self.cloud:
            raise RuntimeError("pick a Google Cloud Storage connection for storage tiers first")
        con = self.cloud.connector(cid)
        if not hasattr(con, "bucket"):
            raise RuntimeError("storage tiers need a Google Cloud Storage bucket connection")
        return GCSBlob(con)

    def _find_local(self, cat: str, ikey: str) -> Path | None:
        _, i, name = ikey.split("/", 2)
        p = self.roots(cat)[int(i)] / name
        return p if p.exists() else None

    def upload_item(self, cat: str, ikey: str, progress=None) -> dict:
        """Copy an item to the bucket (no local delete). Skips files the bucket already holds with the same sha256."""
        p = self._find_local(cat, ikey)
        if not p:
            raise FileNotFoundError(ikey)
        b = self.blob()
        sessions = json.loads(self.up_file.read_text("utf-8")) if self.up_file.exists() else {}
        man = self.manifest()
        prev = {f["rel"]: f for f in (man["items"].get(ikey) or {}).get("files", [])}
        files = []
        base = p if p.is_dir() else p.parent
        for f in sorted(_files(p)):
            rel = f.relative_to(base).as_posix() if p.is_dir() else f.name
            st = f.stat()
            old = prev.get(rel)
            sha = old["sha256"] if old and old["size"] == st.st_size and old.get("mtime") == st.st_mtime \
                else sha256_file(f)
            key = self._object_key(cat, ikey, rel if p.is_dir() else None)
            remote = b.stat(key)
            if not (remote and int(remote.get("size", -1)) == st.st_size
                    and (remote.get("metadata") or {}).get("sha256") == sha):
                try:
                    b.upload(key, f, sha, sessions)
                finally:
                    self._atomic(self.up_file, sessions)
                remote = b.stat(key)
                if not remote or int(remote.get("size", -1)) != st.st_size:
                    raise IOError(f"upload of {rel} did not verify")
            files.append({"rel": rel, "key": key, "size": st.st_size, "sha256": sha, "mtime": st.st_mtime})
            if progress:
                progress(rel)
        with self._lock:
            man = self.manifest()
            _, lu = _size_and_atime(p)
            man["items"][ikey] = {"path": str(p), "dir": p.is_dir(), "files": files, "uploaded": time.time(),
                                  "last_used": lu}
            self._atomic(self.man_file, man)
        return man["items"][ikey]

    def offload_item(self, cat: str, ikey: str) -> dict:
        if _is_live_db(ikey):
            # live databases (her learning memory, dataset index) must never be swapped for a cloud stub
            raise OSError(f"{ikey} is a live database - kept local (backup via upload only)")
        if cat == "base_models" and ikey.endswith("-GGUF"):
            # her chat brain stays on disk: offloading it leaves her unable to talk until a multi-GB pull finishes
            raise OSError(f"{ikey} is a chat model (GGUF) - kept local so Lumi can always talk")
        p0 = self._find_local(cat, ikey)
        if p0 and p0.is_dir():
            # never delete what we can't upload: unfinished downloads (.part/.lumi-dl) or a model folder without
            # its .complete marker would be lost, so such items stay local.
            for dp, _dn, fn in os.walk(p0):
                bad = [n for n in fn if n.endswith((".part", ".lumi-dl"))]
                if bad:
                    raise IOError(f"{ikey} has unfinished downloads ({bad[0]}...) - kept local")
            if cat == "base_models" and not (p0 / ".complete").exists() and p0.name not in ("tts", "stt"):
                raise IOError(f"{ikey} isn't a finished download (no .complete) - kept local")
        m = self.upload_item(cat, ikey)
        p = self._find_local(cat, ikey)
        if p:
            listed = {f["rel"] for f in m["files"]}
            base = p if p.is_dir() else p.parent
            missing = [f for f in ([p] if p.is_file() else [Path(dp) / n for dp, _d, fn in os.walk(p) for n in fn])
                       if f.name not in SKIP_NAMES and (f.relative_to(base).as_posix() if p.is_dir() else f.name)
                       not in listed]
            if missing:
                raise IOError(f"{ikey}: {len(missing)} file(s) not in the bucket copy (e.g. {missing[0].name}) - kept local")
            # write the stub first so an interrupted delete is detectable, then remove
            stub = p.parent / (p.name + ".lumi-offloaded.json")
            stub.write_text(json.dumps({"key": ikey, "files": len(m["files"])}), "utf-8")
            shutil.rmtree(p) if p.is_dir() else p.unlink()
        with self._lock:
            man = self.manifest()
            man["items"][ikey]["offloaded"] = time.time()
            self._atomic(self.man_file, man)
        return man["items"][ikey]

    def restore_item(self, cat: str, ikey: str, progress=None) -> Path:
        man = self.manifest()["items"].get(ikey)
        if not man:
            raise FileNotFoundError(f"{ikey} has no cloud copy")
        _, i, name = ikey.split("/", 2)
        target = self.roots(cat)[int(i)] / name
        b = self.blob()
        total, done = sum(f["size"] for f in man["files"]), 0
        # markers (.complete) last: a half-restored model must never look "downloaded"
        for f in sorted(man["files"], key=lambda f: f.get("rel", "").endswith(".complete")):
            dest = (target / f["rel"]) if man.get("dir") else target
            if dest.exists() and dest.stat().st_size == f["size"] and sha256_file(dest) == f["sha256"]:
                done += f["size"]
                continue
            base = done
            if progress:
                b.download(f["key"], dest, lambda n, base=base: progress(base + n, total))
            else:
                b.download(f["key"], dest)
            done += f["size"]
            got = sha256_file(dest)
            if got != f["sha256"]:
                dest.unlink(missing_ok=True)
                raise IOError(f"checksum mismatch restoring {f['rel']}")
        (target.parent / (name + ".lumi-offloaded.json")).unlink(missing_ok=True)
        with self._lock:
            mm = self.manifest()
            mm["items"][ikey].pop("offloaded", None)
            mm["items"][ikey]["last_used"] = time.time()
            self._atomic(self.man_file, mm)
        return target

    def ensure_local(self, cat: str, name: str) -> Path | None:
        """On-demand pull-back: if `name` in a category root is offloaded, restore it. Returns the local path."""
        for i, root in enumerate(self.roots(cat)):
            p = root / name
            if p.exists():
                return p
            k = f"{cat}/{i}/{name}"
            m = self.manifest()["items"].get(k)
            if m and m.get("offloaded"):
                return self.restore_item(cat, k)
        return None

    # ------------------------------------------------------------ policy
    def plan(self, cat: str) -> list[dict]:
        """What enforce() would offload: least-recently-used local items until under the cap."""
        pol = self.config()["categories"][cat]
        if pol["mode"] == "local":
            return []
        its = [i for i in self.items(cat) if i["local"]]
        if pol["mode"] == "cloud" and pol["cap_gb"] is None:
            cap = 0.0
        elif pol["cap_gb"] is None:
            return []
        else:
            cap = pol["cap_gb"] * 1e9
        total = sum(i["size"] for i in its)
        pins = set(self.config().get("pins") or [])
        out = []
        for it in sorted(its, key=lambda i: i["last_used"]):
            if total <= cap:
                break
            if _is_live_db(it["key"]) or it["key"] in pins:
                continue                      # never evict live DBs or pinned items
            out.append(it)
            total -= it["size"]
        return out

    def enforce(self, cat: str | None = None, progress=None) -> dict:
        done = {"offloaded": [], "uploaded": [], "errors": []}
        cfg = self.config()
        for c in ([cat] if cat else [c.key for c in CATEGORIES]):
            mode = cfg["categories"][c]["mode"]
            if mode == "local":
                continue
            victims = {i["key"] for i in self.plan(c)}
            for it in self.items(c):
                if not it["local"]:
                    continue
                try:
                    if it["key"] in victims:
                        self.offload_item(c, it["key"])
                        done["offloaded"].append(it["key"])
                    elif mode == "both":
                        self.upload_item(c, it["key"])
                        done["uploaded"].append(it["key"])
                except Exception as e:  # keep going; nothing was deleted for a failed item
                    done["errors"].append(f"{it['key']}: {type(e).__name__}: {e}"[:300])
                if progress:
                    progress(it["key"])
        return done

    def sync_outputs(self, busy=None, progress=None) -> dict:
        """Auto-sync outputs (OUTPUT_POLICY): upload new/changed items, verify, free over-cap local copies.
        Categories the user set explicitly keep their setting. Skips everything while `busy()` is true."""
        done = {"uploaded": [], "offloaded": [], "errors": [], "skipped": ""}
        cfg = self.config()
        if not self._blob_factory and (not cfg.get("connection") or self.cloud is None):
            done["skipped"] = "no bucket connection"
            return done
        changed = False
        for c, pol in OUTPUT_POLICY.items():
            cur = cfg["categories"][c]
            if not cur.get("user_set") and (cur["mode"], cur["cap_gb"]) != (pol["mode"], pol["cap_gb"]):
                cfg["categories"][c] = {**pol}
                changed = True
        if changed:
            with self._lock:
                self._atomic(self.cfg_file, cfg)
        # Keep learning memory local+backed-up: pin it so cap eviction never targets it
        try:
            for it in self.items("datasets"):
                if it["name"] == "memory.sqlite" and "learning" in (it.get("path") or ""):
                    self.pin(it["key"], True)
        except Exception:
            pass
        now = time.time()
        for c in OUTPUT_POLICY:
            if busy and busy():
                done["skipped"] = "busy (live stream or job running)"
                break
            mode = cfg["categories"][c]["mode"]
            if mode == "local":
                continue
            victims = {i["key"] for i in self.plan(c)}
            man = self.manifest()["items"]
            for it in self.items(c):
                if not it["local"]:
                    continue
                p = Path(it["path"])
                try:
                    mt = max((f.stat().st_mtime for f in _files(p)), default=0.0)
                    if now - mt < SYNC_MIN_AGE_S:
                        continue                      # still being written (e.g. a recording in progress)
                    if it["key"] in victims and not _is_live_db(it["key"]):
                        self.offload_item(c, it["key"])
                        done["offloaded"].append(it["key"])
                    elif not it["cloud"] or (man.get(it["key"]) or {}).get("uploaded", 0) < mt:
                        self.upload_item(c, it["key"])
                        done["uploaded"].append(it["key"])
                except Exception as e:
                    done["errors"].append(f"{it['key']}: {type(e).__name__}: {e}"[:300])
                if progress:
                    progress(it["key"])
        return done

    def restore_all(self, cat: str) -> list[str]:
        out = []
        for it in self.items(cat):
            if it["offloaded"]:
                self.restore_item(cat, it["key"])
                out.append(it["key"])
        return out

    # ------------------------------------------------------------ cloud-first
    def pin(self, ikey: str, on: bool = True) -> dict:
        """'Keep on this Mac': pinned items are never evicted."""
        with self._lock:
            d = self.config()
            pins = set(d["pins"])
            pins.add(ikey) if on else pins.discard(ikey)
            d["pins"] = sorted(pins)
            self._atomic(self.cfg_file, d)
            return d

    def catalog(self) -> list[dict]:
        """Everything the model pickers can show: local + cloud-only items, size, pinned, cloud badge."""
        pins = set(self.config()["pins"])
        out = []
        for c in CLOUD_FIRST_CATS:
            for it in self.items(c):
                out.append({**it, "category": c, "pinned": it["key"] in pins, "cloud_only": not it["local"],
                            "download_bytes": 0 if it["local"] else it["size"]})
        return out

    def fetch(self, cat: str, ikey: str, progress=None) -> Path:
        """On-demand: model selected/needed -> pull from the bucket (resumable, sha256-verified), then evict LRU."""
        p = self._find_local(cat, ikey)
        if not p:
            p = self.restore_item(cat, ikey, progress)
        self.touch(ikey)
        if self.config()["cloud_first"]:
            self.evict(keep={ikey})
        return p

    def touch(self, ikey: str) -> None:
        with self._lock:
            man = self.manifest()
            if ikey in man["items"]:
                man["items"][ikey]["last_used"] = time.time()
                self._atomic(self.man_file, man)

    def evict(self, keep: set | None = None) -> dict:
        """Over the cache cap: offload least-recently-used unpinned items. offload_item() uploads + verifies size
        and sha256 in the bucket BEFORE any local delete; a failed verify leaves the local copy."""
        cfg = self.config()
        cap = cfg.get("cache_cap_gb")
        done = {"evicted": [], "errors": []}
        if cap is None:
            return done
        keep = set(keep or ()) | set(cfg["pins"])
        local = [{**i, "category": c} for c in CLOUD_FIRST_CATS for i in self.items(c) if i["local"]]
        total = sum(i["size"] for i in local)
        man = self.manifest()["items"]
        lru = lambda i: max(i["last_used"], (man.get(i["key"]) or {}).get("last_used", 0))   # noqa: E731
        for it in sorted(local, key=lru):
            if total <= cap * 1e9:
                break
            if it["key"] in keep:
                continue
            try:
                self.offload_item(it["category"], it["key"])
                total -= it["size"]
                done["evicted"].append(it["key"])
            except Exception as e:
                done["errors"].append(f"{it['key']}: {type(e).__name__}: {e}"[:300])
        return done

    def after_download(self, cat: str, name: str) -> dict | None:
        """Setup/HF download finished: in cloud-first mode copy it to the bucket first (future reinstalls pull from
        the bucket, not Hugging Face), then apply the cache cap."""
        if not self.config()["cloud_first"]:
            return None
        for i, root in enumerate(self.roots(cat)):
            if (root / name).exists():
                k = f"{cat}/{i}/{name}"
                m = self.upload_item(cat, k)
                self.touch(k)
                self.evict(keep={k})
                return m
        return None

    def cloud_has(self, cat: str, name: str) -> str | None:
        for k, v in self.manifest()["items"].items():
            if k.startswith(cat + "/") and k.split("/", 2)[2] == name and v.get("files"):
                return k
        return None

    def move_all_to_cloud(self, progress=None) -> dict:
        """One click: upload every local cloud-first item, verify, then free the local copy (pins stay)."""
        pins = set(self.config()["pins"])
        done = {"moved": [], "kept": [], "errors": [], "freed_bytes": 0}
        for c in CLOUD_FIRST_CATS:
            for it in self.items(c):
                if not it["local"]:
                    continue
                if it["key"] in pins:
                    self.upload_item(c, it["key"])
                    done["kept"].append(it["key"])
                    continue
                try:
                    self.offload_item(c, it["key"])
                    done["moved"].append(it["key"])
                    done["freed_bytes"] += it["size"]
                except Exception as e:
                    done["errors"].append(f"{it['key']}: {type(e).__name__}: {e}"[:300])
                if progress:
                    progress(it["key"])
        return done
