"""Dedupe + quality filters for crawled/uploaded training data (pure numpy / stdlib; unit-tested).

Images: min size, blur (variance of Laplacian), near-duplicate perceptual hash (dHash), optional LAION aesthetic
score (CLIP ViT-L/14 + the improved-aesthetic-predictor MLP) when downloaded.
Audio: too quiet / mostly silent / heavily clipped. Text: language check + boilerplate line removal."""
from __future__ import annotations

import re
from collections import Counter
from pathlib import Path

import numpy as np

MIN_SIDE = 384
BLUR_MIN = 60.0                # variance of Laplacian on a 512px grayscale; below = soft/blurry
DHASH_MAX_DIST = 4             # Hamming distance considered a near-duplicate


# ------------------------------------------------------------------ images
def laplacian_var(gray: np.ndarray) -> float:
    g = gray.astype(np.float64)
    lap = (-4 * g[1:-1, 1:-1] + g[:-2, 1:-1] + g[2:, 1:-1] + g[1:-1, :-2] + g[1:-1, 2:])
    return float(lap.var())


def dhash(img, size: int = 8) -> int:
    from PIL import Image
    g = np.asarray(img.convert("L").resize((size + 1, size), Image.BILINEAR), dtype=np.int16)
    bits = (g[:, 1:] > g[:, :-1]).flatten()
    return int("".join("1" if b else "0" for b in bits), 2)


def hamming(a: int, b: int) -> int:
    return bin(a ^ b).count("1")


class NearDupIndex:
    def __init__(self, hashes: list[int] | None = None, max_dist: int = DHASH_MAX_DIST):
        self.hashes = list(hashes or [])
        self.max_dist = max_dist

    def seen(self, h: int) -> bool:
        return any(hamming(h, x) <= self.max_dist for x in self.hashes)

    def add(self, h: int) -> None:
        self.hashes.append(h)


def image_quality(img, min_side: int = MIN_SIDE, blur_min: float = BLUR_MIN) -> dict:
    """-> {ok, reasons[], width, height, blur, dhash}"""
    from PIL import Image
    w, h = img.size
    reasons = []
    if min(w, h) < min_side:
        reasons.append(f"too small ({w}x{h} < {min_side}px)")
    g = img.convert("L")
    scale = 512 / max(w, h)
    if scale < 1:
        g = g.resize((max(1, int(w * scale)), max(1, int(h * scale))), Image.BILINEAR)
    arr = np.asarray(g)
    blur = laplacian_var(arr) if min(arr.shape) >= 3 else 0.0
    if blur < blur_min:
        reasons.append(f"blurry/flat (sharpness {blur:.0f} < {blur_min:.0f})")
    if arr.std() < 4:
        reasons.append("blank image")
    return {"ok": not reasons, "reasons": reasons, "width": w, "height": h, "blur": round(blur, 1),
            "dhash": dhash(img)}


class AestheticScorer:
    """LAION improved-aesthetic-predictor (Apache-2.0): MLP on normalized CLIP ViT-L/14 image embeddings, ~1-10."""
    MLP_URL = ("https://github.com/christophschuhmann/improved-aesthetic-predictor/raw/main/"
               "sac+logos+ava1-l14-linearMSE.pth")
    CLIP_REPO = "openai/clip-vit-large-patch14"

    def __init__(self, clip_dir: Path, mlp_path: Path, device: str = "cpu"):
        import torch
        from torch import nn
        from transformers import CLIPModel, CLIPProcessor
        self.torch = torch
        self.proc = CLIPProcessor.from_pretrained(str(clip_dir))
        self.clip = CLIPModel.from_pretrained(str(clip_dir)).to(device).eval()
        self.mlp = nn.Sequential(nn.Linear(768, 1024), nn.Dropout(0.2), nn.Linear(1024, 128), nn.Dropout(0.2),
                                 nn.Linear(128, 64), nn.Dropout(0.1), nn.Linear(64, 16), nn.Linear(16, 1))
        sd = torch.load(str(mlp_path), map_location="cpu", weights_only=True)
        self.mlp.load_state_dict({k.replace("layers.", ""): v for k, v in sd.items()})
        self.mlp.to(device).eval()
        self.device = device

    def score(self, img) -> float:
        with self.torch.no_grad():
            x = self.proc(images=img.convert("RGB"), return_tensors="pt").to(self.device)
            e = self.clip.get_image_features(**x)
            e = e / e.norm(dim=-1, keepdim=True)
            return round(float(self.mlp(e.float())[0, 0]), 3)


