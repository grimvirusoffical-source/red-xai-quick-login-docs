package racore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"rottenapple/payments"
	"rottenapple/payments/stripe"
)

// Stripe, server side (ra-core --stripe; docs/WALLET.md). Test mode only: payments/stripe refuses live
// keys. What runs through Stripe:
//
//   - hosted Checkout (POST /v1/checkout) for paid installs (app), one-time in-app products (iap), Core
//     Wallet top-ups (topup) and the $10 paid review (review). The order is the same order the direct
//     path makes (same idempotency key, same finalize), so grants and ledger lines do not depend on how
//     the person paid: the completed session is "the payment method" (cs:<session>), and the provider
//     checks with Stripe that the session is paid, for this order, for this amount, before anything is
//     granted;
//   - signed webhooks (POST /v1/webhooks/stripe): checkout completed / async succeeded / failed /
//     expired, charge.refunded (refunds made in the Stripe dashboard), account.updated (Connect). Every
//     event id is handled once;
//   - saved payment methods (pm_…) for direct charges and wallet funding (stripe.Provider, stripe.Funding)
//     on one Stripe customer per account;
//   - Connect Express for developer payouts: teams onboard (POST /v1/dev/connect/onboard), owners run
//     payouts (POST /v1/owner/payouts/run) that move each team's payable ledger balance to its connected
//     account with a Transfer.
//
// The paid review uses review credits: paying the fee through Checkout buys one credit for the team, and
// SubmitVersion's fast-review authorization consumes it (released again if the submission fails).

// StripeConfig turns Stripe on (Config.Stripe).
type StripeConfig struct {
	Client        *stripe.Client
	WebhookSecret string   // whsec_…; without it webhooks are refused
	Methods       []string // Checkout payment method types (default card, us_bank_account, paypal)
	// Plan subscriptions (stripeplans.go): the publishable key the themed checkout page loads Stripe.js
	// with (STRIPE_PUBLISHABLE_KEY) and the customer portal configuration (bpc_…; empty = default).
	PublishableKey string
	PortalConfig   string
}

// CheckoutMethodPrefix marks a payments.Method that is a completed Checkout session.
const CheckoutMethodPrefix = "cs:"

// DefaultPayoutMinCents: smaller team balances wait for the next run (Config.PayoutMinCents).
const DefaultPayoutMinCents = 1000

// setupStripe wires the Stripe adapters into the service (called from New).
func (s *Service) setupStripe() {
	sc := s.cfg.Stripe
	if sc == nil || sc.Client == nil {
		return
	}
	if len(sc.Methods) == 0 {
		sc.Methods = stripe.MethodsAll
	}
	s.cfg.Provider = &checkoutProvider{Provider: &stripe.Provider{C: sc.Client, Customer: s.stripeCustomer, PaymentMethodTypes: []string{"card"}}, s: s}
	if s.cfg.Funding == nil {
		s.cfg.Funding = &stripe.Funding{C: sc.Client, Customer: s.stripeCustomer}
	}
	if _, ok := s.cfg.Payments.(NoPayments); ok || s.cfg.Payments == nil {
		s.cfg.Payments = reviewCredits{s}
	}
}

// ---- customers

type stripeCustomerRec struct {
	ID       int64  `rx:",id"` // account id
	Customer string `rx:"Customer"`
}

// stripeCustomer returns (creating once) the Stripe customer of an account. Never called with s.mu held.
func (s *Service) stripeCustomer(ctx context.Context, account string) (string, error) {
	id, err := strconv.ParseInt(account, 10, 64)
	if err != nil || id == 0 {
		return "", nil // no account in the metadata: charge without a customer
	}
	s.mu.Lock()
	var rec stripeCustomerRec
	ok, err := s.get(ctx, fCommerce, "StripeCustomer", id, &rec)
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	if ok && rec.Customer != "" {
		return rec.Customer, nil
	}
	a, err := s.Account(ctx, id)
	if err != nil {
		return "", err
	}
	c, err := s.cfg.Stripe.Client.CreateCustomer(ctx, account, a.Email, fmt.Sprintf("ra-customer-%d", id))
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ok, err := s.get(ctx, fCommerce, "StripeCustomer", id, &rec); err == nil && ok && rec.Customer != "" {
		return rec.Customer, nil // someone else won the race (same idempotency key: same customer)
	}
	return c.ID, s.put(ctx, fCommerce, "StripeCustomer", id, &stripeCustomerRec{ID: id, Customer: c.ID}, nil)
}

