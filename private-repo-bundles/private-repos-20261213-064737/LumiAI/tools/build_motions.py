import sys, json, time
sys.path.insert(0, sys.argv[1])
import mocap_mac as M
from pathlib import Path
d = M.parse_index(open(Path.home() / "LumiAI/hotfix/cmu_all.html", encoding="latin-1").read())
print("trials described", len(d))
t = time.time()
idx = M.build_library(Path.home() / "LumiAI/data/dataset/mocap_cmu/allasfamc.zip", d, Path.home() / "LumiAI/data/vtuber/motions",
                      progress=lambda i, n: print(f"{i}/{n}", flush=True) if i % 20 == 0 else None)
from collections import Counter
print("clips", len(idx["clips"]), "secs", round(time.time() - t, 1))
print("by mood", Counter(m for c in idx["clips"] for m in c["mood"]))
print("by tag", Counter(m for c in idx["clips"] for m in c["tags"]))
