# API map — screen by screen

Base URL: **ASSUMED** `https://api.red-xai.com` (`Config.apiBase`). The web panel already links to `https://api.red-xai.com/v1/console/`. Confirm the production host.

Auth, as implemented in `Networking/`:
- **Account session**: after sign-in the server returns a session token (`rxs1.…`) and a refresh token (`rxr1.…`). Send `Authorization: Bearer <session>` (the server also accepts `X-RedX-Session`). On `401` the client swaps the refresh token once at `POST /v1/accounts/token` and retries; if that fails the user signs in again. Both tokens live only in the Keychain.
- **Flow token**: mid sign-in only, in `X-RedX-Flow`.
- **Dangerous operations** need `X-RedX-Confirm: <operation-id>` after authentication (`createKey`, `revokeKey`, `rotateKey`, `deleteDatabase`, `deleteHostedApp`). The app asks Face ID first, then sends the header. Order on the server: 401, then 403, then 428 `confirm_required`.
- Error bodies come in three shapes (`{"error":"text"}`, `{"error":"code","message":"…"}`, `{"error":{"code","message"}}`); `ErrorBody` reads all three.

Status column: **V** = VERIFIED in source (file named), **A** = ASSUMED / needs server work. Every route is one function in `Networking/Endpoint.swift` (`RedXAPI`), tagged the same way.

## 1. Sign in and two-step (screens 5.1, 5.2)

| Action | Request | Used from the response | Status / source |
|---|---|---|---|
| Show sign-up rules | `GET /v1/accounts/rules` | `rules.username`, `rules.password`, `methods` | V `host/acct/service.go` |
| Sign in | `POST /v1/accounts/login` `{login, password}` (login may be username or email) | `next` = `2fa` \| `2fa_setup_email`; `token` (flow); `methods.{totp,call,sms}` | V |
| Place voice call | `POST /v1/accounts/login/call` (`X-RedX-Flow`) | `calling`, masked `phone` | V |
| Verify code | `POST /v1/accounts/login/2fa` `{method: "totp"\|"call", code}` (`X-RedX-Flow`) | `next: "done"`, `token`, `refresh`, `refreshExpiresMs`, `account`, optional `device` | V |
| Who am I | `GET /v1/accounts/me` | `account{id, username, email, roles, twoFactor, phone}`, `amr`, `expiresMs` | V |
| Refresh | `POST /v1/accounts/token` `{grant_type:"refresh_token", refresh_token}` | new `token`, `refresh`, `expiresMs` | V (409 `refresh_grace` means a just-rotated token: retry once with the stored one) |
| Sign out | `POST /v1/accounts/logout` | `{ok:true}` | V |
| Account unlock (budget hit) | emailed link → web | — | V (`unlock` route; opened on the web) |

Errors: `401 credentials`, `403 not_activated`, `429 locked / budget / rate`, `401 flow`, `400 method`, `502 call`.

## 2. Overview (5.4)

| Data | Request | Fields | Status |
|---|---|---|---|
| Sites live, plan caps | `GET /v1/hosted/apps` | `apps[]`, `limits{apps,cpu,memoryMB,diskMB,logDays,domains}`, `usage{apps,diskBytes,running}`, `access`, `suspended`, `readonly` | V `host/apps_api.go` |
| Databases | `GET /v1/dbs` | `dbs[]`, `logical{}`, `readonly`, `suspended` | V `host/tenant.go` |
| Plan, usage | `GET /v1/billing/me` | `plan`, `status`, `access`, `interval`, `periodEnd`, `usage{trafficBytes,storageBytes,hostSwitches,quota{…}}` | V `host/billing_api.go`, `billing/quota.go` |
| Nodes | `GET /v1/compute/nodes` | see §6 | A |
| Recent alerts | `GET /v1/alerts` | see §8 | A |
| Requests, 7 days | none | per-day request counts. The only tenant counter today is `GET /v1/hosting/activity` (`dbs[].requests`, `errors`, `denied[]`), which is per database since the process started. A 7-day series needs a new server rollup | A |

## 3. Sites (5.5) and site detail (5.6)

