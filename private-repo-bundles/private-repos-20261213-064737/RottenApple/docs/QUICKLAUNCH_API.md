# Store API used by QuickLaunch

The contract between ra-core (this repo) and QuickLaunch (`/workspace/quicklaunch`, its
`docs/STORE_CONTRACT.md`). Shapes here are stable: additions are new optional fields; nothing listed
here is renamed or removed without a new route. Errors are `{"error": code, "message": text}`.

Auth: **token** = profile token `ra_pat_…` or session `ra_sess_…` (`Authorization: Bearer`), with the
scope shown; **key** = upload API key (`X-RA-Key`); **session** = signed-in session; **fresh 2FA** = a
session that completed 2FA within the step-up window.

## Devices and uploads (R18)

| Route | Auth | Body → answer |
|---|---|---|
| `POST /v1/dev/devices` | session + fresh 2FA | `{name, kind: "software"\|"secure-enclave", publicKey}` → device (max 20 active per developer) |
| `GET /v1/dev/devices`, `DELETE /v1/dev/devices/{id}` | session (+ fresh 2FA to remove) | |
| `POST /v1/uploads/challenge` | key | → 201 `{nonce, expiresMs, team}`; sign `devicekey.UploadMessage` with the device key |
| `POST /v1/uploads` | key + device proof | `{size, sha256, device: {fingerprint, nonce, signature (base64)}}`; 403 `device_required` / `bad_device_signature`; staff exempt |

## Review eligibility (stable)

`GET /v1/dev/builds/{id}/review-eligibility` (token, `store.builds.read`) and
`GET /v1/builds/{id}/review-eligibility` (key) answer:

```json
{"build":1,"testedMs":0,"requiredMs":54000000,"hours":0,"requiredHours":15,"accounts":0,"sessions":0,
 "mega":false,"staffExempt":false,"eligible":false,"path":"","options":["paid_review","expedited_review","record_test_hours","mega_license"],
 "paidReviewCents":1000,"expeditedCents":5000,"analyticsOptOut":false,"slaHours":72,"expeditedSlaHours":6,"megaFreeExpediteLeft":0}
```

`path`: `mega` (a free weekly expedited review) | `staff` | `test_hours` | `""`. `options` may contain
`submit`, `paid_review` ($10, 3-day decision), `expedited_review` ($50, ≤6h decision), `record_test_hours`,
`enable_analytics` (the build is opted out of analytics: the 15-hour path is closed), `mega_license`.
`slaHours` is the paid-review decision deadline, `expeditedSlaHours` the expedited one, and
`megaFreeExpediteLeft` how many free Mega expedites remain this week. `PUT /v1/dev/builds/{id}/analytics {enabled}`
turns analytics on/off for a build.

## Test sessions (stable, heartbeat added)

| Route | Auth | Body → answer |
|---|---|---|
| `POST /v1/test-sessions` + `X-RA-Device` | tester token (`store.read`) | `{buildId, heartbeats?}` → 201 `{session, ticket, capMs, heartbeatMs, abandonAfterMs}` |
| `POST /v1/test-sessions/{id}/heartbeat` | same account | `{ticket}` → `{session}`; 409 `session_ended` / `session_abandoned` |
| `POST /v1/test-sessions/{id}/end` | same account | `{ticket}` → `{session, progress}`; 409 `session_ended` |

Counting (server clock only): one session counts at most 4 h; one account and one device at most 5 h
per build; overlaps of the same account or device count once; edited rows count 0. A session that is
**never ended** counts only up to its **last heartbeat** once it has been silent for `abandonAfterMs`
(15 min) or has passed the cap; with no heartbeat it counts 0. A session ended explicitly counts up to its last sign of life when it was silent longer than
`abandonAfterMs` (see below). Send a heartbeat every `heartbeatMs` (60 s) while the app runs.

