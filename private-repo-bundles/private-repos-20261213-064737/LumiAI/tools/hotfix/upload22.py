import sys
sys.path.insert(0,"/Applications/LumiAI.app/Contents/Resources/backend")
from pathlib import Path
from toxicai.context import AppContext
from toxicai.storage.tiers import StorageTiers
data=Path.home()/"LumiAI/data"
t=StorageTiers(data,AppContext(data).cloud())
its=[i for i in t.items("lumi_models") if "LumiChat" in i["key"]]
print([i["key"] for i in its], flush=True)
for i in its:
    r=t.upload_item("lumi_models",i["key"])
    for f in r["files"]: print("UPLOADED", f["key"], f["size"], f["sha256"][:12], flush=True)
print("ALLDONE")