| Action | Request | Notes | Status |
|---|---|---|---|
| List | `GET /v1/hosted/apps` | summary fields: `id, name, kind, running, host, db, current, health` | V |
| Create | `POST /v1/hosted/apps` `{name, kind: static\|container\|process, db?}` | name `[a-z0-9-]`; errors `402 app_quota`, `402 plan_required`, `400 invalid app name` | V |
| Detail | `GET /v1/hosted/apps/{id}` | `deploys[], domains[], env, secrets (masked), limits, runtime, diskBytes, needsRedeploy, canary, standby` | V |
| Deploy (zip) | `POST /v1/hosted/apps/{id}/archive?strategy=` body = zip bytes | static/container sources | V |
| Deploy (repo / image) | `POST /v1/hosted/apps/{id}/deploy` `{source, repo, ref, image, dockerfile, strategy, canaryPct}` | `strategy` `direct` \| `canary` \| `blue_green`; canaryPct 1–100 (default 10) | V |
| Deploy history | `GET …/deploys` | `id, version, sequence, status, strategy, source, ref, error` | V |
| Rollback / promote | `POST …/rollback`, `POST …/promote` | | V |
| Start / stop | `POST …/start`, `POST …/stop` | consumes one `host_switch_quota` switch only if state changes | V |
| Health, usage | `GET …/health`, `GET …/usage` | `health`, `diskBytes`, `limits`, plan state | V |
| Logs | `GET …/logs?kind=runtime\|access&q=` | `text/plain`, one line `time \t kind \t message`; `?stream=1` live tail ≤15 s; `…/logs/download` | V `host/apps_logs.go` |
| Domains list | `GET …/domains` | `name, kind, verified, method, records[], http, token` | V |
| Add domain | `POST …/domains` `{name, method: cname\|txt\|http}` | `409 domain_taken`, `domain_quota` | V |
| Verify domain | `POST …/domains/{d}/verify` | | V |
| Remove domain | `DELETE …/domains/{d}` | | V |
| Env vars | `PUT …/env` `{vars:{NAME:value}}` | `REDX_KEY`, `REDX_URL` refused; sets `needsRedeploy` | V |
| Secrets | `PUT …/secrets/{name}` `{value}`, `DELETE …/secrets/{name}`, `GET …/secrets` (masked) | write-only | V |
| Delete site | `DELETE /v1/hosted/apps/{id}` + `X-RedX-Confirm: deleteHostedApp` | | V |
| Attach more than one database | `PUT /v1/hosted/apps/{id}/dbs` | the code binds one `db` at create | A |

