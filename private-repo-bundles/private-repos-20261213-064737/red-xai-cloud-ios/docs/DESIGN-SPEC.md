# Red-XAI Cloud for iOS — design spec

Status: design + buildable scaffold (mock data). Not submitted. No App Store Connect app exists yet.
Owner: Red-XAI LLC · Bundle ID `com.redxai.cloud` · Team `NZPU8H843J` · iOS 17+ · iPhone and iPad · SwiftUI only (native).

Companion files: [API-MAP.md](API-MAP.md) (every route per screen) · [SECURITY.md](SECURITY.md) · [APP-STORE.md](APP-STORE.md) · [OPEN-QUESTIONS.md](OPEN-QUESTIONS.md) · mockups in [`Design/mockups/`](../Design/mockups).

![All screens](../Design/mockups/00-overview.png)

---

## 1. Purpose

Red-XAI Cloud is a paid companion app ($9.99, one-time) that lets a Red-XAI customer **use and manage their Red-XAI cloud from an iPhone or iPad**: check that their sites and databases are up, ship a deploy, read logs, restart or stop something, add a domain, mint or revoke an API key, see compute capacity, watch plan usage, and get an alert when something needs attention.

It is a control surface for an existing service, not a second backend. It talks to the same server (`redxd`) and the same RedX account the web control panel uses.

What it is not: a code editor, a terminal, a place to sign up a brand-new customer (v1 sends sign-up to the web), or a way around Apple's payment rules (see [APP-STORE.md](APP-STORE.md)).

## 2. What Red-XAI cloud is (found in the repos)

"RedX Host and DB" is one merged service. The pieces below are what exists in code today, and what the app assumes. Legend used everywhere in these docs:

- **VERIFIED**: read from source (route and shape confirmed).
- **ASSUMED**: not in the code today; the app needs a server change or a decision from JF. Every assumed item is listed in [OPEN-QUESTIONS.md](OPEN-QUESTIONS.md).

| Piece | What exists | Source |
|---|---|---|
| One RedX account, shared across Red-XAI apps | `redxd` runs its own accounts service at `/v1/accounts/*`: sign-up, email activation, TOTP and phone-call 2FA, login, refresh, logout. Usernames 7–32 chars (≥3 letters, letters/digits/`_ . -`); passwords 12+ with upper, lower, digit and special; age 13+; 2FA is required (a password alone never gets a session). | RedX `host/acct/*` (local `deploy` branch) · VERIFIED |
| Hosting (sites and apps) | `/v1/hosted/apps…`: create, deploy (zip, GitHub repo, container image; direct / canary / blue-green), start/stop, rollback/promote, env and write-only secrets, logs (runtime + access, search, 15 s live tail, download), custom domains with DNS verification, health, usage. Kinds: `static`, `container`, `process`. Rootless podman, per-tenant uid. | `host/apps_api.go`, `docs/hosting-apps.md` · VERIFIED |
| Databases (BoxQL) | `/v1/dbs` (list, create), `/v1/db/{name}/bx` BoxQL console, path API, drop (confirm header). A tenant sees only its own databases (names are namespaced). | `host/tenant.go`, `docs/api.md` · VERIFIED |
| API keys | `/v1/keys`: tenant keys are bound to **one database** (read / write / admin, optional path prefix, TTL, rotate, revoke). Dangerous ops need `X-RedX-Confirm`. | `host/server.go`, `host/danger.go` · VERIFIED |
| Hosting plans | Six tiers (Basic $20 · Bronze $45 · Silver $60 · Gold $80 · Platinum $90 · Emerald $100 per month; annual = 10×). Quotas: traffic, storage, host on/off switches, apps, domains, log retention. 3-day read-only grace then suspended; nothing is deleted. `GET /v1/billing/me` returns `access` = `full` / `readonly` / `suspended` / `none`. Sold on the web through Stripe. | `docs/billing.md`, `host/billing_api.go` · VERIFIED |
| Compute pool | The Host control panel has a **node fleet**: add a node (PC or VPS, labels such as `gpu`), one-time agent token plus install command, live heartbeat (CPU, RAM, disk, docker/cloudflared readiness), rotate token, remove, capacity summary. Jobs go to the least-loaded online node. | `Red-XAIHost-8612` `api/routes/nodes.ts`, `api/agent.ts` · VERIFIED (panel only; cookie-session oRPC) |
| Owner panel | Owner-role accounts get `/v1/owner/*` (overview, accounts, dbs, audit; kick / ban / terminate). | `host/accounts_owner.go` · VERIFIED |
| Two API key types | "Per-database file key" = `/v1/keys` (above). "Main hosting key" = an account-level key for the hosting API and CLI. The code has no separate route for it: tenant keys are DB-bound. | ASSUMED (see Open Questions) |
| GPU in the compute pool | Nodes carry free-form labels (the form hints `gpu, eu-west`); the panel has no first-class GPU fields (model, VRAM). | ASSUMED (labels are used as the GPU flag) |
| Multi-DB attach | A hosted app binds **one** database at create time (`db`). Attaching several is not in the code. | ASSUMED |
| Push alerts | No device registration or alert feed exists. A tenant has `GET /v1/hosting/activity` (per-database request/error/denied counts). redxd also emits update/account events internally. | ASSUMED |