// ---- the provider: Stripe PaymentIntents plus completed Checkout sessions

type checkoutProvider struct {
	*stripe.Provider
	s *Service
}

func (p *checkoutProvider) Charge(ctx context.Context, r payments.Request) (payments.Charge, error) {
	m := string(r.Method)
	if !strings.HasPrefix(m, CheckoutMethodPrefix) {
		return p.Provider.Charge(ctx, r)
	}
	cs, err := p.s.cfg.Stripe.Client.GetCheckout(ctx, strings.TrimPrefix(m, CheckoutMethodPrefix))
	if err != nil {
		return payments.Charge{}, err
	}
	switch {
	case cs.PaymentStatus != "paid":
		return payments.Charge{}, fmt.Errorf("%w: the checkout is not paid (%s)", payments.ErrDeclined, cs.PaymentStatus)
	case cs.AmountTotal != r.AmountCents:
		return payments.Charge{}, fmt.Errorf("%w: the checkout paid %d, the order is %d", payments.ErrDeclined, cs.AmountTotal, r.AmountCents)
	case cs.ClientRef != r.Metadata["order"]:
		return payments.Charge{}, fmt.Errorf("%w: the checkout belongs to another order", payments.ErrDeclined)
	}
	return payments.Charge{ID: cs.PaymentIntent, AmountCents: cs.AmountTotal, Currency: "usd"}, nil
}

// ---- checkout

// CheckoutIn asks for a hosted checkout page.
type CheckoutIn struct {
	Kind           string `json:"kind"` // app | iap | topup | review
	App            int64  `json:"app,omitempty"`
	Product        string `json:"product,omitempty"`
	AmountCents    int64  `json:"amountCents,omitempty"` // top-ups
	IdempotencyKey string `json:"idempotencyKey"`
}

// Checkout is the store's record of one hosted checkout (keyed by its order id).
type Checkout struct {
	ID          int64  `rx:",id" json:"order"`
	Account     int64  `rx:"Account" json:"-"`
	Kind        string `rx:"Kind" json:"kind"`
	App         int64  `rx:"App" json:"app,omitempty"`
	Product     string `rx:"Product" json:"product,omitempty"`
	Team        int64  `rx:"Team" json:"team,omitempty"`
	AmountCents int64  `rx:"AmountCents" json:"amountCents"`
	Idem        string `rx:"Idem" json:"-"`
	Session     string `rx:"Session" json:"session"`
	URL         string `rx:"URL" json:"url"`
	State       string `rx:"State" json:"state"` // open | processing | paid | failed | expired | needs_refund
	Note        string `rx:"Note" json:"note,omitempty"`
	CreatedMs   int64  `rx:"CreatedMs" json:"createdMs"`
}

func errNoStripe() error {
	return aerr(501, "checkout_unavailable", "card, bank and PayPal checkout is not set up on this server")
}