Plan gates on every write: no plan → `402 plan_required`; lapsed inside the grace → `402 plan_readonly`; cross-tenant ids are `404` (the app cannot tell that another tenant's name exists).

## 4. Databases (5.7)

| Action | Request | Notes | Status |
|---|---|---|---|
| List | `GET /v1/dbs` | physical names plus `logical` map | V |
| Create | `POST /v1/dbs` `{name}` | → `{ok, name (physical), logical, seq}`; `402 plan_required`, `409 name_unavailable` | V |
| BoxQL | `POST /v1/db/{physical}/bx` `{q, params?, explain?}` | result `{kind, columns, rows, count, affected, access}`; `400` with `line:col`; limits in `docs/boxql.md` | V `docs/api.md` |
| Path read / write | `GET/PUT/DELETE /v1/db/{db}/path/{file}:{Box}[ID=n].Field` | optional record editor (v1.1) | V |
| Drop | `DELETE /v1/db/{physical}?confirm={physical}` + `X-RedX-Confirm: deleteDatabase` | counts as a host switch | V |
| Per-database counters | `GET /v1/hosting/activity` | `dbs[]{name, logical, requests, errors, denied[]}` | V `host/activity.go` |
| Size, box count, key count per database | none | the list returns names only; sizes need a server field | A |

## 5. API keys (5.8)

| Action | Request | Notes | Status |
|---|---|---|---|
| List | `GET /v1/keys` | `keys[]{id, scope, db, prefix, label, created, expires, revoked, status, rate_rps, rate_burst, rotated_from}` (only keys the account owns) | V `host/server.go` (`KeyView`) |
| Create | `POST /v1/keys` `{db, scope, prefix, label, ttl, rate_rps, rate_burst}` + `X-RedX-Confirm: createKey` | secret returned once; tenant keys must name a database the account owns (`db:"*"` → 404) | V `host/tenant.go` |
| Rotate | `POST /v1/keys/{id}/rotate` + `rotateKey` | | V |
| Revoke | `DELETE /v1/keys/{id}` + `revokeKey` | | V |
| Hosting key (account-level) | `GET/POST /v1/keys/hosting` | no such route; JF's notes say a "main hosting key" exists | A |

## 6. Compute (5.9)

The node fleet exists in the Host panel (`Red-XAIHost-8612`): oRPC procedures behind a cookie session at `/api/rpc`: `nodes.list`, `nodes.create {name, kind: pc|vps, labels}` (returns the one-time agent `token` plus `linuxCommand`, `windowsCommand`, `manualCommand`), `nodes.update`, `nodes.rotateToken`, `nodes.remove`, `nodes.capacity {total, online, cores, memoryMb, diskGb, dockerReady, tunnelReady}`. Node rows carry `status` (`pending|online|offline|disabled`), `cpuCores`, `memoryMb`, `diskGb`, `dockerAvailable`, `cloudflaredAvailable`, `labels`. Agents talk to `/api/agent/{hello,heartbeat,job,usage}` with their own bearer token (not the app's concern).

| Action | App request (proposed) | Maps to | Status |
|---|---|---|---|
| List + capacity | `GET /v1/compute/nodes` | `nodes.list`, `nodes.capacity` | A (needs a token-auth REST or an oRPC bearer mode) |
| Add node | `POST /v1/compute/nodes` | `nodes.create` | A |
| Rotate token / disable / remove | `POST …/{id}/rotate`, `PATCH …/{id}`, `DELETE …/{id}` | `nodes.rotateToken/update/remove` | A |
| GPU model / VRAM / live CPU and memory % | node fields | the agent heartbeat reports cores and memory; GPU is only a label | A |

## 7. Plan and billing (5.10)

| Action | Request | Notes | Status |
|---|---|---|---|
| Plan status | `GET /v1/billing/me` | `enabled, active, plan, status, access, interval, periodEnd, portal, quota, usage` | V |
| Tiers and quotas | `GET /v1/billing/plans` (public) | tier rows monthly + annual with `quota`, `enabled`, publishable key | V |
| Hosting on/off | `POST /v1/billing/hosting` `{action:"on"\|"off"}` | counts as a switch; `402 host_switch_quota` | V |
| Web subscription management | `POST /v1/billing/portal` → `url` | Stripe customer portal; see APP-STORE.md for when the app may show it | V |
| Web checkout (not used in the app) | `POST /v1/billing/checkout {plan, interval, idempotencyKey}` | Stripe Elements; replaced by StoreKit in the app | V |
| Link an App Store purchase to the account | `POST /v1/billing/apple/transaction {signed_transaction}` | host verifies with the App Store Server API, then sets the plan row; plus App Store Server Notifications V2 → `POST /v1/billing/apple/notifications` | A |

Tier data (quotas) from `docs/billing.md`: Basic 10 GB traffic / 1 GB / 2 switches; Bronze 50 / 5 / 5; Silver 150 / 20 / 10; Gold 500 / 50 / 20; Platinum 1 TB / 100 GB / 40; Emerald 5 TB / 500 GB / unlimited. Apps per tier (`hosting-apps.md`): 1, 2, 4, 8, 16, 32.

## 8. Alerts (5.11)

| Action | Request | Status |
|---|---|---|
| Register for push | `POST /v1/devices {apns_token, env, platform}`; `DELETE /v1/devices/{id}` on sign-out | A |
| Alert feed | `GET /v1/alerts?since=` → `[{id, kind: deploy\|quota\|node\|domain\|security\|billing, title, detail, at}]` | A |
| Polling fallback until the feed exists | `GET /v1/hosted/apps` (`health`, `running`), `GET /v1/billing/me` (`access`, usage fractions), `GET /v1/hosting/activity` (errors) → derive alerts on the device | V |
| Server-side signals that already exist | `GET /v1/apps/events` (Accounts events: kicked, banned, terminated, deleted), `GET /v1/updates/events` (WebSocket, host admin only), audit log | V (not tenant-facing) |

## 9. Settings (5.12) and owner (5.13)

| Action | Request | Status |
|---|---|---|
| Account card | `GET /v1/accounts/me` | V |
| Sign out | `POST /v1/accounts/logout` | V |
| Two-step settings, trusted devices | web (`red-xai.com`) | n/a in v1 |
| Owner overview / accounts / dbs / audit | `GET /v1/owner/overview`, `/accounts?q=`, `/accounts/{id}`, `/dbs`, `/audit` | V `host/accounts_owner.go` (owner role only) |
| Owner moderation | `POST /v1/owner/accounts/{id}/kick`, `/ban {reason, untilMs}`, `/terminate {reason, confirm:"TERMINATE"}` | V |

## 10. Rate limits to design around

Sign-in: 0.5 req/s with burst 10 per IP; 2FA 1 req/s burst 10; voice call 3 per account then 1/min; failed-auth throttle 20/min per IP on key routes. The app never auto-retries a sign-in or code call.
