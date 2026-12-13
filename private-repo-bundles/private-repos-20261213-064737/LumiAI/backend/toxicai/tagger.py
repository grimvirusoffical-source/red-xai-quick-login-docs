"""WD14 (SmilingWolf) anime tagger via onnxruntime: image -> danbooru-style tags + caption."""
from __future__ import annotations

import csv
from pathlib import Path


class WD14Tagger:
    def __init__(self, model_dir: Path, general_threshold: float = 0.35, character_threshold: float = 0.85,
                 use_gpu: bool = True):
        import onnxruntime as ort

        model_dir = Path(model_dir)
        providers = ["CPUExecutionProvider"]
        if use_gpu and "CUDAExecutionProvider" in ort.get_available_providers():
            providers.insert(0, "CUDAExecutionProvider")
        self.session = ort.InferenceSession(str(model_dir / "model.onnx"), providers=providers)
        inp = self.session.get_inputs()[0]
        self.input_name = inp.name
        self.size = int(inp.shape[1])
        self.names, self.categories = [], []
        with open(model_dir / "selected_tags.csv", newline="", encoding="utf-8") as f:
            for row in csv.DictReader(f):
                self.names.append(row["name"])
                self.categories.append(int(row["category"]))
        self.gt, self.ct = general_threshold, character_threshold

    def preprocess(self, img):
        import numpy as np
        from PIL import Image

        img = img.convert("RGBA")
        bg = Image.new("RGBA", img.size, (255, 255, 255, 255))
        img = Image.alpha_composite(bg, img).convert("RGB")
        side = max(img.size)
        canvas = Image.new("RGB", (side, side), (255, 255, 255))
        canvas.paste(img, ((side - img.width) // 2, (side - img.height) // 2))
        canvas = canvas.resize((self.size, self.size), Image.BICUBIC)
        arr = np.asarray(canvas, dtype=np.float32)[:, :, ::-1]  # RGB -> BGR as the model expects
        return np.expand_dims(arr, 0)

    def __call__(self, img) -> tuple[list[str], str]:
        probs = self.session.run(None, {self.input_name: self.preprocess(img)})[0][0]
        rating, general, chars = [], [], []
        for name, cat, p in zip(self.names, self.categories, probs):
            if cat == 9:
                rating.append((p, name))
            elif cat == 4 and p >= self.ct:
                chars.append((p, name))
            elif cat == 0 and p >= self.gt:
                general.append((p, name))
        tags = [n for _, n in sorted(chars, reverse=True)] + [n for _, n in sorted(general, reverse=True)]
        tags = [t.replace("_", " ") if len(t) > 3 else t for t in tags]
        top_rating = max(rating)[1] if rating else ""
        caption = ", ".join(tags[:30])
        return tags + ([f"rating:{top_rating}"] if top_rating else []), caption
