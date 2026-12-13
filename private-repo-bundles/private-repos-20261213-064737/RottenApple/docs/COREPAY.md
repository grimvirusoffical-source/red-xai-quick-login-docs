# Core Purchases (formerly Core Pay)

**Naming:** "Core Purchases" is the product name. The service id inside manifests and receipts stays
`corepay` (changing it would break signed packages), so `"services": ["corepay"]` is still what an app
declares.

## Core Purchases at a glance (2026-10-19)

| Piece | Where | State |
|---|---|---|
| Product kinds `consumable`, `non_consumable`, `subscription` (`period: month|year`) | `racore/appsales.go` | Done, tested |
| Subscription products: grant per period, hourly renewal (`RenewIAPSubs`), `past_due` then ended after 7 days, cancel/resume (`POST /v1/catalog/apps/{id}/products/{key}/cancel`), list (`GET /v1/me/subscriptions/products`) | `racore/purchases.go` | Done, tested |
| Signed purchase receipt (`RARXAI-PURCHASE-v1`, Ed25519, per-app user pseudonym, never the account id) returned with every purchase | `rarxai/purchasesig.go`, `POST /v1/catalog/apps/{id}/products/{key}/purchase` | Done, tested |
| Server-side verification with live state (refunded? subscription still active?) | `POST /v1/dev/purchases/verify` | Done, tested |
| Restore | `POST /v1/catalog/apps/{id}/restore` (unchanged) | Done |
| Refunds hook: events feed `GET /v1/dev/apps/{id}/purchase-events?after=` and an optional signed webhook (`PUT /v1/dev/apps/{id}/purchase-webhook`; `RA-Signature: t=,v1=` HMAC-SHA256 of `t.body`, `RA-Event-Id` for idempotency, 8 retries with backoff, https and public hosts only) | `racore/purchases.go` | Done, tested |
| Events: `purchased`, `renewed`, `cancelled`, `past_due`, `expired`, `refunded` | same | Done |
| Paid installs: `StatusTicket.paidApps` + signed license ticket `GET /v1/me/licenses` (`RARXAI-LICENSE-v1`, 30 days) | `racore/revocation.go`, `racore/purchases.go` | Done: store side and launcher check (`launcher/license.go`) |
| Real processor | `payments/stripe` (test mode only; docs/WALLET.md) | Wired: `ra-core --stripe` (`racore/stripepay.go`): Checkout, webhooks, Connect payouts. Test mode only |

The older notes below describe the payment seam itself.

# Core Pay (payment seam)

**Status: a seam and a fake. No real money moves anywhere in this code.**

Rotten Apple's rule (SPEC §14.3): we never hold card numbers and never custody funds. A licensed
processor does both. Core Pay is the narrow interface between the store and that processor, plus
the store-side bookkeeping. This file says what exists, what a real adapter must do, and how to
prove it behaves.

## What exists

| Piece | Where | State |
|---|---|---|
| `payments.Provider` interface | `payments/payments.go` | Done |
| `payments.Disabled` (the default; refuses everything) | same | Done, tested |
| `payments.Stub` (in-memory fake money) | same | Done, tested. **Not a processor.** |
| Conformance suite for any adapter | `payments/paymentstest` | Done. Runs against the stub. Not yet run against a processor sandbox (none exists yet) |
| Price book, orders, subscriptions, entitlements, double-entry ledger | `racore/commerce.go`, `appsales.go` | Done against the stub |
| App purchase, claim (free), in-app products, refunds (self-refund window), restore | `racore/appsales.go`, `api_commerce.go` | Done against the stub |
| Subscriptions (subscribe, cancel, resume, change, hourly renew job) | `racore/commerce.go` | Done against the stub |
| Ads: authorize on submit, capture on approval, void on rejection, renew | `racore/ads.go` | Done against the stub |
| Real processor adapter | `payments/stripe`, `racore/stripepay.go` | Stripe, test mode only (docs/WALLET.md) |
| Card/bank/PayPal entry | Stripe hosted Checkout (`POST /v1/checkout`) | Server done; the web UI purchase sheet still uses the DEMO picker and must redirect to the Checkout URL |
| Webhooks | `POST /v1/webhooks/stripe` | Checkout results (incl. ACH), refunds, Connect account status. Disputes not handled yet |
| Payouts to developers and artists | `racore/stripepay.go` `RunPayouts` | Developer payouts via Connect Express (Stripe does KYC/tax forms); artist payouts still not built |
| Tax, invoices, receipts, currency other than USD | none | **Not built** |
| Disputes and chargebacks | none | **Not built** |

With the default `Disabled` provider every purchase answers `501 payments_not_configured`. The demo
(`cmd/ra-demo`) switches on the stub and says "FAKE MONEY" on every page that takes a payment.

## The interface