# ------------------------------------------------------------------ audio
def audio_quality(y: np.ndarray, sr: int, min_db: float = -40.0, max_silence: float = 0.5,
                  max_clip: float = 0.01) -> dict:
    from .audio_data import frame_rms, rms_db
    reasons = []
    level = rms_db(y)
    if level < min_db:
        reasons.append(f"too quiet ({level:.0f} dBFS)")
    r = frame_rms(y, sr)
    silent = float((20 * np.log10(r + 1e-9) < -50).mean()) if len(r) else 1.0
    if silent > max_silence:
        reasons.append(f"mostly silence ({silent:.0%})")
    clip = float((np.abs(y) >= 0.999).mean()) if len(y) else 0.0
    if clip > max_clip:
        reasons.append(f"heavily clipped ({clip:.1%} of samples)")
    return {"ok": not reasons, "reasons": reasons, "rms_db": round(level, 1), "silence": round(silent, 3),
            "clipped": round(clip, 4)}


# ------------------------------------------------------------------ text
STOPWORDS = {
    "en": "the and of to in is that it for you was with on as have be at this are not but they his from".split(),
    "es": "de la que el en y los se del las un por con no una su para es al lo como".split(),
    "fr": "de la le et les des en un du une que est pour qui dans par sur pas au plus".split(),
    "de": "der die und in den von zu das mit sich des auf für ist im dem nicht ein eine als".split(),
    "pt": "de a o que e do da em um para é com não uma os no se na por mais".split(),
    "it": "di e il la che in a per un è non una sono del le si con da al".split(),
}
BOILER = re.compile(r"(cookie|privacy policy|terms of (use|service)|all rights reserved|subscribe|sign up|log ?in|"
                    r"newsletter|follow us|share (this|on)|skip to (main )?content|copyright ©|©\s*\d{4}|"
                    r"accept all|javascript is disabled|enable javascript|back to top|read more|advertisement)", re.I)


def detect_language(text: str) -> tuple[str, float]:
    """Tiny stopword/script language ID: returns (code, confidence). 'ja','zh','ko','ru','ar' by script."""
    sample = text[:5000]
    scripts = {"ja": r"[\u3040-\u30ff]", "ko": r"[\uac00-\ud7af]", "zh": r"[\u4e00-\u9fff]", "ru": r"[\u0400-\u04ff]",
               "ar": r"[\u0600-\u06ff]"}
    letters = max(1, len(re.findall(r"\w", sample)))
    for code, pat in scripts.items():
        share = len(re.findall(pat, sample)) / letters
        if share > 0.3:
            return code, round(min(1.0, share), 2)
    words = re.findall(r"[a-zà-ÿäöüßéèêç]+", sample.lower())
    if not words:
        return "unknown", 0.0
    c = Counter(words)
    scores = {lang: sum(c[w] for w in sw) / len(words) for lang, sw in STOPWORDS.items()}
    best = max(scores, key=scores.get)
    return (best, round(min(1.0, scores[best] * 3), 2)) if scores[best] > 0.08 else ("unknown", round(scores[best], 2))


def strip_boilerplate(text: str, common_lines: set[str] | None = None) -> str:
    """Drop nav/footer/cookie lines, very short link-like lines and lines repeated across many pages."""
    keep = []
    for line in text.splitlines():
        s = line.strip()
        if not s:
            keep.append("")
            continue
        norm = re.sub(r"\s+", " ", s.lower())
        if common_lines and norm in common_lines:
            continue
        if BOILER.search(s) and len(s) < 200:
            continue
        if len(s) < 25 and not re.search(r"[.!?:]$", s) and len(s.split()) <= 4:
            continue
        if s.count("|") >= 3 or s.count("»") >= 2:
            continue
        keep.append(s)
    return re.sub(r"\n{3,}", "\n\n", "\n".join(keep)).strip()


def repeated_lines(texts: list[str], min_share: float = 0.5, min_docs: int = 3) -> set[str]:
    """Lines present in >= min_share of a crawl's pages are site chrome (menus, footers)."""
    if len(texts) < min_docs:
        return set()
    c = Counter()
    for t in texts:
        c.update({re.sub(r"\s+", " ", ln.strip().lower()) for ln in t.splitlines() if ln.strip()})
    return {ln for ln, n in c.items() if n / len(texts) >= min_share}


def text_quality(text: str, languages: list[str] | None = None, min_chars: int = 200) -> dict:
    lang, conf = detect_language(text)
    reasons = []
    if len(text) < min_chars:
        reasons.append(f"too short ({len(text)} chars)")
    if languages and lang not in languages:
        reasons.append(f"language {lang} not in {languages}")
    words = text.lower().split()
    if len(words) >= 20:
        # type/token ratio in 300-word windows (plain TTR falls with length, so long real articles would fail)
        wins = [words[i:i + 300] for i in range(0, len(words), 300) if len(words[i:i + 300]) >= 20]
        ttr = sum(len(set(w)) / len(w) for w in wins) / len(wins)
        if ttr < 0.25:
            reasons.append(f"repetitive (word variety {ttr:.2f})")
    return {"ok": not reasons, "reasons": reasons, "language": lang, "language_confidence": conf}