// checkoutPrice validates the purchase the way the direct path will, and returns its price and name.
func (s *Service) checkoutPrice(ctx context.Context, acct *Account, in *CheckoutIn) (int64, string, int64, error) {
	switch in.Kind {
	case "app":
		if ok, err := s.HasEntitlement(ctx, acct.ID, fmt.Sprintf("app:%d", in.App)); err != nil {
			return 0, "", 0, err
		} else if ok {
			return 0, "", 0, aerr(409, "already_owned", "you already own this app")
		}
		q, err := s.QuoteApp(ctx, acct, in.App)
		if err != nil {
			return 0, "", 0, err
		}
		app, err := s.loadApp(ctx, in.App)
		if err != nil {
			return 0, "", 0, err
		}
		if q.PayCents <= 0 {
			return 0, "", 0, aerr(400, "free_app", "this app is free; claim it instead")
		}
		return q.PayCents, app.Name, 0, nil
	case "iap":
		var p Product
		ok, err := s.get(ctx, fCommerce, "Product", productID(in.App, in.Product), &p)
		if err != nil {
			return 0, "", 0, err
		}
		if !ok || !p.Active {
			return 0, "", 0, errNotFound
		}
		if p.Kind == ProdSubscription {
			return 0, "", 0, aerr(400, "use_saved_method", "subscriptions to in-app products renew from a saved payment method or the wallet; add one first")
		}
		if p.Kind == ProdNonConsumable {
			if own, err := s.HasEntitlement(ctx, acct.ID, fmt.Sprintf("iap:%d:%s", in.App, in.Product)); err != nil {
				return 0, "", 0, err
			} else if own {
				return 0, "", 0, aerr(409, "already_owned", "you already own this")
			}
		}
		return p.PriceCents, p.Name, 0, nil
	case "topup":
		if in.AmountCents < MinTopUpCents {
			return 0, "", 0, aerr(400, "below_minimum", "the smallest top-up is $5.00")
		}
		if in.AmountCents > MaxTopUpCents {
			return 0, "", 0, aerr(400, "above_maximum", "the largest top-up is $10,000.00")
		}
		s.mu.Lock()
		fr, err := s.walletFrozenLocked(ctx, acct.ID)
		s.mu.Unlock()
		if err != nil {
			return 0, "", 0, err
		}
		if fr {
			return 0, "", 0, aerr(423, "wallet_frozen", "this wallet is frozen; contact support")
		}
		return in.AmountCents, "Core Wallet top-up", 0, nil
	case "review", "expedited_review":
		s.mu.Lock()
		team, err := s.editorTeamLocked(ctx, acct)
		s.mu.Unlock()
		if err != nil {
			return 0, "", 0, err
		}
		if in.Kind == "expedited_review" {
			return int64(s.cfg.ExpeditedReviewCents), "Expedited review (≤6h decision)", team.ID, nil
		}
		return int64(s.cfg.FastReviewCents), "Paid review (3-day decision)", team.ID, nil
	}
	return 0, "", 0, aerr(400, "bad_kind", "kind must be app, iap, topup, review or expedited_review")
}

// StartCheckout opens (or returns, for a repeated key) a hosted Stripe Checkout page for one purchase.
func (s *Service) StartCheckout(ctx context.Context, acct *Account, in CheckoutIn) (*Checkout, error) {
	if s.cfg.Stripe == nil {
		return nil, errNoStripe()
	}
	if err := s.paused(ctx, KillPayments); err != nil {
		return nil, err
	}
	if e := s.requireMayTransact(acct); e != nil {
		return nil, e
	}
	if err := checkIdem(in.IdempotencyKey); err != nil {
		return nil, err
	}
	id := orderID(acct.ID, in.IdempotencyKey)
	s.mu.Lock()
	var cur Checkout
	ok, err := s.get(ctx, fCommerce, "Checkout", id, &cur)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if ok && cur.Session != "" {
		if cur.Kind != in.Kind || cur.App != in.App || cur.Product != in.Product || (in.Kind == "topup" && cur.AmountCents != in.AmountCents) {
			return nil, aerr(409, "idempotency_mismatch", "that idempotencyKey was used for something else")
		}
		cur.ID = id
		return &cur, nil
	}
	amount, name, team, err := s.checkoutPrice(ctx, acct, &in)
	if err != nil {
		return nil, err
	}
	cus, err := s.stripeCustomer(ctx, strconv.FormatInt(acct.ID, 10))
	if err != nil {
		return nil, providerError(err, "checkout")
	}
	base := strings.TrimRight(s.cfg.PublicURL, "/")
	cs, err := s.cfg.Stripe.Client.CreateCheckout(ctx, stripe.CheckoutRequest{
		IdempotencyKey: fmt.Sprintf("ra-checkout-%d", id), Mode: "payment", Customer: cus, ClientReferenceID: strconv.FormatInt(id, 10),
		Lines: []stripe.LineItem{{Name: name, AmountCents: amount, Quantity: 1}}, Methods: s.cfg.Stripe.Methods,
		SuccessURL: fmt.Sprintf("%s/checkout/done?order=%d", base, id), CancelURL: fmt.Sprintf("%s/checkout/cancelled?order=%d", base, id),
		Metadata: map[string]string{"order": strconv.FormatInt(id, 10), "account": strconv.FormatInt(acct.ID, 10), "kind": in.Kind}})
	if err != nil {
		return nil, providerError(err, "checkout")
	}
	c := &Checkout{ID: id, Account: acct.ID, Kind: in.Kind, App: in.App, Product: in.Product, Team: team, AmountCents: amount, Idem: in.IdempotencyKey,
		Session: cs.ID, URL: cs.URL, State: "open", CreatedMs: s.nowMs()}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.put(ctx, fCommerce, "Checkout", id, c, nil); err != nil {
		return nil, err
	}
	return c, nil
}

