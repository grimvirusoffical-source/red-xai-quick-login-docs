"""Replicate predictions API. endpoint = model version id (or "owner/model" for official models) of any
anime image model; options.video_version selects an image-to-video / text-to-video model for animation."""
from __future__ import annotations

import base64
import mimetypes
from pathlib import Path

from .base import CloudBackend, CloudError

API = "https://api.replicate.com/v1"


def data_uri(path: Path) -> str:
    mime = mimetypes.guess_type(str(path))[0] or "application/octet-stream"
    return f"data:{mime};base64," + base64.b64encode(Path(path).read_bytes()).decode()


class ReplicateBackend(CloudBackend):
    name = "replicate"
    supports = {"image", "video"}

    def _h(self):
        return {"Authorization": f"Bearer {self.api_key}", "Content-Type": "application/json"}

    def build_input(self, task: str, params: dict, files: list[Path]) -> dict:
        inp = {"prompt": params.get("prompt", ""), "negative_prompt": params.get("negative", "")}
        for src, dst in (("width", "width"), ("height", "height"), ("steps", "num_inference_steps"),
                         ("guidance", "guidance_scale"), ("seed", "seed"), ("count", "num_outputs")):
            if params.get(src) not in (None, "", -1):
                inp[dst] = params[src]
        if files:
            inp["image"] = data_uri(files[0])     # most Replicate image models accept one init/reference image
        inp.update(self.options.get(f"{task}_extra_input", {}))
        return inp

    def submit(self, task, params, files, settings):
        version = self.options.get("video_version") if task == "video" else self.endpoint
        if not version:
            raise CloudError("set cloud_options.video_version for Replicate animation jobs")
        body = {"input": self.build_input(task, params, files)}
        if ":" in version or "/" not in version:
            body["version"] = version.split(":")[-1]
            url = f"{API}/predictions"
        else:
            url = f"{API}/models/{version}/predictions"
        r = self.session.post(url, json=body, headers=self._h(), timeout=60)
        if r.status_code >= 400:
            raise CloudError(f"Replicate submit failed: {r.status_code} {r.text[:300]}")
        return r.json()["id"]

    def status(self, rid):
        r = self.session.get(f"{API}/predictions/{rid}", headers=self._h(), timeout=60)
        if r.status_code >= 400:
            raise CloudError(f"Replicate status failed: {r.status_code}")
        d = r.json()
        st = d.get("status")
        if st == "succeeded":
            return {"state": "done", "output": d.get("output")}
        if st in ("failed", "canceled"):
            return {"state": "error", "error": d.get("error") or st}
        return {"state": "running" if st == "processing" else "queued", "progress": None}

    def cancel(self, rid):
        try:
            self.session.post(f"{API}/predictions/{rid}/cancel", headers=self._h(), timeout=30)
        except Exception:
            pass

    def collect(self, output, out_dir):
        urls = output if isinstance(output, list) else [output]
        paths = []
        for i, u in enumerate(u for u in urls if isinstance(u, str) and u.startswith("http")):
            r = self.session.get(u, timeout=300)
            if r.status_code != 200:
                raise CloudError(f"download of cloud output failed: {r.status_code}")
            ext = Path(u.split("?")[0]).suffix or ".png"
            p = out_dir / f"toxic_cloud_{i}{ext}"
            p.write_bytes(r.content)
            paths.append(p)
        return paths
