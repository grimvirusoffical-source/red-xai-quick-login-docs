# LumiAI 0.5.1 — Lumi, the local AI VTuber

LumiAI is a local-first desktop app (macOS arm64/x64, Windows, Linux) that runs **Lumi**, an AI VTuber with her own
trainable brain (LumiChat), a 3D VRM avatar, voice, stream tooling, an encrypted private chat (Lumi Private), texting /
calls, and an agent system (Lumi Agents). Everything runs on your own machine; cloud services are optional add-ons.

This tree mirrors the build that is deployed in `/Applications/LumiAI.app` (backend, web UI, Electron shell) plus the
cloud trainer scripts, deploy/hotfix tooling and tests.

## Repository layout

| Path | What it is |
|------|------------|
| `desktop/` | Electron shell: `main.js` (spawns the Python backend on a free port from 7860 and opens the window), `preload.js` (safe IPC bridge), `platform.js`, `bootstrap.*` (first-run setup), `package.json` (electron-builder config) |
| `backend/toxicai/` | Python backend (`python -m toxicai --port 7860 --home ~/LumiAI/data`): `server.py` HTTP API, jobs, models, pipelines, storage tiers, cloud sync |
| `backend/toxicai/updater/` | One-click GitHub release updates (check, download, verify, apply, relaunch, health check, rollback) |
| `backend/toxicai/web/` | Web UI served by the backend: dashboard, VTuber stage, Training, Agents, Calls/Texting, Connections, Reviews, `private/` (Lumi Private PWA) |
| `backend/toxicai/vtuber/` | Lumi's VTuber runtime: brain/persona, mood, memory + learning (`learning.py`), live show, just-chatting, free roam, TTS/STT/visemes, mocap/finger rig, OBS/VTS, owner SMS, calls, Lumi Private, safety floor + `filters.json` |
| `backend/toxicai/lumi/` | LumiChat / image / voice model families: data stores and ingest (`text_data.py`, `audio_data.py`, `manager.py`), training (`train_chat.py`, `train_image.py`, `train_audio.py`), eval-gated promotion (`compare.py`, `quality.py`, `registry.py`), GGUF export, cloud training (`cloud_train.py`, `cloud_pipeline.py`, `cloud_assets/`) |
| `backend/toxicai/agents/` | Lumi Agents: manager/runner, tools (web, browser, files, images, messaging, PC control), approvals, policy, audit log, AI providers, trajectories (training capture) |
| `backend/toxicai/storage/`, `cloudsync/`, `gcp/`, `cloud/` | Storage tiers + cloud-first bucket, cloud connectors (GCS, Drive, Dropbox, Azure, Hugging Face, Firebase/Firestore, BigQuery, Mongo, Postgres hosts and more), GCP helpers |
| `backend/toxicai/crawler/`, `rag/`, `hunt.py` | Web crawling and retrieval (RAG) for Lumi's knowledge |
| `red-xai-hunt/` | Node/TypeScript full-site crawler used for training data (`npm ci && npm run build`) |
| `cloud/` | Colab/Kaggle notebooks and `cloud/vertex/` (Vertex AI custom-job config) |
| `cloud_relay/`, `cloud_worker/` | Optional relay / GPU worker containers |
| `tools/` | Mac deploy + hotfix tooling (`deploy.sh`), cloud job helpers (`tools/cloud/`), GCP setup (`gcp_setup.sh`), smoke/screenshot scripts, `tools/hotfix/` (one-off hotfix verification scripts) |
| `scripts/` | Setup scripts (`setup.sh`, `setup.ps1`, `fetch_uv_mac.sh`), launchers, brand/character tooling |
| `config/filters.json` | Empty template for grim's own filter file (layered on top of the fixed safety floor) |
| `tests/` | pytest suite (`PYTHONPATH=backend pytest -q`) |
| `docs/` | Social, YouTube, storage/cloud and feature docs |

## Architecture

### Backend
A single Python 3.11 process (`toxicai`) serves the JSON API and the web UI on `127.0.0.1:<port>`. Long work runs as
jobs (`jobs.py`). Local LLMs run through llama.cpp (GGUF), image/voice through torch (MPS on Apple Silicon, CUDA or
CPU elsewhere). User data lives under `--home` (default `~/LumiAI/data`), never inside the app bundle.

### Electron shell
`desktop/main.js` finds a free port, starts the backend with the bundled `uv` Python runtime, waits for
`/api/health`, and opens the UI. `preload.js` exposes a minimal, context-isolated bridge. electron-builder packages
`backend/`, `requirements.txt`, `cloud/` and `red-xai-hunt/dist` as extra resources.

### LumiChat training and learning
- **Learning from chat:** every on-the-record session (stream chat, just chatting, free roam, agent chats, owner
  texts, Lumi Private when recording is on) goes through `vtuber/learning.py` → `learn_session()`, which writes to the
  local `memory.sqlite` long-term memory and feeds the LumiChat text store. Live DBs are never offloaded; they are backed
  up to the bucket (debounced).
- **Ingest:** `lumi/manager.py` / `text_data.py` / `audio_data.py` ingest text, lyrics, crawled pages, audio and images
  with source tags and quality filters; `seed.py` seeds from reviews, creator KB, stream transcripts and site data.
- **Training:** LoRA fine-tunes on the Mac (`train_chat.py`, MPS-safe with non-finite-grad rollback) or in the cloud
  (`cloud_train.py` → Vertex AI managed tuning of Qwen3-8B + CPU VM GGUF export/eval, `cloud_assets/`). New versions are
  promoted only if they beat the current and earlier versions on held-out eval; otherwise Lumi stays on the previous
  version / base model. Progress shows on the Training page.

