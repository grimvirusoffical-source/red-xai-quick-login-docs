#!/bin/zsh
# usage: deploy.sh <tgz> <name>   - safe hotfix: refuse if live/generating, backup, untar, single-backend restart
# In-app updates follow the same rules (docs/UPDATES.md, toxicai/updater).
set -e
TGZ=$1; NAME=$2; A=/Applications/LumiAI.app/Contents/Resources/backend/toxicai
L=$(curl -s 127.0.0.1:7860/api/vtuber/live | python3 -c "import sys,json;print(json.load(sys.stdin)['live'])")
P=$(curl -s 127.0.0.1:7860/api/vtuber/generations | python3 -c "import sys,json;print(len(json.load(sys.stdin).get('pending') or []))")
J=$(curl -s 127.0.0.1:7860/api/jobs | python3 -c "import sys,json;d=json.load(sys.stdin);d=d if isinstance(d,list) else d.get('jobs',[]);print(sum(1 for j in d if j.get('status') in ('queued','running') and j.get('id') != '$IGNORE_JOB' and 'download' not in str(j.get('title','')).lower()))")
echo "live=$L pending=$P jobs=$J"; [ "$L" = "False" ] && [ "$P" = "0" ] && [ "$J" = "0" ] || { echo "BUSY - not restarting"; exit 3; }
T=~/LumiAI/hotfix_backup/$(date +%Y%m%d_%H%M%S)_$NAME; mkdir -p $T
cd $A; tar -czf $T/before.tgz $(tar -tzf $TGZ | while read f; do [ -e "$f" ] && echo "$f"; done); tar -xzf $TGZ -C $A
find $A -name __pycache__ -type d -prune -exec rm -rf {} +
codesign --force --deep -s - /Applications/LumiAI.app 2>&1 | tail -1
osascript -e 'quit app "LumiAI"' || true; sleep 4
pkill -f "LumiAI.app/Contents" || true; pkill -f "toxicai --port 7860" || true; sleep 3
pkill -9 -f "toxicai --port 7860" || true; pkill -f "imageio_ffmpeg/binaries/ffmpeg" || true
U="$HOME/Library/Application Support/LumiAI"; for c in "Cache" "Code Cache" "Service Worker" "GPUCache"; do rm -rf "$U/$c"; done; echo "cleared Electron caches"
open -a LumiAI
for i in $(seq 1 30); do curl -s -m 2 127.0.0.1:7860/api/health >/dev/null && break; sleep 2; done
echo "backends: $(pgrep -f 'toxicai --port 7860' | wc -l | tr -d ' ')"
