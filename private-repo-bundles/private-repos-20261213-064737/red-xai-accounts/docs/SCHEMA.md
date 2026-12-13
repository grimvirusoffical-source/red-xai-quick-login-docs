# Red-XAI Accounts: data schema

Status: v1 (2026-10-19). Owner: Red-XAI LLC. This is the contract other teams integrate against.

One shared account database serves every Red-XAI app (Rotten Apple, QuickLaunch, RedX, Gendragoon). A single
**Red-XAI Account** works in all of them. Accounts are always called "Red-XAI Accounts" in UI, docs and APIs,
never "Core Accounts".

## Storage

The service talks to storage only through `internal/store.Store` (whole-record `Get`, `Put`, `Delete`, `List`
by kind and string key). Backends:

| Backend | Use | Notes |
|---|---|---|
| `redx` | **production (required)** | A dedicated RedX (0.4.x) database, `redxai_accounts`, over the RedX host API with a scoped service key read from `REDXAI_REDX_KEY` (never printed or logged). |
| `mem`  | tests and `--dev` only | In-memory only. The server refuses `--store mem` without `--dev`. |

People who look at the data only ever see BoxQL: every record is a Box in the RedX database
`redxai_accounts` (configurable). There is no SQL anywhere in this service.

### RedX mapping

Each kind lives in its own durable RedX file, `rxa-<kind with _ → ->.red-xai.db` (e.g. `rxa-account.red-xai.db`,
`rxa-tos-grant.red-xai.db`), as one Box per record:

```
"rxa-account.red-xai.db":Record[ID=<n>]
```

`<n>` is the first 52 bits of SHA-256(record key), so every string key maps to a stable integer RedX id. The
record body always carries its own `key` field; a read whose `key` differs (a hash collision) is treated as
"not found" and the write is refused. Field names are the JSON names below. Numbers are Box numbers (all
integers stay below 2^53), booleans are `TRUE`/`FALSE`, lists are Box arrays, nested objects are nested boxes.

Example, reading an account in BoxQL:

```
{Get[]} = "rxa-account.red-xai.db":Record[ID=*] -> username, emailVerified, status
```

## Conventions

- Times are Unix milliseconds (`...Ms`). Dates of birth are ISO `YYYY-MM-DD` internally (entered as `MM/DD/YYYY`).
- Secrets are never stored in plain text: passwords use argon2id; one-time tokens are stored as SHA-256 hex of
  the token (the record key); TOTP secrets and phone numbers are encrypted with AES-256-GCM under the data
  key (`REDXAI_DATA_KEY` or `<data-dir>/data.key`).
- IP addresses are stored only as a keyed hash (`ipHash`, HMAC-SHA-256 with the data key, 16 hex chars).
- Age is **never** stored. Only the date of birth is stored; age and age band are computed when needed.

## Kinds

### `account` (key: account id, e.g. `rxa_7J3K...`)

| Field | Type | Meaning |
|---|---|---|
| `key` | string | account id (`rxa_` + 26 base32 chars); the OIDC `sub` |
| `username` | string | as typed (8–32 chars, `[A-Za-z0-9_.-]`, ≥3 letters) |
| `usernameFolded` | string | lower-case form, unique |
| `email` | string | as typed |
| `emailFolded` | string | lower-case form |
| `emailCanonical` | string | uniqueness key: folded, and for gmail.com/googlemail.com without dots and `+tag`, domain gmail.com |
| `emailVerified` | bool | ownership confirmed by the verification email |
| `passHash` | string | `argon2id$v=19$m=..,t=..,p=..$salt$hash` |
| `passwordChangedMs` | number | |
| `dob` | string | `YYYY-MM-DD` |
| `roles` | [string] | `user`, `developer` (owner rights are NOT a stored role; see Owner access) |
| `status` | string | `active` or `banned` (deleted accounts are removed, not flagged) |
| `bannedUntilMs` | number | 0 = forever (when banned) |
| `banReason` | string | shown to the user |
| `twoFactor` | string | `none`, `phone`, `app` |
| `twoFactorState` | string | `off`, `pending` (chosen, not confirmed), `active` |
| `totpSecretEnc` | string | AES-GCM sealed base32 secret |
| `totpLastStep` | number | replay protection |
| `phoneEnc` | string | AES-GCM sealed E.164 phone number |
| `phoneMasked` | string | e.g. `+1******4567` |
| `no2faAckMs` | number | when the person accepted the "No 2FA" warning |
| `adultVerified` | bool | 18+ confirmed by Didit |
| `adultVerifiedMs` | number | |
| `adultVerifiedRef` | string | Didit session id (no documents are kept) |
| `tosVersion` | string | latest accepted Red-XAI Accounts ToS version |
| `tosAcceptedMs` | number | |
| `tosApp` | string | client id where it was accepted (`accounts` for the hosted page) |
| `appTos` | [string] | `"<client_id>=<version>"` for each app whose own terms were accepted (→ `app_tos_version`) |
| `importedFrom` | string | client id of an owner import (empty for normal sign-ups) |
| `smsCodeHash`, `smsCodeExpMs`, `smsAttempts` | string, number, number | pending phone code (SHA-256 only), 10 min, 5 tries |
| `signupApp` | string | client id of the sign-up |
| `falseInfoWarnedMs` | number | when the "false information = no recovery" warning was acknowledged |
| `failedLogins` | number | consecutive failures |
| `lockedUntilMs` | number | lockout end |
| `createdMs`, `updatedMs` | number | |

