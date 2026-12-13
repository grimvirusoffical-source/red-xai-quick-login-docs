# Red-XAI Accounts × Gendragoon

Status: proposal, 2026-10-19. Written against the Red-XAI Accounts v1 contract (`/workspace/red-xai-accounts`,
commit ce61961: `docs/SCHEMA.md`, `docs/API.md`). Gendragoon code: branch `feature/redxai-accounts` in
`gendragoon-cloud-ssd` (backend, `native/Backend/accounts/`) and `gendragoon-apps` (`packages/core/src/accounts/`,
`packages/ui`, `apps/*`).

## 1. How Gendragoon uses Red-XAI Accounts

- **Apps are OIDC public clients**: authorization code + PKCE S256 with the v1 scopes `openid profile email`.
  `/oauth2/token` returns a rotating `refresh_token` with every code exchange, so no `offline_access` scope is used.
- **The Gendragoon backend is a resource server.** It verifies Red-XAI access tokens (ES256) against the issuer's
  JWKS (discovery at `/.well-known/openid-configuration`), checks `iss`, `aud` = `gendragoon`, `exp`/`nbf`/`iat`
  (60 s skew), and maps `sub` to a Gendragoon account (section 5). Profile claims missing from the access token are
  read once from `/oauth2/userinfo` and cached per `sid` for 5 minutes.
- **Gendragoon still enforces the sign-up rules on its side** on every path: username rules on
  `preferred_username`, age band ≥ 13 (`13to17` or `18plus`; anything else is refused), `email_verified`, its own
  Terms version, and the second factor (section 4).
- Until the issuer is live (`REDXAI_ISSUER` unset), sign-up runs on the Gendragoon backend at `/v1/accounts/*`,
  backed by Firebase Auth, with the **same field names, error codes and ToS grant flow** as the contract, so the apps
  switch by base URL.

## 2. App registration requested

```json
{"id": "gendragoon", "name": "Gendragoon", "public": true, "firstParty": true, "minAge": 13,
 "scopes": ["openid", "profile", "email"],
 "redirectUris": [
   "http://127.0.0.1/oauth2/callback",
   "gendragoon://oauth2/callback",
   "https://<chrome-extension-id>.chromiumapp.org/oauth2",
   "https://<firefox-extension-uuid>.extensions.allizom.org/oauth2",
   "https://<gendragoon web domain>/mobile/oauth2/callback"]}
```

- Desktop (Electron) uses a loopback redirect `http://127.0.0.1:<port>/callback` (RFC 8252 §7.3): the port varies,
  so loopback URIs should match on scheme, host and path with any port. The contract says `redirect_uri` must match
  exactly; this is the one exception requested. The refresh token is kept in the OS keychain (Electron safeStorage).
- Mobile (Expo) uses the app scheme `gendragoon://oauth2/callback` in an in-app browser session.
- The browser extension uses `identity.launchWebAuthFlow` with `identity.getRedirectURL("oauth2")` (the
  `chromiumapp.org` / `extensions.allizom.org` URIs above). Only builds with an issuer ask for the `identity` and
  `storage` permissions; tokens live in `storage.session`.
- A second, confidential client `gendragoon-backend` (secret in `REDXAI_CLIENT_SECRET`, never in the apps) for the
  back-channel (`/v1/apps/accounts/{sub}/status`, `/v1/apps/events`).
- `minAge` 13. Josh's decision: no users under 13 anywhere. Gendragoon's own config (`ACCOUNTS_MIN_AGE`) can only
  raise it; values below 13 are raised to 13.

## 3. Claims and scopes Gendragoon needs

| Claim | Where | Why |
|---|---|---|
| `sub`, `aud`, `scope`, `sid`, `client_id` | access token (already in v1) | identity, audience check, userinfo cache key |
| `auth_time`, `amr` | **access token (requested)** | the backend sees only access tokens; it needs `amr` to accept a second factor proven at Red-XAI (`otp`, `sms`) and `auth_time` to scope a Gendragoon-side 2FA check to one sign-in |
| `preferred_username`, `email`, `email_verified`, `age_band` | access token with `profile`/`email` (requested), userinfo (v1) | profile creation without an extra round trip |
| `twofactor`, `twofactor_state` | userinfo (requested) | show the method in Settings; `app`/`phone`/`none` and `off`/`pending`/`active` as in SCHEMA.md |
| `app_tos_version` | ID token, access token, userinfo (requested) | the Gendragoon Terms version this account accepted through the hosted flow for client `gendragoon` (section 6) |

Gendragoon requests only the v1 scopes. A later, separate request: a `gendragoon` scope (consent for Gendragoon
storage access, no extra claims) so RedX or Rotten Apple can get tokens with `aud` = `gendragoon` during the
connect handshake. Nothing on the Gendragoon branch depends on it.

## 4. Second factor

- Contract fields kept as is: `twoFactor` ∈ `app`, `phone`, `none` (`redxai_auth` shown as "Coming soon" and
  refused), `twoFactorState` ∈ `off`, `pending`, `active`, `no2faAckMs`, `phoneMasked`, `totpLastStep`.
- Gendragoon's transitional profiles use the same names (`gd_profiles`), plus `twoFactorPending` (a method being
  changed while the old one stays in force) and `mfaVerified` (the last 10 Firebase `auth_time`s that passed the
  second factor).
- With Red-XAI tokens, Gendragoon treats a session as verified when `amr` contains `otp`, `sms` or `mfa`. Requested:
  `amr` values exactly `pwd`, `otp` (authenticator app), `sms` (phone).
