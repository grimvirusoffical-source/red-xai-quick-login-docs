#!/usr/bin/env bash
# Secret scan for the repo (no gitleaks dependency). Scans tracked and untracked-but-not-ignored files.
# 1. Known credential shapes (RedX keys, GitHub tokens, private keys, Red-XAI client secrets, Twilio, AWS, Slack, Stripe).
# 2. The literal values of secret env vars, when set in this shell (SUPPORT_EMAIL_PASSWORD, REDXAI_REDX_KEY,
#    INFECTEDNATION_GH_TOKEN, DIDIT_API_KEY, DIDIT_WEBHOOK_SECRET, TWILIO_AUTH_TOKEN, REDXAI_DATA_KEY).
# Matches are reported by file and line number only; the matched text is never printed.
set -euo pipefail
cd "$(dirname "$0")/.."

mapfile -d '' files < <(git ls-files -z --cached --others --exclude-standard)
patterns=(
  'rx_live_[A-Za-z0-9_-]{16,}'
  'gh[pousr]_[A-Za-z0-9]{30,}'
  'github_pat_[A-Za-z0-9_]{40,}'
  '-----BEGIN ([A-Z]+ )?PRIVATE KEY-----'
  'rxa_cs_[A-Za-z0-9_-]{30,}'
  'rxa_(s|r|t|h|e|c)_[A-Za-z0-9_-]{40,}'
  'AKIA[0-9A-Z]{16}'
  'xox[abpr]-[A-Za-z0-9-]{10,}'
  'sk_live_[A-Za-z0-9]{20,}'
  'SK[0-9a-fA-F]{32}'
  '(SUPPORT_EMAIL_PASSWORD|REDXAI_REDX_KEY|INFECTEDNATION_GH_TOKEN|DIDIT_API_KEY|TWILIO_AUTH_TOKEN|REDXAI_DATA_KEY)=[^[:space:]$"<{]{6,}'
)
fail=0
for f in "${files[@]}"; do
  [ -f "$f" ] || continue
  case "$f" in scripts/secret-scan.sh) continue ;; esac
  for p in "${patterns[@]}"; do
    if lines=$(grep -nEI -- "$p" "$f" 2>/dev/null | cut -d: -f1 | tr '\n' ' '); [ -n "$lines" ]; then
      echo "secret-scan: possible credential in $f (lines: $lines)"
      fail=1
    fi
  done
done
for v in SUPPORT_EMAIL_PASSWORD REDXAI_REDX_KEY INFECTEDNATION_GH_TOKEN DIDIT_API_KEY DIDIT_WEBHOOK_SECRET TWILIO_AUTH_TOKEN REDXAI_DATA_KEY; do
  val="${!v:-}"
  [ "${#val}" -ge 6 ] || continue
  for f in "${files[@]}"; do
    [ -f "$f" ] || continue
    if grep -qF -- "$val" "$f" 2>/dev/null; then
      echo "secret-scan: the value of \$$v appears in $f"
      fail=1
    fi
  done
done
# Also scan the git history for credential shapes (commit contents only, values never printed).
if git rev-parse --verify HEAD >/dev/null 2>&1; then
  for p in "${patterns[@]}"; do
    if git log -p --all -G"$p" --format='%h' -- . ':!scripts/secret-scan.sh' 2>/dev/null | grep -qE '^[0-9a-f]{7,}$'; then
      echo "secret-scan: a credential-shaped string exists in git history (pattern #$(printf '%s\n' "${patterns[@]}" | grep -nxF -- "$p" | cut -d: -f1))"
      fail=1
    fi
  done
fi
if [ "$fail" = 0 ]; then echo "secret-scan: clean (${#files[@]} files)"; fi
exit "$fail"
