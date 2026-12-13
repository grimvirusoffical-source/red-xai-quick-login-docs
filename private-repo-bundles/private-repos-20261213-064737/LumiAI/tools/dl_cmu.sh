#!/bin/zsh
D=~/LumiAI/data/dataset/mocap_cmu
cd $D
if [ ! -f .complete ]; then
  curl -sS -L -C - --retry 5 -o allasfamc.zip.part http://mocap.cs.cmu.edu/allasfamc.zip && mv allasfamc.zip.part allasfamc.zip && unzip -tq allasfamc.zip && echo "CMU Graphics Lab Motion Capture Database http://mocap.cs.cmu.edu - free for all uses (copy/modify/redistribute without permission). Acknowledgment: The data used in this project was obtained from mocap.cs.cmu.edu. The database was created with funding from NSF EIA-0196217." > LICENSE.txt && date > .complete
fi
echo "$(date) done $(ls -la $D)" >> ~/LumiAI/hotfix/dl_cmu.log
launchctl remove lumi.dlcmu