Where this was read: the public repo `grimvirusoffical-source/RedX` (HEAD `acddd62`) has accounts-OIDC, billing and tenants. The accounts service (`host/acct`) and hosted apps (`/v1/hosted`) are in the local working copy `redx-deploy` (branch `deploy`, HEAD `b074b5e`, 2026-10-21) and in the `Red-XAIHost-8612` panel's integration branches. **Confirm those are what runs in production** before the first live build.

## 3. Principles

1. **Status first.** The first screen answers "is everything up, and am I about to hit a limit?" in one glance.
2. **Phone-sized work only.** Read, restart, deploy a known source, roll back, add a domain, rotate a key. Authoring happens elsewhere.
3. **Risky means Face ID.** Anything that creates a secret, deletes data, or changes traffic asks for Face ID first, then the server's own confirmation (`X-RedX-Confirm`).
4. **The server is the authority.** The app never decides plan access: it shows `access` from the server and handles `402` / `403` / `429` the same way the web panel does.
5. **Honest empty and lapsed states.** A lapsed plan is read-only for 3 days, then suspended, never deleted. Say so.
6. **Brand.** Dark only: `#0A0B0D` background, `#111317` cards, 1 px `#23262D` hairlines, red `#FF2B36` as the single accent; green / amber / red / blue only for status. Same tokens as the web panel (`Core/Theme.swift`).

## 4. Navigation

Five tabs, one `NavigationStack` each (a `NavigationSplitView` sidebar on iPad, same screens).

```
Home        Overview ─ Alerts (bell)
Sites       Sites list ─ New site ─ Site detail [Deploys | Logs | Domains | Env]
Data        Databases ─ New database ─ Database detail (BoxQL console)
Compute     Nodes ─ Node detail ─ Add node
More        API keys ─ Plan & billing ─ Alerts ─ Settings ─ (Owner, owner accounts only; phase 2)
```

Launch path: **Lock** (Face ID, if enabled and a session exists) → **Overview**. No session → **Sign in** → **Two-step** → **Overview**.

## 5. Screens and flows

Each screen lists what it shows, what you can do, and the API calls (full detail in [API-MAP.md](API-MAP.md)). Mockup files are in `Design/mockups/`.

### 5.1 Sign in — `01-sign-in.png`
- Fields: username or email, password (show/hide). Hints echo the real rules (12+ chars, upper/lower/digit/special). Continue is disabled until the password meets the length rule (the server still decides).
- `Create an account` and `Help signing in` open the web (v1 has no in-app sign-up; see APP-STORE.md on Guideline 5.1.1(v)).
- Errors: `401 credentials` ("Wrong username, email or password"), `429 locked` (back-off), `403 not_activated` (activation email pending).
- If the account has no second factor yet the server answers `next: "2fa_setup_email"`: show "Finish setup from the link we emailed you", because a password alone must never be able to enrol a factor.
- API: `POST /v1/accounts/login` → `next: "2fa"` with a short-lived **flow token** and `methods`.