```go
type Provider interface {
    Name() string
    Authorize(ctx, Request) (Auth, error)           // reserve; Capture or Void must follow
    Capture(ctx, authID string, amountCents int64) (Charge, error) // 0 = all
    Void(ctx, authID string) error
    Charge(ctx, Request) (Charge, error)            // authorize + capture
    Refund(ctx, chargeID string, amountCents int64, idempotencyKey string) (Refund, error) // 0 = the rest
    Payout(ctx, recipient string, amountCents int64, currency, idempotencyKey string) (Payout, error)
}
```

`Request` carries `IdempotencyKey`, `AmountCents`, `Currency`, an opaque `Method` token (from the
processor's own form), a description and non-secret metadata.

### Contract (what the store relies on)

1. **Idempotent writes.** The same key with the same parameters returns the same result and moves
   money once. The same key with different parameters returns `ErrIdempotencyMismatch`.
   A missing key is refused. (Fixed in this pass: the stub used to accept a `Charge` with no key.)
2. **Errors are the package's sentinels**, matched with `errors.Is`: `ErrDeclined`,
   `ErrUnavailable` (safe to retry with the same key), `ErrNotConfigured`, `ErrNotFound`,
   `ErrBadState`, `ErrBadAmount`, `ErrIdempotencyMismatch`. An adapter maps every processor error
   onto one of these and must never return raw processor text to a user.
3. **Amounts** are integer cents, greater than zero. Zero and negative give `ErrBadAmount`.
4. **State rules.** `Void` of a captured authorization and `Capture` of a voided one are
   `ErrBadState`; repeating a `Void` or `Capture` is fine and returns the same result. Unknown ids
   give `ErrNotFound`.
5. **Refunds** never exceed what was charged (`ErrBadAmount`), and are idempotent per key.
6. **No card data.** Only tokens. Nothing in `Metadata` may be a secret or personal data.
7. **Context.** Honor cancellation and deadlines; the store calls the provider *without* holding its
   lock.

### Stub test tokens

| Token | Result |
|---|---|
| `tok_ok` | succeeds |
| `tok_declined` | `ErrDeclined` |
| `tok_nofunds` | `ErrDeclined` |
| `tok_outage` | `ErrUnavailable` |
| anything else | `ErrDeclined` (unknown tokens are refused, so a real card number can never "work") |

`Stub.FailNext(n)` makes the next n calls `ErrUnavailable`.

## How the store uses it (rules already in the code, with tests)

* **Idempotency keys from clients** must match `^[A-Za-z0-9_.:-]{8,80}$` (`400 bad_idempotency_key`).
  An order's id is derived from (account, client key). The provider key is derived from the order id
  (`ra-order-<id>`, `ra-ad-<id>`, `resubmit:<app>:<id>`, `fast:<app>:<id>`), so a retry after a crash
  or a timeout cannot double-charge.
* **A failed order burns its key.** A decline (`402`) is recorded on the order; retrying the same
  client key answers `402` again with "start a new one with a new idempotencyKey". A provider
  outage or "not configured" is **not** recorded, so the same key can be retried.
* **Order of operations:** record a pending order under the store lock; call the provider *without*
  the lock; finalize (grant access, write ledger) and mark paid under the lock. Finalize is
  idempotent because it can run twice if the process dies between granting and marking paid.
* **Access has an absolute end time** (subscriptions, ads), not a timer. Renewal is
  `max(now, currentEnd) + period`.
* **Purchases are session-only.** API keys and profile tokens (`ra_pat_`) can never buy
  (`interactive_only`); purchase, order, ad and music routes all require a logged-in session.
* **Ads:** the card is authorized on submit, captured on approval, voided on rejection, so a
  rejected ad is never charged.
* **Discounts** are computed on the list price and funded by the store (assumption D9); the
  developer share is computed from the list price. Minimum charge is `MinChargeCents`.
* **Self-refund window** for app purchases is 14 days (proposal, SPEC §14.8). A refund reverses
  access and the ledger.

## What a real adapter needs

1. Pick a processor (D1) and open a business account (Josh).
2. Write `payments/<name>/` implementing `Provider`, mapping errors to the sentinels, passing the
   store's key as the processor's idempotency key.
3. Run `paymentstest.Run(t, adapter, paymentstest.Tokens{OK: ..., Declined: ...})` against the
   processor's **sandbox**, using its documented test tokens.
4. Build the webhook receiver (signature check, replay protection, idempotent handling) and make
   the order/subscription state machines accept asynchronous results (pending, failed later,
   disputed).
5. Put the processor's client-side form in the web UI and launcher in place of the DEMO picker.
6. Decide currencies, tax handling and refund policy; build receipts.
7. Build developer/artist payouts on the processor's payout rails (the processor owns KYC and tax).
8. Security and legal review before any real charge; then a staged live trial with real small amounts.

Nothing in this list can be done without Josh's accounts and money.
