# Core Wallet, Core Purchases money flow, and Stripe

Status (2026-10-19): built and tested against the payment stub and a fake Stripe API. **Stripe runs in
test mode only** (`payments/stripe` refuses live keys). No real money has moved. Withdrawals are **off**.
Nothing here is legal advice; the "Legal review" section lists what a lawyer must answer before launch.

## 1. What the wallet is

A Red-XAI Account can hold a **Core Wallet balance** (US dollars) and spend it on Rotten Apple: paid
installs, in-app products (Core Purchases), subscriptions to in-app products. It is **store credit**:

* funded by top-ups of **any amount from $5.00** (largest single top-up $10,000.00), paid by card, bank
  (ACH) or PayPal through the processor;
* spent only inside Rotten Apple;
* **not withdrawable** (withdrawals exist in code behind `Config.WalletWithdrawals`, default off);
* not transferable between accounts; no interest.

Accounts are 13+ (docs/AGE.md). Legacy under-13 accounts are locked and cannot transact.

## 2. The ledger is the source of truth

All money in ra-core is double-entry (`racore/commerce.go` `postTxLocked`, `VerifyLedger`). A wallet
balance is **not stored anywhere**: it is the ledger account `wallet:<accountId>` (credits minus debits).

| Event | Debit | Credit |
|---|---|---|
| Top-up (card / bank / PayPal / Checkout) | `processor_receivable` | `wallet:<id>` |
| Paying from the wallet (`walletpay:<order>`) | `wallet:<id>` | `processor_receivable` |
| … then the order's own lines (same as a card payment) | `processor_receivable` | `payable:team:<n>`, `revenue:commission` |
| Refund of a wallet-paid order | reversal of both transactions (money goes back to the wallet) | |
| Paid review (Checkout) | `processor_receivable` | `revenue:review` |
| Withdrawal hold → paid (when enabled) | `wallet:<id>` → `withdrawals_pending` | `withdrawals_pending` → `processor_receivable` |
| Developer payout hold → paid / released | `payable:team:<n>` → `payout_pending` | `payout_pending` → `processor_receivable` (or back to `payable:team:<n>`) |

Ledger row ids derive from the transaction id, so a replayed transaction writes nothing new.
`VerifyLedger` checks every transaction balances; the owner panel ("Wallets & payouts") also checks that
no wallet is below zero and shows the total wallet liability.

## 3. Idempotency and concurrency

* Every money request carries an `idempotencyKey` (`^[A-Za-z0-9_.:-]{8,80}$`). The order id is derived from
  (account, key): the same key returns the same order; a different request with the same key is
  `409 idempotency_mismatch`.
* `runOrder`: record a pending order under the lock → call the processor **without** the lock with
  idempotency key `ra-order-<id>` → finalize (grant + ledger) under the lock. A crash between steps is
  repaired by retrying with the same key; the processor returns the same charge.
* Wallet payments debit under the lock in one step; **insufficient funds does not burn the key** (top up
  and retry the same key).
* Stripe calls always send `Idempotency-Key` (`ra-order-…`, `ra-checkout-…`, `ra-refund-…`,
  `ra-payout-…`, `ra-customer-…`, `ra-connect-…`).
* Webhook events are handled once per event id (`StripeEvent` records); a failing handler is not recorded,
  so Stripe retries it.

## 4. Audit

Wallet changes go to the store audit log (`wallet.topup`, `wallet.spend`, `wallet.withdraw_*`,
`wallet.freeze`); owner actions (freeze, payouts, under-13 deletions) go to the hash-chained owner audit.
The owner panel shows each wallet's movements, saved methods (label only) and audit entries, and lets an
owner freeze or unfreeze a wallet (fresh 2FA, reason required).

## 5. Funding methods: processor tokens only

The store never sees or stores card or bank numbers. `POST /v1/wallet/methods {kind, token}` takes a
processor token (`pm_…` from Stripe.js, a Checkout setup session, Financial Connections for ACH, or
PayPal through Stripe); anything that looks like a raw number (8+ digits) is refused with
`400 raw_number_refused`. Only the token and a label (brand / bank + last 4) are kept. At most 10 methods.

## 6. Stripe (the processor Josh chose)

`ra-core --stripe` reads `STRIPE_SECRET_KEY` (must be `sk_test_…`/`rk_test_…`; live keys are refused) and
`STRIPE_WEBHOOK_SECRET` (`whsec_…`). The keys are never logged or written to files. API version is pinned
(`payments/stripe` `APIVersion = 2026-09-30.endive`; Checkout uses `allowed_payment_method_types`).
`STRIPE_API_BASE` points the client at stripe-mock for local tests. `--stripe` and `--stub-payments` are
mutually exclusive.