- A profile created from a Red-XAI token has `twoFactor: "central"`; Gendragoon never asks for its own code then.

## 5. Mapping and migration from Firebase

- `gd_identity_links/{sha256(iss|sub)}` → `{uid}`. A linked subject opens the existing Firebase account (same
  account hash, same workspaces, teams and billing). An unlinked subject gets the uid `rxa:<sub>`.
- **Link step:** a signed-in Firebase user signs in with Red-XAI once; the app sends
  `POST /v1/accounts/link/redxai {redxaiToken}` with the Firebase token. One subject links to one account.
- **Requested from Red-XAI Accounts:** an owner import endpoint for existing Gendragoon profiles (`username`,
  `email`, `dob`, `tosVersion`/`tosAcceptedMs`, `twoFactor` without secrets) that creates the account with
  `pending: ["password_reset", "2fa_setup"]`, so people who never come back to the app keep their username. Firebase
  password hashes (scrypt) are not exported; imported people reset their password by email.
- After the cut-over, Firebase email sign-up is turned off (Gendragoon side, one flag) and Google sign-in is only used
  to link old accounts.

## 6. Terms of Service per app

- Gendragoon's Terms: `native/Backend/legal/GENDRAGOON_TOS.md` in `gendragoon-cloud-ssd`, version
  **`gendragoon-tos-2026-10-19`** (the `Version:` line). The top of the file carries "Draft: requires attorney review
  before launch." in a comment that the server strips; it is never shown in the apps.
- Requested: `GET /v1/tos?app=gendragoon` serves that text and version (central ToS plus the app's), the hosted
  sign-up/sign-in records the acceptance with `tosApp: "gendragoon"`, and tokens carry `app_tos_version`.
- Until then Gendragoon runs its own Read → Agree grant flow (same shape as the contract):
  `POST /v1/accounts/tos/read {version}` → `{grant, stage:"read"}`, `POST /v1/accounts/tos/agree {grant}` →
  `{grant, stage:"agreed"}`, valid 30 minutes, single use, HMAC-signed with a key derived from `ACCOUNTS_SEAL_KEY`.
  The profile stores `tosVersion`, `tosAcceptedMs`, `tosReadMs`, `tosApp`, and a short `tosHistory`.

## 7. Rules: where Gendragoon matches and where it asks for a change

Matches the contract: lengths, ≥3 letters, the safe password set
(`! # $ % & ( ) * + , - . / : ; = ? @ [ ] ^ _ { | } ~`, only letters, digits and that set), MM/DD/YYYY, age 0–100,
minimum 13, confirm fields, the false-information warning, the 2FA choices, all error codes.

Requested additions:

1. **`username_edges`**: Josh's spec says no leading or trailing separator (`_`, `-`, `.`). The contract's rule
   list doesn't have it. Gendragoon enforces it.
2. **Gmail folding for uniqueness**: Gendragoon also treats `j.osh+tag@gmail.com` and `josh@googlemail.com` as
   `josh@gmail.com` for duplicate checks (the stored address stays as typed). Suggest the same for `emailFolded`.
3. **`email_unverifiable`** (DNS lookup failed, try again) as distinct from `email_domain` (domain can't get mail).
4. **Native first-party sign-up without a second sign-in**: the apps render Josh's sign-up form natively and can call
   `/v1/signup` with `app: "gendragoon"`. To turn the resulting `rxa_s_` session into OIDC tokens, add a
   first-party-only grant on `/oauth2/token` (e.g. `grant_type=urn:red-xai:grant-type:session`, `client_id`,
   `subject_token`, plus PKCE), or accept a `login_hint_token` on `/oauth2/authorize`. Without it, the apps send
   people through the hosted `/signup` page in the system browser (which follows the same rules).

## 8. Gendragoon-side API (transitional, `/v1/accounts`)

`GET rules`, `GET tos`, `POST tos/read`, `POST tos/agree`, `POST validate/{username,email,password,dob}`,
`POST signup`, `POST complete` (quick sign-in completion: Google, or a Red-XAI token without a Gendragoon profile),
`GET me`, `POST me/tos`, `POST me/2fa/setup`, `POST me/2fa/confirm`, `POST 2fa/sms/send`, `POST 2fa/verify`,
`POST link/redxai`. Every other signed-in route answers `403` with `code` = `account_setup_required`,
`tos_required`, `two_factor_setup_required` or `two_factor_required` (and `pending`) until the profile is complete.
Account deletion never needs the second factor and removes the profile, its username/email indexes and its link.

## 9. Testing against the contract

The Red-XAI Accounts implementation is in progress, so Gendragoon tests run against a local mock of the v1 contract
(`gendragoon-apps/packages/core/test/redxai-mock.ts`): discovery, JWKS (ES256), authorize + token with PKCE S256,
refresh rotation with family revocation on reuse, `error=access_denied` under the app minimum age,
`/v1/rules`, `/v1/tos`, `/v1/tos/read` → `/v1/tos/agree`, `/v1/validate/*`, `/v1/signup` (`403 under_min_age`, single-use
`rxa_t_` grants, `rxa_s_` session) and `/v1/me`. The core, desktop and extension suites use it. The backend's
verifier tests use the same token shapes (ES256 keys from discovery and JWKS, key rotation).

## 10. Open items on the Gendragoon side

- Poll `/v1/apps/events` (confidential client) and run Gendragoon account deletion on `account.deleted` /
  `account.terminated` for linked subjects; apply bans and kicks.
- SMS vendor: the phone method runs on a mock (tests and staging only); production shows it as unavailable.
