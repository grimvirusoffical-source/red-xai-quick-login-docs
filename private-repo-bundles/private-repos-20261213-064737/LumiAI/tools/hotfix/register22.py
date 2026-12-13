import sys, time, json
sys.path.insert(0, "/Applications/LumiAI.app/Contents/Resources/backend")
from pathlib import Path
from toxicai.lumi.registry import Registry
from toxicai.lumi.runs import TrainingRun, _smooth
from toxicai.lumi.families import family
root = Path.home() / "LumiAI/data/lumi"
run = TrainingRun.load(root / "runs", "20261015-085716-8c38cf")
exp = run.path / "export"
b = family("LumiChat").base("qwen2.5-1.5b")
L = run.data["losses"]
run.data["step"] = 120
metrics = {"sequences": 37, "method": "lora", "packing": True, "continued_from": "", "steps": 120,
           "final_loss": round(sum(L[-50:]) / len(L[-50:]), 5), "loss_curve": _smooth(L),
           "train_seconds": round(run.data.get("seconds") or 0, 1),
           "export_note": "adapter trained on Mac (MPS); merged + GGUF Q4_K_M on Grok Bot box (Mac disk full)"}
files = {"gguf": exp / "lumichat-q4_k_m.gguf", "adapter": exp / "adapter"}
mf = run.path / "data" / "dataset_manifest.jsonl"
if mf.exists(): files["dataset_manifest"] = mf
reg = Registry(root / "models")
mv = reg.register("LumiChat", base=b.key, base_repo=b.repo, method="lora", files=files,
                  dataset=run.data.get("dataset") or {}, metrics=metrics,
                  training={**run.data["config"], "run": run.id}, compute="local:Apple MPS + box export",
                  base_license=b.license, non_commercial=b.non_commercial, extra={"parent": ""}, activate=False)
run.data.update(status="done", result=mv.name, error="")
run.save()
print(mv.name, mv.path)