| Flow | How |
|---|---|
| Paid installs, one-time in-app products, wallet top-ups, the $10 paid review | **Hosted Checkout**: `POST /v1/checkout {kind: app|iap|topup|review, app?, product?, amountCents?, idempotencyKey}` → `{url, order, state}`. The page offers card, US bank (ACH via Financial Connections, instant verification) and PayPal where Stripe supports it for the account's country. `GET /v1/checkout/{order}` is what the success page polls. |
| Fulfilment | Only from the signed webhook: `checkout.session.completed` with `payment_status=paid`, or `checkout.session.async_payment_succeeded` (ACH settles later; the checkout shows `processing` meanwhile). The store runs the **same order** the direct path would (same key, same grant and ledger lines) with the session as the payment method; before granting, it re-reads the session from Stripe and checks it is paid, for this order, for exactly this amount. A paid session that can no longer be fulfilled (delisted app, price changed) is marked `needs_refund` for an owner. |
| Saved methods, in-app product subscriptions | `pm_…` methods on one Stripe customer per account, charged with PaymentIntents (`stripe.Provider`). Methods that need 3-D Secure answer "finish it in Checkout". |
| Refunds | Store refunds call `POST /v1/refunds` (`ra-refund-<order>`). Full refunds made in the Stripe dashboard (`charge.refunded`) are mirrored onto the order (ledger reversal, access ended) without refunding twice. Partial dashboard refunds are reconciled by hand. |
| Paid review | Paying through Checkout buys a **review credit** for the team; submitting with fast review consumes it (released if the submission fails). |
| Developer payouts | **Connect Express**: a team calls `POST /v1/dev/connect/onboard` and finishes Stripe's onboarding (KYC, tax forms, bank). `account.updated` marks payouts enabled. An owner runs `POST /v1/owner/payouts/run` (fresh 2FA): each team's `payable:team:<n>` balance (≥ $10, `Config.PayoutMinCents`) is held, sent with a Transfer (`ra-payout-<id>`), then booked paid, or released on failure. This is "separate charges and transfers": the platform is the merchant of record and pays developers their share. |
| Store plans (Mega, Get It All) via Stripe Billing | The adapter has subscription Checkout, cancel-at-period-end and the billing portal. **Server wiring is not done**: the store's own renewal job still charges saved methods. Next step: plan Checkout in subscription mode, `invoice.paid` → extend, `customer.subscription.deleted` → end, and turn the store job off for Billing-managed plans. |

Webhook endpoint for the Stripe dashboard: `https://api.rottenapplestore.org/v1/webhooks/stripe`, API
version as above, events: `checkout.session.completed`, `checkout.session.async_payment_succeeded`,
`checkout.session.async_payment_failed`, `checkout.session.expired`, `charge.refunded`,
`account.updated` (Connect, "events on connected accounts"). Live-mode events are refused.

## 7. Where should the wallet balance live? (Josh asked: Stripe customer balance or Connect-held funds)

**Recommendation: neither as the system of record. Keep the balance as closed-loop store credit in our own
ledger, settled into the platform's normal Stripe balance, non-withdrawable.** Reasons:

* **Stripe customer balance** only applies to Stripe Billing invoices. It cannot pay for a PaymentIntent
  or a payment-mode Checkout, so it cannot pay for installs or in-app products. It would also split the
  balance between two systems that must be reconciled. Usable later only if everything moves to invoices.
* **Connect-held funds** are balances of *connected accounts* (sellers). Making every buyer a connected
  account to "hold" their money is not what Connect is for, would require KYC on every buyer, and moves
  the question to "are we holding money for users" anyway.
* Closed-loop credit (spend only with us, no cash out, no transfers) is the arrangement most likely to stay
  out of money transmission, and it keeps one ledger. The money is simply ours once a top-up settles,
  with a liability to deliver goods (shown as the wallet liability in the owner panel).

Developer earnings are different: those **do** go through Connect (Express), so Stripe (licensed) is the
party paying third parties.

## 8. Legal review (NEEDS_JOSH)

Before live keys or withdrawals:

1. **Money transmission / stored value.** Confirm closed-loop, non-withdrawable store credit is outside
   money-transmitter licensing (FinCEN prepaid-access / closed-loop rules and each US state), and what
   changes if withdrawals or person-to-person transfers are ever turned on (they likely make it
   transmission; keep `WalletWithdrawals` off).
2. **Unclaimed property / escheatment** of dormant balances; refund policy for balances when an account is
   deleted or terminated (today: the balance stays in the ledger as a liability; nothing is paid out).
3. **Marketplace facilitator / sales tax** on installs and in-app products; Stripe Tax is not wired.
4. **Terms of Service** additions for the wallet, purchases, refunds, paid review and developer payouts
   (the Terms were lawyer-approved before these; they need a quick look).
5. Stripe account settings: the platform's country (PayPal availability), Connect platform agreement,
   payout schedule.

## 9. Tests

`racore/wallet_test.go` (top-ups, $5 minimum, wallet spending, refunds, freeze, withdrawals gate),
`racore/stripepay_test.go` (Checkout for each kind, ACH processing then paid, duplicate events, forged /
stale / live events, amount mismatch, dashboard refunds, review credits, Connect onboarding and payouts,
ledger balanced), `racore/purchases_test.go` (Core Purchases), `payments/stripe` (form rules, webhook
signatures, stripe-mock shapes; a test-mode conformance run happens only when `STRIPE_SECRET_KEY` holds a
test key).
