#!/bin/sh
cd "$HOME/LumiAI/data/models/Qwen--Qwen2.5-1.5B-Instruct-GGUF" || exit 1
F=qwen2.5-1.5b-instruct-q4_k_m.gguf
U=https://huggingface.co/Qwen/Qwen2.5-1.5B-Instruct-GGUF/resolve/main/$F
for i in 1 2 3 4 5; do curl -sSL -C - -o $F.part "$U" && break; sleep 3; done
H=$(shasum -a 256 $F.part | cut -d' ' -f1)
E=6a1a2eb6d15622bf3c96857206351ba97e1af16c30d7a74ee38970e434e9407e
if [ "$H" = "$E" ]; then mv $F.part $F && date > .complete && echo "FIN sha ok"; else echo "SHA MISMATCH $H"; fi
