# One-click updates

Lumi checks GitHub Releases for [grimvirusoffical-source/LumiAI](https://github.com/grimvirusoffical-source/LumiAI)
(a private repo) on launch and every few hours. When a newer release is there she downloads it,
verifies it, and installs and restarts herself as soon as she is idle.

The Settings UI only talks to `/api/updates`. The install logic is one module,
`backend/toxicai/updater/`, with this interface: **check, download, verify, apply,
relaunch, health check, rollback**. A later shared package
(`packages/updater` in `grimvirusoffical-source/gendragoon-apps`) can replace that
module without changing the UI. Releases carry a small JSON manifest so the
client does not need to guess asset names:

```json
{
  "version": "0.4.0",
  "url": "https://github.com/grimvirusoffical-source/LumiAI/releases/download/v0.4.0/LumiAI-0.4.0-resources.tar.gz",
  "sha256": "<64 hex characters>",
  "notes": "what changed"
}
```

The manifest file on the release is named `lumi-update.json`.

## Set the token

The repo is private, so GitHub will not answer without a token.

1. Open [fine-grained personal access tokens](https://github.com/settings/personal-access-tokens/new).
2. Resource owner: the account or org that can see `grimvirusoffical-source/LumiAI`.
3. Repository access: **only** `LumiAI`.
4. Permissions: **Contents: Read-only**. Nothing else.
5. In Lumi, open **Settings → Updates**, paste the token (it starts with `github_pat_`), and press **Save token**.

The token is stored in the macOS Keychain under the service `LumiAI`, account
`github-release-token`. It is not written to `settings.json`, the update state
file, logs, or any API response. Until a token is saved, Settings shows
**No GitHub token set** and Check now stays disabled.

Clear token removes that Keychain item and nothing else.

Classic `ghp_` tokens are rejected on purpose. They are broader than this needs.

## What you see

- The current version (the running `toxicai.__version__`).
- One status line: **Up to date**, **Downloading v…** (with a percent while the archive is coming down), or **Will restart when idle**.
- Release notes while a newer version is downloaded or waiting.
- **Check now**, a text link, asks GitHub immediately. There is no install button and no restart button.
- She checks on launch and every four hours. A newer release is downloaded and verified on its own, including while she is busy. The install and restart wait until she is idle.

## What an update does

Same safety rules as `tools/deploy.sh`:

1. Download and verify as soon as a newer release is known. This can happen during a stream or a job. Do not install or restart while `/api/vtuber/live` is live, while a VTuber generation is pending, or while a job is queued/running. Model-download jobs are ignored, matching the hotfix script. When those finish, she installs and restarts without being asked.
2. Download the archive from the manifest URL. The token is sent only to `github.com` and `api.github.com`.
3. Compare the file to the manifest SHA-256. On mismatch the download is deleted and the install is not touched. The same bad file is not retried until Check now, or until a release with a different checksum shows up. A build that fails its health check is held the same way, so she does not restart in a loop.
4. Copy the current `Contents/Resources` entries to `~/LumiAI/hotfix_backup/<timestamp>_vX/`.
5. Swap each allowed top-level entry into place with a rename (`backend/`, `requirements.txt`, `cloud/`, `red-xai-hunt/`, `app.asar`). The web UI lives inside `backend/`.
6. Quit Lumi, stop backend processes on port 7860 so only one comes back, delete the Electron **Cache**, **Code Cache**, **Service Worker**, and **GPUCache** folders, re-sign the app, and open Lumi again.
7. Wait for `http://127.0.0.1:7860/api/health`. If that never succeeds, restore the backup, relaunch, and show the rollback on next launch.

These are never modified: `~/LumiAI/data` (including `memory.sqlite` and models), Keychain items other than the token you edit yourself, and the bundled `uv` runtime.

The install that gets replaced is `/Applications/LumiAI.app/Contents/Resources`.

## Cut a release

1. Bump `__version__` in `backend/toxicai/__init__.py` to the version you are shipping, and commit it. The tag must match, without a `v` in the Python string (`0.4.0` and tag `v0.4.0`).
2. Tag that commit and push the tag:

```bash
git tag -a v0.4.0 -m "Release notes go here. They show up in Settings."
git push origin v0.4.0
```

3. `.github/workflows/release.yml` runs on tags matching `v*`. It packs the backend, web UI, requirements, cloud assets, the Red-XAI-Hunt build, and the Electron shell (`app.asar`), writes a SHA-256 file, writes `lumi-update.json`, and publishes all three on the GitHub release.

Annotated tag message becomes the release notes. A lightweight tag falls back to the commit message.

Pushing a branch or opening a PR does not publish a release. Only the tag push does.

## Tests

```bash
PYTHONPATH=backend pytest tests/test_updates.py -q
```

That covers the update check (including that the token is not stored or returned), a checksum mismatch, downloading while a job is running and installing only once it is idle, and rollback when the health check fails.

## On the real Mac

This environment cannot sign, quit, or relaunch `/Applications/LumiAI.app`. After a release exists, confirm on the Mac:

- Save a Contents: Read-only fine-grained token and see it in Keychain Access under `LumiAI` / `github-release-token`. Confirm it is absent from `~/LumiAI/data` and `~/LumiAI/runtime`.
- Check now finds that release. Settings shows **Downloading v…**, then she restarts on her own. With no token, the warning stays up.
- While idle: one backend on port 7860, `/api/health` ok, the new version in Settings, Electron caches cleared, previous files in `~/LumiAI/hotfix_backup/`.
- Start a stream, a generation, or a training job before the install. The status line says **Will restart when idle**, nothing is replaced yet, and she installs only after that work finishes.
- A bad checksum (or a killed backend after install) rolls back to the previous Resources and Lumi opens again.
- `~/LumiAI/data`, the memory DB, models, and other Keychain items are unchanged.
