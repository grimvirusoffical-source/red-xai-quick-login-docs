# QuickLaunch v1: status (2026-10-19)

Built against rotten-apple `audit-fill` at **0f5b6e4** and RedX `main` at **1844c23** (RedX 0.4.3 plus
fixes), both pinned read-only exports (`go.work`; the live trees were being edited by other workers).
CI checks out `../rotten-apple` and `../redx` (default ref 1844c23), see `.github/workflows/desktop.yml`.

`dist/` (checksums in `docs/DIST_SHA256SUMS.txt`) was built by `scripts/make-dist.sh` on a clean
checkout of **234f0e3**; every Go binary in it (CLI and the engine inside each desktop app) reports
`vcs.revision=234f0e3…, vcs.modified=false` and build number 31
(`go version -m <file>`). The commit after it only adds these checksums and this note.

**Reproducible**: the CLI binaries, the extension zips and (since QA L2) the desktop archives
(`*-darwin-*.zip`, `*-linux-x64.tar.gz`, `*-win32-x64.zip`): `scripts/repro-archive.py` writes sorted
entries with every mtime set to `SOURCE_DATE_EPOCH` (the commit time), uid/gid 0 and gzip without a
name or time, so a clean rebuild of the same commit gives the same bytes (checked: two clean `make-dist` runs at 9c0dfa7 match on all 16 of these files). **Not reproducible, by
design**: the two `.rarxai` files and `RARXAI_TEST_ROOT.txt`. Each `make-dist` run gets a new
throwaway developer certificate from the dev store's TEST root, so the signature (and the root) differ
every time; check them with the `quicklaunch verify … --root ra-test=…` line in
`dist/RARXAI_TEST_ROOT.txt` rather than by hash. Their checksums only identify that one build. The build number in the macOS
apps (`CFBundleVersion`) and in the `.rarxai` files is the commit count (`scripts/build-number.sh`).

## Built and tested

