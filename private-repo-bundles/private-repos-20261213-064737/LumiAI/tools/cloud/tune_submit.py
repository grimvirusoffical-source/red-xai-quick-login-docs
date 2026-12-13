import json, time, sys
exec(open("g.py").read().split("if __name__")[0])
B="lumi-ai-reviews-c046c0-lumi"; RUN=time.strftime("v2-%Y%m%d-%H%M%S")
loc = sys.argv[1] if len(sys.argv) > 1 else "global"
host = "aiplatform.googleapis.com" if loc == "global" else f"{loc}-aiplatform.googleapis.com"
body = {"baseModel": "qwen/qwen3@qwen3-8b", "tunedModelDisplayName": f"lumichat-{RUN}",
        "supervisedTuningSpec": {"trainingDatasetUri": f"gs://{B}/datasets/lumichat_v2/managed_train.jsonl",
                                 "validationDatasetUri": f"gs://{B}/datasets/lumichat_v2/managed_val.jsonl",
                                 "hyperParameters": {"epochCount": "1"}, "tuningMode": "TUNING_MODE_FULL"},
        "outputUri": f"gs://{B}/models/lumi/tuning/{RUN}", "labels": {"app": "lumiai", "run": RUN.lower()}}
c, d = post(f"https://{host}/v1beta1/projects/{P}/locations/{loc}/tuningJobs", body)
print(c, json.dumps(d)[:900])
if c == 200:
    open("current_tuning.json", "w").write(json.dumps({"job": d["name"], "run": RUN, "out": f"models/lumi/tuning/{RUN}", "host": host, "submitted": time.time(), "est_tokens": 1452689, "est_usd": 6.07}))
