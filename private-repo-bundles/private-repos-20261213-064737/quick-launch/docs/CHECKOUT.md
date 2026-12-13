# Buying in QuickLaunch (Stripe)

QuickLaunch sells two things today, both **Rotten Apple store** items on the **same Stripe prices**
the store website uses (no separate QuickLaunch products in Stripe):

| Item | Store key | Stripe lookup key | Price |
|---|---|---|---|
| Mega developer licence | plan `license_mega` | `ra_mega_yearly` | $100 / year (renews) |
| Paid review | product `review` | `ra_paid_review_once` | $10 one time |

QuickLaunch has no subscription of its own yet.

## How it works

1. **Subscriptions → Buy in QuickLaunch** opens `checkout.html?plan=license_mega` or `?product=review`
   (QuickLaunch theme: robot blue/purple on night black).
2. The page calls the local service: `GET /api/billing/offers`, `POST /api/billing/checkout`,
   `GET /api/billing/status` (UI token only). The service uses your store **session** (`quicklaunch login
   --email …`) to call the store's `POST /v1/billing/checkout` / `POST /v1/billing/product-checkout`
   with `returnTo: quicklaunch` and its own 127.0.0.1 port.
3. The store creates the Stripe Checkout Session and returns its client secret and the publishable key.
   The page renders Stripe's **Payment Element** (Appearance API, QuickLaunch colours). Card data stays
   in Stripe's iframe; QuickLaunch holds no Stripe key and never sees card numbers.
4. Stripe returns the buyer to `http://127.0.0.1:<port>/checkout.html?return=1&session_id=…`; the page
   polls the status until the store has granted it from Stripe's signed webhook.

The checkout page alone gets a CSP that allows `https://js.stripe.com` and Stripe's iframes
(`CheckoutCSP` in internal/service/service.go); every other page keeps the strict policy.

`checkout.html?…&preview=1` renders the page without Stripe (a styled stand-in for review/screenshots).
