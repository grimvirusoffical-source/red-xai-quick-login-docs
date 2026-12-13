"""Cheap objective metrics used by Compare / History: CLIP score (image vs prompt), CLAP score (audio vs prompt).
Perplexity for LumiChat lives in train_chat.gguf_perplexity."""
from __future__ import annotations

from pathlib import Path

import numpy as np

CLIP_REPO = "openai/clip-vit-base-patch16"
CLAP_REPO = "laion/clap-htsat-unfused"


def cosine_score(a: np.ndarray, b: np.ndarray) -> float:
    """100 * max(cos, 0) (CLIPScore without the 2.5 rescale)."""
    a = np.asarray(a, dtype=np.float64)
    b = np.asarray(b, dtype=np.float64)
    c = float(a @ b / (np.linalg.norm(a) * np.linalg.norm(b) + 1e-12))
    return round(100.0 * max(c, 0.0), 2)


class ClipScorer:
    def __init__(self, model_dir: Path, device: str = "cpu"):
        import torch
        from transformers import CLIPModel, CLIPProcessor
        self.torch = torch
        self.proc = CLIPProcessor.from_pretrained(str(model_dir))
        self.model = CLIPModel.from_pretrained(str(model_dir)).to(device).eval()
        self.device = device

    def embed(self, image=None, text: str | None = None) -> np.ndarray:
        with self.torch.no_grad():
            if image is not None:
                inp = self.proc(images=image, return_tensors="pt").to(self.device)
                return self.model.get_image_features(**inp)[0].cpu().numpy()
            inp = self.proc(text=[text], return_tensors="pt", truncation=True, max_length=77, padding=True).to(self.device)
            return self.model.get_text_features(**inp)[0].cpu().numpy()

    def score(self, image_path: Path, text: str) -> float:
        from PIL import Image
        img = Image.open(image_path).convert("RGB")
        return cosine_score(self.embed(image=img), self.embed(text=text))


def mean_or_none(xs):
    xs = [x for x in xs if isinstance(x, (int, float))]
    return round(sum(xs) / len(xs), 3) if xs else None
