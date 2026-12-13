"""Model registry + resumable HuggingFace downloads with real byte-level progress/ETA."""
from __future__ import annotations

import fnmatch
import os
import threading
import time
from dataclasses import dataclass
from pathlib import Path

from .jobs import JobCancelled

HF = "https://huggingface.co"


@dataclass
class ModelSpec:
    key: str
    setting: str                 # Settings attribute holding the repo id
    label: str
    include: tuple[str, ...] = ()  # explicit glob list; empty = auto (diffusers-style selection)
    license: str = ""
    needed_for: str = ""


REGISTRY = [
    ModelSpec("image", "image_model", "Anime SDXL base (Animagine XL 3.1)", license="Fair AI Public License 1.0-SD",
              needed_for="Create: images"),
    ModelSpec("ip_adapter", "ip_adapter_repo", "IP-Adapter (reference images, SDXL + SD1.5)",
              include=("sdxl_models/ip-adapter-plus_sdxl_vit-h.safetensors", "models/ip-adapter-plus_sd15.safetensors",
                       "models/image_encoder/*"), license="Apache-2.0", needed_for="Create: reference images"),
    ModelSpec("controlnet_sketch", "controlnet_sketch_model", "ControlNet scribble/lineart SDXL (drawings)",
              include=("config.json", "diffusion_pytorch_model.safetensors"), license="Apache-2.0",
              needed_for="Create: drawings/sketches"),
    ModelSpec("video_base", "video_base_model", "Anime SD1.5 base for animation", license="CreativeML OpenRAIL-M",
              needed_for="Create: animation"),
    ModelSpec("motion", "motion_adapter", "AnimateDiff motion adapter v1.5-3", license="Apache-2.0",
              needed_for="Create: animation"),
    ModelSpec("tagger", "tagger_model", "WD14 SwinV2 tagger v3", include=("model.onnx", "selected_tags.csv"),
              license="Apache-2.0", needed_for="Tagging crawled data + references"),
    ModelSpec("general_image", "general_image_model", "General SDXL base (Stable Diffusion XL 1.0)",
              license="CreativeML Open RAIL++-M", needed_for="Image: general (non-anime)"),
    ModelSpec("music", "music_model", "MusicGen small (music / beats)",
              license="CC-BY-NC-4.0 (Meta)", needed_for="Audio: music & beats"),
    ModelSpec("sfx", "sfx_model", "AudioLDM2 (sound effects)",
              license="CC-BY-NC-ND-4.0 (check HF card)", needed_for="Audio: sound effects"),
    ModelSpec("chat", "chat_model", "Qwen2.5-7B-Instruct GGUF (local chat)",
              include=("*q4_k_m*.gguf",),   # one ~4.7 GB quant (all quants = 56 GB)
              license="Apache-2.0", needed_for="Chat"),
]

WEIGHT_EXT = (".safetensors", ".bin", ".ckpt", ".pt", ".pth", ".onnx", ".msgpack", ".h5", ".gguf")


def local_dir(models_root: Path, repo: str) -> Path:
    return Path(models_root) / repo.replace("/", "--")


def select_files(siblings: list[dict]) -> list[dict]:
    """Pick the minimal set for a diffusers repo: configs + one safetensors weight per folder (fp16 preferred)."""
    names = {s["rfilename"] for s in siblings}
    is_diffusers = "model_index.json" in names
    by_dir: dict[str, list[dict]] = {}
    keep = []
    for s in siblings:
        n = s["rfilename"]
        if n.startswith(".") or "/." in n or n.endswith((".md", ".png", ".jpg", ".gif", ".webp", ".mp4")):
            continue
        if n.endswith(WEIGHT_EXT):
            d = n.rsplit("/", 1)[0] if "/" in n else ""
            if is_diffusers and d == "":
                continue  # root single-file checkpoint duplicates the diffusers folders
            by_dir.setdefault(d, []).append(s)
        elif n.endswith((".json", ".txt", ".model", ".csv")):
            keep.append(s)
    for files in by_dir.values():
        st = [f for f in files if f["rfilename"].endswith(".safetensors")]
        fp16 = [f for f in st if ".fp16." in f["rfilename"]]
        if fp16:
            keep += fp16
        elif st:
            keep += [f for f in st if ".fp32." not in f["rfilename"]] or st
        else:
            keep += files
    return keep


