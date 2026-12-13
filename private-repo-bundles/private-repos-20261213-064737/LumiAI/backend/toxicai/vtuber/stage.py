"""Hidden 3D stage for the live stream: a headless Chromium (her own Playwright) opens /ui/stage.html, which renders
her real three.js avatar with a transparent background and POSTs ~30 fps WebP frames to /api/vtuber/live/avatar.
The compositor pastes them over the browser/page bar. Supervised: if frames stop for 6 s, the page is reloaded; if
the browser dies it is relaunched. Runs on its own thread (Playwright sync API is thread-bound)."""
from __future__ import annotations

import os
import threading
import time


def base_url() -> str:
    return f"http://127.0.0.1:{os.environ.get('LUMIAI_BOUND_PORT', '7860')}"


class StageRenderer:
    def __init__(self, comp, fps: int = 30):
        self.comp, self.fps = comp, fps
        self._stop = threading.Event()
        self.t = None
        self.error = ""
        self.restarts = 0

    def start(self):
        self.t = threading.Thread(target=self._run, name="live-stage", daemon=True)
        self.t.start()

    def stop(self):
        self._stop.set()

    def _run(self):
        while not self._stop.is_set():
            try:
                self._session()
            except Exception as e:
                self.error = str(e)[:200]
            if self._stop.wait(3):
                break
            self.restarts += 1

    def _session(self):
        from playwright.sync_api import sync_playwright
        args = ["--ignore-gpu-blocklist", "--enable-webgl", "--disable-background-timer-throttling",
                "--disable-renderer-backgrounding", "--disable-backgrounding-occluded-windows", "--autoplay-policy=no-user-gesture-required"]
        if os.uname().sysname == "Darwin":
            args.append("--use-angle=metal")
        with sync_playwright() as p:
            b = p.chromium.launch(headless=True, args=args)
            try:
                pg = b.new_page(viewport={"width": 720, "height": 960})
                pg.goto(f"{base_url()}/ui/stage.html?fps={self.fps}", wait_until="load", timeout=60000)
                t0 = time.time()
                while not self._stop.is_set():
                    time.sleep(1)
                    age = time.time() - self.comp.avatar_t
                    if age < 2 and self.error.startswith("stage frames stalled"):
                        self.error = ""                     # recovered: don't show a stale error forever
                    if age > 6 and time.time() - t0 > 30:
                        self.error = "stage frames stalled - reloading"
                        pg.reload(wait_until="load", timeout=60000)
                        t0 = time.time()
            finally:
                b.close()
