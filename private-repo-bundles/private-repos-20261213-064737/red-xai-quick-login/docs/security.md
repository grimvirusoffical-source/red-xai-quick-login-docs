# Security model

This is an authorization adapter for the **existing** Red-XAI website identity, not another password, OTP, email or account database. No client can choose its own `sub` identity. The website's `redx_session` is accepted only from the browser's cookie jar, then checked against `http://127.0.0.1:4200/api/accounts/me` on the same trusted host. Only that fixed private URL may receive the cookie.

The external service origin is pinned to `https://red-xai.com`; incoming Host and browser Origin are restricted to it. The browser consent process requires matching request fragment, site session, private browser CSRF cookie and CSRF token. A different account cannot approve a request started by another account. The authorization code is only redeemable with the original app ID and S256 PKCE verifier. Pending authorization requests expire after 300 seconds, and app access tokens expire after at most one hour.

Developer registration is tied to the user's existing site login and protected by same-origin cookies and CSRF. Only confidential **backend** clients receive an API key, shown once. The API-key SHA-256 hash and refresh grant SHA-256 hashes are stored in a private 0600 state file owned by the service user. Public apps use PKCE, not embedded secrets. MFA is required for issuing or rotating confidential API keys, based on real AMR evidence from the website account profile.

Client isolation: `client_id`, scope, and shared user `sub` are separate token claims. Third-party clients may only obtain `profile.read`; first-party apps retain their own explicit scopes. Backend services must verify client audience and scope. Neither a GenDragoon token nor Vortex token grants hosting-admin permissions. Revocation of a user app session, developer app, or confidential key invalidates the affected tokens.

Trust-device selection affects **only app refresh-grant expiry**. The website's password session lifetime cannot be overridden by the Quick Login adapter. `no` returns `remember_device:false` so clients must never persist its refresh token and the server excludes it from restorable grants. Time-limited choices expire after 5/20/30/custom days. `indefinitely` survives service restarts until explicit revocation; users should be able to see and revoke the device, especially if lost or stolen.

The animated UI asks for **optional preference storage**, not blanket consent for essential login cookies. It saves optional consent only after the user accepts. If declined, the prompt can recur per page without blocking access. Browser notification permission is requested only following a deliberate click and is not a promise that push infrastructure is live. To show prompts on every website page, the host website must embed the UX script in its templates.

Browser selection is a native-client decision. The approval page cannot close or minimize arbitrary tabs opened by the system browser. It attempts `window.close()` only when the browser permits it. On macOS, Vortex can hide the selected browser that it opened and reactivate itself after approval. On Windows, the existing Go desktop UI runs inside a browser and may not be able to automatically focus a different browser's window. Do not attempt silent cross-application control without explicit OS permissions.

## Deployment gates

Do not expose a public Quick Login endpoint unless the deployed Red-XAI website's authenticated `/api/accounts/me` contract is verified in the actual environment, the exact proxy route and Host/Origin/cookies are correct, service startup state is private and durable, and production security/rate-limit tests have been performed. The service deliberately starts only on loopback with an explicit persistent state path in production. Run as a dedicated unprivileged user with a private state directory.

For more on proxy and infrastructure prerequisites see [deployment.md](deployment.md).
