"""Optional mic input: faster-whisper (CTranslate2; CPU int8 everywhere, CUDA float16 when available)."""
from __future__ import annotations

import threading
from pathlib import Path


class STT:
    def __init__(self, models_root: Path, size: str = "base.en"):
        self.root = Path(models_root) / "stt"
        self.size = size
        self._model = None
        self._lock = threading.Lock()

    @staticmethod
    def available() -> bool:
        try:
            import faster_whisper  # noqa: F401
            return True
        except Exception:
            return False

    def transcribe(self, audio_path: Path) -> str:
        from faster_whisper import WhisperModel
        with self._lock:
            if self._model is None:
                try:
                    import torch
                    cuda = torch.cuda.is_available()
                except Exception:
                    cuda = False
                self._model = WhisperModel(self.size, device="cuda" if cuda else "cpu",
                                           compute_type="float16" if cuda else "int8", download_root=str(self.root))
        segs, _ = self._model.transcribe(str(audio_path), vad_filter=True, beam_size=1)
        return " ".join(s.text.strip() for s in segs).strip()