### `username` (key: folded username) and `email` (key: canonical email)
`{key, account}`. Uniqueness indexes. Written after the account; removed on deletion.

### `session_index`, `refresh_index` (key: account id)
`{key, items: [string]}`: the account's session / refresh-token keys, for listing and revoke-all.

### `blocked_email` (key: SHA-256 hex of the canonical email)
`{key, reason, untilMs, createdMs}`. Written when an account is **terminated**; refuses re-sign-up.

### `tos_acceptance` (key: random id)
`{key, account, version, appVersion, app, acceptedMs, ipHash}`. Append-only history; one row per acceptance.

### `tos_grant` (key: SHA-256 of the grant token)
The server-side proof of the "Read ToS" then "Agree to ToS" sequence.
`{key, stage: read|agreed, version, appVersion, app, createdMs, readMs, agreedMs, expiresMs, used}`. Expires after 30 min,
single use.

### `session` (key: SHA-256 of the session token)
`{key, id, account, app, createdMs, lastSeenMs, expiresMs, ipHash, userAgent, pending: [string], amr: [string], exchanged}`.
`amr` is `["pwd"]`, `["pwd","otp"]` or `["pwd","sms"]` (RFC 8176). `exchanged` marks a session already traded for
tokens with the session grant (once only).
`pending` lists what must happen before the session is fully usable: `tos` (re-accept a new ToS version),
`2fa_setup` (finish the 2FA method chosen at sign-up). 30-day sliding lifetime, 7-day idle timeout.

### `challenge` (key: SHA-256 of the challenge token)
A login waiting for its second factor. `{key, account, app, method, codeHash, attempts, expiresMs, ipHash}`.

### `email_token` (key: SHA-256 of the token)
`{key, account, purpose: verify|reset, email, createdMs, expiresMs, used}`. Verify: 48 h. Reset: 30 min.

### `app` (key: OAuth client id)
`{key, name, redirectUris: [string], secretHash, public, firstParty, minAge, tosVersion, tosTitle, tosText, createdMs}`.
`tosVersion`/`tosText` are the app's own terms (optional), shown after the central terms. A loopback redirect
URI registered without a port matches any port.
`minAge` is at least 13 (enforced; the central floor) and may be higher.

### `auth_code` (key: SHA-256 of the code)
`{key, app, account, redirectUri, scope, nonce, codeChallenge, authTimeMs, sid, amr, expiresMs, used}`. 60 s, single use.

### `refresh_token` (key: SHA-256 of the token)
`{key, family, app, account, scope, sid, amr, authTimeMs, createdMs, expiresMs, revoked, replacedBy}`. Rotated on every use; reuse
of a rotated token revokes the whole family.

### `audit` (key: zero-padded sequence)
`{key, seq, atMs, actor, action, target, app, ipHash, detail, prev, hash}`. Append-only, hash-chained:
`hash = SHA-256(prev || canonical JSON of the other fields)`. Never contains passwords, tokens or codes.

### `event` (key: zero-padded sequence)
The cross-app feed apps poll: `{key, seq, atMs, type, account, untilMs, reason}`. Types: `account.kicked`,
`account.banned`, `account.unbanned`, `account.terminated`, `account.deleted`, `account.updated`.

### `signing_key` (key: kid)
`{key, alg: ES256, publicJwk, privateEnc, createdMs, active}`. ID and access tokens are ES256 JWTs.

### `counter` (key: name)
`{key, value}` for `audit` and `event` sequences.

## Age model

- Accepted DOB range: age 0–100 (validation). A DOB that is well-formed and in range but under the minimum is
  refused with `under_min_age`.
- **Central minimum age: 13.** No Red-XAI app has under-13 accounts (Josh, 2026-10-19). An app may set a
  higher `minAge`, never a lower one.
- Bands (computed): `13to17`, `18plus`. 18+ content additionally needs `adultVerified` (Didit).

## Owner access (master accounts DB)

Only **owner logins** may list or read all accounts and the audit log, and moderate (kick, ban, terminate).
An account is an owner when, at request time, all of these hold:

1. its email (folded) is listed in the deploy config `REDXAI_OWNER_EMAILS` (comma-separated; nothing is
   hard-coded in the repository). Josh's deploy lists two owners with identical rights: his own address and
   support@infected-nation.com (also the mail sending address),
2. the email is verified, and
3. 2FA (`app` or `phone`) is active **and** the current session was completed with that second factor
   (`amr` contains `otp` or `sms`). Owners without 2FA get `owner_2fa_required` and nothing else.

Every owner read of account data (list, search, view, audit, events) writes an `owner.read` audit entry, tagged
with the acting owner's account id and email, before data is returned. Moderation actions are audited the same way.

Owners can also act with an OIDC access token carrying the `owner` scope. The scope is granted only when the three
rules above hold for that sign-in (`amr` with `otp` or `sms`), is re-checked on every refresh and every request,
and each request is audited as `owner.token_use` (actor `<id> <email> via token client=<client_id> jti=<jti>`)
before it is served.
