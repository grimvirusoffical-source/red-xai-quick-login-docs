# Status

Last updated 2026-10-19. Version 0.1.0 (pre-release). Built and tested on Linux; macOS and Windows
binaries are cross-compiled. Nothing has been published; the GitHub repository is private and has no
release. Items that need Josh: **docs/NEEDS_JOSH.md**. Decisions: **docs/DECISIONS.md**. Differences
from SPEC: **docs/DEVIATIONS.md**. Connect: **docs/CONNECT.md**. Moderation: **docs/MODERATION.md**.
Payments: **docs/COREPAY.md**.

## Summary

| Area | State |
|---|---|
| `.rarxai` packages, signing, test PKI, Quick Launch CLI, upload | Done, tested, fuzzed |
| Accounts, 2FA, recovery codes, tokens, teams, unlock levels, builds | Done, tested |
| Terms of Service: versioned acceptance per account, re-acceptance on change | Done in store, sign-up, launcher; texts are drafts with visible TBDs |
| Owner moderation (panel, automatic rules, appeals, manual actions, enforcement) | Done, tested (docs/MODERATION.md). Both owner addresses are the default allowlist; the second owner is added with `ra-core owner-add` (before audit-fill only one owner could exist) |
| Revocation and kill switches | Done, tested: owner revokes certificate/build/app; signed status ticket `GET /v1/status`; review receipt on every download; launcher (with `--store-key`) needs the receipt and refuses to install, start or roll back to revoked builds; kill switches for uploads, sign-ups, payments, ads, music. Production store key not created (Josh) |
| Connect: RedX / Gendragoon requests, install-and-resume, per-app RedX data link | Rotten Apple side done; handshake tested against a fake RedX, data calls against real RedX 0.4.2 (docs/CONNECT.md) |
| Store catalog, review state machine, pre-scan | Done (the pre-scan is not an antivirus) |
| Review eligibility (Josh, D21/D26): admin/owner exempt; a Mega free weekly expedite (≤6h); 15 test hours (free); a $10 paid review (3-day); or a $50 expedited review (≤6h) | Done, tested (`racore/testhours.go`, D21/D26). Signed, deduplicated, capped test sessions (`/v1/test-sessions`), progress and eligibility at `GET /v1/dev/builds/{id}/review-eligibility` and MCP `store_review_eligibility`. Shown in `ql test-hours`. Heartbeats: an abandoned session counts only up to its last heartbeat. Review kits and QuickLaunch test evidence stored (evidence shown, never counted). Contract: docs/QUICKLAUNCH_API.md |
| Splash rule: only Mega may skip or replace the Rotten Apple splash | Done, tested: upload refuses `custom`/`skip` without Mega; the signed status ticket lists `megaApps`; the launcher reads Mega only from that ticket. Users can only shorten the splash (D22) |
| Admins and owners on every app | Done, tested: listing, products, submit, withdraw, review state on any team's app; each action in the owner audit log (`staff.app.*`, D23) |
| Ages (Red-XAI Accounts are 13+; 13-17 sees All-Ages + 13+; 18+ verified adults via Didit) | Done, tested on server and launcher (docs/AGE.md). Under-13 sign-up refused |
| Self-service: password reset, email verification, account deletion (7-day grace, owner record) | Done, tested; email goes to the log sender. A verified email is not required for anything yet |
| Commerce, ads, music | Done against the **fake** payment provider. Get It All bundle $249/yr (owner-editable price book) |
| Core Players | Profiles (unique handle, avatar choice, hidden or visible), handle lookup, delete; friends, achievements, leaderboards, cloud saves and presence are not built |
| Web UI (store, account, Terms, appeal, owner panel, developer, staff, music, ads) | Done, tested in node and headless Chrome |
| Launcher (Go logic, services socket, UI, splash, chrome, connect, data link) | Done, tested on Linux |
| Launcher shells: macOS Swift, Windows C# | Windows compiles (.NET 8, Windows targeting); macOS compiles only in the manual workflow (not run yet). Neither has run |
| MV3 store extension | Done; tested through a chrome.* shim in headless Chrome; not loaded as an installed extension |
| Platforms | macOS, Windows (`exe`), Android (`apk`), iOS and web packages validate; builds and listings carry `os-arch`; catalog `?platform=`; Android/iOS store-side only (docs/PLATFORMS.md) |
| Web runtime (HTML projects) | Done on the launcher: loopback server with strict CSP + Chromium app window; no services bridge yet |
| QuickLaunch extension CORS | `--extension-origin`, developer GET routes only |
| Custom domains | Design only (docs/DOMAINS.md) |
| Real payments, ID vendor, email delivery, hosting, production root key | Not possible without Josh |

## QA re-test of 4eee29e: fixes (B5-B10)

- **B5** `minLauncher` of every package QuickLaunch packs and every demo package now comes from `VERSION`
  (`rottenapple.Version()`); `ql` can override it (`ManifestOptions.MinLauncher`). Launcher tests use the
  real launcher version, so a mismatch fails CI. `dist/services` repacked.
- **B6** every launch and every update refreshes the signed status ticket (`Launcher.StatusSource`, wired
  in the CLI with `--store` and in the window). A ticket issued within `StatusMaxAge` (60 s) is reused;
  offline, the cached ticket decides while fresh (6 h) or in the 7-day offline grace; past that, or with
  no ticket at all, store-reviewed apps do not start (`ErrStatusStale`). A ticket that does not verify
  stops the start.
