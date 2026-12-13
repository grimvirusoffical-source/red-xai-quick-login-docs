import json, time, sys
exec(open("g.py").read().split("if __name__")[0])
B="lumi-ai-reviews-c046c0-lumi"; RUN=time.strftime("v2-%Y%m%d-%H%M%S")
machine, gpu = (sys.argv[1], sys.argv[2]) if len(sys.argv) > 2 else ("a2-highgpu-1g", "NVIDIA_TESLA_A100")
extra = sys.argv[3:] 
cmd = ("export PYTORCH_CUDA_ALLOC_CONF=expandable_segments:True HF_HUB_ENABLE_HF_TRANSFER=1 && "
       "pip install -q 'transformers==4.57.1' 'peft==0.17.1' accelerate bitsandbytes hf_transfer sentencepiece gguf && "
       f"python /gcs/{B}/models/lumi/vertex/lumi_cloud_train.py --data /gcs/{B}/datasets/lumichat_v2 --out /gcs/{B}/models/lumi/vertex_runs/{RUN} "
       f"--v1_adapter /gcs/{B}/models/lumi/lumi_models/LumiChat/LumiChat-v1/adapter --micro_tokens 6144 --accum 6 " + " ".join(extra))
spec = {"displayName": f"lumichat-{RUN}", "labels": {"app": "lumiai", "run": RUN.lower()},
  "jobSpec": {"workerPoolSpecs": [{"machineSpec": {"machineType": machine, "acceleratorType": gpu, "acceleratorCount": 1},
      "replicaCount": "1", "diskSpec": {"bootDiskType": "pd-ssd", "bootDiskSizeGb": 200},
      "containerSpec": {"imageUri": "us-docker.pkg.dev/vertex-ai/training/pytorch-gpu.2-4.py310:latest", "command": ["bash", "-lc", cmd]}}],
    "scheduling": {"timeout": "12600s", "strategy": "SPOT"}}}
c, d = post(f"https://us-central1-aiplatform.googleapis.com/v1/projects/{P}/locations/us-central1/customJobs", spec)
print(c, d.get("name") if c == 200 else json.dumps(d)[:800]); print("RUN", RUN)
if c == 200: open("current_job.json","w").write(json.dumps({"job": d["name"], "run": RUN, "out": f"models/lumi/vertex_runs/{RUN}", "machine": machine, "gpu": gpu, "submitted": time.time()}))
