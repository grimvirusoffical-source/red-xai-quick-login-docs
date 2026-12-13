"""Opt-in Google Cloud features for Lumi AI. Everything is OFF by default and nothing here creates billable
resources unless grim turns a feature on and presses its button.

Credentials: these features use Application Default Credentials (`gcloud auth application-default login`
as the project owner). They never use the storage service-account key: that key is for the bucket only.
"""
from __future__ import annotations

import json
import time
from pathlib import Path

PROJECT = "lumi-ai-reviews-c046c0"

FEATURES = {
    "vertex_training": {
        "label": "Cloud GPU fine-tunes (Vertex AI custom training)",
        "what": "Sends a LoRA / QLoRA training run to a cloud L4 GPU, watches it, and downloads the new Lumi version.",
        "cost": "Pay per minute while a job runs: about $0.85/h for g2-standard-8 + 1× L4 in us-central1, plus a "
                "Vertex management fee and the disk. A typical 1–2 h LoRA ≈ $1–3. Spot (preemptible) ≈ $0.49/h. "
                "Nothing is billed when no job is running.",
        "apis": ["aiplatform.googleapis.com", "storage.googleapis.com"],
        "settings": {"region": "us-central1", "machine": "g2-standard-8", "gpu": "NVIDIA_L4", "spot": True,
                     "image": "us-docker.pkg.dev/vertex-ai/training/pytorch-gpu.2-4.py310:latest",
                     "max_hours": 3},
    },
    "gemini_chat": {
        "label": "Gemini as an optional chat brain (Vertex AI)",
        "what": "Lumi can answer with Gemini instead of the local Qwen model (local stays the default).",
        "cost": "gemini-3-flash-preview: $0.50 per 1M input tokens, $3.00 per 1M output. A 2-hour stream with "
                "~600 replies is roughly $0.20–0.60. gemini-2.5-flash ($0.30/$2.50) retires Oct 20, 2026.",
        "apis": ["aiplatform.googleapis.com"],
        "settings": {"region": "global", "model": "gemini-3-flash-preview", "monthly_budget_usd": 5},
    },
    "speech_to_text": {
        "label": "Cloud Speech-to-Text for your mic / co-host voice",
        "what": "Transcribes your voice with Google instead of the local Whisper model.",
        "cost": "First 60 min/month free, then about $0.016 per minute (≈ $0.96/h of talking).",
        "apis": ["speech.googleapis.com"],
        "settings": {"language": "en-US", "model": "latest_long"},
    },
    "memory_firestore": {
        "label": "Lumi's memory in Firestore (or a GCS snapshot)",
        "what": "Keeps her learned-memory records in Firestore so another computer can use them. The free option is a "
                "SQLite snapshot in your bucket (Data & Cloud → Sync → Vectors), which already works.",
        "cost": "Firestore free tier: 1 GiB stored, 50k reads + 20k writes per day. Lumi's memory is far below that, "
                "so normally $0. GCS snapshot: about $0.02 per GB-month.",
        "apis": ["firestore.googleapis.com"],
        "settings": {"database": "(default)"},
    },
    "cloud_run_relay": {
        "label": "Always-on relay on Cloud Run",
        "what": "A tiny always-reachable endpoint for Twitch/YouTube webhooks and phone access while your Mac sleeps; "
                "it queues events in your bucket and your Mac picks them up. Deploy script: scripts/gcp/deploy_relay.sh.",
        "cost": "Scales to zero. Free tier covers 2M requests + 180k vCPU-seconds/month, so a webhook relay is "
                "normally $0. Keeping 1 instance always warm would be ≈ $10–15/month (left off).",
        "apis": ["run.googleapis.com", "artifactregistry.googleapis.com", "cloudbuild.googleapis.com"],
        "settings": {"region": "us-central1", "min_instances": 0},
    },
    "cloud_scheduler": {
        "label": "Scheduled reviews / uploads (Cloud Scheduler)",
        "what": "Fires scheduled review or upload jobs through the Cloud Run relay, even when the app is closed.",
        "cost": "3 jobs free per billing account, then $0.10 per job per month. Needs the relay above.",
        "apis": ["cloudscheduler.googleapis.com"],
        "settings": {"timezone": "America/New_York", "jobs": []},
    },
}


