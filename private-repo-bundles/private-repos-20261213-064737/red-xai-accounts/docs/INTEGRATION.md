# Integrating a Red-XAI app with Red-XAI Accounts

Contract: `docs/API.md` (v1.1). Clients: `client/go` (package `redxaccounts`) and `client/js`
(`redxai-accounts.mjs`). The issuer URL is a placeholder until Josh picks the domain (`REDXAI_ISSUER`).

## Common to every app

1. **Register the client** (owner: `POST /v1/owner/apps`, or the deploy `--apps` file / built-in seeds). Public
   clients (browser, desktop, mobile, extension) never get a secret. Backends that call the back-channel or forward
   user IPs use a confidential client; get its secret once with `redxai-accounts app-secret <id>`.
2. **Sign-in = OIDC authorization code + PKCE S256.** Open
   `/oauth2/authorize?client_id=<id>&redirect_uri=…&response_type=code&scope=openid profile email&state&nonce&code_challenge&code_challenge_method=S256`
   (`screen_hint=signup` opens the sign-up page). The hosted pages run the ToS scroll gate, the field rules, 2FA
   and email verification. Exchange the code at `/oauth2/token`, keep the rotating refresh token, verify access
   tokens with JWKS (`iss`, `aud` = your client id, `exp`).
3. **Quick sign-up/login inside your own UI (first-party apps only)**: use the JSON API (`/v1/tos?app=`,
   `/v1/tos/read`, `/v1/tos/agree`, `/v1/signup`, `/v1/login`, `/v1/login/2fa`) with exactly the same rules —
   the server enforces them on every path — then trade the fresh `rxa_s_` session for tokens with
   `grant_type=urn:red-xai:grant-type:session` (≤10 min old, once). Your ToS UI must keep the gate: scroll to
   the bottom → **Read ToS** → **Agree to ToS**. Show the false-information warning and the No-2FA warning
   from `/v1/rules`.
4. **Age**: nobody under 13 anywhere. Use `minAge` from `/v1/rules?app=` for your UI; 18+ features need
   `age_band = 18plus` and `adult_verified = true` (Didit via `/v1/me/age-verification`).
5. **Moderation**: poll `/v1/apps/events` with your confidential client (store `next`, repeat while `hasMore`),
   and apply `account.kicked/banned/terminated/deleted` in your app. Refresh tokens are already revoked centrally.
6. **2FA**: `amr` tells you how the user signed in (`pwd`, `pwd otp`, `pwd sms`). Require `otp`/`sms` for
   sensitive actions if you need it.
7. **Pending steps**: a login can return `pending: ["tos"]` or `["2fa_setup"]`; send the user to `/account`
   (hosted) or run the step via `/v1/me/tos` / `/v1/me/2fa/confirm` before using the session.

## Rotten Apple (store)
- Client `rotten-apple`, public, first party, `minAge` 13 (raise to 18 only if the whole store becomes adult).
  Redirects: the web store callback, plus `http://127.0.0.1/oauth2/callback` for the desktop app (any port).
- Replace the local `racore` account tables with the OIDC `sub`. Keep purchases, Core Wallet balances and Stripe
  customer ids in Rotten Apple, keyed by `sub`.
- 18+ storefront items: check `age_band` + `adult_verified` from the access token, not a local DOB.
- Back-channel: register `rotten-apple-backend` (confidential) for the event feed.

## QuickLaunch
- Client `quicklaunch`, public, first party. Desktop/mobile: loopback `http://127.0.0.1/oauth2/callback` (any port)
  or the app scheme `com.redxai.quicklaunch:/oauth2/callback`. Keep refresh tokens in the OS keychain.

## RedX
- Client `redx`, **confidential**, first party, seeded with redirect `<REDXAI_REDX_ADVERTISE>/v1/auth/callback`.
  Secret: `redxai-accounts app-secret redx` → store in RedX's secret manager (e.g. `REDXAI_CLIENT_SECRET`).
- RedX's server does the code exchange with HTTP Basic, and may forward the end user's IP with
  `X-RedXAI-Client-IP` on JSON calls it makes for the user (honoured only with the client secret).
- Owner console in RedX: request `scope=openid profile email owner`; it is granted only to the owner emails after
  a 2FA sign-in (`amr` has `otp`/`sms`). Call `/v1/owner/*` with that access token; every use is audit-logged.
- The production accounts DB itself lives in RedX (`redxai_accounts`, scoped key) — RedX ops must not hand that
  key to anything but this service.

## Gendragoon
- Clients per [docs/integration/REDXAI_ACCOUNTS_GENDRAGOON.md](integration/REDXAI_ACCOUNTS_GENDRAGOON.md): `gendragoon` (public, first party, minAge 13) with
  `http://127.0.0.1/oauth2/callback` (any port, Electron), `gendragoon://oauth2/callback` (Expo), plus the extension
  and web URIs from `REDXAI_GENDRAGOON_REDIRECTS` — the Firefox extension URI is known
  (`https://f162f677593098fb39ecc387bf97d845de3f3a34.extensions.allizom.org/oauth2`), the Chromium ones are pending until the store ids exist; `gendragoon-backend` (confidential)
  for `/v1/apps/accounts/{sub}/status` and `/v1/apps/events`.
- Gendragoon Terms `gendragoon-tos-2026-10-19` (`REDXAI_GENDRAGOON_TOS_FILE`) are shown after the central terms
  (HTML comments stripped); send `appVersion` on `/v1/tos/read` (required for this app);
  the accepted version is the `app_tos_version` claim in ID token, access token and userinfo.
- Quick sign-up in the apps uses the JSON API + the session grant. Existing Firebase users move with
  `POST /v1/owner/import` (owner, 2FA); they set a password with "Forgot password".
