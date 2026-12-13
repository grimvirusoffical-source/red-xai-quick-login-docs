# Storage tiers and Google Cloud features (LumiAI 0.3.x)

## Your data is never touched by updates
Everything you download or create lives in `~/LumiAI` (`models/`… are under `~/LumiAI/data`, the Python runtime
under `~/LumiAI/runtime`). The app bundle (`/Applications/LumiAI.app`) holds only code, so replacing it, re-running
the installer or a hotfix never deletes or rewrites that folder. The desktop shell refuses to start if the data
folder were ever inside the bundle.

Setup reuses what is already there:
* the Python venv and PyTorch are kept when their versions match (no 0.5–3 GB re-download);
* model files already on disk are checked by size and the Hub's SHA-256 (hashes are cached in `.verified.json`)
  and reused instead of downloaded again; partial `.part` files resume with HTTP Range;
* a model you offloaded to the cloud is restored from your bucket instead of Hugging Face.

## Storage page (Local / Cloud / Both)
| Category | Local folders (under `~/LumiAI/data`) | Bucket prefix |
|---|---|---|
| Base models | `models/` | `models/base/` |
| Lumi model versions | `lumi/models/`, `loras/` | `models/lumi/` |
| Datasets & crawls | `dataset/`, `hunt/`, `lumi/datasets/`, `vtuber/learning/` | `datasets/` |
| Voices | `vtuber/voices/` | `voices/` |
| Looks / VRM | `vtuber/library/` | `looks/` |
| Reviews & videos | `vtuber/reviews/`, `outputs/` | `reviews/` |
| Runtime cache | `../runtime/uv-cache/` | `cache/` |

* **Local** – never uploaded. **Both** – kept locally and backed up. **Cloud** – lives in the bucket.
* **Local cap (GB)** – when a Both/Cloud category is over its cap, the least-recently-used items are offloaded
  (uploaded, verified, then removed locally; a `NAME.lumi-offloaded.json` stub marks them).
* Uploads use GCS resumable sessions (8 MiB chunks, resumed after a crash), every object carries its SHA-256 in
  metadata and is skipped when the bucket already has the same content, so nothing is stored twice.
* Restores resume with HTTP Range and are verified by SHA-256 before they replace anything.
* Looks restore automatically when Lumi needs them; base models restore when you press Download.
* Buttons: **Offload now** (all categories), per-row **Offload** / **Restore**, and a usage bar.
* Config: `data/lumi/storage.json`; manifest: `data/lumi/offload.json`.

Storage uses the bucket connection from Data & Cloud (service account `lumiai-storage`, bucket-only roles).

## Google Cloud features (all OFF by default)
None of these is turned on, and LumiAI never enables APIs or creates billable resources by itself. They use your
own login via Application Default Credentials (`gcloud auth application-default login`), never the storage key.

| Feature | APIs to enable | Cost (Oct 2026 list prices) |
|---|---|---|
| Vertex AI custom training (LoRA/QLoRA on an L4) | `aiplatform`, `storage` | ≈ $0.85/h g2-standard-8 + L4 (us-central1) + Vertex fee; Spot ≈ $0.49/h; 1–2 h LoRA ≈ $1–3 |
| Gemini chat backend (`gemini-3-flash-preview`) | `aiplatform` | $0.50 / 1M input, $3.00 / 1M output tokens. `gemini-2.5-flash` retires Oct 20 2026 |
| Speech-to-Text (your mic) | `speech` | 60 min/month free, then ≈ $0.016/min |
| Firestore memory | `firestore` | free tier (1 GiB, 50k reads/20k writes per day) → normally $0 |
| Cloud Run relay (`cloud_relay/`, `scripts/gcp/deploy_relay.sh`) | `run`, `artifactregistry`, `cloudbuild` | scales to zero, normally in the free tier; 1 warm instance ≈ $10–15/mo |
| Cloud Scheduler (via the relay) | `cloudscheduler` | 3 jobs free per billing account, then $0.10/job/month |

Bucket storage itself: ≈ $0.02/GB-month (Standard, single region) plus ≈ $0.12/GB download to the internet.
