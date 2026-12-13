"""App-wide singletons: paths, settings, DB, jobs, lazily-created hardware info / generators / tagger."""
from __future__ import annotations

import threading
from pathlib import Path

from .config import Paths, SettingsStore, default_home
from .db import Database
from .jobs import JobManager


class AppContext:
    def __init__(self, home: Path | None = None):
        self.paths = Paths(Path(home) if home else default_home()).ensure()
        self.store = SettingsStore(self.paths)
        self.db = Database(self.paths.db_file)
        self.jobs = JobManager()
        self._hw = None
        self._lock = threading.Lock()
        self._image = None
        self._video = None
        self._audio = None
        self._chat = None
        self._tagger = None
        self._rag = None
        self._lumi = None
        self._cloud = None
        self._vtuber = None

    @property
    def settings(self):
        return self.store.settings

    @property
    def hw(self):
        if self._hw is None:
            from .hardware import detect
            self._hw = detect()
        return self._hw

    def image_generator(self):
        with self._lock:
            if self._image is None:
                from .pipelines.image import ImageGenerator
                self._image = ImageGenerator(self)
            return self._image

    def video_generator(self):
        with self._lock:
            if self._video is None:
                from .pipelines.video import VideoGenerator
                self._video = VideoGenerator(self)
            return self._video

    def audio_generator(self):
        with self._lock:
            if self._audio is None:
                from .pipelines.audio import AudioGenerator
                self._audio = AudioGenerator(self)
            return self._audio

    def chat_engine(self):
        with self._lock:
            if self._chat is None:
                from .pipelines.chat import ChatEngine
                self._chat = ChatEngine(self)
            return self._chat

    def rag(self):
        with self._lock:
            if self._rag is None:
                from .rag.store import RagStore
                self._rag = RagStore(self.paths)
            return self._rag

    def vtuber(self):
        with self._lock:
            if self._vtuber is None:
                from .vtuber.brain import VTuberBrain
                self._vtuber = VTuberBrain(self)
                try:
                    self._vtuber.start_background()
                except Exception:
                    pass
            return self._vtuber

    def cloud(self):
        with self._lock:
            if self._cloud is None:
                from .cloudsync.manager import CloudManager
                self._cloud = CloudManager(self)
            return self._cloud

    def lumi(self):
        """grim's own model families (LumiAudio / LumiImageGen / LumiChat): registry, datasets, training."""
        with self._lock:
            if self._lumi is None:
                from .lumi.manager import Lumi
                self._lumi = Lumi(self)
            return self._lumi

    def free_vram(self, keep: str = "") -> None:
        """Only one heavy pipeline family stays resident."""
        changed = False
        mapping = {
            "image": "_image",
            "video": "_video",
            "audio": "_audio",
            "chat": "_chat",
        }
        for kind, attr in mapping.items():
            if keep != kind and getattr(self, attr) is not None:
                setattr(self, attr, None)
                changed = True
        if changed:
            import gc
            gc.collect()
            try:
                import torch
                if torch.cuda.is_available():
                    torch.cuda.empty_cache()
            except ImportError:
                pass

    def tagger(self):
        with self._lock:
            if self._tagger is None:
                from .models import ensure_model, local_dir
                repo = self.settings.tagger_model
                if not ensure_model(self.paths.models, repo):
                    return None
                try:
                    from .tagger import WD14Tagger
                    self._tagger = WD14Tagger(local_dir(self.paths.models, repo))
                except ImportError:
                    return None
            return self._tagger