### 5.2 Two-step verification — `02-two-factor.png`
- Segmented control: **Authenticator** (6-digit TOTP, auto-submits at 6 digits, one-time-code autofill) or **Phone call** ("Call me" places a Twilio Verify call, then enter the spoken code). Methods shown come from the login response (`totp`, `call`; `sms` is false today).
- "Trust this iPhone for 30 days" maps to the server's trusted-device token (`device` in the response), kept in the Keychain.
- On success the app stores the session and refresh tokens in the Keychain and loads Overview.
- Errors: `401 flow` (expired, start over), `429 locked/budget` (too many wrong codes; the server may email an unlock link: show that text).
- API: `POST /v1/accounts/login/2fa` (`X-RedX-Flow`), `POST /v1/accounts/login/call`.

### 5.3 Lock — `12-lock.png`
- Shown on cold start and after the app has been in the background (immediately, configurable later), when Face ID lock is on and a session exists. Face ID with device-passcode fallback. Cancel keeps the app locked; nothing renders behind the lock.
- No API call. See SECURITY.md.

### 5.4 Overview — `03-dashboard.png`
- Header: account name, plan name, bell with unread count.
- **Status card**: "All systems running" (green) or "Plan needs attention" (amber) from `billing/me.access`; counts for sites live / allowed, databases, nodes online / total.
- **Usage card**: traffic this cycle, storage, host on/off switches, each against the plan quota (bars turn amber at 60%, red at 85%).
- **Requests** sparkline (7 days).
- **Recent** 2 alerts; tap the bell for all.
- Pull to refresh; auto-refresh every 60 s while visible.
- API: `GET /v1/hosted/apps` (running count, limits), `GET /v1/dbs`, `GET /v1/billing/me` (plan, access, `usage` with quota and counters), nodes (assumed), alerts (assumed). Requests 7-day series needs a server field (assumed; see API-MAP).

### 5.5 Sites — `04-sites.png`
- List of hosted apps with status dot and pill (Running, Stopped, Canary n%), default hostname, kind (`static`, `container`, `process`), current deploy, bound database.
- Filter: All / Running / Stopped. `New` opens the new-site sheet (name, kind). Over-quota create returns `402 app_quota`: show an upgrade prompt that follows APP-STORE.md.
- Read-only banner when `access` is `readonly`; empty state when none.
- API: `GET /v1/hosted/apps`, `POST /v1/hosted/apps`.

