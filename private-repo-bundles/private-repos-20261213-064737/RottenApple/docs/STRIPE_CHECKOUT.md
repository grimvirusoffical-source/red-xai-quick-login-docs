# Store plans on Stripe Billing and the themed checkout

Builds on the Stripe server side in docs/WALLET.md (`ra-core --stripe`, `/v1/checkout`, `/v1/webhooks/stripe`).

## Stripe objects (Red-XAI LLC account, live)

Prices are found by **lookup key**; change a price in Stripe by making a new Price and moving the lookup key.

| Plan / product | Lookup key | Price |
|---|---|---|
| `license_regular` Developer license | `ra_license_regular_yearly` | $40 / year |
| `license_mega` Mega | `ra_mega_yearly` | $100 / year |
| `spore` Spore (tier 1) | `ra_spore_monthly` | $5 / month |
| `blight` Blight (tier 2) | `ra_blight_monthly` | $25 / month |
| `music` Rotten Apple Music | `ra_music_monthly` | $15 / month |
| `qp_silver` Quick Post Silver | `ra_quickpost_silver_monthly` | $20 / month |
| `qp_gold` Quick Post Gold | `ra_quickpost_gold_monthly` | $30 / month |
| `bundle` Get It All | `ra_get_it_all_yearly` | $249 / year |
| `review` Paid review (one time) | `ra_paid_review_once` | $10 |

Products and prices carry `metadata.app=rotten-apple` and `metadata.plan`. Customer portal configuration:
`bpc_1USGb8CtNDGcw0e6qVqc0RYv` (set `STRIPE_PORTAL_CONFIG`; it is also the account default).
QuickLaunch sells `license_mega` and `review` on these same prices (QuickLaunch docs/CHECKOUT.md).

## Flow

- `GET /v1/billing/plans` (public): plans and products with the Stripe amounts and the publishable key.
- `POST /v1/billing/checkout {plan, idempotencyKey, returnTo?, returnPort?}`: a subscription Checkout
  Session (`ui_mode=elements`) for the plan's price; returns `clientSecret` + `publishableKey`.
- `POST /v1/billing/product-checkout {product:"review", …}`: the paid review on the same page
  (one-time session; fulfilled by the existing `completeCheckout`, one review credit for the team).
- `GET /v1/billing/checkout/{session}`: the return page's status (only the buyer can read it).
- `POST /v1/billing/portal`: Stripe customer portal (cards, invoices, cancel, Spore ↔ Blight).
- The page: `/billing/checkout?plan=…` and `/billing/return?session_id=…` (webui/static/billing.html,
  Payment Element with the Appearance API in the Rotten Apple theme). Only these paths get a CSP that
  allows `https://js.stripe.com` and Stripe's iframes (`webui.CheckoutCSP`). `?preview=1` renders without Stripe.
- The Account page's **Subscribe** buttons and the Dev page's licence / paid-review links go to the
  themed page when `/v1/config` reports `payments.stripeCheckout` (Stripe on and a publishable key set);
  otherwise the old purchase sheet stays (stub / fake money in dev).

Return URLs are fixed: the store website, or `http://127.0.0.1:<port>/checkout.html` for QuickLaunch.

## Webhooks (same endpoint: `POST https://api.rottenapplestore.org/v1/webhooks/stripe`)

Add these events to the endpoint, API version `2026-09-30.endive`:
`checkout.session.completed`, `checkout.session.async_payment_succeeded`, `checkout.session.async_payment_failed`,
`checkout.session.expired`, `charge.refunded`, `account.updated`, `customer.subscription.created`,
`customer.subscription.updated`, `customer.subscription.deleted`, `customer.subscription.paused`,
`customer.subscription.resumed`, `invoice.paid`, `invoice.payment_failed`.

- `customer.subscription.*`: the store re-reads the subscription from Stripe, mirrors it onto a local
  Subscription (`Method stripe:<sub_id>`) and grants the plan's entitlements to the paid period end + 3
  days; a switched plan revokes what the new plan does not include; deleted / canceled / unpaid revoke now.
- `invoice.paid`: extends to the new period. `invoice.payment_failed`: past due, access runs to the period end.
- Stripe owns renewals: `RenewDue` skips Stripe-billed subscriptions, and local cancel / resume / change
  answer `409 manage_in_portal`.
- Subscriptions whose `metadata.app` is another app (RedX on the same account) are ignored.

## Keys and live mode

Env only, never in files or logs: `STRIPE_SECRET_KEY`, `STRIPE_PUBLISHABLE_KEY`, `STRIPE_WEBHOOK_SECRET`,
optional `STRIPE_PORTAL_CONFIG`. Live keys need **both** `--stripe --stripe-live` and `--production`;
without `--stripe-live` a live key is refused as before. The publishable key must be the same mode as the
secret key. In live mode test-mode events are refused (and live events in test mode).
