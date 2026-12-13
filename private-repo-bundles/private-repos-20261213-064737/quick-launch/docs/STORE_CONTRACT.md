# Store contract used by QuickLaunch

## ra-core routes (real, audit-fill 0f5b6e4)

| Route | Auth | Use |
|---|---|---|
| `GET /v1/token/whoami` | profile token `ra_pat_` | scopes check at login |
| `POST /v1/auth/login`, 2FA verify, step-up | session | paid review, device and tester actions |
| `POST /v1/dev/devices {name, kind, publicKey}` / `GET /v1/dev/devices` | session + fresh 2FA | register this computer's Ed25519 upload key |
| `POST /v1/uploads/challenge` → sign → upload | token + device proof | uploads (403 `device_required` / `bad_device_signature`); staff exempt |
| `GET/PUT /v1/dev/apps…/listing`, `GET /v1/dev/apps/{id}/versions`, `GET /v1/dev/versions/{id}` | token | listing and status |
| `POST /v1/dev/apps/{id}/submit {buildId, fastReview, confirmPaid}` | token (+ session for paid) | submit. 403 `test_hours_needed`. Mega gets `mega` automatically, paid gets `paid_review` |
| `GET /v1/dev/builds/{id}/review-eligibility` | token | `{testedMs, requiredMs, accounts, sessions, mega, staffExempt, eligible, path, options, paidReviewCents, slaHours}` |
| `POST /v1/test-sessions {buildId, heartbeats: true}` + `X-RA-Device` → `{session, ticket, capMs, heartbeatMs, abandonAfterMs}` | tester token | start (server clock) |
| `POST /v1/test-sessions/{id}/heartbeat {ticket}` → `{session}` | tester token | sent every 60 s while the session is open (`internal/engine/tests.go` heartbeat loop; started with `heartbeats: true`). ra-core counts every session only up to its last heartbeat once it has been silent 15 min, so a session with no heartbeats that ends late counts 0 (QA B13) |
| `POST /v1/test-sessions/{id}/end {ticket}` → `{session, progress}` | tester token | end. Caps: 4 h per session, 5 h per Red-XAI Account and per device |
| `GET/POST /v1/dev/apps/{id}/testers`, `DELETE …/testers/{invite}`, `POST /v1/dev/apps/{id}/tester-builds` | token | invite-only testers, release a build to testers |
| `GET /v1/tester/invites`, `POST …/{id}/accept|decline`, `GET /v1/tester/apps`, `GET /v1/tester/apps/{id}/download` | session (+ fresh 2FA) | tester side. A verified email is required |

## QuickLaunch proposal (FAKE in the dev store, `internal/fakestore`)

- `PUT /v1/dev/builds/{id}/review-kit`: review notes, test account names (no passwords in the local
  copy) and steps for reviewers.
- `PUT /v1/dev/builds/{id}/test-evidence`: the signed local session records (`testhours.Bundle`), so
  reviewers can see what was tested. ra-core's own count stays the authority.
- `GET /v1/review/builds/{id}/test-data` (staff): what a reviewer sees.

Each response carries `X-QuickLaunch-Fake: review-kit`. Without these routes QuickLaunch saves the
bundle to `kits/` and says so.