### 5.6 Site detail — `05-site-detail.png`
Header: name, kind, status pill, public URL. Action row: **Deploy**, **Start/Stop**, **Rollback**.
- **Deploys**: version, strategy (direct / canary / blue-green), source (archive, GitHub ref, image), status; promote or roll back a canary or standby. `GET /v1/hosted/apps/{id}/deploys`, `POST …/deploy`, `…/rollback`, `…/promote`.
- **Logs**: runtime / access toggle, search, tail (the server's live tail runs at most 15 s, so the app polls and re-opens it), download (share sheet). Status codes are coloured (4xx amber, 5xx red). `GET …/logs?kind=&q=`, `?stream=1`, `…/logs/download`. Retention follows the plan (1–90 days).
- **Domains**: default hostname (always verified) and custom domains with the DNS records to create (CNAME, TXT `_redx-challenge.<domain>` or an HTTP token), method picker (cname / txt / http), "Check now". `GET/POST …/domains`, `POST …/domains/{d}/verify`, `DELETE …/domains/{d}`. Over the plan's domain cap returns `domain_quota`.
- **Env**: variables (names `[A-Z_][A-Z0-9_]*`) and write-only secrets (values never come back, only a mask). Changing either sets `needsRedeploy`; the app offers Restart (counts as one host switch). `PUT …/env`, `PUT/DELETE …/secrets/{name}`.
- **Danger**: delete site → Face ID → typed name → `DELETE /v1/hosted/apps/{id}` with `X-RedX-Confirm: deleteHostedApp`.
- **Deploy sources on a phone**: re-deploy the last source; deploy a GitHub `owner/repo` at a ref; deploy a container image; upload a zip from Files or the share sheet (`POST …/archive`, `application/zip`).
- Start/stop count against the plan's monthly **host switch** budget; the app shows "3 of 10 used" before spending one and handles `402 host_switch_quota`.

### 5.7 Databases — `06-databases.png`
- List of the account's BoxQL databases (logical name; the physical name `t<10hex>_<name>` is shown small), status, plus size, boxes and key count when the server provides them.
- `New` creates one (`POST /v1/dbs`, needs an active or trialing plan: `402 plan_required` otherwise, `409 name_unavailable` for reserved or taken names).
- Detail = **BoxQL console**: a monospaced editor, Run, result table (columns, rows, count, `access: index:<name> | scan`). Queries that write (`Add`, `Set`, `Delete`, `Tx`) ask Face ID first. Errors show `line:col` from the server.
- **Browse**: box list and record paging through BoxQL (`{Get[]} = file:Box[...] -> [...] , Limit = n`), never raw file access.
- **Attach**: bind a database to a site (see Site detail). v1 maps to the single `db` field; multi-DB attach is assumed.
- **Drop**: Face ID + type the name → `DELETE /v1/db/{name}?confirm={name}` with `X-RedX-Confirm: deleteDatabase`. Counts as a host switch.
- API: `GET /v1/dbs`, `POST /v1/dbs`, `POST /v1/db/{name}/bx`, `DELETE /v1/db/{name}`, `GET /v1/hosting/activity` for the request/error/denied counters.

### 5.8 API keys — `07-api-keys.png`
- Segmented: **Database keys** (VERIFIED) and **Hosting key** (ASSUMED).
- Database keys: label, scope pill (read / write / admin), database, prefix, created, expiry, status (`active`, `expired`, `revoked`). Long-press: Rotate, Revoke.
- New key sheet: database, scope, label, path prefix (`file`, `file:Box`, `file:Box.Field`), expiry. Face ID → server confirm → **reveal once** screen: monospaced key, Copy (clipboard item expires after 60 s and is local-only), then it is gone. Never stored on the device, never logged.
- Plan note: a key minted under an active plan becomes read-only with the plan and stops after the grace.
- API: `GET /v1/keys`, `POST /v1/keys`, `POST /v1/keys/{id}/rotate`, `DELETE /v1/keys/{id}` (each with `X-RedX-Confirm`). The account-level hosting key is assumed (`/v1/keys/hosting`).

### 5.9 Compute — `08-compute.png`
- Pool summary: online cores, memory, GPUs. Cards per node: name, kind chip (CPU / GPU / PC), status, CPU and memory gauges, readiness chips (podman, tunnel), labels, last seen.
- **Add node**: name, kind, labels (`gpu`, region) → server returns a **one-time agent token** and install commands (Linux one-liner, Windows PowerShell) → Copy / AirDrop-friendly share. Token is shown once.
- Node detail: rotate token (Face ID), disable, remove (Face ID), recent heartbeats, which sites replicate here.
- API: the panel's oRPC `nodes.list / create / update / rotateToken / remove / capacity`. There is no token-authenticated REST surface for a customer today: ASSUMED `/v1/compute/nodes…`. Quota for nodes per plan is also unknown (Open Questions).

### 5.10 Plan & billing — `09-billing.png`
- **Current plan**: tier, status, renewal date, interval, and the lapse banner ("read-only for 3 days, then suspended, nothing deleted") when `access` is `readonly` or `suspended`.
- **Plans**: the six tiers with quotas, current one highlighted. Buying or changing a plan **in the app is In-App Purchase** (StoreKit 2): see [APP-STORE.md](APP-STORE.md). Restore Purchases and Manage Subscription (Apple's page) are always present.
- Existing web (Stripe) subscribers sign in and see their plan read-only; they are not asked to buy again.
- **Host on/off**: the master hosting switch (`POST /v1/billing/hosting`), with remaining switches.
- API: `GET /v1/billing/me`, `GET /v1/billing/plans` (names, quotas, `enabled`), `POST /v1/billing/hosting`, `POST /v1/billing/portal` (web-subscription management), and the assumed `POST /v1/billing/apple/transaction` to link an App Store purchase to the account.

### 5.11 Alerts — `10-alerts.png`
- **Activity**: a timeline (deploy finished / failed, site or node down, quota past 80% and 100%, domain verified, plan past due or renewing, new sign-in from a new device).
- **Rules**: per-type push toggles (deploy, down, quota, billing, security). Permission is requested only when the user turns the first one on.
- Delivery: APNs push (server sends, see SECURITY.md for payload privacy). Until the server sender exists the feed is built on open from polling (`/v1/hosted/apps` health, `/v1/billing/me`, `/v1/hosting/activity`).
- API: `POST /v1/devices` (register APNs token), `GET /v1/alerts`. Both ASSUMED.

### 5.12 Settings — `11-settings.png`
- Account card (username, masked email, 2FA status).
- Security: Face ID lock toggle and timeout, "risky actions ask Face ID" (always on, informational), trusted devices, two-step settings (opens web).
- Notifications → Alerts rules.
- Server (read-only host name), appearance (dark), version, Sign out (revokes the session with `POST /v1/accounts/logout`, wipes Keychain items).
- Support, privacy policy, terms links. Account deletion: not offered in v1 because there is no in-app sign-up (see APP-STORE.md).

### 5.13 Owner (phase 2, owner-role accounts only)
Not in the scaffold. For JF: `/v1/owner/overview`, `/accounts`, `/dbs`, `/audit`; kick, ban, terminate (typed `TERMINATE`). Hidden unless `account.roles` contains `owner`; the server enforces it regardless.

## 6. Cross-cutting behaviour

**Plan states.** `access` drives the whole UI. `full`: everything. `readonly`: reads work, every create/deploy/write control is disabled with the banner. `suspended` / `none`: data screens show a plan-required state with the upgrade path; Billing stays usable.

**Errors.** One mapping (`APIError`): 401 → refresh once, else sign-in; 402 `plan_required` / `plan_readonly`; 402/429 `quota_exceeded` with `limit` (`storage_quota`, `traffic_quota`, `host_switch_quota`, `app_quota`, `app_disk_quota`); 428 `confirm_required` (the app always sends the confirm header after Face ID, so this means a client bug); 429 back-off with `Retry-After`; transport errors keep cached data on screen.

**Offline.** Last good Overview, sites and keys list are cached in memory only (no on-disk cache of key metadata or logs in v1). Mutating controls are disabled offline.

**iPad.** Sidebar navigation, two-column Sites and Data (list + detail), logs full width.

**Accessibility.** Dynamic Type (monospaced values scale), VoiceOver labels on every status dot ("Running", "Offline"), no information by colour alone (pill text always present), reduced motion respected.

**Localization.** English first; strings in the string catalog; numbers and dates via `Formatter`s.

**Refresh.** Pull to refresh everywhere; Overview 60 s; logs tail while visible; everything stops when the app is backgrounded.

## 7. Where Red-SecretsXAI (rsx) is used

Server side, redxd already uses rsx for account records, tokens, secrets and backups; the app does not touch that. In the app, rsx belongs only where the app itself must encrypt something:
1. Sealing an exported key bundle or a node install bundle before it leaves the app (AirDrop, Files).
2. Optional encrypted QR / `.Red_SecretXAI` hand-off of a new API key to another device.
Both are v1.1. The scaffold has a `SealProviding` protocol and **no implementation**. When built, the app links `RSXCore.xcframework` produced in CI from the private rsx repo (same approach as the Red-SecretsXAI messenger). rsx is not reimplemented and its source is never copied into this repository.

## 8. Technical overview (scaffold)

- SwiftUI, iOS 17+, `@Observable` app state, no third-party dependencies.
- `Networking/`: `Endpoint` (one place for every route, each tagged `verified` or `assumed`), `APIClient` (Bearer session, one automatic refresh on 401, `X-RedX-Confirm`, error mapping), `Models`.
- `Data/`: `CloudRepository` protocol with `MockCloudRepository` (default, design data) and `LiveCloudRepository` (real endpoints; assumed ones throw "not available yet"). Set `REDX_LIVE_API=1` to try live.
- `Security/`: `KeychainStore` (WhenUnlockedThisDeviceOnly), `SessionTokens`, `BiometricGate` (LocalAuthentication), `SealProviding` (rsx seam).
- `Features/`: one folder per screen group.
- CI: GitHub Actions on `macos-26`, XcodeGen, unsigned simulator build, no secrets.

## 9. Phasing

- **v1.0**: sign-in + 2FA, lock, overview, sites (list, detail, logs, restart/stop, deploy a known source, domains), databases (list, console), keys (database keys), billing status + IAP, alerts feed (polled), settings.
- **v1.1**: push alerts (needs server sender), compute node management, hosting key, zip upload from Files, rsx key hand-off.
- **v1.2**: iPad two-column polish, widgets (site status), owner panel for owner accounts.
