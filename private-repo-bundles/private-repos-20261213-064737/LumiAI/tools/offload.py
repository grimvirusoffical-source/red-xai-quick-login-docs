"""Upload each local model to the bucket, verify size+sha256 per file, then remove the local copy (StorageTiers.offload_item)."""
import sys,json,time,shutil
sys.path.insert(0,"/Applications/LumiAI.app/Contents/Resources/backend")
from pathlib import Path
from toxicai.context import AppContext
from toxicai.storage.tiers import StorageTiers
data=Path.home()/"LumiAI/data"
t=StorageTiers(data,AppContext(data).cloud())
PINS={"base_models/0/tts","base_models/0/Qwen--Qwen2.5-7B-Instruct-GGUF","base_models/0/stt"}
t.set_config({"cloud_first":True,"connection":"gcs-4f77db"})
for p in PINS: t.pin(p,True)
log=open(Path.home()/"LumiAI/hotfix/tools/offload.log","a")
def L(*a):
    print(time.strftime("%H:%M:%S"),*a,file=log,flush=True)
free0=shutil.disk_usage(data).free; freed=0
for cat in ("base_models","runtime_cache"):
    for it in sorted(t.items(cat),key=lambda i:i["size"]):
        if not it["local"] or it["key"] in PINS or it["size"]==0: continue
        L("START",it["key"],round(it["size"]/1e9,2),"GB")
        try:
            t0=time.time(); t.offload_item(cat,it["key"]); freed+=it["size"]
            L("DONE",it["key"],f"{it['size']/1e6/max(1,time.time()-t0):.1f} MB/s","freed_total_GB",round(freed/1e9,2))
        except Exception as e:
            L("ERROR (local copy kept)",it["key"],type(e).__name__,str(e)[:200])
L("ALL DONE freed_GB",round(freed/1e9,2),"disk free delta GB",round((shutil.disk_usage(data).free-free0)/1e9,2))
