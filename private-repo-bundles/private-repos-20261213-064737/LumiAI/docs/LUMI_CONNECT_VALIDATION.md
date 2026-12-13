# Lumi Connect validation

This private review build integrates with the **Mac/Electron 0.3.0 tree**, based on main commit
`5901ba7e76e3f6c0c149d7b5c8d876f12542086d`. The earlier Windows/PySide6 implementation is commit `a1bce5a`
on `gpt-connec-lumi`. Its obsolete app files are not part of this tree. Nothing was merged into main or deployed
to an installed app.

## Scope

- Native Settings > Lumi Connect and an explicit route checkbox in main Chat.
- Official Sign in with ChatGPT, account-specific model catalog, manual backup or availability-only fallback.
- Separate cloud-data and plan-use consent; history and retrieved notes are extra opt-ins.
- ChatGPT tokens in the OS Keychain only. A non-secret account list on disk. Account-bound consent, refresh serialization, and sign-out. An older encrypted session file is moved into the Keychain and then removed.
- Native main-frame IPC and a per-launch capability protect plan requests, jobs and history from browsers/LAN.
- No automatic writes to learning/training/retrieval stores. Existing VTuber, Private, agents and calls are unchanged.

## Offline checks

Tests ran in a Linux Python 3.12 environment with mock accounts, models, and Keychain. No real OAuth registration,
stored user credential, paid API request, or live inference was used. No Electron or native Mac runtime was launched.

`PYTHONPATH=backend pytest tests/ -q` reported **312 passed, 12 skipped, 9 failed**, plus **48 subtests**.
The focused Connect tests (`test_lumi_connect.py`, `test_lumi_connect_sessions.py`, `test_lumi_connect_security.py`,
`test_lumi_connect_ui.py`) were **72 passed** and **48 subtests**. `node --test` on the desktop and renderer
files was **15 passed**.

The nine failures match the pre-existing baseline (missing avatar files, occupied callback ports, a storage-tier
Node helper, a webhook string, and an ffprobe fixture). They are not in the Connect path.
`tests/test_models.py::test_download_recovers_from_oversized_part_and_serializes` passed in this environment.

The pre-existing failures are:

1. `tests/test_live_show.py::test_real_30fps_pipeline_and_youtube_lifecycle` (ffprobe duration/fixture)
2. `tests/test_social.py::test_twitch_connect_chat_clip_streamkey` (callback port unavailable)
3. `tests/test_social.py::test_tiktok_direct_post_private` (callback port unavailable)
4. `tests/test_storage_tiers.py::test_data_root_outside_bundle_and_torch_reuse` (missing platform helper)
5. `tests/test_viewer_tools.py::test_tunnel_start_health_webhook_stop` (webhook expectation mismatch)
6. `tests/test_vtuber.py::test_vrm_pro_pass_structure` (excluded avatar asset)
7. `tests/test_vtuber.py::test_round3_structure_and_fun` (excluded avatar asset)
8. `tests/test_vtuber.py::test_tentari_v2_vrm_structure` (excluded avatar asset)
9. `tests/test_vtuber.py::test_tentari_v2_springs_and_toon` (excluded avatar asset)

The current crawler's `npm ci` is also blocked by its pre-existing package-lock mismatch: the declared Playwright
optional dependency is absent from its lockfile. The crawler files were not changed by this feature. Desktop
`npm ci --dry-run --ignore-scripts` passed dependency-lock validation; that is not an install or runtime test.

## Reproduce focused tests

Install only the lightweight test dependencies, then run:

```bash
python -m pip install -r requirements-dev.txt
PYTHONPATH=backend python -m pytest tests/test_lumi_connect.py tests/test_lumi_connect_sessions.py \
  tests/test_lumi_connect_security.py tests/test_lumi_connect_ui.py -q
node --test tests/test_lumi_connect_desktop.cjs tests/test_lumi_connect_renderer.cjs
```

Scope broader pytest discovery to `tests/`. The unrelated `tools/hotfix/` directory contains live operational
scripts and must not be collected as unit tests. Run full-repository validation in an isolated environment without
production credentials, models, user data or network access. The new Connect tests use synthetic credentials.

## Owner verification still required

Real macOS Python 3.11 bootstrap, Keychain prompts, Electron packaging/signing, your account's SIWC eligibility,
the browser authorization return, refresh/revocation with OpenAI, and one complete live model reply have not been
tested here. Follow [the setup guide](LUMI_CONNECT_SETUP.md) in a separate source checkout and review consent before
the live test. The source archive is not a signed installer.
