#!/usr/bin/env bash
# Public HTTPS smoke test for the Kamatera deploy. Creates NO accounts (every sign-up tried here is refused).
# Usage: smoke-test.sh [IP]   — with IP, curl pins the hostnames to it (--resolve) instead of using DNS.
set -u
IP=${1:-}
A=accounts.rottenapplestore.org; S=api.rottenapplestore.org
R=(); [ -n "$IP" ] && R=(--resolve "$A:443:$IP" --resolve "$S:443:$IP" --resolve "$A:80:$IP" --resolve "$S:80:$IP")
pass=0; fail=0
ok(){ echo "PASS  $1"; pass=$((pass+1)); }; bad(){ echo "FAIL  $1"; fail=$((fail+1)); }
j(){ curl -sS --max-time 20 "${R[@]}" "$@"; }
chk(){ # name expected_status url [curl args...]
  local n=$1 e=$2 u=$3; shift 3; local out code
  out=$(j -o /tmp/smoke.body -w '%{http_code}' "$@" "$u"); code=$out
  if [ "$code" = "$e" ]; then ok "$n ($code)"; else bad "$n (got $code, want $e): $(head -c 200 /tmp/smoke.body)"; fi
}
py(){ python3 -c "import json,sys; d=json.load(open('/tmp/smoke.body')); $1"; }

chk "accounts /healthz" 200 https://$A/healthz
chk "accounts OIDC discovery" 200 https://$A/.well-known/openid-configuration
py "assert d['issuer']=='https://$A', d['issuer']; print('      issuer', d['issuer']); print('      jwks_uri', d['jwks_uri'])" || bad "issuer value"
JW=$(py "print(d['jwks_uri'])")
chk "accounts JWKS" 200 "$JW"
py "k=d['keys']; assert k and all('d' not in x for x in k); print('      keys', [(x.get('kid'),x.get('kty'),x.get('alg')) for x in k])" || bad "JWKS has public keys only"
chk "accounts /v1/rules?app=rotten-apple" 200 "https://$A/v1/rules?app=rotten-apple"
py "print('      minAge', d.get('minAge'))"
# Under-13 sign-up: terms grant, then sign-up with a 10-year-old DOB → 403 under_min_age.
chk "accounts /v1/tos" 200 "https://$A/v1/tos?app=accounts"
V=$(py "print(d['version'])")
G=$(j -X POST -H 'Content-Type: application/json' -d "{\"app\":\"accounts\",\"version\":\"$V\"}" https://$A/v1/tos/read | python3 -c 'import json,sys;print(json.load(sys.stdin)["grant"])')
j -o /dev/null -X POST -H 'Content-Type: application/json' -d "{\"grant\":\"$G\"}" https://$A/v1/tos/agree
DOB=$(date -u -d '10 years ago' +%m/%d/%Y)
chk "accounts sign-up refused for under-13 DOB $DOB" 403 https://$A/v1/signup -X POST -H 'Content-Type: application/json' \
  -d "{\"app\":\"accounts\",\"username\":\"smoke_kid_test\",\"password\":\"Smoke-Test-9x!q\",\"passwordConfirm\":\"Smoke-Test-9x!q\",\"email\":\"smoke-kid@infected-nation.com\",\"emailConfirm\":\"smoke-kid@infected-nation.com\",\"dob\":\"$DOB\",\"tosGrant\":\"$G\",\"twoFactor\":\"app\",\"acknowledgeFalseInfo\":true}"
py "assert d['error']=='under_min_age', d; print('      error', d['error'])" || bad "under_min_age code"
# Phone 2FA without a Twilio sender → refused cleanly, nothing created.
G=$(j -X POST -H 'Content-Type: application/json' -d "{\"app\":\"accounts\",\"version\":\"$V\"}" https://$A/v1/tos/read | python3 -c 'import json,sys;print(json.load(sys.stdin)["grant"])')
j -o /dev/null -X POST -H 'Content-Type: application/json' -d "{\"grant\":\"$G\"}" https://$A/v1/tos/agree
chk "accounts phone-2FA sign-up refused (no Twilio sender)" 503 https://$A/v1/signup -X POST -H 'Content-Type: application/json' \
  -d "{\"app\":\"accounts\",\"username\":\"smoke_phone_test\",\"password\":\"Smoke-Test-9x!q\",\"passwordConfirm\":\"Smoke-Test-9x!q\",\"email\":\"smoke-phone@infected-nation.com\",\"emailConfirm\":\"smoke-phone@infected-nation.com\",\"dob\":\"01/01/1990\",\"tosGrant\":\"$G\",\"twoFactor\":\"phone\",\"phone\":\"+15555550123\",\"acknowledgeFalseInfo\":true}"
py "assert d['error']=='sms_unavailable', d; print('      error', d['error'])" || bad "sms_unavailable code"

chk "store API /healthz" 200 https://$S/healthz
chk "store API /v1/config" 200 https://$S/v1/config
py "print('      storeURL', d.get('storeURL'), 'apiURL', d.get('apiURL'))"
chk "store /v1/billing/plans (not on sale)" 200 https://$S/v1/billing/plans
py "print('      plans', json.dumps(d)[:300])"
chk "store /v1/legal" 200 https://$S/v1/legal
T=$(py "x=d if isinstance(d,list) else d.get('documents',d.get('docs',[])); print(next((i.get('version','') for i in x if 'term' in (i.get('id','')+i.get('kind','')).lower()),''))" 2>/dev/null)
BD=$(date -u -d '10 years ago' +%Y-%m-%d)
chk "store sign-up refused for under-13 DOB $BD" 403 https://$S/v1/signup -X POST -H 'Content-Type: application/json' \
  -d "{\"email\":\"smoke-kid@infected-nation.com\",\"password\":\"Smoke-Test-9x!q\",\"birthDate\":\"$BD\",\"acceptTerms\":\"$T\"}"
py "print('      error', d.get('error'))"
chk "http → https redirect (api)" 308 http://$S/healthz
chk "http → https redirect (accounts)" 308 http://$A/healthz
for h in $A $S; do
  echo | openssl s_client -connect "${IP:-$h}:443" -servername $h 2>/dev/null | openssl x509 -noout -issuer -subject -enddate -ext subjectAltName 2>/dev/null | tr '\n' ' ' | sed "s/^/      $h: /"; echo
  echo | openssl s_client -connect "${IP:-$h}:443" -servername $h -verify_return_error 2>&1 | grep -q 'Verify return code: 0 (ok)' && ok "TLS chain verifies for $h" || bad "TLS verify $h"
done
echo "passed=$pass failed=$fail"