| Area | Tested how | Result |
|---|---|---|
| Engine (pack, sign, verify, upload with a device proof, listing, submit, review status, plans, context) | `go test -race ./...` e2e against the real ra-core in memory (`internal/devstore`) | pass |
| Three review paths | `TestRegularDeveloperThreePaths`: paid ($10, FAKE charge, `paid_review`) is approved. Testers: 3 invited testers accept and download the release; uninvited and own-team sessions are refused; 4+4+4+1+1 h, refused at 14 h, submits at 15 h | pass |
| Mega and staff | `TestMegaAndStaff`: custom splash, path `mega`, scanned, in review with an SLA of 72 h or less, no charge. Staff policy on another team's build | pass |
| Test-hour counting (local preview) | `internal/testhours` unit tests: caps, dedupe, tamper detection, derived paths | pass |
| Local service | `internal/service` tests: Host check, token scopes, CORS for extension origins only, pairing, secrets never returned | pass |
| RedX connect | **real `redxd` process** built from RedX main 1844c23 (version 0.4.3+1844c23, default engine), `scripts/redx-e2e.sh`: QuickLaunch's link → `POST /v1/connect/start` (admin key made offline) → approve refused without typing `quicklaunch` (`unknown_provider`, QuickLaunch is unverified) → approve → `connect redx finish` (code on stdin) exchanges, then reads the workspace's `/stats` with the new key → RedX's `/v1/connect/apps` lists it → a replayed code gets `409 code_used` → cross-site admin call `403 csrf` → `disconnect redx` calls `POST /v1/connect/revoke` with the key (`revoked_by: app`); no `rx_live_` key in clear in QuickLaunch's home or output. In-process tests (`redx/host` at the same commit): the same plus the revoked key gets `401`, and the service's loopback callback is accepted (`callback_ok`, `deliver: callback`) and finishes the connection | pass |
| Accounts, Secrets & Variables | `internal/asv` tests (scopes, expiry, revoke, reveal idle/toggle/restart re-lock, REST, MCP over HTTP and stdio, no plaintext on disk), service tests, `scripts/asv-e2e.sh` (CLI, tokens shown once, MCP stdio like an AI client, REST via `serve`), `extensions/test/asv-ui.test.js` (web page in headless Chrome, 13 checks). See docs/AI_CONNECT.md | pass |
| Android | `TestAndroidInspectProject`, `TestAndroidBuildSignPack` (real build of `testdata/android-hello` with SDK build-tools 35.0.0 / android-35 / JDK 21: aapt2, javac, d8, zipalign, apksigner; signer certificate = vaulted key; keystore never on disk in clear), `scripts/android-e2e.sh` (CLI: `android key create`, `pack`, `android verify`, store gap reported, password nowhere in clear). Skipped when the SDK is missing | pass |
| Naming and About | Red-XAI Account wording (docs/NAMING.md); About page in the desktop app (`desktop/test/smoke.js` checks the copy verbatim and the version/build) and the popup's About tab (`extension.test.js`: copy, extension build, the paired app's build, `author`); `quicklaunch about` / `version` | pass |
| iOS | `TestIOSOffMac`: off a Mac, `pack` of an Xcode project explains Mac-only and the remote-worker design | pass (the Mac path **untested**) |
| Gendragoon connect | against a fake provider that follows the plan (**MOCK**) | pass |
| CLI | `scripts/cli-e2e.sh`: login, keys, session, device registration, pack, verify, upload, listing, testdata refused at 0 h, paid submit (FAKE), secrets set/list/run, doctor, no secret value in output | pass |
| Extensions | `extensions/test/extension.test.js` in Google Chrome 155 (headless, real unpacked extension, real service and dev store): web origins refused, pairing, state, labelled mocks, upload, 15-hour bar, three paths, FAKE MONEY label, theme persists, store token only in `storage.session`, apps and eligibility, unpair | pass |
| Firefox package | `web-ext lint` (web-ext 8) | 0 errors, 0 warnings |
| Desktop | `desktop/test/smoke.js` under Xvfb: source tree **and** the packaged Linux app. Window, night theme, nav, theme bridge, engine stops with the window, no UI token in logs | pass |
| Desktop cross-builds | darwin-arm64, darwin-x64, win32-x64 packaged on Linux. Engine binaries checked (Mach-O / PE headers) | built, **not run** |
| macOS ad-hoc signing | `scripts/sign-mac-adhoc.sh` (rcodesign 0.29.0): every executable has the hardened runtime, app + helpers carry `entitlements.mac.plist`, engine `entitlements.engine.plist`. Checked by `scripts/verify-mac-signature.py --require-runtime` (16 Mach-O files per app, page hashes, Info.plist / CodeResources / entitlements slots, every sealed file); tamper tests (resource, binary page, Info.plist) are caught | pass (ad-hoc, **not Gatekeeper**) |
| macOS `.rarxai` | `dist/QuickLaunch-<v>-macos-{arm64,x64}.rarxai`, signed with a developer certificate from the RA **TEST** root (dev store; public key in `dist/RARXAI_TEST_ROOT.txt`) and verified. `TestPackAppWithFramework`: framework app packs, verifies and installs through Rotten Apple's launcher | pass |
| Developer ID + notarisation | QA on Josh's Mac (arm64, macOS 27.0.1) at 4f7b824 (report `qa/quicklaunch-desktop-4f7b824`): zip, dmg and pkg for arm64 and x64 all Developer ID signed, notarised (**Accepted**), stapled, `spctl` accepted; the arm64 app launched. Found B1 (SIGPIPE false "wrong team"), B2 (both arches merged into one `.app`), L1 (`TMPDIR`), I1 (`--rarxai` build 0), all fixed afterwards and covered by `scripts/test-mac-sign-notarize.sh` (stub Apple tools) | pass at 4f7b824 (with a QA-local B1 patch); the fixed script is **dry-run only** until the next Mac run |
| Windows packaging | `TestWindowsPackaging`, `TestWindowsUploadToStore`: `.exe` or app folder → `.rarxai` (`windows-x64` / `windows-arm64`), cross-target only with `--target`, verified and installed by Rotten Apple's launcher on a Windows host, refused on a Mac host, accepted by the store | pass |
| Extension origins | the service accepts only `chrome-extension://jpfelfjjoioeellhnimbngnojeglaafl` (our pinned unpacked ID) plus IDs from `quicklaunch config extension-ids add` / `QUICKLAUNCH_EXTENSION_IDS`; Firefox origins may pair with the one-time code and are then pinned (`config firefox deny` turns it off) | pass |
| Secret scan | `scripts/secret-scan.sh` with `QL_SCAN_STORE=1`: token patterns in source and in `dist/`, `bin/`, `desktop/out/` (unpacked apps, so the zip/rarxai contents are covered), `extensions/out/`; plus every stored secret value searched in all of those files (only names printed) | clean |

## Mocked or not real (labelled in the UI and CLI)

- **Payments**: the dev store uses `FakeReviewPayments`, labelled **FAKE MONEY**. ra-core production
  has `NoPayments`, so the $10 paid review cannot really charge yet.
- **Review kit and test-evidence upload**: `PUT /v1/dev/builds/{id}/review-kit`,
  `PUT /v1/dev/builds/{id}/test-evidence` and `GET /v1/review/builds/{id}/test-data` are a
  **QuickLaunch proposal** served by `internal/fakestore` (header `X-QuickLaunch-Fake: review-kit`).
  Against a store without them, QuickLaunch saves the bundle locally (`kits/build-N.evidence.json`).
  Test hours, review eligibility, testers and the three paths are ra-core's own routes.
- **Dev store**: TEST signing root, recording mailer, `GET /fake/totp`. Throwaway Red-XAI Accounts only.
- **Gendragoon** `/provider/v1` is not deployed. Tested against a fake.
- **RedX**: connect needs RedX 0.4.3+ (tested against main 1844c23). RedX 0.4.2 and older need a
  console key (`connect redx --key -`). QuickLaunch is not in RedX's provider registry, so the consent
  page shows *Unverified app (quicklaunch)* and the admin must type `quicklaunch` to confirm.
- **Android `.rarxai`**: rarxai has no `android` (or `ios`) platform. The signed APK/AAB is built and
  kept in `<home>/builds/`; the upload is reported as a store gap.