class FeatureStore:
    def __init__(self, data_root: Path):
        self.file = Path(data_root) / "lumi" / "gcp_features.json"
        self.file.parent.mkdir(parents=True, exist_ok=True)

    def _read(self) -> dict:
        return json.loads(self.file.read_text("utf-8")) if self.file.exists() else {}

    def state(self) -> dict:
        d = self._read()
        out = {"project": d.get("project") or PROJECT, "features": {}}
        for k, f in FEATURES.items():
            cur = (d.get("features") or {}).get(k) or {}
            out["features"][k] = {"enabled": bool(cur.get("enabled", False)),
                                  "settings": {**f["settings"], **(cur.get("settings") or {})}}
        return out

    def describe(self) -> dict:
        st = self.state()
        return {"project": st["project"], "features": [
            {"key": k, **{x: f[x] for x in ("label", "what", "cost", "apis")}, **st["features"][k]}
            for k, f in FEATURES.items()],
            "credentials": "Application Default Credentials (gcloud auth application-default login). "
                           "The bucket's service-account key is never used for these."}

    def update(self, patch: dict) -> dict:
        d = self._read()
        if patch.get("project"):
            d["project"] = str(patch["project"])
        feats = d.setdefault("features", {})
        for k, v in (patch.get("features") or {}).items():
            if k not in FEATURES:
                raise ValueError(f"unknown feature {k}")
            cur = feats.setdefault(k, {})
            if "enabled" in v:
                cur["enabled"] = bool(v["enabled"])
            if "settings" in v:
                allowed = FEATURES[k]["settings"].keys()
                cur.setdefault("settings", {}).update({s: x for s, x in v["settings"].items() if s in allowed})
        tmp = self.file.with_suffix(".tmp")
        tmp.write_text(json.dumps(d, indent=2), "utf-8")
        tmp.replace(self.file)
        return self.describe()

    def require(self, key: str) -> dict:
        st = self.state()["features"][key]
        if not st["enabled"]:
            raise PermissionError(f"{FEATURES[key]['label']} is off. Turn it on in Settings → Google Cloud first.")
        return st["settings"]

    @property
    def project(self) -> str:
        return self.state()["project"]


# ------------------------------------------------------------------ credentials (ADC, never the storage SA key)
def adc_token() -> str:
    try:
        import google.auth
        from google.auth.transport.requests import Request
    except ImportError as e:
        raise RuntimeError("needs google-auth (pip install google-auth)") from e
    cred, _ = google.auth.default(scopes=["https://www.googleapis.com/auth/cloud-platform"])
    if getattr(cred, "service_account_email", None) and "lumiai-storage" in str(cred.service_account_email):
        raise RuntimeError("refusing to use the storage-only service account for cloud features")
    cred.refresh(Request())
    return cred.token


def _session(session=None):
    if session:
        return session
    import requests
    return requests.Session()


# ------------------------------------------------------------------ Vertex AI custom training
def vertex_job_spec(name: str, settings: dict, data_uri: str, out_uri: str, args: list[str]) -> dict:
    """CustomJob body: one worker on an L4, reading the dataset zip from GCS and writing the adapter to out_uri."""
    spec = {
        "displayName": name[:120],
        "jobSpec": {
            "workerPoolSpecs": [{
                "machineSpec": {"machineType": settings["machine"], "acceleratorType": settings["gpu"],
                                "acceleratorCount": 1},
                "replicaCount": "1",
                "diskSpec": {"bootDiskType": "pd-ssd", "bootDiskSizeGb": 100},
                "containerSpec": {"imageUri": settings["image"],
                                  # Vertex mounts the bucket at /gcs/<bucket>; the app uploads the trainer there first
                                  "command": ["bash", "-lc", "pip install -q peft accelerate transformers datasets "
                                              "bitsandbytes && python \"$0\" \"$@\"", settings.get(
                                                  "trainer", "/gcs/BUCKET/models/lumi/vertex/lumi_cloud_train.py")],
                                  "args": ["--data", data_uri, "--out", out_uri, *args]},
            }],
            "baseOutputDirectory": {"outputUriPrefix": out_uri},
            "scheduling": {"timeout": f"{int(settings.get('max_hours', 3)) * 3600}s",
                           **({"strategy": "SPOT"} if settings.get("spot") else {})},
        },
    }
    return spec


