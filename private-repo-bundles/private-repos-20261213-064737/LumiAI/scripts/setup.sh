#!/usr/bin/env bash
set -euo pipefail
ROOT="${1:-$HOME/LumiAI}"
APPDIR="$(cd "$(dirname "$0")/.." && pwd)"
RUNTIME="$ROOT/runtime"; VENV="$RUNTIME/venv"; DATA="$ROOT/data"; TOOLS="$APPDIR/tools"
mkdir -p "$RUNTIME" "$DATA" "$TOOLS"
export UV_CACHE_DIR="$RUNTIME/uv-cache" UV_PYTHON_INSTALL_DIR="$RUNTIME/python"
UV="$TOOLS/uv"
if [[ ! -x "$UV" ]]; then
  echo "Downloading uv..."
  curl -LsSf https://astral.sh/uv/install.sh | env UV_INSTALL_DIR="$TOOLS" sh
  UV="$TOOLS/uv"
fi
"$UV" python install 3.11
[[ -x "$VENV/bin/python" ]] || "$UV" venv --python 3.11 "$VENV"
PY="$VENV/bin/python"
INDEX=cpu
if command -v nvidia-smi >/dev/null; then
  CAP=$(nvidia-smi --query-gpu=compute_cap --format=csv,noheader | head -1)
  INDEX=$(python3 -c "print('cu128' if float('$CAP')>=12 else 'cu126')")
fi
"$UV" pip install --python "$PY" torch==2.7.1 torchvision==0.22.1 --index-url "https://download.pytorch.org/whl/$INDEX"
"$UV" pip install --python "$PY" -r "$APPDIR/requirements.txt"
echo "Done. PYTHONPATH=$APPDIR/backend $PY -m toxicai --home $DATA"