**Strict end rule (QA B13, the default for every session).** A session that is ended more than
`abandonAfterMs` (15 min) after its last sign of life (the start, or the last heartbeat) counts only up to
that sign of life, so **zero heartbeats and a late end = 0**, whatever the client sends. The only grace:
a session ended within `abandonAfterMs` of its start counts in full (a short run that ended before its
first heartbeat). `"heartbeats": true` at start is still accepted but no longer changes anything.
**Breaking for clients that never heartbeat:** their sessions longer than 15 min now count 0.
A session silent for `abandonAfterMs` no longer blocks a new
session on the same device (`session_open`).
Testers need an accepted invite (R39) and, by default, a verified email (D21).

## Testers (R39)

`GET/POST /v1/dev/apps/{id}/testers` (`{email}`), `DELETE /v1/dev/apps/{id}/testers/{invite}`,
`POST /v1/dev/apps/{id}/tester-builds` (`{buildId}`); tester side `GET /v1/tester/invites`,
`POST /v1/tester/invites/{id}/accept|decline`, `GET /v1/tester/apps`,
`GET /v1/tester/apps/{id}/download`.

## Review kits and test evidence (adopted from QuickLaunch's proposal)

| Route | Auth | Body → answer |
|---|---|---|
| `PUT /v1/dev/builds/{id}/review-kit` | token (`store.builds.submit`), team editor or admin/owner | any JSON object ≤ 16 MB (QuickLaunch's `Kit`, with test-account passwords) → `{bundleId: "kit_<id>", sha256, source: "store"}` |
| `PUT /v1/dev/builds/{id}/test-evidence` | same | `testhours.Bundle` `{v, buildId, records:[{record, sig}]}` ≤ 8 MB → `{bundleId: "tde_…", sha256, progress, rejected, source: "store"}` |
| `GET /v1/review/builds/{id}/test-data` | reviewer (admin/owner, `store.review`) | → `{eligibility, evidence, evidenceSha256, evidenceRejected, kit, kitSha256, source}` |

- The kit is sealed at rest (AES-GCM, server key) and only reviewers read it back; each read is in the
  owner audit log (`review.test_data.read`).
- Evidence records are verified exactly as QuickLaunch signs them (Ed25519 over
  `"quicklaunch-testsession-v1\n"` + the record JSON in struct order, device id = first 8 bytes of
  sha256(pub)); duplicates and bad records are counted in `rejected` and dropped. Evidence is **shown to
  reviewers, never counted**: `eligibility` is ra-core's own count.
- The answers carry `source: "store"` and no `X-QuickLaunch-Fake` header, so QuickLaunch can tell the real
  store from its fake.

## Staff on other teams' apps (D23)

Admins and owners use the same developer routes on any team's app: listing, products, submit,
withdraw, testers, review kit and evidence, analytics, review eligibility. `GET /v1/dev/apps?team=<id>`
lists a team's apps for them. Every such action is in the hash-chained owner audit log
(`staff.app.<action>`, `staff.apps.list`).

## CORS for the browser extension

`ra-core --extension-origin chrome-extension://<id>[,moz-extension://<uuid>]` lets those origins `GET`
the developer read routes (`/v1/dev/…`, `/v1/token/whoami`, `/v1/catalog/…`; test-hour progress is
`GET /v1/dev/builds/{id}/review-eligibility`) cross-origin with a bearer
token. Preflight allows `GET` with `Authorization, Content-Type` only; no credentials; writes are never
opened. `/v1/test-sessions/…` is never cross-origin (an earlier build listed a `/v1/test-sessions/progress`
prefix with no route behind it; it was removed). Without the flag the extension needs host permissions
for the store origin.

## Platforms

Builds and listings carry `platforms` (`os-arch`: `macos-arm64`, `windows-x86_64`, `android-arm64`,
`ios-arm64`, `web-any`); `GET /v1/catalog/apps?platform=windows[-x64]` filters. See docs/PLATFORMS.md.
