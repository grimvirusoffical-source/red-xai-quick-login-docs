"""RunPod Serverless worker for Toxic AI (phase 2: deploy only if you want Cloud compute).
Runs the SAME toxicai pipelines on a rented GPU. Protocol documented in backend/toxicai/cloud/base.py.
Deploy: build cloud_worker/Dockerfile, push to your registry, create a RunPod Serverless endpoint, then paste the
endpoint id + your RunPod API key into Toxic AI -> Settings -> Compute."""
import base64
import tempfile
from pathlib import Path

import runpod

from toxicai import services
from toxicai.context import AppContext
from toxicai.metadata import read_sidecar

HOME = Path("/runpod-volume/toxicai") if Path("/runpod-volume").exists() else Path("/tmp/toxicai")
ctx = AppContext(HOME)


def handler(job):
    inp = job["input"]
    task, params = inp["task"], inp.get("params", {})
    ctx.store.update({k: v for k, v in inp.get("settings", {}).items() if hasattr(ctx.settings, k)})
    ctx.store.update({"compute_backend": "local"})
    with tempfile.TemporaryDirectory() as td:
        files = []
        for f in inp.get("files", []):
            p = Path(td) / Path(f["name"]).name
            p.write_bytes(base64.b64decode(f["b64"]))
            files.append(p)
        if any(m["downloaded"] is False for m in services.system_info(ctx)["models"] if m["key"] in ("image", "ip_adapter", "controlnet_sketch")):
            ctx.jobs.wait(services.start_download(ctx, ["image", "ip_adapter", "controlnet_sketch", "tagger"]).id, 3600)
        if task in ("image", "video"):
            j = services.start_generate(ctx, task, params, files, params.get("kinds") or {})
        elif task == "train":
            import zipfile
            with zipfile.ZipFile(files[0]) as z:
                z.extractall(Path(td) / "ds")
            imgs = [p for p in (Path(td) / "ds").iterdir() if p.suffix.lower() in (".png", ".jpg", ".jpeg", ".webp")]
            services.import_user_refs(ctx, imgs)
            j = services.start_train(ctx, params)
        else:
            return {"error": f"task {task} not supported by this worker"}
        while j.status in ("queued", "running"):
            runpod.serverless.progress_update(job, {"progress": j.percent / 100.0, "stage": j.stage})
            ctx.jobs.wait(j.id, 5)
        if j.status != "done":
            return {"error": j.error or j.status}
        outs = list(j.result.get("outputs", []))
        if j.result.get("lora"):
            outs.append(str(ctx.paths.loras / j.result["lora"]))
        return {"result": {k: v for k, v in j.result.items() if k != "outputs"},
                "outputs": [{"name": Path(o).name, "b64": base64.b64encode(Path(o).read_bytes()).decode(),
                             "sidecar": read_sidecar(Path(o))} for o in outs]}


runpod.serverless.start({"handler": handler})
