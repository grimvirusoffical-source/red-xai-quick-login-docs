"""Backends that talk to the Toxic AI cloud worker (same pipelines as local, running on a rented GPU)."""
from __future__ import annotations

import base64
import json
from pathlib import Path

from ..metadata import sidecar_path
from .base import CloudBackend, CloudError, encode_file


def _save_outputs(outputs: list[dict], out_dir: Path) -> list[Path]:
    paths = []
    for o in outputs or []:
        name = Path(o["name"]).name   # never trust remote paths
        p = out_dir / name
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_bytes(base64.b64decode(o["b64"]))
        if o.get("sidecar"):
            sc = dict(o["sidecar"], file=name, compute="cloud")
            sidecar_path(p).write_text(json.dumps(sc, indent=2))
        paths.append(p)
    return paths


class RunPodBackend(CloudBackend):
    """RunPod Serverless: endpoint = your endpoint id (deploy cloud_worker/Dockerfile)."""
    name = "runpod"
    base = "https://api.runpod.ai/v2"

    def _h(self):
        return {"Authorization": f"Bearer {self.api_key}", "Content-Type": "application/json"}

    def submit(self, task, params, files, settings):
        body = {"input": {"task": task, "params": params, "files": [encode_file(f) for f in files],
                          "settings": settings}}
        r = self.session.post(f"{self.base}/{self.endpoint}/run", json=body, headers=self._h(), timeout=60)
        if r.status_code >= 400:
            raise CloudError(f"RunPod submit failed: {r.status_code} {r.text[:300]}")
        return r.json()["id"]

    def status(self, rid):
        r = self.session.get(f"{self.base}/{self.endpoint}/status/{rid}", headers=self._h(), timeout=60)
        if r.status_code >= 400:
            raise CloudError(f"RunPod status failed: {r.status_code}")
        d = r.json()
        st = d.get("status")
        out = d.get("output")
        if st == "COMPLETED":
            return {"state": "done", "output": out}
        if st in ("FAILED", "CANCELLED", "TIMED_OUT"):
            return {"state": "error", "error": d.get("error") or st}
        prog = out.get("progress") if isinstance(out, dict) else None
        return {"state": "running" if st == "IN_PROGRESS" else "queued", "progress": prog}

    def cancel(self, rid):
        try:
            self.session.post(f"{self.base}/{self.endpoint}/cancel/{rid}", headers=self._h(), timeout=30)
        except Exception:
            pass

    def collect(self, output, out_dir):
        return _save_outputs((output or {}).get("outputs", []), out_dir)


class ModalBackend(CloudBackend):
    """Modal (or any HTTPS host): endpoint = URL of the deployed cloud_worker/modal_app.py web endpoint.
    Uses submit + poll routes so long trainings don't hit HTTP timeouts."""
    name = "modal"
    max_payload = 200 * 1024 * 1024

    def _h(self):
        return {"Authorization": f"Bearer {self.api_key}"}

    def submit(self, task, params, files, settings):
        body = {"task": task, "params": params, "files": [encode_file(f) for f in files], "settings": settings}
        r = self.session.post(self.endpoint.rstrip("/") + "/submit", json=body, headers=self._h(), timeout=120)
        if r.status_code >= 400:
            raise CloudError(f"worker submit failed: {r.status_code} {r.text[:300]}")
        return r.json()["id"]

    def status(self, rid):
        r = self.session.get(self.endpoint.rstrip("/") + f"/status/{rid}", headers=self._h(), timeout=120)
        if r.status_code >= 400:
            raise CloudError(f"worker status failed: {r.status_code}")
        return r.json()

    def cancel(self, rid):
        try:
            self.session.post(self.endpoint.rstrip("/") + f"/cancel/{rid}", headers=self._h(), timeout=30)
        except Exception:
            pass

    def collect(self, output, out_dir):
        return _save_outputs((output or {}).get("outputs", []), out_dir)