// CheckoutOf returns one of the account's checkouts (the success page polls it).
func (s *Service) CheckoutOf(ctx context.Context, acct *Account, id int64) (*Checkout, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var c Checkout
	ok, err := s.get(ctx, fCommerce, "Checkout", id, &c)
	if err != nil {
		return nil, err
	}
	if !ok || c.Account != acct.ID {
		return nil, errNotFound
	}
	c.ID = id
	return &c, nil
}

func (s *Service) setCheckoutState(ctx context.Context, id int64, state, note string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var c Checkout
	ok, err := s.get(ctx, fCommerce, "Checkout", id, &c)
	if err != nil || !ok || c.State == "paid" {
		return err
	}
	c.ID, c.State, c.Note = id, state, note
	return s.put(ctx, fCommerce, "Checkout", id, &c, nil)
}

// completeCheckout fulfils a paid session through the same order the direct path makes. Idempotent.
func (s *Service) completeCheckout(ctx context.Context, sessionID, clientRef string) error {
	id, err := strconv.ParseInt(clientRef, 10, 64)
	if err != nil {
		return nil // not ours
	}
	s.mu.Lock()
	var c Checkout
	ok, err := s.get(ctx, fCommerce, "Checkout", id, &c)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if !ok || c.Session != sessionID {
		return nil // not a session this store opened
	}
	c.ID = id
	if c.State == "paid" {
		return nil
	}
	acct, err := s.Account(ctx, c.Account)
	if err != nil {
		return err
	}
	method := payments.Method(CheckoutMethodPrefix + sessionID)
	switch c.Kind {
	case "app":
		_, _, err = s.PurchaseApp(ctx, acct, c.App, method, c.Idem)
	case "iap":
		_, err = s.PurchaseProduct(ctx, acct, c.App, c.Product, method, c.Idem)
	case "topup":
		_, err = s.topUpWith(ctx, acct, c.AmountCents, method, "checkout", "Stripe Checkout", c.Idem)
	case "review":
		_, err = s.buyReviewCredit(ctx, acct, c.Team, c.AmountCents, "fast_review", method, c.Idem)
	case "expedited_review":
		_, err = s.buyReviewCredit(ctx, acct, c.Team, c.AmountCents, "expedited_review", method, c.Idem)
	}
	if err != nil {
		var ae *APIError
		if errors.As(err, &ae) && ae.Status < 500 {
			// paid but cannot be fulfilled (delisted, already owned...): an owner refunds it
			s.cfg.Logf("checkout %d paid but not fulfilled: %s", id, ae.Code)
			return s.setCheckoutState(ctx, id, "needs_refund", ae.Code)
		}
		return err // retried: Stripe resends the webhook
	}
	return s.setCheckoutState(ctx, id, "paid", "")
}

// ---- review credits (the $10 paid review through Checkout)

// ReviewCredit is one paid review a team bought and has not used yet.
type ReviewCredit struct {
	ID     int64  `rx:",id"`
	Team   int64  `rx:"Team"`
	Order  int64  `rx:"Order"`
	Kind   string `rx:"Kind"`   // "" / "fast_review" = the normal $10 review; "expedited_review" = the $50 ≤6h review
	UsedBy string `rx:"UsedBy"` // the authorization key that consumed it ("" = unused)
}

// creditKind normalises a credit's review kind: a legacy credit (empty) is a normal fast review.
func creditKind(k string) string {
	if k == "" {
		return "fast_review"
	}
	return k
}

func (s *Service) buyReviewCredit(ctx context.Context, acct *Account, team, amount int64, kind string, method payments.Method, idem string) (*Order, error) {
	desc := "Paid review"
	if kind == "expedited_review" {
		desc = "Expedited review"
	}
	return s.runOrder(ctx, orderSpec{acct: acct.ID, kind: "review", ref: fmt.Sprintf("team:%d", team), amount: amount, idem: idem, method: method, desc: desc,
		finalize: func(ctx context.Context, o *Order, _ payments.Charge) error {
			cid := hid(fmt.Sprintf("review-credit|%d", o.ID))
			var cur ReviewCredit
			if ok, err := s.get(ctx, fCommerce, "ReviewCredit", cid, &cur); err != nil || ok {
				return err
			}
			if err := s.put(ctx, fCommerce, "ReviewCredit", cid, &ReviewCredit{ID: cid, Team: team, Order: o.ID, Kind: kind}, nil); err != nil {
				return err
			}
			return s.postTxLocked(ctx, fmt.Sprintf("order:%d", o.ID), []ledgerLine{{account: "processor_receivable", debit: amount}, {account: "revenue:review", credit: amount}})
		}})
}

