# Red-XAI Accounts: API reference

Status: **contract v1.1.1** (2026-10-19). v1.1 is backward compatible with v1 (ce61961) except where marked
**changed**; see the changelog at the end. Base URL in production: the issuer, e.g. `https://accounts.red-xai.example`
(placeholder until Josh picks the domain). All bodies are JSON (`Content-Type: application/json`), UTF-8.
A Go client for every endpoint below is in `client/go` (package `redxaccounts`), a JS client in `client/js`.

## Conventions

- **Errors**: `{"error": "<code>", "message": "<plain words for the person>", "field": "<input name, optional>"}`
  with a 4xx/5xx status. Codes are stable; messages may change.
- **Auth**: a session token in `Authorization: Bearer rxa_s_...`, or the `rxa_session` cookie set by the hosted
  pages (HttpOnly, SameSite=Lax, Secure outside `--dev`). Cookie-authenticated `POST`s must carry an `Origin`
  equal to the issuer (CSRF protection); bearer calls need no Origin.
- **Apps**: every sign-up and login names the app with `app` = its OAuth `client_id` (`accounts` for the hosted
  account pages). Unknown apps are refused (`unknown_app`).
- **Rate limits**: per IP and per account; `429 rate_limited` with `Retry-After` (seconds).
- **Forwarded client IP**: a registered **confidential** client that authenticates with its client secret (HTTP
  Basic `client_id:client_secret`, or `client_secret` in a form body at `/oauth2/*`) may send the end user's IP in
  `X-RedXAI-Client-IP: <IPv4 or IPv6>`. It is then used for rate limits, lockout and IP hashes in the audit log.
  From anyone else (public clients, wrong secret, no secret, browsers) the header is ignored and the TCP peer
  (or, behind `--trust-proxy`, the first `X-Forwarded-For`) is used. An unparsable value is ignored.
- No endpoint ever returns a password hash, token hash, TOTP secret (except once at setup), phone number or DOB
  of another person.

## Rules (enforced server-side on every path, including quick sign-up and quick login)

| Field | Rule | Error codes |
|---|---|---|
| username | 8–32 chars; only `A–Z a–z 0–9 _ . -`; at least 3 letters; does not start or end with `_ - .`; unique (case-insensitive) | `username_short`, `username_long`, `username_chars`, `username_letters`, `username_edges`, `username_taken` |
| password | 12–665 chars; ≥1 upper, ≥1 lower, ≥1 digit, ≥1 special from the safe set; only letters, digits and the safe set | `password_short`, `password_long`, `password_upper`, `password_lower`, `password_digit`, `password_special`, `password_chars`, `password_mismatch` |
| email | required; RFC 5322 addr-spec subset, ≤254 chars; domain has MX or A/AAAA records (null MX refused); not a disposable domain; in production also not an RFC 2606 example domain (`example.com`, `example.net`, `example.org` and subdomains → `email_disposable`; allowed in `--dev` and tests); unique by canonical form (case-folded; for gmail.com/googlemail.com dots and `+tag` are ignored and googlemail→gmail); ownership confirmed by email | `email_required`, `email_syntax`, `email_domain`, `email_disposable`, `email_unverifiable` (**503**, temporary DNS failure: retry), `email_taken`, `email_mismatch`, `email_blocked` |
| dob | required; `MM/DD/YYYY`; a real date, not in the future; age 0–100; age ≥ app minimum (≥13 everywhere) | `dob_required`, `dob_format`, `dob_invalid`, `dob_range`, `under_min_age` |
| ToS | a `tosGrant` that went through Read then Agree for the current version and this app | `tos_required`, `tos_not_read`, `tos_changed`, `tos_grant_invalid` |
| warning | `acknowledgeFalseInfo: true` (false information = the account cannot be recovered) | `false_info_ack_required` |
| 2FA | `twoFactor` ∈ `phone`, `app`, `none`; `redxai_auth` is "Coming soon" and refused; `none` needs `acceptNo2faRisk: true` | `twofactor_invalid`, `twofactor_unavailable`, `no2fa_ack_required`, `phone_invalid` |

**Safe special characters** (printable ASCII, no space, quotes, backslash, backtick or angle brackets):

