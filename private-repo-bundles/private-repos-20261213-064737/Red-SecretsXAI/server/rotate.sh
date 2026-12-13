#!/bin/bash
# Cron entrypoint: rotate the server key. Keep all previous versions.
set -euo pipefail
export RSX_KEYDIR="${RSX_KEYDIR:-/opt/rsx-keyd/keys}"
export RSX_LOGFILE="${RSX_LOGFILE:-/var/log/rsx-keyd/audit.log}"
/opt/rsx-keyd/bin/rsx_keyd.py rotate >>"$RSX_LOGFILE" 2>&1