// ReviewCredits counts a team's unused paid reviews.
func (s *Service) ReviewCredits(ctx context.Context, team int64) (int, error) {
	recs, err := s.st.List(ctx, fCommerce, "ReviewCredit")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range recs {
		var c ReviewCredit
		if err := DecodeRecord(r.ID, r.Body, &c); err != nil {
			return 0, err
		}
		if c.Team == team && c.UsedBy == "" {
			n++
		}
	}
	return n, nil
}

// reviewCredits is the Payments adapter with Stripe: the fast review consumes a credit bought through
// Checkout. Called by SubmitVersion with s.mu held, so it uses the store directly.
type reviewCredits struct{ s *Service }

func (rc reviewCredits) Authorize(ctx context.Context, c ReviewCharge) (string, error) {
	recs, err := rc.s.st.List(ctx, fCommerce, "ReviewCredit")
	if err != nil {
		return "", err
	}
	var free *ReviewCredit
	var list []ReviewCredit
	for _, r := range recs {
		var x ReviewCredit
		if err := DecodeRecord(r.ID, r.Body, &x); err != nil {
			return "", err
		}
		x.ID = r.ID
		if x.Team != c.Team {
			continue
		}
		if x.UsedBy == c.IdempotencyKey {
			return fmt.Sprintf("credit:%d", x.ID), nil // replay
		}
		list = append(list, x)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Order < list[j].Order })
	// A review charge is covered by an unused credit of the SAME review kind, so a $10 credit can
	// never pay for a $50 expedited review and vice versa. paid_resubmission is not covered here.
	reviewable := c.Kind == "fast_review" || c.Kind == "expedited_review"
	if reviewable {
		for i := range list {
			if list[i].UsedBy == "" && creditKind(list[i].Kind) == c.Kind {
				free = &list[i]
				break
			}
		}
	}
	if free == nil {
		msg := "buy a paid review first (POST /v1/checkout kind=review)"
		if c.Kind == "expedited_review" {
			msg = "buy an expedited review first (POST /v1/checkout kind=expedited_review)"
		}
		return "", fmt.Errorf("%w: %s", payments.ErrDeclined, msg)
	}
	free.UsedBy = c.IdempotencyKey
	if err := rc.s.put(ctx, fCommerce, "ReviewCredit", free.ID, free, nil); err != nil {
		return "", err
	}
	return fmt.Sprintf("credit:%d", free.ID), nil
}

func (rc reviewCredits) Release(ctx context.Context, ref string) error {
	id, err := strconv.ParseInt(strings.TrimPrefix(ref, "credit:"), 10, 64)
	if err != nil {
		return nil
	}
	var x ReviewCredit
	if ok, err := rc.s.get(ctx, fCommerce, "ReviewCredit", id, &x); err != nil || !ok {
		return err
	}
	x.ID, x.UsedBy = id, ""
	return rc.s.put(ctx, fCommerce, "ReviewCredit", id, &x, nil)
}

// ---- webhooks

type stripeEventRec struct {
	ID   int64  `rx:",id"`
	Type string `rx:"Type"`
	Ms   int64  `rx:"Ms"`
}

type skipRefundKey struct{}

