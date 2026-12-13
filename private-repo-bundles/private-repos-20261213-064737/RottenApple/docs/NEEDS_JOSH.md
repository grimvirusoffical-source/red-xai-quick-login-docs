# Items that need Josh

Everything below depends on an account, money, a decision or hardware that the code cannot supply.
Nothing has been published, bought, signed up for or sent. The GitHub repository is private and no
release has been published.

## Before any public launch

1. **Terms of Service and Privacy Notices** (`legal/`). They are drafts marked `DRAFT - have a lawyer
   review before publishing` and contain `[TBD by Josh]` placeholders, which the store shows as written.
   The TBDs that **block going live** for Rotten Apple:
   * ~~Lawyer review~~ **Done (2026-10-19): Josh's lawyer reviewed and approved the Rotten Apple Terms.**
     A quick second look is still needed for what was added after that review: the 13+ minimum age
     wording (§2), the Red-XAI LLC owner line, and the Core Wallet / Stripe / paid-install sections
     (docs/WALLET.md). Remove the DRAFT marker when publishing.
   * Effective date; legal entity name and registered address; mailing address.
   * ~~Parental-consent provider~~ Not needed: Red-XAI Accounts are 13+ (your rule, 2026-10-19); under-13
     sign-ups are refused and the consent flow was removed (docs/AGE.md).
   * Strike thresholds and expiry (the code uses warn / 24 h / 72 h / owner review, 90-day expiry; D19).
   * Appeal window and response time (the code accepts appeals in the store at any time).
   * Change-notice period (the store already forces re-acceptance when the text changes).
   * Limitation of liability amounts; governing law and courts.
   * Account deletion method: self-service deletion is built (Account page or `DELETE /v1/me`, 7-day grace, owner-panel record); the Terms must say so and give the grace period.
   * Retention periods for account data and logs (IP hashes and device links are kept until termination).
   * Copyright complaint process (and a registered DMCA agent if the US safe harbour is wanted).
   * Whether a separate full privacy policy is published.

   TBDs that block **paid features** (can stay open for a free-only launch): ~~payment processor~~ (decided: **Stripe**, 2026-10-19; adapter in `payments/stripe`, test mode only), taxes,
   refunds, subscriptions, developer fees, revenue share and payouts, payout handling on termination.
   TBDs that block **18+ apps**: the age-verification provider and the data it handles.
   TBDs that block **developer sign-up**: published developer guidelines.

   The RedX and Gendragoon Terms (shown in those apps' listings) have their own TBDs: hosted plan
   limits, cancellation, non-payment, software licence, backups, SLA, data-processing agreement, owner
   access disclosure method (RedX); plans, prices, file-name encryption, providers (Gendragoon). Those
   block listing the hosted or paid versions of those apps publicly.
2. **A real signing root.** Created offline by Josh once. Until then every certificate and package is
   signed by a TEST root and `--production` refuses to run without `--roots`.
3. **Hosting, a domain and TLS** for `ra-core` and a RedX host (one `ra-core` process per database), plus
   a backup destination for RedX packs.
4. **Email sender** (SMTP or a mail API). Recovery and warnings run through a development log sender
   today; nothing is emailed.
5. **QA sign-off** (QA Dev) and Josh's go-ahead before `scripts/release.sh --publish` is run.

## Accounts and money

6. **Payment processor.** Core Pay is a fake until then (`docs/COREPAY.md`).
7. **ID / age verification vendor** for developers, artists and the 18+ band. Today the vendor is a
   fake that verifies nothing.
8. **Chrome Web Store developer account** to publish the extension (optional).
9. **Apple notarization of the launcher** (optional, D2): only removes the one-time Gatekeeper prompt for
   the launcher binary. Rotten Apple's own signing chain covers everything the launcher installs.
10. **GitHub Actions secret `REDX_READ_TOKEN`** (read access to `grimvirusoffical-source/RedX`) so the
    manual `platforms` workflow can check out RedX next to Rotten Apple. The workflow has not been run.

## Hardware

11. A Mac (Apple silicon) to run the Swift launcher shell, the Keychain backend, the macOS peer check
    and app start through `open`. The `platforms` workflow compiles the shell on `macos-latest`; it has
    not been run yet.
12. A Windows PC to run the C# / WebView2 shell. It compiles (checked with the .NET 8 SDK using Windows
    targeting); it has never run.