class VertexTraining:
    def __init__(self, store: FeatureStore, token=adc_token, session=None):
        self.store, self.token, self.s = store, token, _session(session)

    def _base(self, region):
        return f"https://{region}-aiplatform.googleapis.com/v1/projects/{self.store.project}/locations/{region}"

    def submit(self, name: str, data_uri: str, out_uri: str, args: list[str]) -> dict:
        st = self.store.require("vertex_training")
        r = self.s.post(f"{self._base(st['region'])}/customJobs", json=vertex_job_spec(name, st, data_uri, out_uri, args),
                        headers={"Authorization": f"Bearer {self.token()}"}, timeout=60)
        r.raise_for_status()
        return r.json()

    def status(self, job_name: str) -> dict:
        st = self.store.require("vertex_training")
        r = self.s.get(f"https://{st['region']}-aiplatform.googleapis.com/v1/{job_name}",
                       headers={"Authorization": f"Bearer {self.token()}"}, timeout=60)
        r.raise_for_status()
        j = r.json()
        return {"name": j.get("name"), "state": j.get("state"), "error": j.get("error"),
                "start": j.get("startTime"), "end": j.get("endTime")}

    def cancel(self, job_name: str) -> None:
        st = self.store.require("vertex_training")
        self.s.post(f"https://{st['region']}-aiplatform.googleapis.com/v1/{job_name}:cancel",
                    headers={"Authorization": f"Bearer {self.token()}"}, timeout=60).raise_for_status()

    def wait(self, job_name: str, poll=30, on=None, timeout_h=6) -> dict:
        end = time.time() + timeout_h * 3600
        while time.time() < end:
            s = self.status(job_name)
            if on:
                on(s)
            if s["state"] in ("JOB_STATE_SUCCEEDED", "JOB_STATE_FAILED", "JOB_STATE_CANCELLED", "JOB_STATE_EXPIRED"):
                return s
            time.sleep(poll)
        raise TimeoutError(job_name)


# ------------------------------------------------------------------ Gemini chat backend
def gemini_chat(store: FeatureStore, messages: list[dict], system: str = "", token=adc_token, session=None) -> str:
    st = store.require("gemini_chat")
    region = st["region"]
    host = "aiplatform.googleapis.com" if region == "global" else f"{region}-aiplatform.googleapis.com"
    url = (f"https://{host}/v1/projects/{store.project}/locations/{region}/publishers/google/models/"
           f"{st['model']}:generateContent")
    body = {"contents": [{"role": "model" if m["role"] == "assistant" else "user", "parts": [{"text": m["content"]}]}
                         for m in messages if m.get("role") != "system"]}
    if system:
        body["systemInstruction"] = {"parts": [{"text": system}]}
    r = _session(session).post(url, json=body, headers={"Authorization": f"Bearer {token()}"}, timeout=120)
    r.raise_for_status()
    c = (r.json().get("candidates") or [{}])[0]
    return "".join(p.get("text", "") for p in (c.get("content") or {}).get("parts", []))


# ------------------------------------------------------------------ Speech-to-Text
def transcribe(store: FeatureStore, wav_bytes: bytes, token=adc_token, session=None, rate=16000) -> str:
    import base64
    st = store.require("speech_to_text")
    body = {"config": {"languageCode": st["language"], "model": st["model"], "encoding": "LINEAR16",
                       "sampleRateHertz": rate, "enableAutomaticPunctuation": True},
            "audio": {"content": base64.b64encode(wav_bytes).decode()}}
    r = _session(session).post("https://speech.googleapis.com/v1/speech:recognize", json=body,
                               headers={"Authorization": f"Bearer {token()}",
                                        "X-Goog-User-Project": store.project}, timeout=120)
    r.raise_for_status()
    return " ".join(a["alternatives"][0]["transcript"] for a in r.json().get("results", []) if a.get("alternatives"))


# ------------------------------------------------------------------ Cloud Scheduler (via relay)
def scheduler_job(store: FeatureStore, name: str, cron: str, relay_url: str, action: dict, relay_token: str) -> dict:
    st = store.require("cloud_scheduler")
    store.require("cloud_run_relay")
    return {"name": f"projects/{store.project}/locations/us-central1/jobs/{name}", "schedule": cron,
            "timeZone": st["timezone"],
            "httpTarget": {"uri": relay_url.rstrip("/") + "/schedule", "httpMethod": "POST",
                           "body": __import__("base64").b64encode(json.dumps(action).encode()).decode(),
                           "headers": {"Content-Type": "application/json", "X-Lumi-Relay-Token": relay_token}}}
