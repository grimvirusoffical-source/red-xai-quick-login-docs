# Quick Login API v1

**Origin:** `https://red-xai.com`. **Base path:** `/redxai-connect`. **Protocol:** `redx-site-session-v1`. All JSON endpoints are HTTPS only in production and set `Cache-Control: no-store`.

Application IDs are ASCII lowercase letters, digits and hyphens, beginning with a letter, 3–50 characters. The built-in clients are `gendragoon` (scope `gendragoon.receiver`), `vortex` (scope `vortex.app`), and `bridge` (scope `bridge.app`). Bridge login does not grant MCP device permissions; the desktop app still requires separate OAuth pairing and per-device owner approval. Developer-registered clients use `profile.read`.

## Browser approval / device flow

`POST /start` with JSON body:
```json
{"client_id":"vortex","code_challenge":"BASE64URL_SHA256_PKCE_VERIFIER_43_CHARS","code_challenge_method":"S256"}
```
Returns 200:
```json
{"device_code":"...43 chars...","user_code":"AB12CD34","verification_uri":"https://red-xai.com/redxai-connectx#request=...","expires_in":300,"interval":3,"protocol":"redx-site-session-v1"}
```
Do not reconstruct the verification URL; use the returned value exactly. The `#request=` fragment is opaque and is used only by the browser consent page. Select a browser in the native app or open in the system default. If the browser already has a valid Red-XAI website login, it shows the app and permissions immediately; otherwise it offers **Sign in** or **Register** on red-xai.com. A new first-time app always requires explicit user consent.

`POST /context` and `POST /approve` are browser-only: JSON, same-origin `Origin` header, Red-XAI website `redx_session` cookie, and a browser-specific CSRF cookie. The site **never** returns its session cookie to the native application. Approval takes:
```json
{"request":"...opaque fragment...", "csrf":"...browser CSRF...", "trust":{"mode":"20days"}}
```

Trust choice: `no`, `5days`, `20days`, `30days`, `indefinitely` or `custom` plus integer `days` (1–3650). If omitted, the default legacy compatibility duration is 30 days; the updated consent UI always asks explicitly.

`POST /token`:
```json
{"client_id":"vortex","device_code":"...","code_verifier":"..."}
```
Returns 428 while pending, 429 for polling too fast, 400 for denied/invalid/expired, or 200:
```json
{"protocol":"redx-site-session-v1","issuer":"https://red-xai.com","client_id":"vortex","scope":"vortex.app","token_type":"Bearer","access_token":"rxca_...","refresh_token":"rxcr_...","expires_in":3600,"remember_device":true,"trusted_until_ms":1730000000000,"trust_mode":"20days","user":{"sub":"red-xai-account-id","email":"...","email_verified":true}}
```
An indefinite trusted session returns `trusted_until_ms:null`. A **No** choice returns `remember_device:false`; keep tokens **in memory only**, not OS keychain or browser localStorage. The approved app's permission scope cannot be changed by the client. Server-side revocation remains effective.

`POST /refresh`:
```json
{"client_id":"vortex","refresh_token":"rxcr_..."}
```
Returns a rotated refresh token; replace the previous stored token atomically. It is bound to the original app, subject and device-trust deadline. Revoked or expired sessions return 401.

`POST /revoke`:
```json
{"token":"rxcr_..."}
```
Invalidates that app session's refresh and access credentials. Calling sign-out in one app never signs out every other app.

`GET /userinfo`, header `Authorization: Bearer rxca_...`: returns the exact verified `sub`, profile, `client_id`, `scope`, `issuer` and `protocol`. Backends must validate client_id/scope and never accept another app's bearer.

## Third-party clients and API keys

Developer portal: `GET /developer`. A same-origin authenticated `POST /developer/session` (body `{}`) returns CSRF, current user, and **only their own registered apps**. `POST /developer/register` requires matching CSRF plus:
```json
{"csrf":"...","id":"my-company-app","name":"My Company App","kind":"confidential"}
```
Returns `app` and `api_key` **once** for confidential clients. Keys start with `rxql_sk_`; only their SHA-256 hash is kept by the service. `kind:"public"` returns `api_key:null`; public clients must use PKCE.

For confidential clients only, include `X-RedXAI-Client-Key: rxql_sk_...` in the **native backend's** `/token` and `/refresh` requests. No confidential API key is ever placed in frontend JavaScript, website localStorage, or a public app binary. A valid Red-XAI website session with MFA must be present to issue or rotate keys.

`POST /developer/rotate` (`csrf`, `id`) rotates the confidential key, revoking existing grants.
`POST /developer/revoke` (`csrf`, `id`) revokes the app and its grants, but not other clients.
Built-in client IDs cannot be modified using the developer portal.

## Account-linked app devices

`POST /device/list` with same-origin site session (`{}`) returns the current account's app sessions and trust expiry. `POST /device/revoke` with CSRF from `/developer/session` and `device_id` revokes one app session (including indefinite grants).

## Website consent UI

`POST /session/status` with existing site cookie and a same-origin request returns `signedIn:true`, a privacy-preserving login marker, and verified profile, or `signedIn:false`. This never returns the site cookie.

Embed `<script src="/redxai-connect/ux.js" defer></script>` on authenticated website pages to show:
- Animated Red-X speech bubble for optional preference/cookie consent. Essential site sign-in cookies are governed by the website, not this popup. Denial is not persisted, so the optional prompt may recur per page.
- Browser notification permission once per login, triggered only by a user click. Notification delivery requires separately configured push infrastructure.

## Errors

All API errors have `{"error":"machine_readable_code"}`; they may return HTTP 400, 401, 403, 404, 409, 410, 415, 428, 429 or 503. Poll clients should treat 428 as pending, 429 as rate-limit/backoff, 401 as invalid/expired credential, and 503 as temporary service downtime. Do not silently fall back to accepting unsigned user identifiers.
