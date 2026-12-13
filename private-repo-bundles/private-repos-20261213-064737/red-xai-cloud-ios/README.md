# Red-XAI Cloud for iOS

Native SwiftUI app (iPhone and iPad, iOS 17+, `com.redxai.cloud`) for Red-XAI LLC customers to **use and manage Red-XAI cloud from their phone**: sign in with required two-step verification, see status and usage, manage sites (deploy, restart, logs, domains), databases, API keys, compute nodes, plan and billing, and alerts. Paid app, $9.99.

**Status: design + buildable scaffold.** Mock data by default. Not published; no App Store Connect app yet.

## Read this first
| | |
|---|---|
| [docs/DESIGN-SPEC.md](docs/DESIGN-SPEC.md) | Purpose, every screen and flow, what exists vs what is assumed |
| [docs/API-MAP.md](docs/API-MAP.md) | Every API route per screen (verified in source or assumed) |
| [docs/SECURITY.md](docs/SECURITY.md) | Keychain, Face ID lock, risky-action confirmation, where rsx fits |
| [docs/APP-STORE.md](docs/APP-STORE.md) | $9.99 paid app, in-app purchase rules for hosting plans, privacy, export compliance |
| [docs/OPEN-QUESTIONS.md](docs/OPEN-QUESTIONS.md) | What JF must decide |
| [Design/mockups/](Design/mockups) | PNG mockups (dark, red accent); `00-overview.png` shows all |

## Mockups
`Design/mockups/`: `01-sign-in`, `02-two-factor`, `03-dashboard`, `04-sites`, `05-site-detail`, `06-databases`, `07-api-keys`, `08-compute`, `09-billing`, `10-alerts`, `11-settings`, `12-lock`, and `00-overview`. They are rendered from HTML by headless Chromium (`Design/source/render.py`, fonts Chakra Petch / IBM Plex as on the web panel) at 1179×2556. Mock data only.

![overview](Design/mockups/00-overview.png)

## Build
Needs a Mac with Xcode 26 and [XcodeGen](https://github.com/yonaskolb/XcodeGen).
```sh
xcodegen generate --spec project.yml
open RedXAICloud.xcodeproj          # run on a simulator: demo data, any 12+ character password and any 6-digit code
```
CI (`.github/workflows/ios.yml`, `macos-26`) builds the simulator app unsigned on every push; it needs no secrets. Live API mode: set `REDX_LIVE_API=1` in the scheme environment (many routes are still assumed, see API-MAP).

## Layout
```
project.yml                     XcodeGen spec
Sources/RedXAICloud/
  App/        entry point, app state (sign-in phase, lock), root + tabs
  Core/       theme tokens, shared components, formatting, config
  Networking/ Endpoint (every route, tagged verified/assumed), APIClient, models, errors
  Data/       CloudRepository protocol, Mock (default) and Live implementations
  Security/   Keychain, session tokens, Face ID gate, rsx seam (interface only)
  Features/   Auth, Dashboard, Sites, Data, Keys, Compute, Billing, Alerts, Settings
Design/       mockups + the renderer
docs/         spec, API map, security, App Store notes, open questions
```

## Rules this project follows
Native only. Encryption beyond TLS and the Keychain is JF's own Red-SecretsXAI, linked from its private repo, never reimplemented here and never copied into this repo. No secrets in the repo. No third-party SDKs.