def plan(spec: ModelSpec, repo: str, api=None) -> list[dict]:
    if api is None:
        from huggingface_hub import HfApi
        api = HfApi()
    info = api.model_info(repo, files_metadata=True)
    sib = [{"rfilename": s.rfilename, "size": s.size or 0,
            "sha256": getattr(getattr(s, "lfs", None), "sha256", None) or (
                (s.lfs or {}).get("sha256") if isinstance(getattr(s, "lfs", None), dict) else None)}
           for s in info.siblings]
    if spec.include:
        return [s for s in sib if any(fnmatch.fnmatch(s["rfilename"], p) for p in spec.include)]
    return select_files(sib)


_repo_locks: dict[str, threading.Lock] = {}
_locks_guard = threading.Lock()


def repo_lock(repo: str) -> threading.Lock:
    """Two jobs writing the same .part file corrupt it (seen on Windows: duplicate clicks)."""
    with _locks_guard:
        return _repo_locks.setdefault(repo, threading.Lock())


def is_downloaded(models_root: Path, repo: str) -> bool:
    return (local_dir(models_root, repo) / ".complete").exists()


def in_cloud(models_root: Path, repo: str) -> bool:
    """Has a verified copy in the storage-tier bucket (offloaded or cloud-first)."""
    try:
        from .storage.tiers import StorageTiers
        name = local_dir(models_root, repo).name
        return any(k.startswith("base_models/") and k.endswith("/" + name) and v.get("files")
                   for k, v in StorageTiers(Path(models_root).parent).manifest()["items"].items())
    except Exception:
        return False


def ensure_model(models_root: Path, repo: str) -> bool:
    """Cloud-first: local, or pulled on demand from the bucket (sha256-verified). False if neither."""
    return is_downloaded(models_root, repo) or restore_from_cloud(models_root, repo)


def _sha256(p: Path) -> str:
    import hashlib
    h = hashlib.sha256()
    with open(p, "rb") as fh:
        for b in iter(lambda: fh.read(1 << 20), b""):
            h.update(b)
    return h.hexdigest()


def existing_ok(target: Path, f: dict, cache: dict | None = None) -> bool:
    """True when a file already on disk matches the planned size and (when the Hub gives one) its sha256.
    Verified hashes are cached by (size, mtime) in .verified.json so re-runs don't re-hash 5 GB files."""
    if not target.exists():
        return False
    st = target.stat()
    size = f.get("size") or 0
    if size and st.st_size != size:
        return False
    want = f.get("sha256")
    if not want:
        return True
    key = f"{target.name}:{st.st_size}:{int(st.st_mtime)}"
    if cache is not None and cache.get(key) == want:
        return True
    ok = _sha256(target) == want
    if ok and cache is not None:
        cache[key] = want
    return ok


def reuse_existing(models_root: Path, repo: str, files: list[dict]) -> bool:
    """Setup / re-install path: if every planned file is already present and verified, mark the repo complete
    without downloading anything. Returns True when nothing needs fetching."""
    import json as _json
    dest = local_dir(models_root, repo)
    if not dest.exists():
        return False
    vf = dest / ".verified.json"
    cache = {}
    if vf.exists():
        try:
            loaded = _json.loads(vf.read_text("utf-8"))
            cache = loaded if isinstance(loaded, dict) else {}
        except (OSError, _json.JSONDecodeError):
            cache = {}
    ok = all(existing_ok(dest / f["rfilename"], f, cache) for f in files)
    tmp = vf.with_name(vf.name + ".tmp")
    tmp.write_text(_json.dumps(cache), "utf-8")
    tmp.replace(vf)
    if ok:
        (dest / ".complete").write_text(repo)
    return ok


def restore_from_cloud(models_root: Path, repo: str) -> bool:
    """If the storage tiers offloaded this repo to GCS, pull it back (checksummed) instead of re-downloading."""
    try:
        from .storage.tiers import StorageTiers
    except Exception:
        return False
    data_root = Path(models_root).parent
    t = StorageTiers(data_root)
    name = local_dir(models_root, repo).name
    cf = t.config().get("cloud_first")
    m = [k for k, v in t.manifest()["items"].items() if k.startswith("base_models/") and k.endswith("/" + name)
         and (v.get("offloaded") or (cf and v.get("files")))]
    if not m:
        return False
    try:
        from .context import AppContext
        t = StorageTiers(data_root, AppContext(data_root).cloud())
        t.restore_item("base_models", m[0])
        return is_downloaded(models_root, repo)
    except Exception:
        return False