```
! # $ % & ( ) * + , - . / : ; = ? @ [ ] ^ _ { | } ~
```

`GET /v1/rules?app=<client_id>` returns all of the above as data so app UIs can show the same hints:

```json
{"minAge": 13, "centralMinAge": 13, "appMinAge": 13,
 "username": {"min": 8, "max": 32, "minLetters": 3, "allowed": "A-Z a-z 0-9 _ . -"},
 "password": {"min": 12, "max": 665, "safeSpecials": "!#$%&()*+,-./:;=?@[]^_{|}~"},
 "dob": {"format": "MM/DD/YYYY", "minAgeRange": 0, "maxAge": 100},
 "app": {"id": "gendragoon", "name": "Gendragoon"},
 "twoFactor": [{"id": "phone", ...}, {"id": "app", ...}, {"id": "redxai_auth", "enabled": false, "note": "Coming soon"}, {"id": "none", ...}],
 "falseInfoWarning": "...", "no2faWarning": "..."}
```

`minAge` is the effective minimum age for this app (never below 13). `appMinAge` is a deprecated alias kept for
v1 clients.

## Terms of Service gate

1. `GET /v1/tos?app=<id>` → `{version, title, text, privacyVersion, privacyText, app, appName, appVersion,
   appTitle, appText, falseInfoWarning, no2faWarning}`. `appVersion`/`appTitle`/`appText` are the app's own terms
   (e.g. `?app=gendragoon` → `gendragoon-tos-2026-10-19`), empty when the app has none. HTML comments
   (`<!-- … -->`, e.g. draft notes in the Markdown sources) are stripped from `text`, `appText` and `privacyText`. Show the central terms and
   then the app terms in one scroll box. Enable **Read ToS** only when the box is scrolled to the bottom.
2. **Read ToS** → `POST /v1/tos/read {app, version, appVersion}` → `{grant: "rxa_t_...", stage: "read"}`.
   `appVersion` is **required** when the app has its own terms (`400 tos_app_version_required`, `field:
   "appVersion"`); omit it (or send `""`) for apps without terms. `409 tos_changed` if either version is not current.
3. Enable **Agree to ToS** → `POST /v1/tos/agree {grant}` → `{grant, stage: "agreed"}` (same token, advanced).
   Agree without Read → `409 tos_not_read`.
4. Pass `tosGrant` to `/v1/signup` (or `/v1/me/tos`). The grant is single-use, valid 30 min. The account is created
   only with an agreed grant; the acceptance (time, version, app, IP hash) is stored.

The acceptance of the app's terms is recorded per app (`Me.appTos`: `["gendragoon=gendragoon-tos-2026-10-19"]`)
and exposed as the `app_tos_version` claim. When the central or the app's ToS version changes, the next login in
that app returns `pending: ["tos"]`; the session can only call `/v1/me`,
`/v1/tos*`, `/v1/me/tos` and `/v1/logout` until the person re-accepts with a new grant.

## Validation (real time, for sign-up forms)

All return `200 {"ok": bool, "checks": [{"id", "ok", "message"}], "error"?, "message"?}`. Rate-limited.

- `POST /v1/validate/username {username}` checks: `length`, `chars`, `letters`, `edges`, `available`.
- `POST /v1/validate/password {password}` checks: `length`, `upper`, `lower`, `digit`, `special`, `chars`. Not stored or logged.
- `POST /v1/validate/email {email}` checks: `syntax`, `domain` (DNS MX or A/AAAA; no SMTP probing), `disposable`, `available`.
- `POST /v1/validate/dob {dob, app}` checks: `format`, `range`, `min_age`; returns `age` and `minAge`.

## Sign-up and sign-in