## Decisions

13. Mega license terms (price $100/yr and what it includes, splash rights and the 3-day review, are built; D8); custom splash format (D17). Confirm the test-hour assumptions (D21), that users may only shorten the splash (D22), and staff access to every app (D23).
14. Artist share of music revenue (70% proposed); music licensing beyond artists' own uploads.
15. Analytics: where launcher events go and how long they are kept (the receiver is a stub).
16. Who funds subscriber discounts, bundle price, commission (D9-D11).
17. Review policy, content policy for fictional violence, trademark check on "Rotten Apple" (D13, D12, D14).
18. `data.redx` at L1 (D18). Gendragoon storage binding (`data.storage`, L2 in `services/services.go`) waits for Gendragoon's provider API.
19. Splash audio (none exists).
21. Didit: the key works (HTTP 400 `invalid fields: workflow_id`, no session created). Add the
    workflow id (`DIDIT_WORKFLOW_ID`) from the Didit console to run the one real session.
20. Gendragoon per-call levels (gendragoon-apps feature/sdk 40e86f4, `sdk/docs/LEVELS.md`): the
    L2/L3 split matches Rotten Apple's level meaning (billing and sharing at L3, like Core Pay), but
    Rotten Apple gates per **service**, not per call, and its L4 is a manual approval **per service**
    that no team reaches by rule. As things stand: (a) once `gendragoon` (L2) is unlocked, Rotten Apple
    does not stop L3 calls; only Gendragoon's client gate and server do; (b) the launcher does not set
    `GENDRAGOON_SDK_MAX_LEVEL` (and has no single "team level" to set: the status ticket lists unlocked
    services); (c) Gendragoon's L4 calls (key export, storage wipe, delete-account, team delete/transfer)
    have no Rotten Apple approval to hang on. Proposal: register `gendragoon.manage` (L3: billing,
    sharing, bulk delete) and `gendragoon.admin` (L4, manual approval) as service ids, have the launcher
    set `GENDRAGOON_SDK_MAX_LEVEL` from which of the three is entitled (2/3/4), and have Gendragoon map
    its operations onto those. Also: Gendragoon's copy of the L2/L3 criteria omits "≥ 100 sessions"
    (L2) and "analytics on for the latest build of each live app" (L3).
22. Core Players friends and presence (R25): not built. Decide whether 13-17 accounts may add friends
    and show presence, who moderates handles/reports, and whether it is opt-in. Achievements,
    leaderboards and cloud saves are built.
23. Legacy under-13 accounts (QA re-test of e0a86b8): they are now **locked** (no sign-in, sessions and
    tokens void) and listed for owners at `GET /v1/owner/under13`, where an owner deletes them. They are
    not deleted automatically. Say if you want automatic deletion after N days instead.
24. Test hours (QA B13): the strict heartbeat rule now applies to every session. QuickLaunch clients that
    never send heartbeats will see sessions longer than 15 minutes count 0; QuickLaunch must heartbeat
    (every 60 s; `docs/QUICKLAUNCH_API.md`).
25. Money: legal review of the Core Wallet (closed-loop store credit, no withdrawals) and of developer
    payouts, before live Stripe keys: docs/WALLET.md §8. Recommendation there: keep the balance in our own
    ledger (not a Stripe customer balance, not Connect-held funds); developers are paid through Connect
    Express. Also needed: a Stripe test key and webhook secret to run the test-mode conformance suite, and
    the webhook endpoint registered in the Stripe dashboard (events listed in WALLET.md §6).

The full list with the code's current assumptions is `docs/DECISIONS.md`.
