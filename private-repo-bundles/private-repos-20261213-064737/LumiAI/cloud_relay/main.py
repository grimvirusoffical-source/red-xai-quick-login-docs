"""Lumi AI relay for Cloud Run (opt-in). Receives webhooks / scheduled actions while the Mac is off and queues
them as JSON objects under gs://$BUCKET/queue/. LumiAI on the Mac pulls the queue when it starts.
Auth: every request (webhooks and Cloud Scheduler jobs) must carry X-Lumi-Relay-Token, set at deploy time."""
import json
import os
import time
import uuid

from fastapi import FastAPI, HTTPException, Request
from google.cloud import storage

app = FastAPI()
BUCKET = os.environ["BUCKET"]
TOKEN = os.environ.get("RELAY_TOKEN", "")


def _auth(req: Request):
    if req.headers.get("x-lumi-relay-token") == TOKEN and TOKEN:
        return
    raise HTTPException(401, "unauthorised")


@app.get("/healthz")
def health():
    return {"ok": True}


@app.post("/{kind}")
async def enqueue(kind: str, request: Request):
    _auth(request)
    if kind not in ("schedule", "twitch", "youtube", "event"):
        raise HTTPException(404, "unknown kind")
    body = await request.body()
    name = f"queue/{kind}/{int(time.time())}-{uuid.uuid4().hex[:8]}.json"
    storage.Client().bucket(BUCKET).blob(name).upload_from_string(
        json.dumps({"kind": kind, "at": time.time(), "body": body.decode("utf-8", "replace")[:100000]}),
        content_type="application/json")
    return {"queued": name}