### `POST /v1/signup`
```json
{"app": "rotten-apple", "username": "grim_player1", "password": "…", "passwordConfirm": "…",
 "email": "a@b.com", "emailConfirm": "a@b.com", "dob": "07/04/2001", "tosGrant": "rxa_t_…",
 "twoFactor": "app", "phone": "+15555550123", "acceptNo2faRisk": false, "acknowledgeFalseInfo": true}
```
`201` → `{"account": Me, "session": "rxa_s_…", "pending": ["2fa_setup"], "totp": {"secret", "otpauthUri"}}`.
`totp` only for `twoFactor: "app"`; for `phone` a code is sent by SMS (Twilio Messages API when `TWILIO_AUTH_TOKEN`
is set, sender `TWILIO_FROM_NUMBER` — `TWILIO_FROM` is an accepted alias — or `TWILIO_MESSAGING_SERVICE_SID`;
otherwise, in `--dev`, a fake that sends nothing; in production without a sender, phone 2FA is refused with `503 sms_unavailable` — at sign-up and `/v1/me/2fa/setup`, before anything is stored — and authenticator-app 2FA keeps working). Either way `pending` holds `2fa_setup`
until `POST /v1/me/2fa/confirm`. A verification email is sent. Under-13 is refused (`403 under_min_age`) on
every path; there are no under-13 Red-XAI Accounts and no parental-consent flow.

Apps (no `Origin` = issuer) get `session` in the body; the hosted pages get the `rxa_session` cookie instead and
`session` is empty.

### `POST /v1/signup/resend-sms` (session, `pending` allowed)
Re-sends the phone confirmation code while phone 2FA is pending (right after sign-up, or after
`/v1/me/2fa/setup {method: "phone"}`). → `200 {"ok": true, "phoneMasked": "+1******0123"}`.
Limits: one per 30 s and 5 per hour per account, 20 per hour per IP (`429 rate_limited` + `Retry-After`).
`400 no_pending_phone` when no phone is waiting for confirmation.

