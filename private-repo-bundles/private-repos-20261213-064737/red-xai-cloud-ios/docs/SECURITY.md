# Security

## Credentials and tokens
- **Keychain only.** Session token, refresh token and trusted-device token are `kSecClassGenericPassword` items with `kSecAttrAccessibleWhenUnlockedThisDeviceOnly`: not in iCloud Keychain, not restored to another device, unreadable while locked. Never in `UserDefaults`, files, logs, crash reports or analytics.
- Refresh tokens rotate on every use. A replayed token outside the 10 s grace ends the whole sign-in on the server, so the client refreshes from exactly one place (`SessionTokens.refreshSession`, guarded against concurrent refresh).
- **The password and 2FA codes are never stored.** The password lives in a `SecureField` and goes straight to `POST /v1/accounts/login`. AutoFill for the password is allowed (`textContentType`).
- New API keys, node agent tokens and anything else the server shows once are held in memory for that one sheet. Copy uses a local-only pasteboard item that expires after 60 seconds.
- No third-party SDKs, no analytics, no advertising identifiers. Nothing tracks the user.

## App lock and risky actions
- **Face ID lock** (default on): the app locks when it goes to the background and requires Face ID (device passcode as fallback, `deviceOwnerAuthentication`) to return. A privacy cover (logo on black) replaces the UI whenever the app is not active, so the app-switcher snapshot never shows data; after the app has been in the background the lock screen is shown.
- **Step-up for risky actions**, always on: create / rotate / revoke key, delete site or database, rollback, any BoxQL write, rotate or remove a node token. Face ID first, then the server's own `X-RedX-Confirm`. Typing the resource name is required for deletes.
- `NSFaceIDUsageDescription` explains both uses.

## Transport
- HTTPS only (App Transport Security default, no exceptions). Optional: pin the redxd certificate fingerprint (redxd supports fingerprint pinning for its own TLS); decide when the production host is fixed.
- Requests carry no secrets in URLs (the `?access_token=` form redxd allows for browsers is **not** used).
- 2FA is enforced by the server: the app cannot get a session without it, and a password alone can never enrol a factor.

## Data minimisation
- No on-disk cache of logs, key metadata, database rows or BoxQL results. Overview data is kept in memory.
- Push payloads are generic ("blog: deploy finished"). Details are fetched after unlock. Never put hostnames of private resources, keys or log text in a payload.
- The APNs `.p8` signing key stays on the server (secrets store). It is never in this repository or the app.

## Encryption (rsx)
Any app-level encryption must use JF's own Red-SecretsXAI. The app does not reimplement crypto; transport is TLS and at-rest secrets are the Keychain. The seams where rsx would be linked are in [DESIGN-SPEC.md §7](DESIGN-SPEC.md). `Security/SealProviding.swift` is an interface with no implementation. rsx source is not in this repo and must never be copied into it.

## Repo hygiene
- No secrets, tokens, keys or real account data in the repo, mockups or mock data (mock identities use `example.com` and fake IDs).
- `.gitignore` excludes `*.p8`, `*.pem`, `.env`, `.secrets/`.
- CI builds unsigned and uses no secrets.