// HandleStripeWebhook verifies and handles one event. A handled event id is never handled again.
func (s *Service) HandleStripeWebhook(ctx context.Context, body []byte, sigHeader string) error {
	if s.cfg.Stripe == nil {
		return errNoStripe()
	}
	ev, err := stripe.VerifyWebhook(body, sigHeader, s.cfg.Stripe.WebhookSecret, stripe.DefaultTolerance, s.now())
	if err != nil {
		return aerr(400, "bad_signature", "the webhook signature does not verify")
	}
	if live := s.cfg.Stripe.Client.Mode() == "live"; ev.Livemode != live {
		if !live {
			return aerr(400, "live_event", "this server runs Stripe in test mode")
		}
		return aerr(400, "test_event", "this server runs Stripe in live mode")
	}
	key := hid("stripe-event|" + ev.ID)
	s.mu.Lock()
	var seen stripeEventRec
	ok, err := s.get(ctx, fCommerce, "StripeEvent", key, &seen)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if ok {
		return nil
	}
	if err := s.handleStripeEvent(ctx, ev); err != nil {
		return err // not recorded: Stripe retries
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.put(ctx, fCommerce, "StripeEvent", key, &stripeEventRec{ID: key, Type: ev.Type, Ms: s.nowMs()}, nil)
}

func (s *Service) handleStripeEvent(ctx context.Context, ev *stripe.Event) error {
	if handled, err := s.handleBillingEvent(ctx, ev); handled {
		return err
	}
	switch ev.Type {
	case "checkout.session.completed", "checkout.session.async_payment_succeeded":
		var cs stripe.CheckoutSession
		if err := json.Unmarshal(ev.Data.Object, &cs); err != nil {
			return aerr(400, "bad_event", "unreadable event")
		}
		if cs.PaymentStatus != "paid" { // ACH: completed now, paid later (async_payment_succeeded)
			if id, err := strconv.ParseInt(cs.ClientRef, 10, 64); err == nil {
				return s.setCheckoutState(ctx, id, "processing", "")
			}
			return nil
		}
		return s.completeCheckout(ctx, cs.ID, cs.ClientRef)
	case "checkout.session.async_payment_failed", "checkout.session.expired":
		var cs stripe.CheckoutSession
		if err := json.Unmarshal(ev.Data.Object, &cs); err != nil {
			return aerr(400, "bad_event", "unreadable event")
		}
		if id, err := strconv.ParseInt(cs.ClientRef, 10, 64); err == nil {
			st := "failed"
			if ev.Type == "checkout.session.expired" {
				st = "expired"
			}
			return s.setCheckoutState(ctx, id, st, "")
		}
		return nil
	case "charge.refunded":
		var ch struct {
			PaymentIntent  string `json:"payment_intent"`
			Amount         int64  `json:"amount"`
			AmountRefunded int64  `json:"amount_refunded"`
		}
		if err := json.Unmarshal(ev.Data.Object, &ch); err != nil {
			return aerr(400, "bad_event", "unreadable event")
		}
		if ch.PaymentIntent == "" || ch.AmountRefunded < ch.Amount {
			return nil // partial refunds are reconciled by hand (docs/WALLET.md)
		}
		return s.refundFromProcessor(ctx, ch.PaymentIntent)
	case "account.updated":
		var a stripe.ConnectAccount
		if err := json.Unmarshal(ev.Data.Object, &a); err != nil {
			return aerr(400, "bad_event", "unreadable event")
		}
		return s.updateConnect(ctx, &a)
	}
	return nil // payment_intent.payment_failed and the rest: nothing to do (orders fail synchronously)
}

// refundFromProcessor mirrors a refund made in Stripe (dashboard, dispute) onto the order: ledger reversal
// and access ended, without asking Stripe to refund again.
func (s *Service) refundFromProcessor(ctx context.Context, pi string) error {
	recs, err := s.st.List(ctx, fCommerce, "Order")
	if err != nil {
		return err
	}
	for _, r := range recs {
		var o Order
		if err := DecodeRecord(r.ID, r.Body, &o); err != nil {
			return err
		}
		if o.ProviderRef != pi || o.State != OrderPaid {
			continue
		}
		_, err := s.RefundOrder(context.WithValue(ctx, skipRefundKey{}, true), s.systemActor(), r.ID, "refunded in Stripe")
		return err
	}
	return nil
}

// systemActor stands in for staff on processor-driven changes (audit shows actor 0).
func (s *Service) systemActor() *Account {
	return &Account{ID: 0, Roles: []string{RoleOwner}}
}

// ---- Connect payouts

// TeamConnect is a team's Stripe Express account.
type TeamConnect struct {
	ID             int64  `rx:",id" json:"team"`
	Account        string `rx:"Account" json:"account"`
	PayoutsEnabled bool   `rx:"PayoutsEnabled" json:"payoutsEnabled"`
	Details        bool   `rx:"Details" json:"detailsSubmitted"`
}

// ConnectOnboard creates the team's Express account once and returns a fresh onboarding link.
func (s *Service) ConnectOnboard(ctx context.Context, actor *Account) (string, *TeamConnect, error) {
	if s.cfg.Stripe == nil {
		return "", nil, errNoStripe()
	}
	s.mu.Lock()
	team, err := s.editorTeamLocked(ctx, actor)
	var tc TeamConnect
	var ok bool
	if err == nil {
		ok, err = s.get(ctx, fCommerce, "TeamConnect", team.ID, &tc)
	}
	s.mu.Unlock()
	if err != nil {
		return "", nil, err
	}
	if !ok || tc.Account == "" {
		a, err := s.cfg.Stripe.Client.CreateExpressAccount(ctx, strconv.FormatInt(team.ID, 10), actor.Email, fmt.Sprintf("ra-connect-%d", team.ID))
		if err != nil {
			return "", nil, providerError(err, "payout setup")
		}
		tc = TeamConnect{ID: team.ID, Account: a.ID, PayoutsEnabled: a.PayoutsEnabled, Details: a.DetailsSubmitted}
		s.mu.Lock()
		err = s.put(ctx, fCommerce, "TeamConnect", team.ID, &tc, nil)
		s.mu.Unlock()
		if err != nil {
			return "", nil, err
		}
	}
	tc.ID = team.ID
	base := strings.TrimRight(s.cfg.PublicURL, "/")
	link, err := s.cfg.Stripe.Client.OnboardingLink(ctx, tc.Account, base+"/dev/payouts?refresh=1", base+"/dev/payouts?done=1", fmt.Sprintf("ra-onboard-%d-%d", team.ID, s.nowMs()/60000))
	if err != nil {
		return "", nil, providerError(err, "payout setup")
	}
	return link, &tc, nil
}

func (s *Service) updateConnect(ctx context.Context, a *stripe.ConnectAccount) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.st.List(ctx, fCommerce, "TeamConnect")
	if err != nil {
		return err
	}
	for _, r := range recs {
		var tc TeamConnect
		if err := DecodeRecord(r.ID, r.Body, &tc); err != nil {
			return err
		}
		if tc.Account == a.ID {
			tc.ID, tc.PayoutsEnabled, tc.Details = r.ID, a.PayoutsEnabled, a.DetailsSubmitted
			return s.put(ctx, fCommerce, "TeamConnect", r.ID, &tc, nil)
		}
	}
	return nil
}

