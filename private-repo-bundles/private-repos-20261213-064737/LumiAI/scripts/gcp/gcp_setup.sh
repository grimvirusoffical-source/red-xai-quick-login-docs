#!/usr/bin/env bash
# LumiAI Google Cloud setup. Run AFTER:
#   gcloud auth login
#   gcloud auth application-default login
set -euo pipefail
PROJECT="${PROJECT:-lumi-ai-reviews-c046c0}"
BUCKET="${BUCKET:-lumi-ai-reviews-c046c0-lumi}"
LOCATION="${LOCATION:-us-central1}"
SA_NAME="lumiai-storage"
SA="$SA_NAME@$PROJECT.iam.gserviceaccount.com"
LUMI="${LUMI:-http://127.0.0.1:7860}"
export PATH="$HOME/google-cloud-sdk/bin:$PATH"
export CLOUDSDK_CORE_DISABLE_PROMPTS=1

# Optional: ./gcp_setup.sh --youtube-client ~/Downloads/client_secret_XXXX.json  (imports the Desktop OAuth JSON only)
if [[ "${1:-}" == "--youtube-client" ]]; then
  f="${2:?path to the downloaded client JSON}"
  curl -fsS -X POST --data-binary @"$f" -H 'Content-Type: application/json' "$LUMI/api/vtuber/youtube/client" && echo
  echo "Imported. In LumiAI open Reviews -> press Connect YouTube."; exit 0
fi

say(){ printf '\n\033[1;35m==> %s\033[0m\n' "$*"; }
gcloud auth list --filter=status:ACTIVE --format='value(account)' | grep -q . || { echo "Run: gcloud auth login   first"; exit 1; }

say "Project $PROJECT"
gcloud config set project "$PROJECT" >/dev/null
gcloud auth application-default set-quota-project "$PROJECT" >/dev/null 2>&1 || true

say "Enabling APIs (YouTube Data, Cloud Storage, IAM Credentials, IAM)"
gcloud services enable youtube.googleapis.com storage.googleapis.com iamcredentials.googleapis.com iam.googleapis.com

say "Bucket gs://$BUCKET"
if gcloud storage buckets describe "gs://$BUCKET" >/dev/null 2>&1; then
  echo "reusing existing bucket"
else
  gcloud storage buckets create "gs://$BUCKET" --location="$LOCATION" --uniform-bucket-level-access --public-access-prevention
fi

say "Folders models/ voices/ reviews/ datasets/"
TMP=$(mktemp -d); : > "$TMP/.keep"
for d in models voices reviews datasets; do gcloud storage cp "$TMP/.keep" "gs://$BUCKET/$d/.keep" >/dev/null; echo "  gs://$BUCKET/$d/"; done
rm -rf "$TMP"

say "Service account for unattended sync ($SA)"
gcloud iam service-accounts describe "$SA" >/dev/null 2>&1 || \
  gcloud iam service-accounts create "$SA_NAME" --display-name="LumiAI storage sync"
gcloud storage buckets add-iam-policy-binding "gs://$BUCKET" --member="serviceAccount:$SA" --role=roles/storage.objectAdmin >/dev/null
KEY=$(mktemp); chmod 600 "$KEY"
gcloud iam service-accounts keys create "$KEY" --iam-account="$SA" >/dev/null

say "Saving the GCS connection into LumiAI (key goes to the macOS Keychain, never to JSON)"
curl -fsS "$LUMI/api/health" >/dev/null || { rm -f "$KEY"; echo "LumiAI isn't running. Open it and re-run this script."; exit 1; }
KEY="$KEY" PROJECT="$PROJECT" BUCKET="$BUCKET" LUMI="$LUMI" python3 - <<'PY'
import json, os, urllib.request
key = open(os.environ["KEY"]).read()
lumi = os.environ["LUMI"]; bucket = os.environ["BUCKET"]
conns = json.load(urllib.request.urlopen(lumi + "/api/cloud/connections"))
conns = conns.get("connections", conns) if isinstance(conns, dict) else conns
existing = next((c for c in (conns.values() if isinstance(conns, dict) else conns)
                 if c.get("provider") == "gcs" and c.get("fields", {}).get("bucket") == bucket), None)
body = {"provider": "gcs", "mode": "manual", "label": f"GCS {bucket}",
        "values": {"bucket": bucket, "service_account_json": key}, "test": True}
if existing:
    req = urllib.request.Request(f"{lumi}/api/cloud/connections/{existing['id']}", json.dumps(body).encode(),
                                 {"Content-Type": "application/json"}, method="PUT")
else:
    req = urllib.request.Request(lumi + "/api/cloud/connections", json.dumps(body).encode(),
                                 {"Content-Type": "application/json"}, method="POST")
c = json.load(urllib.request.urlopen(req))
print("  connection", c.get("id"), "test:", c.get("last_test"))
PY
rm -f "$KEY"

cat <<TXT

$(printf '\033[1;35m==> YouTube sign-in key (Google does not allow creating this from the command line)\033[0m')
1. Consent screen (choose External, add yourself as a Test user, add scope youtube.upload + youtube):
   https://console.cloud.google.com/auth/overview?project=$PROJECT
2. Create the client: Application type = "Desktop app", name "LumiAI", then DOWNLOAD JSON:
   https://console.cloud.google.com/auth/clients/create?project=$PROJECT
3. Import it:  ~/LumiAI/gcp_setup.sh --youtube-client ~/Downloads/client_secret_*.json
   (or in LumiAI: Reviews -> "Set up the Google OAuth client (once)" -> paste JSON -> Save client)
   then press "Connect YouTube" in Reviews. Redirect is a 127.0.0.1 loopback; nothing else to configure.

Bucket ready: https://console.cloud.google.com/storage/browser/$BUCKET?project=$PROJECT
TXT
