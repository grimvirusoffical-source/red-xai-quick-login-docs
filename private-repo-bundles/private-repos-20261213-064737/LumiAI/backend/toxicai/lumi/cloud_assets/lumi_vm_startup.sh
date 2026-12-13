#!/bin/bash
# LumiChat-v2 post-process VM bootstrap (Compute Engine startup-script). Runs once; the VM deletes itself at the end.
exec > /var/log/lumi_post.log 2>&1
set -x
MD=http://metadata.google.internal/computeMetadata/v1/instance/attributes
get() { curl -s -H "Metadata-Flavor: Google" "$MD/$1"; }
export CLOUDSDK_PYTHON=/usr/bin/python3
export BUCKET=$(get lumi-bucket) RUN=$(get lumi-run) CKPT=$(get lumi-ckpt) NO_SHUTDOWN=1
[ -f /work/.started ] && exit 0
mkdir -p /work && touch /work/.started && cd /work
up() { gsutil -q cp /var/log/lumi_post.log gs://$BUCKET/models/lumi/v2/$RUN/vm.log || true; }
apt-get update -qq && apt-get install -y -qq git cmake build-essential python3-venv python3-pip curl >/dev/null
python3 -m venv /work/venv && . /work/venv/bin/activate
pip -q install --upgrade pip
pip -q install torch --index-url https://download.pytorch.org/whl/cpu
pip -q install "transformers>=4.51" huggingface_hub sentencepiece protobuf numpy safetensors jinja2
gsutil -q cp gs://$BUCKET/models/lumi/vertex/lumi_postprocess.py /work/
git clone -q --depth 1 https://github.com/ggml-org/llama.cpp /work/llama.cpp
pip -q install -r /work/llama.cpp/requirements/requirements-convert_hf_to_gguf.txt --extra-index-url https://download.pytorch.org/whl/cpu || true
pip -q install /work/llama.cpp/gguf-py
up
python3 /work/lumi_postprocess.py
up
ZONE=$(curl -s -H "Metadata-Flavor: Google" http://metadata.google.internal/computeMetadata/v1/instance/zone | awk -F/ '{print $NF}')
gcloud compute instances delete "$(hostname)" --zone "$ZONE" -q || shutdown -h now
