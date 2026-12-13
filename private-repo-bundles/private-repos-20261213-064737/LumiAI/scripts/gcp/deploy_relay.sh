#!/usr/bin/env bash
# Opt-in: deploy the Lumi AI relay to Cloud Run (scales to zero; normally inside the free tier).
# Needs: run.googleapis.com, artifactregistry.googleapis.com, cloudbuild.googleapis.com enabled and billing on.
# Run it yourself as the project owner. LumiAI never runs this for you.
set -euo pipefail
PROJECT="${PROJECT:-lumi-ai-reviews-c046c0}"
REGION="${REGION:-us-central1}"
BUCKET="${BUCKET:-lumi-ai-reviews-c046c0-lumi}"
TOKEN="${RELAY_TOKEN:-$(openssl rand -hex 24)}"
cd "$(dirname "$0")/../../cloud_relay"
gcloud run deploy lumi-relay --project "$PROJECT" --region "$REGION" --source . \
  --min-instances 0 --max-instances 1 --memory 256Mi --cpu 1 --allow-unauthenticated \
  --set-env-vars "BUCKET=$BUCKET,RELAY_TOKEN=$TOKEN"
echo "Relay token (paste into LumiAI → Storage → Cloud Run relay): $TOKEN"
