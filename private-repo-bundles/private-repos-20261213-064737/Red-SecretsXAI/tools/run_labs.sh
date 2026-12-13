#!/usr/bin/env bash
# Re-run Phase C damage + failure labs against the current image/core drop.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
export PYTHONPATH="${ROOT}${PYTHONPATH:+:$PYTHONPATH}"
if [[ -f .venv-test/bin/activate ]]; then
  # shellcheck disable=SC1091
  source .venv-test/bin/activate
elif [[ -f .venv/bin/activate ]]; then
  # shellcheck disable=SC1091
  source .venv/bin/activate
fi
SEED="${LAB_SEED:-20261019}"
echo "== failure lab =="
python labs/failure/run_failure_lab.py
echo "== damage lab (seed=$SEED) =="
python labs/damage/run_damage_lab.py --seed "$SEED"
echo "== perf dashboard (optional quick) =="
python labs/perf/run_perf_dashboard.py
echo "labs OK"
