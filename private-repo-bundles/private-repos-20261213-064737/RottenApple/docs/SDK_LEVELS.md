# SDK levels — PROPOSAL for Josh

Status: **proposal** (numbers and placement are Josh's call; the owner edits thresholds in the owner
console, `racore.LevelPolicy`). It extends SPEC §9.1–9.6, which already has levels L0–L4 and the
enforcement layers; this file maps every SDK to a level and defines how a developer license unlocks them.

## 1. The SDKs

Two kinds:

* **In-app SDKs** run inside the shipped app and talk only to the launcher (JSON-RPC over the launcher's
  local socket, see `launcher/host.go`). The launcher holds every key and token; the app never does.
  Every method belongs to a service id in `services/services.go`; the app must declare it in the manifest.
* **Developer (server/tool) SDKs** run on the developer's machine or server and call ra-core over HTTPS
  with an API key. They never ship inside an app (the static scan flags a key-shaped string in a package).

| SDK | Kind | Service id(s) | Needs |
|---|---|---|---|
| Account (full) | developer | `/v1/dev/*`, `/v1/tokens`, team, keys | a **full-access** key of the developer's account (scope `account.full`; only the account holder can mint it, fresh 2FA) |
| Store Listing | developer | `/v1/dev/apps/{id}/listing`, media, products | a full-access key (or `store.listings.write`); server validation, see §4 |
| QuickLaunch | developer | uploads, devices, test hours, review eligibility (`docs/QUICKLAUNCH_API.md`) | team API key + registered device |
| Settings / Window / Listing read | in-app | `launcher.settings`, `launcher.window`, `store.listing` | declaration |
| Crash reporting | in-app | `crash` | declaration |
| Data link | in-app | `data.redx`, `data.storage`, and **any database** (see §6) | declaration + the person's consent in the launcher |
| Notifications | in-app | `notifications` | declaration, **off by default per app** (§5) |
| Analytics | in-app | `analytics` | declaration; per-build opt-out (§7) |
| Updates | in-app | `updates` | declaration |
| Licensing / entitlements | in-app | `license` | declaration |
| Core Players (social, cloud saves) | in-app | `coreplayers`, `cloudsave` | declaration |
| Core Pay / IAP | in-app | `corepay` | declaration + payout (tax/KYC) set up |
| Profile read | in-app | `profile.read` | declaration |
| Background agent | in-app | `background` | declaration |
| Music, AI gateway, Ads | in-app | `music.api`, `ai.gateway`, `ads` | declaration |
| Real money, unfiltered AI, matching/location | in-app | `realmoney`, `ai.unfiltered`, `hookup.data` | manual approval per service, with documents |
| RedX | in-app (RedX team) | `redx`, `data.redx` | integration points §8 |
| Gendragoon | in-app (Gendragoon team) | `gendragoon`, `data.storage` | integration points §8 |

*Built (dev-hub):* the developer picks these SDKs per app on the Dev page (`services.SDKCatalog`, ids such as
`accounts` = Red-XAI Accounts, `store-listing`, `quicklaunch`, `redx`, `gendragoon`); an SDK unlocks when every
service under it is unlocked for the team (developer SDKs at L1). The selection goes into the signed manifest
(`"sdks"`) and upload refuses SDKs that are not selected or not unlocked; owners and admins are exempt.
See docs/DEV_HUB_API.md §7.