### `POST /v1/login {app, login, password}`
`login` is the username or the email. Responses:
- `200 {"step": "ok", "session", "pending", "account"}`
- `200 {"step": "2fa", "challenge": "rxa_h_…", "method": "app"|"phone", "phoneMasked"?}`
- `401 bad_credentials` (same for an unknown login), `423 locked` (10 failures in 15 min lock the account for
  15 min), `403 banned` (with `reason`, `until`), `403 under_min_age` (this app's minimum is higher than the age).

### `POST /v1/login/2fa {challenge, code}` → like `step: ok`. 5 wrong codes kill the challenge.
### `POST /v1/login/2fa/resend {challenge}` → resends the SMS code (phone only; one per 30 s, 5 per hour).
### `POST /v1/logout` → ends the current session.

## The signed-in account (`/v1/me…`, session required)

- `GET /v1/me` → `Me`: `{id, username, email, emailVerified, age, ageBand, adultVerified, roles, twoFactor,
  twoFactorState, phoneMasked, tosVersion, tosCurrent, tosAcceptedMs, createdMs, owner, pending}`.
  `age` is computed from the DOB now; the DOB itself is never returned.
- `GET /v1/me/sessions` → `[{id, app, createdMs, lastSeenMs, current}]`; `POST /v1/me/sessions/revoke {id}`;
  `POST /v1/me/sessions/revoke-all` (also revokes refresh tokens).
- `POST /v1/me/tos {grant}` → re-accept the current ToS.
- `POST /v1/me/2fa/setup {method, phone?}` → `{totp?}`; `POST /v1/me/2fa/confirm {code}` → activates.
- `POST /v1/me/2fa/send-code` → sends a fresh SMS code to an account that uses phone 2FA (e.g. before delete).
- `POST /v1/me/2fa/disable {password, code, acceptNo2faRisk}` → refused (`403 twofactor_required`) for developers and owners.
- `POST /v1/me/developer` → adds the `developer` role; `403 twofactor_required` without active 2FA.
- `POST /v1/me/password {current, password, passwordConfirm}` → ends every other session and refresh token.
- `POST /v1/me/delete {password, code?, confirm: "DELETE"}` → deletes the account in every app.
- `POST /v1/me/age-verification` → `{url}` of the Didit hosted 18+ check. `POST /v1/webhooks/didit` (Didit only, HMAC-signed).

## Email

- `POST /v1/email/verify {token}` → marks the email verified.
- `POST /v1/email/resend` (session) → resends the verification email (rate-limited).
- `POST /v1/password/forgot {email}` → always `202` (no account enumeration). Sends a reset link valid 30 min.
- `POST /v1/password/reset {token, password, passwordConfirm}` → sets the password, ends all sessions and refresh tokens.

Mail goes through the shared SMTP sender (support@infected-nation.com, password from env
`SUPPORT_EMAIL_PASSWORD` only, never printed).

## OIDC / OAuth 2.0 provider

Discovery: `GET /.well-known/openid-configuration`. Signing: ES256 JWTs, keys at `GET /oauth2/jwks` (`kid` in
every header; old keys stay published after rotation).

- `GET /oauth2/authorize?response_type=code&client_id&redirect_uri&scope=openid%20profile%20email&state&nonce&code_challenge&code_challenge_method=S256`
  PKCE S256 is **required** for every client (public and confidential). `redirect_uri` must exactly match a
  registered one, with one exception: a registered loopback URI without a port (`http://127.0.0.1/cb`,
  `http://[::1]/cb`, `http://localhost/cb`) matches the same scheme, host, path and query on **any port**
  (RFC 8252 §7.3). With no signed-in, fully usable session the browser is sent to the hosted `/signin` page
  (`screen_hint=signup` → `/signup`) and comes back afterwards. `prompt=none` → `error=login_required`;
  `prompt=login` forces a new sign-in. Under the app's minimum age → `error=access_denied`. Every redirect carries
  `iss` (RFC 9207).
- `POST /oauth2/token` (form-encoded; confidential clients authenticate with HTTP Basic or `client_secret`)
  - `grant_type=authorization_code&code&redirect_uri&client_id&code_verifier` — code valid 60 s, single use.
  - `grant_type=refresh_token&refresh_token&client_id` — rotation; reusing an old refresh token revokes the family.
  - `grant_type=urn:red-xai:grant-type:session&client_id&subject_token=rxa_s_…&scope` — **first-party apps only**
    (`firstParty: true`): trades a session created by quick sign-up/login **in that same app**, at most 10 min old,
    with nothing pending, **once**, for tokens. Errors: `invalid_grant`, `unauthorized_client` (not first party).
  → `{access_token, token_type: "Bearer", expires_in: 600, id_token, refresh_token, scope}`. **Every** successful
  exchange returns a rotating `refresh_token` (`offline_access` is accepted but not needed).
- `GET|POST /oauth2/userinfo` (Bearer access token)
- `POST /oauth2/revoke` (`token`, `client_id`) — RFC 7009.

### Scopes

| Scope | Grants |
|---|---|
| `openid` | required; `sub` |
| `profile` | `preferred_username`, `age_band` (`13to17` or `18plus`), `adult_verified`; userinfo adds `twofactor` (`app`/`phone`/`none`) and `twofactor_state` (`off`/`pending`/`active`) |
| `email` | `email`, `email_verified` |
| `offline_access` | accepted, no effect (refresh tokens are always issued) |
| `owner` | moderation API access with the access token (below). **Granted only** to an account whose email is in `REDXAI_OWNER_EMAILS`, is verified, has 2FA active, and whose `amr` for this sign-in includes `otp` or `sms`. For anyone else it is silently dropped from the granted `scope` (check the `scope` in the token response). Re-checked on every refresh and every use. |

### Claims (pinned)

| Claim | ID token | Access token (`typ: at+jwt`) | userinfo |
|---|---|---|---|
| `iss`, `sub`, `aud` (= client id), `exp`, `iat` | ✓ | ✓ | `sub` |
| `client_id`, `scope`, `jti` | | ✓ | |
| `sid` (session id) | ✓ | ✓ | |
| `auth_time` (seconds; time of the sign-in) | ✓ | ✓ | |
| `amr` | ✓ | ✓ | |
| `nonce` (if sent to authorize) | ✓ | | |
| `preferred_username`, `age_band`, `adult_verified` (scope `profile`) | ✓ | ✓ | ✓ |
| `email`, `email_verified` (scope `email`) | ✓ | ✓ | ✓ |
| `twofactor`, `twofactor_state` (scope `profile`) | | | ✓ |
| `app_tos_version` (when this account accepted the client's own terms) | ✓ | ✓ | ✓ |

`amr` follows RFC 8176 and is exactly one of: `["pwd"]` (password only), `["pwd", "otp"]` (password + authenticator
app TOTP), `["pwd", "sms"]` (password + phone code). Sessions from sign-up are `["pwd"]` until the next 2FA
sign-in. No other values are emitted.

Access tokens live 10 min; ID tokens 10 min; refresh tokens 30 days (rotating). Verify access tokens locally
(ES256 against JWKS; check `iss`, `aud`, `exp`, 60 s leeway is fine) or call userinfo, which also fails for
banned/deleted accounts.

## App back-channel (confidential clients, HTTP Basic `client_id:client_secret`)

- `GET /v1/apps/accounts/{sub}/status` → `{active, status, until, reason, ageBand, adultVerified}`.
  `status` is `active`, `banned` or `deleted` (`until` = ban end in ms, 0 = permanent).

### Account events: `GET /v1/apps/events?since=<cursor>&limit=<n>`

Cursor polling. `since` is the last `next` you stored (start with `0`); `limit` 1–500 (default 100).

```json
{"events": [
   {"seq": 41, "atMs": 1792413000000, "type": "account.banned", "account": "rxa_…", "untilMs": 1792499400000, "reason": "spam"},
   {"seq": 42, "atMs": 1792413060000, "type": "account.deleted", "account": "rxa_…"}
 ],
 "next": 42,
 "hasMore": false}
```

- `seq` is a strictly increasing integer across all events; events are returned in `seq` order, only those with
  `seq > since`. `next` is the `seq` of the last returned event (or `since` when empty). Store `next` after you
  have applied the page, then poll again with `since=next`: immediately while `hasMore` is `true`, otherwise every
  15–60 s. Delivery is at-least-once from your stored cursor, so handlers must be idempotent.
- `type` ∈ `account.kicked` (sessions and refresh tokens ended), `account.banned` (`untilMs` = end, 0 = permanent;
  `reason`), `account.unbanned`, `account.terminated` (owner removed the account; email blocked),
  `account.deleted` (the person deleted their account), `account.updated` (profile/2FA/email changed — re-read
  userinfo if you cache it). `untilMs` and `reason` are omitted when not relevant. Unknown types must be ignored.
- Events never contain email, username, DOB or IPs; map `account` (= OIDC `sub`) to your own user.
- Moderation also revokes every refresh token at once, so a kicked account cannot get new access tokens anywhere
  (existing access tokens expire within 10 min; userinfo fails immediately).

## Owner (master accounts DB)

Either an owner **session** (the email is in `REDXAI_OWNER_EMAILS`, verified, 2FA active and used in this session),
or an OIDC **access token with the `owner` scope** (`Authorization: Bearer eyJ…`), issued to any registered client
for an owner whose `amr` includes `otp` or `sms`. Both owners (configured in deploy config, never hard-coded) have
identical access. Token requests re-check the owner rules each time and are audit-logged as `owner.token_use`
(`actor` = `<id> <email> via token client=<client_id> jti=<jti>`, `detail` = method and path) **before** the request
is served; issuing such a token is logged as `owner.token_issued`. Every read is also logged as `owner.read` tagged
with the acting owner. Errors: `401 invalid_token`, `403 insufficient_scope`, `403 owner_2fa_required`,
`403 owner_email_unverified`, `403 forbidden`.

- `GET /v1/owner/accounts?q=&limit=&offset=` → `{accounts: [OwnerView], total}`
- `GET /v1/owner/accounts/{id}` → `OwnerView` (adds `dob`, `signupApp`, `status`, `banReason`, `sessions`)
- `POST /v1/owner/accounts/{id}/kick {reason}` — ends every session and refresh token
- `POST /v1/owner/accounts/{id}/ban {reason, untilMs}` — `untilMs` 0 = forever; kicks too
- `POST /v1/owner/accounts/{id}/unban {reason}`
- `POST /v1/owner/accounts/{id}/terminate {reason}` — deletes the account and blocks its email
- `GET /v1/owner/audit?since=&limit=` — the hash-chained audit log; `GET /v1/owner/audit/verify` checks the chain
- `GET /v1/owner/apps` → `{apps: [{id, name, redirectUris, public, firstParty, minAge, tosVersion, tosTitle, createdMs}]}`
- `POST /v1/owner/apps {id, name, redirectUris, public, minAge, firstParty, tosVersion?, tosTitle?, tosText?}` →
  `{clientSecret?}` (once, for a new confidential client). Upsert; `minAge` below 13 → `400 min_age_too_low`.
- `POST /v1/owner/import {app, users: [{username, email, dob, tosVersion?, tosAcceptedMs?, twoFactor?}]}` (1–500
  rows, 1 MB) → `{results: [{username, account?, error?, message?}]}`. Imports an app's existing users under the
  same rules (13+ and the app minimum enforced per row; username/email rules and uniqueness); each row is audit-logged.
  Imported accounts have no password until the person uses "Forgot password" (which also verifies the email);
  a chosen 2FA method stays `pending` until set up.

## Hosted pages

`/signup`, `/signin`, `/verify-email`, `/reset-password`, `/forgot-password`, `/account`, `/tos`, `/privacy`.
Strict CSP (`default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self';
form-action 'self'; frame-ancestors 'none'; base-uri 'none'`), no inline scripts or styles, dark theme by default.

## Seeded clients

At start the server upserts these clients (an `--apps` JSON file can add or override clients):

| client_id | Type | Redirect URIs |
|---|---|---|
| `accounts` | public, first party | `<issuer>/account` (the hosted pages) |
| `redx` | confidential, first party | `<REDXAI_REDX_ADVERTISE>/v1/auth/callback` (only when `REDXAI_REDX_ADVERTISE` / `--redx-advertise` is set; https outside `--dev`) |
| `gendragoon` | public, first party, minAge 13 | `http://127.0.0.1/oauth2/callback` (any port), `gendragoon://oauth2/callback`, plus `REDXAI_GENDRAGOON_REDIRECTS` (comma-separated; e.g. the Firefox extension `https://f162f677593098fb39ecc387bf97d845de3f3a34.extensions.allizom.org/oauth2`; the Chromium `https://<chrome-extension-id>.chromiumapp.org/oauth2` URIs are pending until the store ids exist; `https://<web>/mobile/oauth2/callback`); app ToS from `REDXAI_GENDRAGOON_TOS_FILE`, version `REDXAI_GENDRAGOON_TOS_VERSION` (default `gendragoon-tos-2026-10-19`) |
| `gendragoon-backend` | confidential, first party | none (back-channel only) |

Confidential client secrets are issued with `redxai-accounts app-secret <client_id>` (printed once to the
operator) and stored only as hashes.

## Changelog

### v1.1 (2026-10-19)
- Username: `username_edges` (no leading/trailing `_ - .`).
- Email uniqueness by canonical form (Gmail dots/`+tag`/googlemail folding); `email_unverifiable` (503, retryable).
- Loopback redirect URIs match any port.
- Access tokens carry `auth_time`, `amr`, profile/email claims and `app_tos_version`; ID tokens carry `email`,
  `email_verified`, `preferred_username` when the scopes are requested; userinfo adds `twofactor`,
  `twofactor_state`, `app_tos_version`. `amr` pinned to RFC 8176 `pwd` / `otp` / `sms`.
- Per-app terms in `/v1/tos?app=` and `appVersion` in `/v1/tos/read`.
- `urn:red-xai:grant-type:session` grant for first-party apps; refresh token on every code exchange.
- `owner` scope; owner endpoints accept owner-scoped access tokens (audit-logged per use).
- `X-RedXAI-Client-IP` from authenticated confidential clients.
- `/v1/rules` field `minAge` (**changed**: `appMinAge` is now a deprecated alias).
- `POST /v1/signup/resend-sms`, `POST /v1/me/2fa/send-code`; phone 2FA through Twilio.
- `/v1/apps/events` shape pinned with `hasMore`; `/v1/owner/apps` returns `{apps: [...]}` with `id` (**changed**);
  `POST /v1/owner/import`.
- Seeded `redx`, `gendragoon` and `gendragoon-backend` clients.

### v1.1.1 (2026-10-19, from Gendragoon's live test)
- HTML comments are stripped from served terms text.
- `appVersion` required on `/v1/tos/read` when the app has its own terms (`400 tos_app_version_required`).
- RFC 2606 example domains refused only in production (allowed in dev/tests).
- Twilio sender env: `TWILIO_FROM_NUMBER` (canonical), `TWILIO_FROM` (alias).