- **Secure Enclave** device signer (ra-core) is a stub. QuickLaunch uses a software Ed25519 device key.

## Planned, not built

- **Paid install price and Core Purchases products** as optional listing fields: a stub only
  (docs/STORE_PRICING.md), waiting for Rotten Apple's docs.

## Untested / limitations

- Windows desktop app **not run** (no Windows host). The x64 macOS app was not launched (no Rosetta on
  Josh's Mac); the arm64 one was. `dist/` macOS builds are ad-hoc signed; the Developer ID copies are
  made on the Mac (docs/MAC_SIGNING.md) and kept there. Windows builds are unsigned. The
  Windows exe has no custom icon or version info (rcedit needs Windows or wine). The workflow
  `desktop` (manual, macos-latest / windows-latest / ubuntu) runs the smoke test on the real OS.
- Native keychains (macOS Keychain, Windows Credential Manager, Secret Service) are coded but only
  the encrypted file vault was exercised. On this box the vault is in **device-key** mode: a random
  key file next to it. Run `quicklaunch secrets rekey` with a passphrase for stronger protection.
- Extensions ran only in Chrome. Edge and Opera use the identical package. Firefox was linted, not run.
- An abandoned test session counts the full 4 h cap in ra-core (a gap to close store-side).
- A staff submit for another team's app is not wired in the engine (`EnsureApp` uses your own team's apps).
- Interrupted uploads resume, but a new device challenge is fetched each time.
- The React/Base44 app in `src/` is unchanged. It still keeps API keys in the Base44 `ApiKeyVault`
  entity (`src/pages/QuickApiKeys.jsx`, `src/components/TempDragoonZipUploader.jsx`). Recommended:
  move them to QuickLaunch's local store and talk to `127.0.0.1:47821` with an extension-style
  pairing. Not done, to keep `main` and the Base44 deploy untouched.
- Android: only the direct build (plain project) and prebuilt APK re-signing were run. Gradle,
  Flutter, Godot and Unity builds, AAB signing (jarsigner) and installing on a device/emulator were
  **not** run (docs/PLATFORMS.md).
- iOS: `xcodebuild` archive/export and `.ipa` packing need a Mac: **untested**. The remote Mac worker
  is a design only.
- Accounts, Secrets & Variables: real AI clients (Claude Desktop, Cursor) were not connected; MCP was
  driven with JSON-RPC exactly as they send it. Clipboard auto-clear was tested in the desktop IPC
  logic and the CLI path selection, not on a real Mac/Windows clipboard. Two processes writing the
  file vault at once is last-write-wins.
- RedX: TLS (https with a certificate pin), followers/failover and the console's own consent page UI
  were not exercised; the e2e plays the console with the admin API.
- Web runtime for HTML projects is not in ra-core yet. QuickLaunch packs `.app` bundles only.

## Needed from Josh

- **Browser store developer accounts** for a later public release (not done; nothing was submitted):
  Chrome Web Store ($5 one-off), Microsoft Edge Add-ons (Partner Center, free), Opera add-ons (free),
  Firefox AMO (free; the gecko id is `quicklaunch@grimvirus.dev`, change it if you prefer).
- **Code signing**: the Apple Developer ID exists (team NZPU8H843J, on Josh's Mac): QA runs
  `scripts/mac-sign-notarize.sh` there (docs/MAC_SIGNING.md lists the files to copy). For CI signing
  later, the certificate (.p12) and a notary API key would go in repository secrets. Still needed: a
  Windows code-signing certificate.
- **Browser extension IDs** once the extensions are published: add each store-assigned ID with
  `quicklaunch config extension-ids add <id>` (the store builds are `*-store.zip`, without the pinned key).
- Repository secrets `ROTTENAPPLE_READ_TOKEN` and `REDX_READ_TOKEN` for the `desktop` workflow.
- **Rotate the Didit API key.** It was pasted in chat once. Then store it again with
  `quicklaunch secrets set Didit_Primary_API`.

## Changes needed in rotten-apple (listed, not made)

1. Adopt or replace the review-kit / test-evidence routes (see STORE_CONTRACT.md).
2. Count an abandoned test session as 0, or as the last heartbeat, instead of the full 4 h cap.
3. A real payment provider for the $10 review (production `NoPayments`).
4. CORS (or an allow-list) on `/v1/dev/*` read routes, if the extension's store-token mode should work
   without host permissions.
5. (RedX, not rotten-apple) a provider registry entry for `quicklaunch`, with
   `http://127.0.0.1:<port>/redx-callback` (already allowed as loopback).
6. A way for staff to submit or act on another team's app through the developer API.
7. A web runtime for HTML projects (ROADMAP).
8. `rarxai` refuses symlink chains, so every macOS framework layout (`Foo -> Versions/Current/Foo`)
   is refused. QuickLaunch works around it by packing a staged copy with direct links; the format
   should resolve in-bundle chains instead (docs/MAC_SIGNING.md).
9. `android` / `ios` platforms and `apk` / `aab` / `ipa` entries in rarxai, and a launcher that hands
   them to the OS installer (docs/PLATFORMS.md).