Languages: Go, JS/TS, Swift and C# thin clients (`sdk/`). Engines: Unity uses the C# client directly;
Godot (GDScript/C#) and Unreal (C++) use either the C# client (Godot .NET) or the launcher protocol
directly: it is newline-delimited JSON-RPC 2.0 over a local socket whose path is in `RA_LAUNCHER_SOCK` (authenticated with the one-launch token in `RA_LAUNCH_TOKEN`; `ra.hello` first),
so any language with sockets and JSON works; a C ABI shim (`ra_call(method, json) -> json`) is specified
in `sdk/README.md` for engines that prefer a native library.

## 2. Levels and what unlocks them

| Level | Name | Unlocks when (all of) | SDKs |
|---|---|---|---|
| L0 | Applicant | account only | none in apps; may not upload |
| L1 | Starter | developer license active, ID verified (Didit), developer 2FA set up, certificate issued, device registered | Account (full), Store Listing, QuickLaunch, Settings, Window, Listing read, Crash, Data link (`data.redx`, own database), Licensing (read-only check) |
| L2 | Established | ≥ 1 approved app, license ≥ 30 days old, no open strikes, crash-free sessions ≥ 98 % **and** analytics sent back for ≥ 1 shipped build (≥ 100 sessions) | Notifications, Analytics, Updates, Licensing (full), Core Players, Cloud saves, Remote config, Storage binding (`data.storage`) |
| L3 | Trusted | ≥ 3 approved apps, license ≥ 90 days, ≥ 1,000 installs, no strike in 180 days, payout set up, analytics on for the latest build of each live app | Core Pay / IAP, Profile read, Background agent, Music, AI gateway, Ads |
| L4 | By approval | manual owner/admin approval **per service**, with documents (gambling licence and geo list, AI safety attestation, data-protection assessment) | Real money, Unfiltered AI, Matching/location |

Rules:

* **Clean record** means: no open policy strike, no upheld takedown in the window, no build rejected for
  malware/bypass (a confirmed bypass attempt, §3, resets the team to L1 and starts the 180-day clock).
* **Analytics data sent back** is the "proof the apps are used and stable" input. A team that opts every
  build out of analytics (§7) can still reach L2/L3 through a manual review by an admin.
* Mega license holders: same levels (Mega buys review speed, not risk). Admin fast-track exists (SPEC §9.2).
* Downgrades take effect in the next entitlement ticket (≤ 6 h) and immediately on the server.
* Already-declared services above the team's level upload as `pending` and do nothing (SPEC §9.6).
* *Built (audit-fill), progressive unlock:* `racore/levelsauto.go` gathers what ra-core knows (owner's
  license and its age, approved certificate = verified ID, 2FA, live upload devices, live apps, strikes of
  every seat holder) and takes crash-free rate, analytics sessions, installs, payout and "analytics on
  for the latest builds" from `Config.LevelStats` (not wired to a data source yet: those count as not met,
  so automatic L2/L3 waits for the analytics receiver). Thresholds are `DefaultLevelPolicy`. The
  housekeeping loop raises teams (never lowers, never L4, audited `team.level.auto`);
  `GET /v1/dev/level` shows the checks and what the next level is missing.

## 3. Blocking bypass attempts

Three independent layers; any one refusing is enough.

1. **Static scan at `ql pack` and at upload** (`scan` package, re-run by ra-core on every upload and before
   a tester release): undeclared RA service endpoints or JSON-RPC method names; private launcher IPC paths
   (anything that is not `RA_LAUNCHER_SOCK` (authenticated with the one-launch token in `RA_LAUNCH_TOKEN`; `ra.hello` first)), reading the launcher's key directory or receipt files;
   patching or hooking the launcher (references to its binary, `DYLD_INSERT_LIBRARIES`,
   `task_for_pid`, `ptrace` on the launcher); embedded API keys or tokens; code that rewrites its own bundle
   after install. Undeclared use blocks packaging; tampering patterns are high-severity (scan verdict
   `block`, review rejected, admin alerted).
2. **Signed entitlement tickets at runtime**: the launcher only answers methods of services that are in
   the store-signed review receipt **and** in the current signed entitlement ticket for the team. A call
   outside that set fails and is counted; a threshold holds the app (SPEC §9.5 layer 6).
   *Built (audit-fill):* the receipt's `services` and the status ticket's `suspended` map (per live app:
   approved services its team has not unlocked now) are intersected with the manifest at session start
   (`launcher.EntitledServices`); `ra.hello` reports the result. After `MaxRefusedCalls` (50) refused
   calls the session hangs up and `Host.OnRefused` fires once. Layer 1 rules built: `static.bypass.*`
   and `static.secret.embedded_key` (High → verdict blocks) plus `service.undeclared`; self-rewriting
   code is not detected statically.
