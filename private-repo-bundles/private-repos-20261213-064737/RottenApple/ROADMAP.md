# Rotten Apple — Phased Build Roadmap

Companion to `SPEC.md` (section numbers below refer to it). Draft for Josh · 2026-10-18.
**Nothing here publishes anything, creates an account, or spends money.** Every phase says what can be built and tested **locally with no account, payment or publication**, and separately lists the things that need Josh's approval first.

## 0. How to read this

* **Effort** = rough *builder-weeks* (one experienced engineer), ±50%. It's for ordering and expectation-setting, not a promise.
* **[PROPOSAL]** marks prices/numbers Josh didn't specify.
* **Local-first rule:** every outside service (ID verification, SMS, payments, tax, email, AI, scanners, CA signer, push) sits behind an adapter with a **mock** implementation, so phases can be tested end to end on one machine with `redxd` (SPEC §19).
* **Definition of done for every phase:** unit + integration tests pass including `go vet` and race tests (as in RedX's practice); a scripted demo that runs from a clean checkout; threat notes updated; no secrets in repo or logs; docs updated; Josh sees a short demo before the next phase starts.
* **Hardware reality:** the build box is Linux. Swift/AppKit UI code and real Gatekeeper/Secure Enclave behavior can only be verified on **a real Mac** (Josh's, or a rented Mac later, which costs money and needs approval). The roadmap keeps logic in Go (testable on Linux) and isolates Mac-only code in thin Swift layers.

## 1. Order at a glance

| Phase | Name | Effort | Cumulative | Milestone |
|---|---|---|---|---|
| P0 | Decisions and foundations | 1 | 1 | Josh answers the blocking decisions; repo skeleton |
| **P1** | **Quick Launch working against RedX host + DB** | 5 | 6 | **Alpha 0:** pack, sign (test CA), upload, see build on local RedX |
| P2 | Store backend (ra-core) | 8 | 14 | **Alpha 1:** accounts, teams, certs, keys, 2FA, catalog, services — all via API |
| P3 | Owner and admin tools | 4.5 | 18.5 | Console, moderation, approvals, ID-review queue |
| P4 | Launcher (macOS) | 10 | 28.5 | **Alpha 2:** install a reviewed test app through the real launcher on a Mac |
| P5 | Review pipeline | 7 | 35.5 | **Private beta ready** (scans, queue, tester community, paid-review flow with mock pay) |
| P6 | Payments and subscriptions | 7 | 42.5 | Test-mode commerce, licenses, subscriptions, bundle, payouts |
| P7 | Ads | 3.5 | 46 | Self-serve ads with test billing |
| P8 | Rotten Apple Music | 12 | 58 | Gated by licensing (D15) |
| P9 | Windows, extension, libraries, Core Players, MCP, GenDragoon add-on | 8 | 66 | Ecosystem |
| P10 | Beta and launch readiness | 4 | 70 | Legal, ops, security review, **every publication step needs Josh's approval** |

Sequential total ≈ 70 builder-weeks. With three parallel tracks (backend, client/Mac, review/security) after P2, calendar time is roughly **10–12 months** to a private beta with payments, longer with Music. A useful **Alpha 1 is ~14 builder-weeks in**.

---

## P0 — Decisions and foundations (≈ 1 week)

**Goal:** unblock the architecture; no feature code.
**Deliverables**
* Josh's answers to the blocking decisions: **D2** (Apple Developer ID), **D3** (ID docs/master key), **D4** (18+), **D6**, **D12** (ambiguities). Others (D1, D9–D11, D14–D16) can come later but block P6+.
* Monorepo skeleton `rotten-apple/` (Go workspace): `ra-core/`, `quicklaunch/` (engine + CLI), `rarxai/` (format library), `ra-ca/` (test CA tool), `launcher/` (Swift + shared Go lib), `sdk/`, `console/` (web), `docs/`. Same conventions as RedX (race tests, fuzzers, docs).
* Architecture decision records for: custom container vs ZIP, entitlement tickets, adapter interfaces, data model files (SPEC §20).
* RedX baseline check: build and run `redxd` locally, record the exact versions; list RedX gaps to close (SPEC §1.3.2) as issues.
**Depends on:** nothing. **Test criteria:** skeleton builds on Linux; CI script runs `go vet`, tests, race tests. **Local:** all of it. **Needs Josh:** decisions only.

---

## P1 — Quick Launch working against the RedX host and DB (≈ 5 weeks) — *first, as requested*

**Goal:** the developer tool works end to end against a local RedX host/DB, with the existing Quick Launch UI preserved.

### Deliverables
1. **`rarxai` library + CLI** (SPEC §8): strict container writer/reader, manifest schema validation (unknown keys rejected), Merkle chunk tree (1 MiB, same as RedX packs), signature block, deterministic archive. Fuzzers for the parser.
2. **Test PKI (`ra-ca`)**: *RA Test Root* → *RA Test Developer CA* → dev certs; tickets signer. Test keys marked so a production-pinned verifier rejects them (SPEC §7.4).
3. **Quick Launch engine (Go)**: `check`, `guess`, `pack`, `sign`, `upload`, `status`, `context`, `doctor` (SPEC §11). OS-level file checks: magic bytes, Mach-O/fat parsing (Go's `debug/macho`), `Info.plist` validation, bundle layout, forbidden items. **Hardware Guess** (static): min macOS, architectures, GPU/framework hints, disk estimate (§11.4).
4. **Uploader to RedX**: chunked, resumable, SHA-256 verified streaming upload into a `.red-xai-pack`; manifest + Build records into a `.red-xai.db`; list/status via REST. Uses RedX API keys with a path prefix (the `redx` JS/Python SDK patterns in Go).
5. **RA API keys v0** (minimal `ra-core` seed): create/revoke/rotate keys (argon2id, show-once, prefix id, scopes by team/project/services), `GET /v1/context`, **services declared vs. unlocked** check at upload (SPEC §9.5 layers 1–2).
6. **Quick Launch UI on a data seam**: introduce `dataClient` in the existing React app and a **RedX adapter** for `App`, `Submission`, `User`; keep the Base44 adapter as a fallback. **Retire `ApiKeyVault`** (credentials move to Keychain/credential-manager API in the engine) (§11.10). Add tests (none exist today) for the adapters.
7. **Keychain/credential store module** (macOS Keychain via Swift helper; file-based mock on Linux).
8. **"Install by command" locally:** `ra-setup` that installs `redxd` + `redx` + `quicklaunch` from a local `dist/` directory, creates the first admin key once (offline), and prints next steps. Uses RedX's existing installer scripts (SPEC §11.8). *No publishing.*
9. **AI connection (first slice):** an MCP server for Quick Launch (read-only tools: check/guess/status) and for the RedX host (key-scoped get/query).
10. **Backup basics:** `redx backup` job plus an off-box copy script for packs (RedX packs aren't replicated).

### Dependencies
P0; RedX 0.4.2 (host, packs, keys, BoxQL via `POST /v1/bx`; RedX has no SQL) exists.

### Test criteria
* Round-trip: `pack → verify → unpack` reproduces bytes; parser fuzzing 10M+ executions with no crash; tamper tests (flip one byte in manifest, payload chunk, signature, cert) all fail verification.
* File checks reject: script renamed `.app`, Windows `.exe`, bundle with `..` path, symlink escape, setuid file, `.kext`, `.pkg`, fat binary with mismatched `Info.plist` arch — using **fixtures built on Linux** (Go can cross-compile small Mach-O binaries for darwin/arm64 and amd64).
* Upload of a 1.2 GB synthetic build with a forced network drop in the middle resumes and ends with an identical SHA-256 server-side; interrupted uploads leave no half-committed Build.
* **Service enforcement:** a build whose bundle references an undeclared service (e.g., a stub SDK module for `analytics`) is refused at pack time; a manifest requesting a locked service uploads as `pending` (§9.6); a forged manifest with a swapped service list fails the signature.
* Keys: show-once, wrong key and revoked key give identical 401, prefix-scoped key can't read other teams' paths, rate limits work (reusing RedX test patterns).
* UI: Apps/Builds/Keys pages work against the RedX adapter with the Base44 adapter disabled (network blocked in the test).
* `ra-setup` works from a clean user account on Linux and (manually) on Josh's Mac: first admin key printed once and never logged. **First real macOS and Windows runs of `redxd`/`redx` recorded** (RedX's docs say these were only cross-compiled).

### Local without any account, payment or publication
Everything: the CA is a test CA; no store accounts; no Apple account (ad-hoc signing only); no domain; Base44 not needed.
### Needs Josh (outside the local box)
Nothing for P1. *Optional later:* Apple Developer ID to notarize the first public `ra-setup`/launcher (D2).
**Effort:** ≈ 5 weeks (engine 2.5, RedX adapter + keys 1, UI seam 1, installer/MCP/backup 0.5).

---

## P2 — Store backend, `ra-core` (≈ 8 weeks)

**Goal:** all store logic behind an API, tested with mock adapters.

### Deliverables
* **Accounts and auth:** sign-up, email verification (mock mailer), passwords (argon2id) + **passkeys (WebAuthn)**, sessions in `sessions.red-xai-db-qs`, brute-force throttling.
* **2FA** (SPEC §12.3): TOTP, SMS (mock provider), "both in sequence", recovery codes, step-up. Keys inert until 2FA done.
* **Identity verification** (SPEC §6): vendor adapter + mock vendor (scripted match/no-match results); admin-review records; name-match rules; one-time personal-info change counter (§6.4).
* **Teams, seats, weekly-limit logic** (§5.4, §7.4); **Mac registration** and device keys (§7.5); device-signed upload envelope.
* **Certificates:** CSR → issue from the test CA after "approval + license paid (mock)" → seat set → status tickets and revocation (§7.6–7.7).
* **Keys and tokens:** full RA API keys, CI tokens, **profile access tokens** with permissions/expiry/never guardrails (§12.4), launch tokens.
* **Services and unlock levels** (§9): catalog, level rules with owner-editable numbers, unlock evaluation, entitlement tickets.
* **Catalog:** apps, versions, listings, categories, search (text index), ratings/reviews (moderated), downloads via pack Range with signed short-lived tickets, privacy labels.
* **Data model files** and `.red-xai-sec` policy, link files, indexes, pulse rules (SPEC §20); **sweep jobs** for every deadline (bans, seats, tickets, ads later).
* **OpenAPI** spec + generated JS/Python clients; MCP server for the store/dev API (read-only default).
* Audit log (append-only by policy).

### Dependencies
P1 (keys, rarxai, test CA, upload path). RedX features: sec policy, indexes, links, pulse, packs.

### Test criteria
* **Authorization matrix test** generated from SPEC §3.2: every role × capability must match (owner/admin/dev/member/user/artist), including **admin cannot act on owner or admin** at API **and** at data layer (direct RedX write with an admin-scoped key is denied by `.red-xai-sec`).
* Weekly limit: concurrent seat-change requests (100 goroutines) — exactly one succeeds per seat per window; the team cap holds; time travel tests with a fake clock.
* 2FA: wrong/replayed/old TOTP rejected; SMS cooldown and per-number limits; "both" requires both in order; keys return `403 2fa_required` until done.
* Certificate: expired, revoked, wrong-team, wrong-device, test-root-in-prod-mode all fail verification; ticket expiry honored with fake clock; revocation propagates within TTL.
* Unlock engine: scenarios (L1→L2→L3, strike demotes) produce the expected service sets in `/v1/context`.
* Crash/restart: kill `redxd` mid-operation (RedX crash-test style); no double-issued certificate, no lost seat change, no half-registered device.
* Load: 1k concurrent catalog reads and 100 uploads on one local node within agreed latency budgets (record real numbers; no inherited RedX headline figures).
* Security: secrets never in logs (scan test), IDOR tests on every ID in every route, rate limits.

### Local / Needs Josh
All local with mocks (mail, SMS, ID vendor, payments). **Needs Josh/accounts later:** real ID-verification vendor, SMS provider, email sender, domain — all deferred to P10.
**Effort:** ≈ 8 weeks.

---

## P3 — Owner and admin tools (≈ 4.5 weeks)

**Goal:** the console that runs the store: owner page, admin views, moderation with approvals.

### Deliverables
* **Console web app** (new `console/`, Rotten-Apple themed per Appendix A; reuses Quick Launch's component library): dashboard with live queues (WebSocket subscribe), people, ID review, certificate approval, build review shell, reports, takedowns, audit, system health, **owner-only** pricing/policy/discount-tier menus (§4.6), kill switches.
* **Owner bootstrap:** offline owner creation, passkey + TOTP mandatory, step-up for sensitive actions, separate owner hostname config (§4.3).
* **Admin lifecycle:** create/capabilities/suspend/expiry (§4.5).
* **Moderation** (§5): warn, kick, ban, IP ban, device ban, unban, appeals; evidence attachments (encrypted pack); association rules and preview (§5.5).
* **Approvals workflow** (§5.3): modes off/all/selected/by-command, queue, approve/deny/modify, expiry, atomic execution, notifications (mock mail/push).
* **Safety nets** (§5.7): admin rate limits.
* Public **transparency/rules** pages (static).

### Dependencies
P2.

### Test criteria
* Hierarchy: admin→owner, admin→admin attempts fail for **every command**, in UI, API and data layer; owner can't self-ban; last owner can't be demoted.
* Approvals: pending actions never execute before approval; approve executes exactly once even with double-clicks or concurrent owner sessions; deny and expiry never execute; stale-target invalidation; admin can't approve own request; with approvals off, a mass-action threshold still pauses (SPEC §5.7).
* Device ban: bans the device ID; associated accounts are *flagged* not auto-banned; preview matches executed scope; unban restores.
* Audit: every privileged action produces one immutable entry linking request → decision → execution; tamper attempts (update/delete) are denied by policy.
* Accessibility/theme: dark default, system/light switch, WCAG AA contrast script passes; keyboard-only operation of the approval screen.
* Pen-test style checks: CSRF, session fixation, clickjacking headers, privilege escalation through `ModAction` edits.

### Local / Needs Josh
All local. Owner-hostname and passkey behavior on `grimvirusoffical.com` needs the real domain (P10); locally test on `localhost` and a test domain entry. **Effort:** ≈ 4.5 weeks.

---

## P4 — Launcher, macOS first (≈ 10 weeks)

**Goal:** a native Mac app that browses, installs, verifies, updates and launches reviewed apps, hosts the service API, and has the splash and window design.

### Deliverables
* **Shared Go library** (testable on Linux): `.rarxai` verification, chain pinning (test root in dev builds), ticket/receipt verification, install planner, update planner (chunk deltas), IPC protocol server (JSON-RPC), settings schema engine.
* **Swift app**: sign-in/2FA UI, store browse/search/detail, library, install/update/uninstall (non-sandboxed Developer ID-style app; installs into `/Applications` or `~/Applications`), age gate, entitlement display, launch through LaunchServices, install records.
* **Splash** (Rive/Lottie; SPEC §10.2, App. B) with Mega skip/custom modes enforced by ticket; Reduce Motion fallback.
* **Window chrome** (§10.3): borderless window with the left rail silhouette (close corner, minimize, maximize/fullscreen, settings), accessibility and standard keyboard behaviors; style packs *Poison/Core/Rot/Bruise/Spore* (§10.4); user picture option.
* **Launcher service API v1** (§10.6): hello, settings, window signals (+ack), analytics, crash, listing, license, updates; per-launch tokens and peer verification.
* **Settings**: fixed basics plus dev-defined schema controls.
* **Notification service** helper (WebSocket to RedX; local notifications) with explicit user approval.
* **Self-update** of the launcher (separate update key).
* **Reference test apps:** native (Swift), Electron/Node, Python (py2app/PyInstaller), Java (jpackage), HTML runtime — each exercises the services.
* **Client libraries v1** for launcher services: C++, C#, Python, JS, Node (OpenRPC-generated + conformance tests).

### Dependencies
P1 (format, signing), P2 (tickets, catalog, keys), P3 (kill switch/status for revocation UI). A Mac to run and debug.

### Test criteria
* **Verification suite** (runs on Linux): every tamper case from P1 plus: revoked cert, expired ticket, receipt for a different `payloadRoot`, downgrade to an older version, mixed chunk from another build — all refuse to install or launch; offline grace behavior with fake clock.
* **Install** of each reference app on **macOS (current and previous two major versions, Apple silicon and Intel where available)**: installs without any Terminal command, launches with no Gatekeeper dialog, TCC prompts attributed to the app (not the launcher), update applies only changed chunks, uninstall removes everything listed. *The trust model (SPEC §7.3) is proven or disproven here*; if a macOS release changes behavior, the fallback (dev notarization option) is the plan.
* **Service API**: conformance tests for every method; undeclared-service calls return `permission_denied`; token from another app/launch is rejected; socket not reachable by other users.
* **Window**: UI test captures prove the rail layout at several scales; VoiceOver can reach all controls; ⌘W/⌘M/⌃⌘F work; high-contrast mode; Reduce Motion replaces the splash.
* **Splash**: frame-timing test (no dropped frames on a baseline Mac), ≤ 3.2 s total, Mega skip works only with a valid Mega ticket and reverts when lapsed.
* Notification service: install requires consent; apps without `notifications` can't post.
* Performance: cold start of launcher < 1.5 s on baseline hardware **[PROPOSAL]**; memory budget recorded.

### Local / Needs Josh
Local on Josh's Mac with ad-hoc signed *dev* builds of the launcher (users on that Mac use right-click/Open Anyway or `xattr`; fine for development). **Needs Josh's approval/account:** Apple Developer ID + notarization for a distributable launcher (D2); a second/older Mac or cloud Mac to test OS versions (cost). **Effort:** ≈ 10 weeks (Go lib 2, Swift app 4, splash+chrome+styles 2, service API/notifications/SDKs 2).

---

## P5 — Review pipeline (≈ 7 weeks)

**Goal:** every upload is scanned several ways; reviews, tester community and paid-review flow work (with mock payments).

### Deliverables
* **Scanner workers** (SPEC §13.2): container checks, ClamAV, YARA, capability analysis, SBOM + vulnerability matching, secret scan, endpoint extraction, hash-reputation adapter (hash lookup only by default), service-use comparison.
* **Findings model**, severities, policies (auto-reject high, route medium to human), reports (HTML/JSON) in a pack.
* **Dynamic sandbox v1:** macOS VM runner (Virtualization framework) on a Mac, scripted interaction, file/process/network capture, VM reset; **hardware "measured" guess**. (Needs Mac hardware; keep optional for Alpha.)
* **Reviewer UI** (in the console): queue, diff against previous version, checklist (§13.5), notes, approve/changes-requested/reject, **ReviewReceipt** signing (§8.2).
* **Review policy engine:** paid review state machine (authorize → start → decision within SLA), **resubmission counter (6 free)**, SLA alerts and refund hook (mock), low-risk auto-approval policy **[D13]**.
* **Tester community** (§13.4): private channel, invites, consent notice, tester caps, tester-only receipts, analytics gate evaluation, human-glance step.
* **Post-release:** daily rescans, drift detection, user reports, kill switch tied to revocation tickets.
* AI-assisted triage summaries (adapter; local/mock model by default; reviewer-only).

### Dependencies
P2, P3; P4 for end-to-end tester installs and measured sandbox runs.

### Test criteria
* **Malware corpus tests, safely:** EICAR test files for ClamAV; benign-but-suspicious fixtures crafted per YARA rule/capability (fake stealer that only matches strings, fake launch-agent installer that writes to a temp HOME in the sandbox); **no real malware in the repo**. Expected: every fixture flagged by at least its intended stage; clean sample apps pass.
* **Evasion drills:** obfuscated string version, packed version, renamed extension, nested archive, zip-bomb-like bundle, oversized file — each is caught or refused by a defined stage.
* Receipt tamper: modified build after approval doesn't run in launcher; approved build + different service set is rejected.
* SLA: fake clock moves past 3 days → alert and refund hook fire exactly once; resubmission #7 requires a new paid review; counter isn't reset by a malware rejection.
* Tester path: invite-only access enforced (a non-invited Mac user gets 404, no listing, no download); caps hold; analytics gate with synthetic data passes/fails at the exact thresholds; **scan failure blocks tester release**.
* Revocation drill: revoke a build → installed launchers (test fleet) stop launching it within the ticket TTL.
* Throughput: N concurrent scans without starving the queue; scanner crash doesn't lose findings; a scanner timeout yields `needs-human`, never silent approve.

### Local / Needs Josh
Local: scanners are open source; ClamAV signatures download needs internet only (no account); VirusTotal API key is optional and **Josh-approved** (account). Mac VM farm: runs on Josh's Mac initially; a Mac mini farm or rented Macs cost money (approval). **Effort:** ≈ 7 weeks.

---

## P6 — Payments and subscriptions (≈ 7 weeks)

**Goal:** full commerce in **test mode**: licenses, reviews, subscriptions, bundle, IAP, payouts — with no real money.

### Deliverables
* `commerce.red-xai.db` model, **double-entry ledger**, idempotent orders, price book as data (SPEC §14.1; all Josh's prices as listed), taxes adapter (mock).
* **Core pay**: processor adapter interface + **mock processor** (cards, failures, 3-D Secure flow, disputes, refunds, payouts), webhook signature verification, reconciliation.
* **License purchase** flow (verify → pay → cert) including Mega upgrade and renewals/lapse/grace (§14.2).
* **Store subscriptions** ($5 / $25), **Quick Post Silver/Gold**, **music standalone** entitlement (feature hidden until P8), **master bundle** with child entitlements and cost centers (§14.6).
* **Discount engine** for qualifying apps (owner menu, store-funded default, best-single-discount rule) (§4.6, §14.5).
* **IAP/pay service for builds** (`corepay`, SPEC §14.4): purchase sheet in launcher, entitlements delivery, test mode.
* **Paid review** payment hook ($10) from P5.
* **Payouts**: onboarding adapter (mock KYC/tax), balance, holdback, monthly run, minimum.
* **Refund/chargeback** workflows; revenue reports in the owner console.
* **Proposals as data:** 15% commission, payout minimum $50, holdback 14 days (all labeled **[PROPOSAL]**, editable).

### Dependencies
P2 (accounts/entitlements), P3 (owner menus), P4 (purchase sheet), P5 (paid review).

### Test criteria
* Ledger invariants after every test (sum of debits = credits, no negative balances); **property tests** over random order/refund/chargeback sequences.
* Idempotency: replay each webhook 100× and each API call with the same key → same result; concurrent duplicate purchases create one entitlement.
* Subscription time logic with fake clock: renewals, proration, downgrade at period end, grace 7 days, **no in-memory timers** (restart `redxd` mid-period; entitlement state unchanged).
* Discounts: tier A/B on qualifying vs non-qualifying apps; funded-by store vs dev produces correct ledger lines; floor price enforced.
* Bundle: each child entitlement active/expired independently; cancelling the bundle cancels all.
* Payouts: holdback respected, below-minimum rolls over, KYC-incomplete blocks payout.
* Security: price tampering client-side has no effect; amounts only from the price book; no card data ever touches ra-core (processor-hosted fields only; verified by static scan).
* Crash safety: kill during order creation/ledger post (RedX crash-test style); no money created or lost.

### Local / Needs Josh
Local with the mock processor (no real accounts). **Needs Josh + legal first:** D1 (processor, entity, tax), D9–D11 (discount funding, bundle, commission), and then a *test-mode* processor account is a free-to-create step Josh must approve; **live mode requires approval of the processor, KYC, and legal review**. **Effort:** ≈ 7 weeks.

---

## P7 — Ads (≈ 3.5 weeks)

**Goal:** self-serve ads for the Free tier, in side and top-bar placements, with templates.

### Deliverables
* `ads.red-xai.db` model; **advertiser flow**: choose placement, title (optional), about (optional), media (image **or** ≤ 30 s video, required), link (required), pay (test), preview, submit (§15.2).
* **Stacking logic** `newEnd = max(now, currentEnd) + 30d` in one transaction (§15.3).
* **Creative checks:** image/video validation (dimensions, size, codec, duration cut at 30.000 s), link checks (https, redirect resolve, reputation adapter), landing screenshot.
* **Ad review queue** (admin), policy, takedown, pro-rata refund.
* **Serving:** launcher placements (side, top bar; unobtrusive), Free-and-18+-verified only, frequency caps, de-dup, subscribers see none; reporting (impressions, clicks, CTR).
* **Templates page** with downloadable assets (§15.5).
* **Pricing as data** with the **[PROPOSAL]** Stage A/B table (§15.4).

### Dependencies
P4 (launcher placements), P3 (review queue), P6 (billing).

### Test criteria
* Stacking: buy during an active period → end date moves by exactly 30 days; buy after lapse → starts at purchase; double-submit idempotent; fake-clock sweeps stop serving at the exact end.
* Validation: 30.1 s video rejected or trimmed per policy; `javascript:`/`data:`/redirect-to-exe links rejected; oversized media rejected.
* Serving: subscriber and unverified accounts never receive an ad; frequency caps hold; click de-dup; counters survive restart (`(N)*` flush semantics tested).
* UI: top bar never overlaps controls at any window size (screenshot tests); Reduce Motion pauses video.

### Local / Needs Josh
Local with test billing. **Needs Josh:** approve final ad prices; ad-related legal terms. **Effort:** ≈ 3.5 weeks.

---

## P8 — Rotten Apple Music (≈ 12 weeks; **gated by the licensing decision D15**)

**Goal:** playlists, sharing, listen-live, artist profiles, free tier with ads, premium and bundle entitlements.

### Deliverables
* **Catalog and artist onboarding** (ID + selfie + distributor proof via P2 adapters), release upload, **ingest worker** (ffmpeg transcode, loudness normalization, artwork), media library on RedX (§16.5).
* **Player**: queue, gapless, seek (HTTP Range), offline (encrypted) for premium, media keys/Now Playing integration (Swift).
* **Playlists** (collaborative), library, follow, sharing links, search (prefix/word index; no fuzzy), recommendations v0 (rules-based).
* **Listen live**: rooms on `rooms.red-xai-db-qs`, host controls, drift correction (§16.5).
* **Free tier ads**: audio-spot and banner placements with the **[PROPOSAL]** music ad prices; skips limit.
* **Entitlements**: free, $15 premium, included in $25 tier, bundle.
* **Royalty reporting**: play rollups, monthly statements, payouts hook (P6), takedown/DMCA tools.
* Admin tools: artist verification queue, takedowns, fake-artist reports.

### Dependencies
P4, P5-style review for audio (copyright/hash checks), P6 (entitlements/payouts), P7 (ads).

### Test criteria
* Sync: 5 clients in a room stay within ±200 ms of the host over 30 minutes with simulated jitter; reconnect rejoins at the right position.
* Streaming: seek and resume correct across 1,000 random ranges; corrupted chunk detected (RedX integrity) and re-fetched; playback survives a `redxd` restart.
* Playlist consistency under concurrent edits (no lost tracks).
* Royalty math: synthetic plays → statements match an independent calculation to the cent; takedown removes track from playback, search and offline within SLA.
* Artist onboarding: mismatch ID/distributor name is flagged; unverified accounts can't publish.
* Privacy: recommendation opt-out removes personalization; royalty counts can't be disabled.

### Local / Needs Josh
Local with royalty-free/own-recorded test audio. **Needs Josh before any public use:** D15 licensing path, a lawyer, a registered DMCA agent, a CDN/object storage (cost), rights-holder agreements. **Effort:** ≈ 12 weeks for indie-first v1; major-label catalog is a business project, not an engineering task.

---

## P9 — Windows, extension, libraries, Core Players, MCP, GenDragoon add-on (≈ 8 weeks, partly parallel from P4 on)

**Deliverables**
* **Windows apps** (SPEC D12): Quick Launch for Windows (PE checks, Credential Manager, Authenticode signing option) first; launcher/store client second (Windows install + trust model research: SmartScreen/Defender behavior differs; Authenticode certificate cost is a decision).
* **Store extension**: Safari Web Extension + Chromium extension (`rottenapple://` deep links, "Get on Rotten Apple" buttons, listing import) — assumption confirmed in D12.
* **Libraries:** C#, C++, Python, JS, Node complete for **RedX client, store/dev API, launcher services**; Java and Ruby (proposed). Conformance suite shared. Docs and samples.
* **Core Players** (§9.7): profiles, friends, achievements, leaderboards, cloud-save slots, presence; launcher UI; SDK.
* **MCP**: store/admin/QL/RedX MCP servers hardened (confirmation tokens, injection-resistant output marking).
* **GenDragoon add-on** (parked until D12): cloud saves/build archives on GenDragoon storage, scan-capacity, AI generation for Quick Post; bundle plumbing from P6.
* **Quick Post paid AI** (Silver/Gold) with real-capture screenshots/video pipeline (§11.7) — can start as soon as P1+P6 exist.
* **Multi-store connectors** for Quick Launch (§11.6) one by one, using local credential storage.

**Test criteria:** each library passes the conformance suite against local `redxd` + `ra-core`; extension works against the local catalog in Safari and Chrome; Core Players: leaderboard/consistency and privacy tests (hidden presence invisible to friends); MCP: injection test corpus doesn't trigger writes without a confirmation token; Quick Post: screenshot pipeline produces *real* frames (hash-compare to a direct capture), AI-labeled composites flagged in metadata.
**Local / Needs Josh:** local except Authenticode/Apple accounts, extension store submissions (publication), AI provider keys (accounts, cost) — all need approval. **Effort:** ≈ 8 weeks.

---

## P10 — Closed beta and launch readiness (≈ 4 weeks, ongoing)

**Deliverables (every item that publishes, signs up, buys or contacts third parties needs Josh's explicit approval):**
* Legal: counsel review of ToS, privacy policy, developer agreement, content policy, DMCA agent, trademark clearance (D14), age-verification and regional compliance for adult/gambling/hookup/AI content (SPEC §17.4), payment terms (D1).
* Accounts to create **with Josh's approval**: Apple Developer Program (D2), domain/DNS/hosting, ID-verification vendor, SMS provider, payment processor(s), email sender, error/uptime monitoring, VirusTotal (optional), code-signing for Windows. The Account Keeper logs each (no passwords stored).
* **Production runbook:** leader + 2 followers, TLS, backups (databases **and** packs/media), restore drill, **manual failover drill** (RedX failover is manual and can lose acknowledged writes), monitoring, on-call.
* **Security review:** external pen-test of ra-core, console and launcher; CA key ceremony (offline root); secrets scan; dependency audit; bug-bounty page later.
* **Private beta:** invite-only users and devs; success metrics (install success ≥ 99%, crash-free sessions ≥ 99%, review SLA met ≥ 95%, zero Sev-1 security issues); feedback loop.
* **Publication steps (each approved separately):** signed/notarized launcher download, `ra-setup` and Homebrew tap publication, domain go-live, store listing pages.

**Test criteria:** a restore from backup yields a working store (including pack data); failover drill documented with measured data loss window; macOS release-matrix test passes; kill-switch drill (revoke an app within one ticket TTL) passes; incident-response tabletop done.
**Effort:** ≈ 4 weeks + external lead times.

---

## Proposals for anything Josh left undecided (all editable data, all **[PROPOSAL]**)

| Item | Proposal | Where |
|---|---|---|
| Ad price, side (30 days) | **$39** until 10k MAU, then CPM **$6** | SPEC §15.4 |
| Ad price, top bar (30 days) | **$59** until 10k MAU, then CPM **$9** | §15.4 |
| Both placements | **$79** (−15% after Stage B) | §15.4 |
| Music: banner/side ad | **$49** → CPM **$12** | §15.4 |
| Music: audio spot on the free tier | **$99** min → CPM **$25**, minimum campaign **$200** | §15.4, §16.2 |
| Ad period | 30 days | §15.3 |
| Free (ad-supported) Music listener price | **$0**, limited skips | §16.2 |
| Store commission | **15%** | §14.1 |
| Payout minimum / holdback | **$50** / **14 days** | §14.7 |
| Paid review after 6 free resubmissions | **$10** again | §13.3 |
| Review SLA breach | refund or credit | §13.3 |
| Master bundle | price at **$299–$399**, or narrow contents, or cap as founder offer (the $100 stated price doesn't cover costs) | §14.6 |
| Subscription names | "Spore" ($5), "Blight" ($25) | §14.5 |
| Unlock thresholds (L2/L3) | 1 app + 30 days; 3 apps + 90 days + 1,000 installs | §9.2 |
| Tester gate | ≥ 25 devices, ≥ 14 days, ≥ 300 sessions, crash-free ≥ 98% | §13.4 |
| Registered Macs per dev / team | 3 / 30 | §7.5 |
| Team seat-change cap | 2 per rolling week (plus 1 per seat) | §5.4 |
| Status ticket TTL / offline grace | 6 h / 7 days | §7.6 |

## Suggested ownership (Dev room)
* **Grok Bot's builder (Go):** RedX fixes, `rarxai`, `ra-core`, Quick Launch engine, scanners' glue, tests.
* **Planner:** specs, UI/UX tokens, the console and launcher design, roadmap upkeep.
* **Researcher:** vendor and legal research (ID verification, processors, scanners, music licensing, regional gambling/adult rules), verified links and costs — **no sign-ups**.
* **Account Keeper:** the log of any account Josh approves in P10 (service, email used, date, purpose, status — never passwords).
* **Josh:** decisions in SPEC §21, approvals for anything external, real-Mac testing.
