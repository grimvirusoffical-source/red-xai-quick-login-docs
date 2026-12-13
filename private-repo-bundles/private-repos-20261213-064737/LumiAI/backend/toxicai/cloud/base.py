"""Pluggable cloud compute. Heavy jobs (train / video / crawl / image) can be offloaded to a cloud GPU.

Protocol for the Toxic AI worker (cloud_worker/ in this repo, deployable to RunPod Serverless or Modal):
  request  {"task": "image|video|train|crawl", "params": {...}, "files": [{"name": str, "b64": str}],
            "settings": {...model ids...}}
  response {"outputs": [{"name": str, "b64": str, "sidecar": {...}}], "result": {...}}
No credentials ship with the app: the API key is entered by the user (Settings) or read from TOXICAI_CLOUD_API_KEY.
"""
from __future__ import annotations

import base64
import time
from pathlib import Path


class CloudError(RuntimeError):
    pass


def encode_file(path: Path) -> dict:
    return {"name": Path(path).name, "b64": base64.b64encode(Path(path).read_bytes()).decode()}


class CloudBackend:
    name = "base"
    poll_interval = 3.0
    max_payload = 9 * 1024 * 1024
    supports = {"image", "video", "train", "crawl"}

    def __init__(self, api_key: str, endpoint: str, options: dict | None = None, session=None,
                 sleep=time.sleep):
        if not api_key:
            raise CloudError("No cloud API key set. Add it in Settings -> Compute (or env TOXICAI_CLOUD_API_KEY).")
        if not endpoint:
            raise CloudError("No cloud endpoint set. Add your endpoint id / URL / model version in Settings -> Compute.")
        if session is None:
            import requests
            session = requests.Session()
        self.api_key, self.endpoint, self.options = api_key, endpoint, options or {}
        self.session, self.sleep = session, sleep

    # subclasses implement
    def submit(self, task: str, params: dict, files: list[Path], settings: dict) -> str: ...
    def status(self, remote_id: str) -> dict: ...   # {"state": queued|running|done|error, "output":..., "progress":0..1}
    def cancel(self, remote_id: str) -> None: ...
    def collect(self, output, out_dir: Path) -> list[Path]: ...

    def run(self, task: str, params: dict, files: list[Path], settings: dict, out_dir: Path, progress,
            timeout: float = 6 * 3600) -> dict:
        if task not in self.supports:
            raise CloudError(f"{self.name} backend does not support '{task}' jobs")
        payload_size = sum(Path(f).stat().st_size for f in files) * 4 / 3
        if payload_size > self.max_payload:
            raise CloudError(f"references too large for {self.name} request payload "
                             f"({payload_size / 1e6:.1f} MB > {self.max_payload / 1e6:.0f} MB)")
        progress.stage(f"submitting to cloud ({self.name})")
        rid = self.submit(task, params, files, settings)
        progress.log(f"cloud job id {rid}")
        progress.stage("running on cloud GPU", 1000)
        start = time.time()
        while True:
            try:
                progress.check()
            except Exception:
                self.cancel(rid)
                raise
            st = self.status(rid)
            if st["state"] == "done":
                break
            if st["state"] == "error":
                raise CloudError(f"cloud job failed: {st.get('error')}")
            if st.get("progress") is not None:
                progress(int(1000 * float(st["progress"])))
            if time.time() - start > timeout:
                self.cancel(rid)
                raise CloudError("cloud job timed out")
            self.sleep(self.poll_interval)
        progress(1000)
        out_dir.mkdir(parents=True, exist_ok=True)
        paths = self.collect(st.get("output"), out_dir)
        return {"outputs": [str(p) for p in paths], "remote_id": rid, "backend": self.name}


def get_backend(settings, session=None, sleep=time.sleep) -> CloudBackend:
    from .replicate import ReplicateBackend
    from .worker import ModalBackend, RunPodBackend

    cls = {"runpod": RunPodBackend, "replicate": ReplicateBackend, "modal": ModalBackend}.get(settings.cloud_provider)
    if cls is None:
        raise CloudError(f"unknown cloud provider {settings.cloud_provider}")
    return cls(settings.effective_cloud_key(), settings.cloud_endpoint, settings.cloud_options, session=session,
               sleep=sleep)