// TeamPayout is one transfer of a team's earnings to its connected account.
type TeamPayout struct {
	ID          int64  `rx:",id" json:"id"`
	Team        int64  `rx:"Team" json:"team"`
	AmountCents int64  `rx:"AmountCents" json:"amountCents"`
	Recipient   string `rx:"Recipient" json:"recipient"`
	State       string `rx:"State" json:"state"` // pending | paid | failed
	Transfer    string `rx:"Transfer" json:"transfer,omitempty"`
	Error       string `rx:"Error" json:"error,omitempty"`
	Ms          int64  `rx:"Ms" json:"ms"`
}

// RunPayouts moves every onboarded team's payable balance (at least $10) to its connected account. Owner
// only, logged. The balance is held in payout_pending before the transfer and released on failure.
func (s *Service) RunPayouts(ctx context.Context, owner *Account) ([]TeamPayout, error) {
	if !owner.HasRole(RoleOwner) {
		return nil, errForbidden
	}
	bal, err := s.VerifyLedger(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	recs, err := s.st.List(ctx, fCommerce, "TeamConnect")
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	out := []TeamPayout{}
	for _, r := range recs {
		var tc TeamConnect
		if err := DecodeRecord(r.ID, r.Body, &tc); err != nil {
			return out, err
		}
		owed := -bal[fmt.Sprintf("payable:team:%d", r.ID)] // credits are negative in VerifyLedger's sums
		min := s.cfg.PayoutMinCents
		if min <= 0 {
			min = DefaultPayoutMinCents
		}
		if !tc.PayoutsEnabled || owed < min {
			continue
		}
		s.mu.Lock()
		id, err := s.nextID(ctx, fCommerce, "team-payout")
		p := &TeamPayout{ID: id, Team: r.ID, AmountCents: owed, Recipient: tc.Account, State: "pending", Ms: s.nowMs()}
		if err == nil {
			err = s.postTxLocked(ctx, fmt.Sprintf("payouthold:%d", id), []ledgerLine{{account: fmt.Sprintf("payable:team:%d", r.ID), debit: owed}, {account: "payout_pending", credit: owed}})
		}
		if err == nil {
			err = s.put(ctx, fCommerce, "TeamPayout", id, p, nil)
		}
		s.mu.Unlock()
		if err != nil {
			return out, err
		}
		po, perr := s.cfg.Provider.Payout(ctx, tc.Account, owed, "usd", fmt.Sprintf("ra-payout-%d", id))
		s.mu.Lock()
		if perr == nil {
			p.State, p.Transfer = "paid", po.ID
			err = s.postTxLocked(ctx, fmt.Sprintf("payout:%d", id), []ledgerLine{{account: "payout_pending", debit: owed}, {account: "processor_receivable", credit: owed}})
		} else {
			p.State, p.Error = "failed", providerError(perr, "a payout").(*APIError).Code
			err = s.postTxLocked(ctx, fmt.Sprintf("payoutrelease:%d", id), []ledgerLine{{account: "payout_pending", debit: owed}, {account: fmt.Sprintf("payable:team:%d", r.ID), credit: owed}})
		}
		if err == nil {
			err = s.put(ctx, fCommerce, "TeamPayout", id, p, nil)
		}
		if err == nil {
			err = s.ownerAuditLocked(ctx, owner.ID, SourceOwner, "payout."+p.State, fmt.Sprintf("team:%d", r.ID), "", "owner payout run", fmt.Sprintf("%d cents to %s", owed, tc.Account))
		}
		s.mu.Unlock()
		if err != nil {
			return out, err
		}
		out = append(out, *p)
	}
	return out, nil
}

// TeamPayouts lists payouts (owner).
func (s *Service) TeamPayouts(ctx context.Context) ([]TeamPayout, error) {
	recs, err := s.st.List(ctx, fCommerce, "TeamPayout")
	if err != nil {
		return nil, err
	}
	out := []TeamPayout{}
	for _, r := range recs {
		var p TeamPayout
		if err := DecodeRecord(r.ID, r.Body, &p); err != nil {
			return nil, err
		}
		p.ID = r.ID
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, nil
}

// ---- routes

func (s *Service) stripeRoutes(pub func(string, apiHandler), ses func(string, bool, apiHandler)) {
	s.billingRoutes(ses, pub)
	ses("POST /v1/checkout", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		var in CheckoutIn
		if err := decode(r, &in); err != nil {
			return err
		}
		c, err := s.StartCheckout(r.Context(), a, in)
		if err != nil {
			return err
		}
		writeJSON(w, 200, c)
		return nil
	})
	ses("GET /v1/checkout/{order}", false, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		id, err := strconv.ParseInt(r.PathValue("order"), 10, 64)
		if err != nil {
			return errNotFound
		}
		c, err := s.CheckoutOf(r.Context(), a, id)
		if err != nil {
			return err
		}
		writeJSON(w, 200, c)
		return nil
	})
	pub("POST /v1/webhooks/stripe", func(w http.ResponseWriter, r *http.Request) error {
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			return aerr(400, "bad_body", "unreadable body")
		}
		if err := s.HandleStripeWebhook(r.Context(), body, r.Header.Get("Stripe-Signature")); err != nil {
			return err
		}
		writeJSON(w, 200, map[string]bool{"received": true})
		return nil
	})
	ses("POST /v1/dev/connect/onboard", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		link, tc, err := s.ConnectOnboard(r.Context(), a)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"url": link, "connect": tc})
		return nil
	})
	ses("GET /v1/dev/connect", false, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		s.mu.Lock()
		team, err := s.editorTeamLocked(r.Context(), a)
		var tc TeamConnect
		if err == nil {
			_, err = s.get(r.Context(), fCommerce, "TeamConnect", team.ID, &tc)
			tc.ID = team.ID
		}
		s.mu.Unlock()
		if err != nil {
			return err
		}
		credits, err := s.ReviewCredits(r.Context(), team.ID)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"connect": tc, "reviewCredits": credits, "stripe": s.cfg.Stripe != nil})
		return nil
	})
	ses("GET /v1/owner/payouts", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		if !a.HasRole(RoleOwner) && !a.HasRole(RoleAdmin) {
			return errForbidden
		}
		l, err := s.TeamPayouts(r.Context())
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"payouts": l})
		return nil
	})
	ses("POST /v1/owner/payouts/run", true, func(w http.ResponseWriter, r *http.Request) error {
		sess, a := sessOf(r)
		if err := s.RequireFresh2FA(sess); err != nil {
			return err
		}
		l, err := s.RunPayouts(r.Context(), a)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"payouts": l})
		return nil
	})
}
