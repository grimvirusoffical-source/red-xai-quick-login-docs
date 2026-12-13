"""GPU detection and VRAM-appropriate defaults."""
from __future__ import annotations

import platform
from dataclasses import asdict, dataclass


@dataclass
class HardwareInfo:
    device: str            # cuda | mps | cpu
    gpu_name: str
    vram_gb: float
    torch_version: str
    dtype: str             # float16 | float32
    profile: str           # low | mid | high | cpu
    warning: str = ""

    def to_dict(self) -> dict:
        return asdict(self)


def profile_for_vram(vram_gb: float, device: str) -> str:
    if device == "cpu":
        return "cpu"
    if device == "mps":
        return "mid"
    if vram_gb < 10:
        return "low"     # 6-9 GB: cpu offload, small video, train 512
    if vram_gb < 16:
        return "mid"     # 10-15 GB
    return "high"


PROFILE_DEFAULTS = {
    "cpu":  {"width": 768, "height": 768, "steps": 20, "video_frames": 8, "train_resolution": 512, "offload": "sequential"},
    "low":  {"width": 832, "height": 1216, "steps": 24, "video_frames": 12, "train_resolution": 512, "offload": "model"},
    "mid":  {"width": 896, "height": 1152, "steps": 28, "video_frames": 16, "train_resolution": 768, "offload": "model"},
    "high": {"width": 1024, "height": 1024, "steps": 30, "video_frames": 24, "train_resolution": 1024, "offload": "none"},
}


def detect() -> HardwareInfo:
    try:
        import torch  # noqa: WPS433
    except ImportError:
        return HardwareInfo("cpu", platform.processor() or "CPU", 0.0, "not installed", "float32", "cpu",
                            "PyTorch is not installed. Run setup to install it.")
    if torch.cuda.is_available():
        props = torch.cuda.get_device_properties(0)
        vram = round(props.total_memory / 1024 ** 3, 1)
        return HardwareInfo("cuda", props.name, vram, torch.__version__, "float16", profile_for_vram(vram, "cuda"))
    if getattr(torch.backends, "mps", None) and torch.backends.mps.is_available():
        name = "Apple Silicon GPU (Metal/MPS)" if platform.machine() == "arm64" else "Mac GPU (Metal/MPS)"
        return HardwareInfo("mps", name, 0.0, torch.__version__, "float16", "mid")
    return HardwareInfo("cpu", platform.processor() or "CPU", 0.0, torch.__version__, "float32", "cpu",
                        "No GPU detected: generation will be VERY slow on CPU. Consider the Cloud compute backend.")


def torch_device(prefer: str | None = None) -> str:
    """Best available torch device string: cuda > mps (Apple Metal) > cpu. `prefer` forces one if available."""
    try:
        import torch  # noqa: WPS433
    except ImportError:
        return "cpu"
    has_mps = bool(getattr(torch.backends, "mps", None) and torch.backends.mps.is_available())
    if prefer == "cpu":
        return "cpu"
    if prefer == "mps" and has_mps:
        return "mps"
    if torch.cuda.is_available():
        return "cuda"
    return "mps" if has_mps else "cpu"
