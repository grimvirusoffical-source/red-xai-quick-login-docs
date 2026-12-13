# QA checklist (0.1.0)

Run on a clean machine. Record pass or fail with a note. Release only after sign-off and Josh's go-ahead.

## Build and integrity
- [ ] `RA_FUZZ=10s scripts/ci.sh` ends in `OK` on Linux.
- [ ] Actions → `platforms` → Run workflow (needs secret `REDX_READ_TOKEN`): both jobs green, Swift and C# shells compile.
- [ ] `cd dist && sha256sum -c SHA256SUMS` passes; every archive opens; binaries print `-h`.
- [ ] `scripts/release.sh` (dry run) lists the expected assets and refuses a dirty tree.

## Store (web, `ra-demo`)
- [ ] Dark by default; Dark / System / Light switch persists. Favicon and PWA manifest show the apple icon.
- [ ] Sign-up requires ticking the Terms; the Terms page shows the DRAFT and TBD markers as written.
- [ ] Change a legal text (dev build) → signed-in person is sent to Terms and must accept again; history shows both versions.
- [ ] Footer, app page, appeal page show Terms, support@infected-nation.com and Discord links; RedX and Gendragoon pages show their own terms.
- [ ] Under-13 sign-up REFUSED (`403 under13_closed`, no account made; Red-XAI Accounts are 13+, Josh 2026-10-19); the sign-up page says "13 or older"; no parent-consent form or route exists; DOBs of 12y364d, 10, 7 and 0 and `ageBand: under13` all refused at `POST /v1/signup`, and `POST /v1/account/age` refuses them too; a legacy under-13 account (made directly in the store for the test) cannot sign in (`403 under13_locked`), its open session answers 403, and it appears in `GET /v1/owner/under13` where an owner can delete it; 13-17 sees All-Ages + 13+; 18+ app invisible to unverified accounts (docs/AGE.md).
- [ ] Every payment screen says DEMO / fake money.
- [ ] Core Players: create a profile, duplicate handle refused, hide, delete; "Not built yet" notice visible.

## Owner moderation
- [ ] Owner panel closed without allowlist, without 2FA, and 2 hours after sign-in; every change asks for a fresh code.
- [ ] Ban until a date in AM/PM and 24-hour forms: preview shows the absolute time and zone. Shared-IP warning appears.
- [ ] Kick, IP, device, full ban, terminate (grace and immediate); banned person sees the reason and appeal link.
- [ ] Appeal while banned (with attachment); accept lifts and clears the strike; decline shows the reason.
- [ ] Audit chain verifies; editing one entry in the database is detected.
- [ ] Banned account or device: launcher refuses to install.

## Launcher (Linux `ra-launcher ui`; macOS/Windows shells when available)
- [ ] Install from a `rottenapple://install` link: sheet shows price, store, app terms and "Needs" lines.
- [ ] App that requires RedX: Launch → "RedX needed" → Connect RedX for <app> → consent → (with a RedX that supports connect) connected → Launch works.
- [ ] RedX missing: Install RedX from the store, then the request resumes.
- [ ] Uninstall of a linked app shows the key id to revoke in RedX.
- [ ] Terms banner after the store's Terms change; legal page renders text only.
- [ ] Splash: default, repeat-launch, reduced motion; custom still image with a Mega license.

## Extension
- [ ] Load unpacked from the extension zip; popup lists all-ages apps; Install opens the launcher link; footer links work.

## Known gaps to confirm, not to fail on
- Connect handshake against real RedX (needs RedX `/v1/connect/*`), Gendragoon storage binding, real payments,
  ID vendor and email delivery are not available (docs/STATUS.md, Known limitations).

- [ ] B13 (strict by default): start a test session WITHOUT `heartbeats`, send no heartbeat, end it after 16+ min: 0 ms credited; end one within 15 min: counts in full; one heartbeat then silence: counts to that heartbeat (docs/QUICKLAUNCH_API.md).

## Money (c2797cf and later; docs/WALLET.md)
- [ ] Launcher license: buy a paid app, install and launch it; sign out: launching the paid app is refused ("no license for it"); a free app still launches. Refund the purchase: next refresh refuses it.
- [ ] Stripe fake / stripe-mock: `go test ./racore -run 'Stripe|Checkout'` passes. With a Stripe TEST key only: `ra-core --stripe` (env `STRIPE_SECRET_KEY`, `STRIPE_WEBHOOK_SECRET`) starts; a live key is refused at start; `--stripe --stub-payments` is refused.
- [ ] `POST /v1/checkout` for app / iap / topup / review returns a Checkout URL; access is granted only after the signed webhook; a replayed event changes nothing; a forged signature is 400.
- [ ] Owner panel → "Wallets & payouts": liability total, ledger "Balanced", wallets list; open one: movements, methods (labels only, no numbers), audit; freeze needs a reason and a fresh code, then wallet payments fail with `wallet_frozen`; unfreeze. "Run payouts now" pays onboarded teams over $10 and lists them.