### Lumi Private
End-to-end encrypted chat between paired devices and Lumi (`vtuber/private_chat.py`, `private_api.py`,
`web/private/`): X25519 pairing via a one-time QR, HKDF per-device keys, ChaCha20-Poly1305 for every message, history
encrypted at rest with a key in the macOS Keychain, an off-the-record mode (RAM only), mood box + personality presets,
web search, generated images, voice messages and calls. The optional flirty style pack
(`vtuber/private_data/romance_pack.jsonl`) is private data and is **not** in this repo; the app runs fine without it.

### Lumi Agents
`agents/` lets Lumi create any number of agents (`make an agent that…`) that can search the web, browse, work with
files, make images, message the owner, spawn helpers and (opt-in) control the PC. Risky actions (delete, purchase,
send, etc.) require an Approve/Deny card; there is a global kill switch and an audit log.

### AI Providers
`agents/providers.py`: plug in API keys for OpenAI, Anthropic, xAI, Google Gemini and OpenAI-compatible hosts. Each
agent picks its brain; one click switches all agents to Lumi's own model; on failure they fall back to local
llama.cpp. Keys live only in the OS Keychain. Each provider has a "Use outputs for training" checkbox, **off by
default** for providers whose terms restrict training competing models.

### Cloud-first bucket
`storage/tiers.py` + `cloudsync/`: with cloud-first on, models, datasets and backups live in your GCS bucket
(`models/lumi/...`) and are pulled back on demand; pinned items and live databases stay local. GCP access uses a
service account stored in the Keychain (see `tools/gcp_setup.sh`).

## Setup (development)

```bash
# Python backend
scripts/setup.sh ~/LumiAI          # uv + Python 3.11 venv + torch + requirements.txt
PYTHONPATH=backend ~/LumiAI/runtime/venv/bin/python -m toxicai --port 7860 --home ~/LumiAI/data

# Electron shell
cd desktop && npm ci && npm start  # or: npm run dist:mac / dist:win / dist:linux
# put the uv binary in desktop/vendor/<platform>/ before packaging (scripts/fetch_uv_mac.sh)

# Crawler
cd red-xai-hunt && npm ci && npm run build

# Tests
pip install -r requirements-dev.txt && PYTHONPATH=backend pytest tests/ -q
```

Credentials (Twilio, AI provider keys, GCP service account, YouTube OAuth, social logins) are entered in the app and
stored in the OS Keychain. Nothing secret belongs in this repo; see `.gitignore`.

### Lumi Connect: optional ChatGPT backup

In the native desktop window, open **Settings > Lumi Connect**, use **Continue with ChatGPT**, load your account's
eligible models, review the cloud-data and plan-use choices, and save a route. Then check **Use Lumi Connect route**
in main Chat. Choose **Local only**, **Prefer local, use backup if unavailable**, or **Use backup now**.

The [complete Mac setup guide](docs/LUMI_CONNECT_SETUP.md) explains source launch, sign-in, consent, limits and
disconnect. This is a private review build, not a signed installer. Real macOS packaging/Keychain and live OAuth/
inference have not been tested here; see [offline validation](docs/LUMI_CONNECT_VALIDATION.md).

Lumi Connect is text inference in **main Chat only**. It is Sign in with ChatGPT (plan usage), not the OpenAI
API-key provider under AI Providers. ChatGPT access, refresh, and ID tokens are OS Keychain items.
`lumi-connect/accounts.json` stores registration labels only. Replies remain ordinary local chat history, marked
`training: false`, and are not automatically added to learning, RAG, or training stores. Recent main Chat history
and retrieved-library notes each require an extra sharing opt-in. Lumi Private files are not read. VTuber, Private,
calls and agents keep their existing behavior. ChatGPT plan limits do not trigger a paid API fallback. Account
controls and this backup route are native-window-only; a browser, phone, or LAN token cannot invoke them.

Run offline tests with `pytest tests/`, not unrestricted root discovery: `tools/hotfix/` contains live operational
scripts that are not the unit-test suite. Tests do not prove your account is eligible or that a live model works.

### Hotfix deploys on the Mac
`tools/deploy.sh <tgz> <name>` refuses while live/generating, backs up the files it replaces to
`~/LumiAI/hotfix_backup/`, untars into the installed backend, re-signs, clears Electron caches and restarts the app.

### One-click updates
Settings → Updates keeps a read-only fine-grained token in the macOS Keychain. Lumi checks this private repo's GitHub Releases on launch and every few hours, downloads and verifies a newer build, then installs and restarts herself when she is idle. Cut a release by bumping `__version__`, then `git tag -a vX.Y.Z -m "notes" && git push origin vX.Y.Z`. See [docs/UPDATES.md](docs/UPDATES.md).

### Remote access
The backend binds `127.0.0.1` only. Settings → Remote access starts a named Cloudflare Tunnel (not a quick tunnel) with Access in front of it. Tunnel credentials stay in the macOS Keychain. See [docs/CLOUDFLARE_TUNNEL.md](docs/CLOUDFLARE_TUNNEL.md).

Sign-in (YouTube, Twitch, cloud OAuth, Cloudflare, and ChatGPT when Lumi Connect is installed) opens a private window of the Mac's default browser. See [docs/PRIVATE_SIGN_IN.md](docs/PRIVATE_SIGN_IN.md).

## Not in this repo (by design)
Secrets/keys/tokens/.env/Keychain data/cookies; user data (chat logs, private chats, SMS logs, `memory.sqlite`,
datasets, recordings); model weights, LoRA adapters, GGUFs and the `Tentari.vrm` avatar (kept in the bucket /
`~/LumiAI/data`); the private romance pack; venvs, `node_modules`, `uv` binaries and build outputs.