def download(spec: ModelSpec, repo: str, models_root: Path, progress, session=None, api=None) -> Path:
    """Stream files with HTTP Range resume; progress is in bytes so the ETA reflects real throughput."""
    import requests

    session = session or requests.Session()
    dest = local_dir(models_root, repo)
    if is_downloaded(models_root, repo):
        return dest
    if restore_from_cloud(models_root, repo):
        progress.stage(f"{spec.label}: restored from your Google Cloud bucket", 1)
        return dest
    files = plan(spec, repo, api)
    if not files:
        raise RuntimeError(f"no files matched for {repo}")
    total = sum(f["size"] for f in files)
    headers = {}
    if os.environ.get("HF_TOKEN"):
        headers["Authorization"] = f"Bearer {os.environ['HF_TOKEN']}"
    lock = repo_lock(repo)
    if not lock.acquire(blocking=False):
        progress.stage(f"waiting: {spec.label} is already downloading in another job", total)
        while not lock.acquire(timeout=0.5):
            if hasattr(progress, "check"):
                progress.check()
        if is_downloaded(models_root, repo):
            lock.release()
            return dest
    try:
        if is_downloaded(models_root, repo):
            return dest
        if reuse_existing(models_root, repo, files):
            progress.stage(f"{spec.label}: already downloaded, verified, reusing", 1)
            return dest
        progress.stage(f"downloading {spec.label} ({total / 1e9:.2f} GB)", total)
        done = 0
        for f in files:
            done = _fetch(session, repo, f, dest, headers, progress, done)
        (dest / ".complete").write_text(repo)
    finally:
        lock.release()
    _cloud_first_after(models_root, dest, progress, spec)
    return dest


def _cloud_first_after(models_root: Path, dest: Path, progress, spec) -> None:
    """Cloud-first storage: copy the fresh download to the bucket (verified) so reinstalls pull from there."""
    try:
        from .storage.tiers import StorageTiers
        from .context import AppContext
        data_root = Path(models_root).parent
        t = StorageTiers(data_root)
        if not t.config().get("cloud_first"):
            return
        progress.stage(f"{spec.label}: saving to your Google Cloud bucket", 1)
        StorageTiers(data_root, AppContext(data_root).cloud()).after_download("base_models", dest.name)
    except Exception as e:      # never fail a finished download because of the bucket
        try:
            progress.stage(f"{spec.label}: downloaded (bucket copy failed: {str(e)[:80]})", 1)
        except Exception:
            pass


def _fetch(session, repo: str, f: dict, dest: Path, headers: dict, progress, done: int, attempts: int = 4) -> int:
    target = dest / f["rfilename"]
    target.parent.mkdir(parents=True, exist_ok=True)
    size = f["size"]
    if existing_ok(target, f):
        progress(done + target.stat().st_size)
        return done + target.stat().st_size
    part = target.with_name(target.name + ".part")
    url = f"{HF}/{repo}/resolve/main/{f['rfilename']}"
    for attempt in range(attempts):
        have = part.stat().st_size if part.exists() else 0
        if size and have > size:          # corrupted (e.g. concurrent writers): start over
            part.unlink()
            have = 0
        h = dict(headers)
        if have and (not size or have < size):
            h["Range"] = f"bytes={have}-"
        try:
            if size and have == size:
                pass                      # complete .part left by an interrupted rename
            else:
                with session.get(url, headers=h, stream=True, timeout=60, allow_redirects=True) as r:
                    if r.status_code == 416:  # range not satisfiable: local part is bad
                        part.unlink(missing_ok=True)
                        continue
                    if r.status_code == 200 and have:
                        have = 0  # server ignored range
                    elif r.status_code not in (200, 206):
                        raise RuntimeError(f"download failed {r.status_code} for {url}")
                    with open(part, "ab" if have else "wb") as out:
                        cur = done + have
                        for chunk in r.iter_content(1 << 20):
                            out.write(chunk)
                            cur += len(chunk)
                            progress(cur)
            got = part.stat().st_size
            if size and got != size:
                raise IOError(f"size mismatch for {f['rfilename']}: {got} != {size}")
            if f.get("sha256") and _sha256(part) != f["sha256"]:
                part.unlink(missing_ok=True)
                raise IOError(f"checksum mismatch for {f['rfilename']}")
            part.replace(target)
            return done + got
        except (RuntimeError, JobCancelled):
            raise
        except Exception:  # network hiccup / size mismatch: resume or restart
            if attempt == attempts - 1:
                raise
            time.sleep(2 * (attempt + 1))
    raise RuntimeError(f"could not download {url}")
