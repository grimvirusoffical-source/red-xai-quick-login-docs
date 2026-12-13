"""Paths and persistent settings. Everything lives under one local folder ("your PC is the database")."""
from __future__ import annotations

import json
import os
import secrets
import threading
from dataclasses import asdict, dataclass, field
from pathlib import Path
from typing import Any


def default_home() -> Path:
    env = os.environ.get("LUMIAI_HOME") or os.environ.get("TOXICAI_HOME")
    if env:
        return Path(env)
    # Prefer LumiAI; fall back to legacy ToxicAI data folder if it already exists
    lum = Path.home() / "LumiAI" / "data"
    legacy = Path.home() / "ToxicAI" / "data"
    return lum if lum.exists() or not legacy.exists() else legacy


@dataclass
class Paths:
    root: Path

    @property
    def models(self) -> Path: return self.root / "models"
    @property
    def loras(self) -> Path: return self.root / "loras"
    @property
    def dataset(self) -> Path: return self.root / "dataset"
    @property
    def dataset_images(self) -> Path: return self.root / "dataset" / "images"
    @property
    def dataset_media(self) -> Path: return self.root / "dataset" / "media"
    @property
    def hunt(self) -> Path: return self.root / "hunt"
    @property
    def outputs(self) -> Path: return self.root / "outputs"
    @property
    def uploads(self) -> Path: return self.root / "uploads"
    @property
    def logs(self) -> Path: return self.root / "logs"
    @property
    def db_file(self) -> Path: return self.root / "toxicai.sqlite3"
    @property
    def settings_file(self) -> Path: return self.root / "settings.json"

    def ensure(self) -> "Paths":
        for p in (self.root, self.models, self.loras, self.dataset_images, self.dataset_media, self.hunt, self.outputs, self.uploads, self.logs):
            p.mkdir(parents=True, exist_ok=True)
        return self


DEFAULT_SEED_QUERIES = ["anime character design", "anime girl illustration", "manga character", "chibi character"]
DEFAULT_DANBOORU_TAGS = ["original", "1girl solo", "1boy solo", "character_sheet"]


@dataclass
class Settings:
    # models (HuggingFace repo ids; downloaded into data/models)
    image_model: str = "cagliostrolab/animagine-xl-3.1"
    ip_adapter_repo: str = "h94/IP-Adapter"
    controlnet_sketch_model: str = "xinsir/controlnet-scribble-sdxl-1.0"
    video_base_model: str = "Lykon/AAM_AnyLora_AnimeMix"
    motion_adapter: str = "guoyww/animatediff-motion-adapter-v1-5-3"
    tagger_model: str = "SmilingWolf/wd-swinv2-tagger-v3"
    general_image_model: str = "stabilityai/stable-diffusion-xl-base-1.0"
    music_model: str = "facebook/musicgen-small"
    sfx_model: str = "cvssp/audioldm2"
    chat_model: str = "Qwen/Qwen2.5-7B-Instruct-GGUF"
    chat_context: int = 4096
    active_lora: str = ""            # file name inside data/loras; "" = latest trained, "none" = disabled
    lora_scale: float = 0.8
    # generation defaults
    steps: int = 28
    guidance: float = 6.5
    width: int = 896
    height: int = 1152
    video_frames: int = 16
    video_fps: int = 8
    negative_prompt: str = ("lowres, bad anatomy, bad hands, text, error, missing fingers, extra digit, "
                            "fewer digits, cropped, worst quality, low quality, jpeg artifacts, signature, watermark, blurry")
    # crawler
    crawl_sources: list[str] = field(default_factory=lambda: ["wikimedia"])
    crawl_queries: list[str] = field(default_factory=lambda: list(DEFAULT_SEED_QUERIES))
    crawl_danbooru_tags: list[str] = field(default_factory=lambda: list(DEFAULT_DANBOORU_TAGS))
    crawl_seed_urls: list[str] = field(default_factory=list)
    crawl_max_images: int = 500
    crawl_rate_per_host: float = 1.0   # requests/second per host
    crawl_safe_only: bool = True
    crawl_user_agent: str = "Red-XAI-Hunt/1.0 (+LumiAI local training library; respects robots.txt)"
    hunt_scope: str = "same-origin"   # same-origin | subdomain | any
    hunt_max_depth: int = 5
    hunt_max_pages: int = 200
    hunt_concurrency: int = 4
    hunt_playwright: bool = False
    # training
    train_steps: int = 1500
    train_rank: int = 16
    train_lr: float = 1e-4
    train_resolution: int = 0          # 0 = auto from VRAM
    train_batch: int = 1
    # compute
    compute_backend: str = "local"     # local | cloud
    cloud_provider: str = "runpod"     # runpod | replicate | modal
    cloud_api_key: str = ""            # user-entered; may also come from TOXICAI_CLOUD_API_KEY
    cloud_endpoint: str = ""           # RunPod endpoint id / Modal URL / Replicate model version
    cloud_options: dict = field(default_factory=dict)  # provider extras, e.g. replicate_video_version
    cloud_jobs: list[str] = field(default_factory=lambda: ["train", "video", "crawl"])
    # server
    lan_access: bool = False
    access_token: str = field(default_factory=lambda: secrets.token_urlsafe(18))

    def public_dict(self) -> dict[str, Any]:
        d = asdict(self)
        d["cloud_api_key"] = "********" if self.effective_cloud_key() else ""
        return d

    def effective_cloud_key(self) -> str:
        return self.cloud_api_key or os.environ.get("TOXICAI_CLOUD_API_KEY", "")


class SettingsStore:
    def __init__(self, paths: Paths):
        self.paths = paths
        self._lock = threading.Lock()
        self.settings = self._load()

    def _load(self) -> Settings:
        f = self.paths.settings_file
        s = Settings()
        if f.exists():
            try:
                data = json.loads(f.read_text("utf-8"))
                for k, v in data.items():
                    if hasattr(s, k):
                        setattr(s, k, v)
            except (json.JSONDecodeError, OSError):
                pass
        self._save(s)
        return s

    def _save(self, s: Settings) -> None:
        tmp = self.paths.settings_file.with_suffix(".tmp")
        tmp.write_text(json.dumps(asdict(s), indent=2), "utf-8")
        tmp.replace(self.paths.settings_file)

    def update(self, changes: dict[str, Any]) -> Settings:
        with self._lock:
            for k, v in changes.items():
                if not hasattr(self.settings, k):
                    raise KeyError(f"unknown setting: {k}")
                if k == "cloud_api_key" and v == "********":
                    continue  # masked value echoed back from UI
                cur = getattr(self.settings, k)
                if isinstance(cur, bool):
                    v = bool(v)
                elif isinstance(cur, int) and not isinstance(cur, bool):
                    v = int(v)
                elif isinstance(cur, float):
                    v = float(v)
                elif isinstance(cur, list) and isinstance(v, str):
                    v = [x.strip() for x in v.splitlines() if x.strip()]
                elif isinstance(cur, dict) and isinstance(v, str):
                    v = json.loads(v or "{}")
                if k == "compute_backend" and v not in ("local", "cloud"):
                    raise ValueError("compute_backend must be local or cloud")
                if k == "cloud_provider" and v not in ("runpod", "replicate", "modal"):
                    raise ValueError("cloud_provider must be runpod, replicate or modal")
                setattr(self.settings, k, v)
            self._save(self.settings)
            return self.settings
