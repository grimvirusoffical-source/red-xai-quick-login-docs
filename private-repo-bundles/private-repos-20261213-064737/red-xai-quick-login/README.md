# Red-XAI Quick Login

One **Red-XAI website account**, independently authorized for GenDragoon Cloud SSD, Red-XAI Vortex, Red-XAI Bridge, and third-party applications. This is a standalone, self-hosted authorization service—not another user database.

## What works

- **Shared account ID:** the existing Red-XAI website's verified account `id` becomes the subject (`sub`) of every connected application.
- **Scoped approval:** each app receives its own client ID, scopes, refresh credentials and revocation. A Vortex token is not a GenDragoon receiver token.
- **Browser login:** public clients use short-lived authorization requests and PKCE S256. The user visits the existing Red-XAI website, signs in or registers if needed, checks the displayed code, and authorizes the particular app.
- **Developer apps:** register up to ten clients per account at `/redxai-connect/developer`. Public desktop/mobile clients need no embedded API key. Confidential server clients receive an `rxql_sk_` API key shown **once** and stored as a SHA-256 hash, with rotation and revocation. A fresh authenticated site session with MFA is required for confidential key creation/rotation.
- **Trust this device:** No (memory-only), 5 days, 20 days, 30 days, indefinitely until revoked, or 1–3,650 custom days. Only the app's separately issued refresh session uses this setting; it cannot override the website's own session policy.
- **Site UI:** an animated cartoon Red-X asks about optional preferences after login; denying means the preference question can recur on every page. A separate browser-notification permission question appears once per website login and only calls the browser permission API following a user click. The host site must embed `/redxai-connect/ux.js` on each page to show prompts site-wide.
- **Devices and sessions:** account holders can list their app sessions and revoke a specific session. Revocation invalidates refresh and access tokens for that app session.
- **Browser choice:** native clients can offer default browser, Edge, Chrome, Firefox, Brave, and Safari (on macOS). The approval page attempts to close a tab only when browser policy allows it; the macOS native client can return itself to the foreground.

## Status

**Implementation and automated tests are local/repository-ready; this is not proof of live deployment.** Production requires a trusted reverse-proxy integration with the existing Red-XAI website and verification against its actual authenticated account response. The website's existing sign-in cookie and two-factor process must remain authoritative. Red-XAI Vortex and GenDragoon builds need to include the updated clients to use new flows.

Before enabling this publicly, see [deployment](docs/deployment.md), [security](docs/security.md), and [API](docs/api.md). The live website login itself remains subject to the website service's cookie expiry: "trust this device" in this repository applies to **per-app Quick Login refresh sessions**, not the website password session.

## Run tests locally

```bash
node --version # Node.js 20+
npm test
```

## Start a test/production service

```bash
# Production stores only hashes of refresh tokens and confidential app keys.
export REDXAI_QUICK_STATE=/var/lib/red-xai-quick-login/state.json
export REDXAI_QUICK_PORT=17774
node server.cjs
```

This service binds to `127.0.0.1` and contacts only `http://127.0.0.1:4200/api/accounts/me` to verify the current Red-XAI website cookie. It must be deployed **behind the same-origin red-xai.com HTTPS proxy** at `/redxai-connect/`; running it by itself on localhost cannot establish the public website login.

## Quick start for application developers

1. Sign in with your existing Red-XAI account and visit `https://red-xai.com/redxai-connect/developer` once the service is deployed.
2. Register a **public** client ID for desktop/mobile, or **confidential** for a trusted server. Never put a confidential API key in an app bundle or browser JavaScript.
3. Generate a fresh PKCE verifier and S256 challenge. Send `POST /redxai-connect/start`.
4. Open the exact `verification_uri` in the user's selected browser. Compare the 8-character user code.
5. The user approves this app, chooses a trust duration, and returns to the application.
6. Poll `POST /redxai-connect/token` every `interval` seconds with the original client ID, device code, and verifier. Pending responses use HTTP 428. Respect HTTP 429 backoff.
7. Use `GET /userinfo` with the app's access token. For trusted devices, store the rotating refresh credential in the OS credential store; on no-trust sessions **do not persist it**.
8. Use `POST /refresh` before expiration and `POST /revoke` on sign-out. A confidential client must send its server-only key in `X-RedXAI-Client-Key` when redeeming and refreshing.

The OAuth-like flow uses the current Red-XAI site-session protocol `redx-site-session-v1`, **not standard OAuth 2.0/OIDC discovery**. Third-party implementations should follow the documented request/response contract until standards-compliant OIDC is released.

### Examples

- [Node.js](examples/node/quick-login.cjs)
- [Python](examples/python/quick_login.py)
- [API reference](docs/api.md)

## Privacy and security

No application receives your Red-XAI password, website session cookie, GenDragoon credentials or hosting-admin API key. Explicit cookie denial never disables essential sign-in cookies but prevents storage of optional Quick Login preference consent. Browser notification permission and any future push delivery are separate.

[Read the implementation security guide](docs/security.md).