3. **Server-side enforcement**: every ra-core endpoint behind an SDK re-checks the team's level, the app's
   approved service set and the key scope. Nothing is trusted from the client.

## 4. Store Listing SDK validation

Edits through a key are treated exactly like the Dev page: the same text cleaning, content checks
(18+ words in an "everyone" listing, links, contact data), media checks (`mediacheck`), price rules (no
price above the cap, no "was/now" fake discounts, price changes at most once per 24 h and not within 7
days of a sale), rate limits (60 listing writes per hour per app), and an audit record per change.
Changes to a **live** app's listing go through a **free review** with a target of up to **7 business
days**; the live listing stays as it was until approved. Builds still follow the review rules (a Mega free
weekly expedite, the $10 or $50 paid reviews, or 15 test hours; D26).
*Built (audit-fill):* on a live app, edits of name, tagline, description, genres and tags become a pending
listing change (`racore/listingreview.go`); `PUT /v1/dev/apps/{id}/listing` answers with the unchanged
live fields plus `pendingChange` (its id). The due date is 7 weekdays (UTC, holidays not excluded) after
submission. Rating raises, added content flags, hardware and price apply at once as before (a rating
lower or a flag removal is still `409 rating_change_needs_review`). A newer edit supersedes the pending
one. Reviewers: `GET /v1/review/listing-changes` (oldest first, `overdue` flag, current vs proposed) and
`POST /v1/review/listing-changes/{id}` `{approve, note}` (a rejection needs a note). Developers:
`GET /v1/dev/apps/{id}/listing-changes`. Staff edits apply at once.

## 5. Notifications

Off by default for every app. The developer turns them on per app and chooses whether people may toggle
them; the launcher enforces both (an app with notifications off cannot post; when the toggle is offered
the person's choice wins). Implemented in `launcher/notify.go` policy plus the app setting on the server.

## 6. Data link: any database

RedX is recommended, not required. An app may declare `data.database.kind` as `redx`, `postgres`,
`mysql`, `sqlite`, `mongodb`, `http` (the developer's own API) or `none`; for non-RedX kinds the launcher
shows the host and asks for consent, and the app connects itself. SPEC "RedX required" wording is
updated accordingly.
*Built (audit-fill):* `rarxai` accepts the external kinds with `reason` (required), `mode` `app` (the
developer's server: `host`, lower-case `name[:port]`, must also be in `network.declaredHosts`) or `user`
(the person enters their own server; no host); `sqlite` is a local file (no mode, no host). External
kinds take no RedX settings (minRedx/scope/prefix/engines), no `data.storage` block and no
`data.redx`/`data.storage` service. The install sheet shows one line per kind (`datalink.NeedsOf`), and an
install is undone when the package's database kind, mode or host differs from what the sheet showed.
The launcher holds no key for an external database; the app connects itself (its network rules apply).

## 7. Analytics opt-out

A developer can opt a build out of analytics. That build then cannot use the free review path (15 test
hours); the Mega free weekly expedite and the paid ($10 / $50) reviews still work. Turning analytics back on restores the path for that
build (`ReviewEligibility.analyticsOptOut`).

## 8. RedX and Gendragoon integration points (built by their teams)

* Service ids `redx`, `data.redx`, `gendragoon`, `data.storage` stay reserved in `services/services.go`.
* The launcher forwards `redx.*` / `data.*` and `gendragoon.*` methods to the linked product
  (`launcher/datalinkhost.go`), holding their keys; their SDKs speak the same JSON-RPC.
* Store side: the manifest `data` and `links` blocks (docs/CONNECT.md), the status ticket, and email via
  the shared `mailer` package (docs/EMAIL.md).
* Each team publishes its SDK's method list; ra-core adds them to the service catalog and the static
  scan's endpoint list, and assigns a level with Josh.
* Gendragoon's per-call levels (gendragoon-apps 40e86f4, `sdk/docs/LEVELS.md`) are checked against this
  document in `docs/NEEDS_JOSH.md` item 20: Rotten Apple gates services, not calls, so its L3/L4 calls
  are not enforced here yet; a proposal is there.