- **B7** `ra-launcher run` with `RA_STORE_TOKEN` and `--store` asks the store for the account's rating
  (`launcher.MaxRatingFrom`), fail closed (all-ages) when the store does not answer.
- **B8** the reset code is spent only after the new password passes the checks.
- **B9** the FAKE demo consent no longer shows "A parent agreed".
- **B10** the web UI strips browser-added `style` attributes before re-rendering: 0 CSP errors in the QA
  kid sign-up/consent script.

## Test results (2026-10-19)

`RA_FUZZ=10s scripts/ci.sh` ends in `OK`: gofmt, `go vet ./...`, cross builds for linux, darwin and
windows (amd64, plus darwin/arm64), `go test -race -count=1 ./...` (real-`redxd` and headless-Chrome
tests included), node tests, the C# shell compile, and 10 fuzz targets for 10 s each. Run on
2026-10-19 on branch `audit-fill`: 529 top-level Go tests pass, 0 fail, 0 skip;
54 node tests pass; all 10 fuzz targets ran 10 s each without a failure. The C# shell step was
SKIPPED on this machine (no dotnet SDK). Re-run the script for current numbers.

## Terms of Service

* Texts: `legal/ROTTEN_APPLE_TOS.md`, `REDX_TOS.md`, `GENDRAGOON_TOS.md`, embedded verbatim, `DRAFT` and
  `[TBD by Josh]` markers included.
* Version: `v1-` + first 12 hex of SHA-256 of the text. Any text change creates a new version.
* Sign-up requires ticking acceptance of the current version (400 `tos_required`, 409 `tos_changed`).
  Accepted version and time are stored on the account, with a history (`GET /v1/legal-history`).
* After a change, signed-in actions answer 403 `tos_required` until the person accepts again; the web
  UI redirects to `#/terms`, the launcher shows a banner and the Terms page. Reading listings and prices
  is not gated.
* RedX and Gendragoon terms are shown on those apps' store pages and in the launcher's install sheet.
* Footer, app pages, appeal page, launcher and extension link to the Terms, `support@infected-nation.com`
  and Discord (`https://discord.gg/8ESRPHcu2`).

## Honest stubs

| Stub | What it does | Label |
|---|---|---|
| Payment provider | Fake `Stub` (test tokens) in the demo; `Disabled` by default | "DEMO STORE: fake money only" on every payment screen |
| ID / age vendor | Fake vendor that verifies nothing | Labelled fake in the demo |
| Email | `EmailSender` interface; `LogSender` writes messages to the log (development) | Startup log line; nothing is sent |
| Analytics receiver | Accepts and validates launcher events, keeps counters in memory only (off unless `--analytics-stub`); no storage, retention or dashboard | `racore/analytics.go` header |
| Custom splash | Manifest field `launcher.splash.asset` (assumption D17); still images only | Default splash plays otherwise |
| Core Players | Profiles only | "Not built yet" notice on the page |
| Gendragoon storage binding | `data.storageBind` answers "not available" | docs/CONNECT.md |

## Limits (ads and music)

* Ads: title 40 chars, text 300 chars, image 2 MB, video 25 MB and 30 s, 30-day period, at most 3
  impressions of one ad per person per hour, no music ad slots.
* Music: track 64 MB and 60 min, rights proof 5 MB, free plan 6 skips per hour and an ad break (15 s)
  every 3 tracks (proposals), playlists up to 1000 tracks, listen-live rooms up to 50 people, artist
  share 70% (proposal; royalty calculator only, nothing is paid out). No catalogue licence.

## Known limitations

* **Not run on macOS or Windows.** Shells, the Keychain backend, the macOS peer check and `open`-based
  app start have never run. The borderless native window is drawn and tested in headless Chrome only.
* **Connect handshake is tested against fakes.** RedX 0.4.2 has no `/v1/connect/*`; Gendragoon's provider
  API is proposed. Uninstalling an app cannot revoke its RedX key (the person is told to revoke it).
* **IP and device bans can be evaded**; rule counters and rate limits are in memory.
* One `ra-core` process per database; catalog search is an in-memory scan.
* Raw IPs are never stored (hashes only).
* Fuzzing runs are short (seconds per target).
* The full requirement-by-requirement audit is **docs/PLAN_AUDIT.md** (counts per status, evidence, what remains).
* Session tokens in the launcher are memory-only; the file key store is not encrypted.
* Launcher links to the Terms, email and Discord open through the shell; the Linux development shell
  opens them in Chrome.
* RedX and Gendragoon packages: RedX 0.4.2 macOS is packed TEST-signed (`scripts/package-services.sh`);
  Gendragoon has no macOS build to pack, so the demo uses a labelled stand-in listing.
* Demo apps are empty bundles signed by a TEST root; demo audio is silence.
* Stripe is wired (`--stripe`, test mode only): Checkout, webhooks, Connect developer payouts. Not yet: store plans via
  Stripe Billing, disputes, tax, partial-refund mirroring, artist payouts, non-USD currencies; no passkeys. Password reset,
  email verification and self-service deletion exist but only send through the log sender.
