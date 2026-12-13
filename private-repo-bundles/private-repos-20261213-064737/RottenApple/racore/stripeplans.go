package racore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"rottenapple/payments/stripe"
)

// Store plans on Stripe Billing (docs/STRIPE_CHECKOUT.md).
//
// Each plan in planDefs has a Stripe Price with a fixed lookup key (PlanLookupKeys). The buyer pays on
// the store's own themed page (/billing/checkout?plan=…, Payment Element on a Checkout Session with
// ui_mode=elements). Stripe then owns renewals, retries and cancellation (customer portal); the store
// mirrors each Stripe subscription onto a local Subscription (Method "stripe:<sub_id>", skipped by
// RenewDue) and grants or revokes the plan's entitlements only from signed webhooks:
//
//	customer.subscription.created / updated   grant to the paid period end (+ grace), or revoke
//	customer.subscription.deleted             revoke now
//	invoice.paid                              re-read the subscription from Stripe and extend
//	invoice.payment_failed                    mark past due (access runs to the period end)
//
// The prices themselves live in Stripe; the owner price book still documents them, and the plans
// endpoint shows the Stripe amount so the page never shows a price Stripe would not charge.

// PlanLookupKeys maps store plans to Stripe price lookup keys (created in the Red-XAI LLC account).
var PlanLookupKeys = map[string]string{
	"license_regular": "ra_license_regular_yearly",
	"license_mega":    "ra_mega_yearly",
	"spore":           "ra_spore_monthly",
	"blight":          "ra_blight_monthly",
	"music":           "ra_music_monthly",
	"qp_silver":       "ra_quickpost_silver_monthly",
	"qp_gold":         "ra_quickpost_gold_monthly",
	"bundle":          "ra_get_it_all_yearly",
}

func planOfLookupKey(k string) string {
	for p, lk := range PlanLookupKeys {
		if lk == k {
			return p
		}
	}
	return ""
}

// StripeSubMethodPrefix marks a local Subscription that Stripe Billing renews.
const StripeSubMethodPrefix = "stripe:"

// stripeGrace keeps access a little past the period end while Stripe collects the renewal.
const stripeGrace = 3 * 24 * time.Hour

func isStripeManaged(sub *Subscription) bool {
	return strings.HasPrefix(sub.Method, StripeSubMethodPrefix)
}

// PlanOffer is one plan as the checkout page shows it.
type PlanOffer struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Period      string   `json:"period"`
	AmountCents int64    `json:"amountCents"`
	Currency    string   `json:"currency"`
	LookupKey   string   `json:"lookupKey"`
	Grants      []string `json:"grants"`
	NeedsDev    bool     `json:"needsDev"`
	Available   bool     `json:"available"` // a Stripe price exists for it
}

// BillingConfig is what the checkout page needs (the publishable key is public by design).
type BillingConfig struct {
	Enabled        bool        `json:"enabled"`
	Mode           string      `json:"mode,omitempty"` // test | live
	PublishableKey string      `json:"publishableKey,omitempty"`
	Plans          []PlanOffer `json:"plans"`
	Products       []PlanOffer `json:"products"` // one-time (the paid review)
}

// BillingPlans lists the plans with their Stripe amounts.
func (s *Service) BillingPlans(ctx context.Context) (*BillingConfig, error) {
	out := &BillingConfig{Plans: []PlanOffer{}, Products: []PlanOffer{}}
	sc := s.cfg.Stripe
	if sc != nil && sc.Client != nil {
		out.Enabled, out.Mode, out.PublishableKey = sc.PublishableKey != "", sc.Client.Mode(), sc.PublishableKey
	}
	pb, err := s.PriceBook(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range planDefs {
		o := PlanOffer{Key: p.Key, Name: p.Name, Period: p.Period, AmountCents: pb.Value(p.PriceKey), Currency: "usd", LookupKey: PlanLookupKeys[p.Key],
			Grants: append([]string(nil), p.Grants...), NeedsDev: p.NeedsDev}
		if sc != nil && sc.Client != nil && o.LookupKey != "" {
			if pr, err := sc.Client.PriceByLookupKey(ctx, o.LookupKey); err == nil {
				o.AmountCents, o.Currency, o.Available = pr.UnitAmount, pr.Currency, true
			} else {
				s.logPriceLookup(o.LookupKey, err)
			}
		}
		out.Plans = append(out.Plans, o)
	}
	rv := PlanOffer{Key: "review", Name: "Paid review", Period: "once", AmountCents: int64(s.cfg.FastReviewCents), Currency: "usd", LookupKey: ReviewLookupKey, NeedsDev: true}
	ev := PlanOffer{Key: "expedited_review", Name: "Expedited review", Period: "once", AmountCents: int64(s.cfg.ExpeditedReviewCents), Currency: "usd", LookupKey: ExpeditedReviewLookupKey, NeedsDev: true}
	if sc != nil && sc.Client != nil {
		for _, o := range []*PlanOffer{&rv, &ev} {
			if pr, err := sc.Client.PriceByLookupKey(ctx, o.LookupKey); err != nil {
				s.logPriceLookup(o.LookupKey, err)
			} else if pr.UnitAmount == o.AmountCents {
				o.Available = true
			} else {
				s.logPriceLookup(o.LookupKey, fmt.Errorf("Stripe price is %d cents, the store charges %d", pr.UnitAmount, o.AmountCents))
			}
		}
	}
	out.Products = []PlanOffer{rv, ev}
	return out, nil
}

// PlanCheckoutIn opens a plan checkout.
type PlanCheckoutIn struct {
	Plan           string `json:"plan"`
	IdempotencyKey string `json:"idempotencyKey"`
	ReturnTo       string `json:"returnTo,omitempty"`   // "" (store website) | "quicklaunch" (the local QuickLaunch app)
	ReturnPort     int    `json:"returnPort,omitempty"` // QuickLaunch's 127.0.0.1 port
}

// checkoutReturnURL is where Stripe sends the buyer after paying. Only the store website or the
// developer's own local QuickLaunch (127.0.0.1) are allowed, never an arbitrary URL.
func (s *Service) checkoutReturnURL(to string, port int) (string, error) {
	switch to {
	case "":
		return strings.TrimRight(s.cfg.PublicURL, "/") + "/billing/return?session_id={CHECKOUT_SESSION_ID}", nil
	case "quicklaunch":
		if port < 1024 || port > 65535 {
			return "", aerr(400, "bad_return", "returnPort must be QuickLaunch's local port")
		}
		return fmt.Sprintf("http://127.0.0.1:%d/checkout.html?return=1&session_id={CHECKOUT_SESSION_ID}", port), nil
	}
	return "", aerr(400, "bad_return", "returnTo must be empty or quicklaunch")
}

// PlanCheckout is returned to the buyer's page.
type PlanCheckout struct {
	Session        string `json:"session"`
	ClientSecret   string `json:"clientSecret"`
	PublishableKey string `json:"publishableKey"`
	Plan           string `json:"plan"`
	AmountCents    int64  `json:"amountCents"`
	Period         string `json:"period"`
}

// StartPlanCheckout creates a subscription Checkout Session for a plan by its lookup key.
func (s *Service) StartPlanCheckout(ctx context.Context, acct *Account, in PlanCheckoutIn) (*PlanCheckout, error) {
	sc := s.cfg.Stripe
	if sc == nil || sc.Client == nil {
		return nil, errNoStripe()
	}
	if sc.PublishableKey == "" {
		return nil, aerr(503, "stripe_not_configured", "STRIPE_PUBLISHABLE_KEY is not set")
	}
	if e := s.requireMayTransact(acct); e != nil {
		return nil, e
	}
	p := planByKey(in.Plan)
	lk := PlanLookupKeys[in.Plan]
	if p == nil || lk == "" {
		return nil, aerr(400, "unknown_plan", "unknown plan %q", in.Plan)
	}
	if p.NeedsDev && !acct.HasRole(RoleDev) {
		return nil, aerr(403, "developer_approval_required", "a developer license needs an approved developer account first")
	}
	if err := checkIdem(in.IdempotencyKey); err != nil {
		return nil, err
	}
	s.mu.Lock()
	subs, err := s.subsLocked(ctx, acct.ID)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	for _, x := range subs {
		if x.State == SubEnded || x.PeriodEndMs <= s.nowMs() && x.State != SubPastDue {
			continue
		}
		if x.Plan == p.Key {
			return nil, aerr(409, "already_subscribed", "you already have this plan")
		}
		if tierConflict(x.Plan, p.Key) {
			return nil, aerr(409, "use_plan_change", "you already have a store tier; change plan in billing settings")
		}
	}
	price, err := sc.Client.PriceByLookupKey(ctx, lk)
	if err != nil {
		if errors.Is(err, stripe.ErrPriceNotFound) {
			return nil, aerr(409, "not_for_sale", "this plan has no Stripe price yet")
		}
		return nil, providerError(err, "checkout")
	}
	cus, err := s.stripeCustomer(ctx, strconv.FormatInt(acct.ID, 10))
	if err != nil {
		return nil, providerError(err, "checkout")
	}
	ret, err := s.checkoutReturnURL(in.ReturnTo, in.ReturnPort)
	if err != nil {
		return nil, err
	}
	cs, err := sc.Client.CreateSubscriptionCheckout(ctx, stripe.SubscriptionCheckout{
		IdempotencyKey: fmt.Sprintf("ra-plan-%d-%s", acct.ID, in.IdempotencyKey), Customer: cus, PriceID: price.ID,
		ReturnURL:         ret,
		ClientReferenceID: fmt.Sprintf("plan:%d", acct.ID),
		Metadata:          map[string]string{"app": "rotten-apple", "plan": p.Key, "account": strconv.FormatInt(acct.ID, 10)},
	})
	if err != nil {
		return nil, providerError(err, "checkout")
	}
	s.mu.Lock()
	err = s.audit(ctx, acct.ID, "billing.checkout", "plan:"+p.Key, 0, cs.ID)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return &PlanCheckout{Session: cs.ID, ClientSecret: cs.ClientSecret, PublishableKey: sc.PublishableKey, Plan: p.Key, AmountCents: price.UnitAmount, Period: p.Period}, nil
}

// PlanCheckoutStatus is shown on the return page. Only the buyer can read their session.
type PlanCheckoutStatus struct {
	Session string `json:"session"`
	Status  string `json:"status"`  // open | complete | expired
	Payment string `json:"payment"` // paid | unpaid | no_payment_required
	Plan    string `json:"plan"`
	Active  bool   `json:"active"` // the webhook has granted the plan already
}

func (s *Service) PlanCheckoutOf(ctx context.Context, acct *Account, session string) (*PlanCheckoutStatus, error) {
	sc := s.cfg.Stripe
	if sc == nil || sc.Client == nil {
		return nil, errNoStripe()
	}
	cs, err := sc.Client.GetElementsSession(ctx, session)
	if err != nil {
		return nil, errNotFound
	}
	if cs.Metadata["account"] != strconv.FormatInt(acct.ID, 10) || cs.Metadata["app"] != "rotten-apple" {
		return nil, errNotFound
	}
	out := &PlanCheckoutStatus{Session: cs.ID, Status: cs.Status, Payment: cs.PaymentStatus, Plan: cs.Metadata["plan"]}
	if order, err := strconv.ParseInt(cs.Metadata["order"], 10, 64); err == nil && (cs.Metadata["kind"] == "review" || cs.Metadata["kind"] == "expedited_review") {
		if c, err := s.CheckoutOf(ctx, acct, order); err == nil {
			out.Active = c.State == "paid"
		}
		return out, nil
	}
	if cs.Subscription != "" {
		s.mu.Lock()
		sub, err := s.loadSub(ctx, stripeSubID(cs.Subscription))
		s.mu.Unlock()
		out.Active = err == nil && sub.State == SubActive
	}
	return out, nil
}

// BillingPortalURL opens the Stripe customer portal (cancel, switch tier, cards, invoices).
func (s *Service) BillingPortalURL(ctx context.Context, acct *Account) (string, error) {
	sc := s.cfg.Stripe
	if sc == nil || sc.Client == nil {
		return "", errNoStripe()
	}
	cus, err := s.stripeCustomer(ctx, strconv.FormatInt(acct.ID, 10))
	if err != nil {
		return "", providerError(err, "portal")
	}
	u, err := sc.Client.BillingPortalConfig(ctx, cus, strings.TrimRight(s.cfg.PublicURL, "/")+"/#/account", sc.PortalConfig,
		fmt.Sprintf("ra-portal-%d-%d", acct.ID, s.nowMs()/60000))
	if err != nil {
		return "", providerError(err, "portal")
	}
	return u, nil
}

func stripeSubID(id string) int64 { return hid("stripe-sub|" + id) }

// syncStripeSub mirrors one Stripe subscription onto the store: the local record, then the grants.
func (s *Service) syncStripeSub(ctx context.Context, b *stripe.BillingSub, deleted bool) error {
	if b.Metadata["app"] != "" && b.Metadata["app"] != "rotten-apple" {
		return nil // another app on the same Stripe account
	}
	plan := planOfLookupKey(b.LookupKey())
	if plan == "" {
		plan = b.Metadata["plan"]
	}
	p := planByKey(plan)
	acctID, err := strconv.ParseInt(b.Metadata["account"], 10, 64)
	if p == nil || err != nil || acctID == 0 {
		return nil // not a store plan subscription
	}
	if _, err := s.Account(ctx, acctID); err != nil {
		return nil // account deleted: nothing to grant
	}
	start, end := b.Period()
	now := s.now()
	state := SubActive
	switch b.Status {
	case "active", "trialing":
	case "past_due":
		state = SubPastDue
	case "incomplete":
		return nil // first payment not done yet: nothing to grant
	default: // canceled, unpaid, incomplete_expired, paused
		state = SubEnded
	}
	if deleted {
		state = SubEnded
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id := stripeSubID(b.ID)
	sub, err := s.loadSub(ctx, id)
	if err != nil {
		sub = &Subscription{ID: id, Account: acctID, CreatedMs: now.UnixMilli(), Method: StripeSubMethodPrefix + b.ID}
	}
	if sub.Account != acctID {
		return nil // never move a subscription between accounts
	}
	oldPlan := sub.Plan
	sub.Plan, sub.State, sub.CancelAtEnd = p.Key, state, b.CancelAtPeriodEnd
	if start > 0 {
		sub.PeriodStartMs = start * 1000
	}
	if end > 0 {
		if end*1000 > sub.PeriodEndMs && sub.PeriodEndMs != 0 {
			sub.Periods++
		} else if sub.Periods == 0 {
			sub.Periods = 1
		}
		sub.PeriodEndMs = end * 1000
	}
	for _, it := range b.Items.Data {
		if it.Price.UnitAmount > 0 {
			sub.PriceCents = it.Price.UnitAmount
		}
	}
	if state == SubPastDue && sub.FailedMs == 0 {
		sub.FailedMs = now.UnixMilli()
	} else if state == SubActive {
		sub.FailedMs = 0
	}
	if err := s.put(ctx, fCommerce, "Subscription", sub.ID, sub, nil); err != nil {
		return err
	}
	src := fmt.Sprintf("sub:%d", sub.ID)
	keep := map[string]bool{}
	if state != SubEnded {
		for _, g := range p.Grants {
			keep[g] = true
		}
		grantEnd := time.UnixMilli(sub.PeriodEndMs).Add(stripeGrace).UnixMilli()
		if err := s.grantPlanLocked(ctx, sub, grantEnd); err != nil {
			return err
		}
	}
	// revoke what this subscription no longer grants (ended, or switched to a smaller plan)
	ents, err := s.entitlementsLocked(ctx, acctID)
	if err != nil {
		return err
	}
	for _, e := range ents {
		if e.Source != src || keep[e.Key] || e.RevokedMs != 0 {
			continue
		}
		e.RevokedMs = now.UnixMilli()
		if err := s.put(ctx, fCommerce, "Entitlement", e.ID, &e, nil); err != nil {
			return err
		}
	}
	detail := fmt.Sprintf("%s %s", b.Status, b.ID)
	if oldPlan != "" && oldPlan != p.Key {
		detail += " from " + oldPlan
	}
	return s.audit(ctx, acctID, "billing.sync", "plan:"+p.Key, 0, detail)
}

// handleBillingEvent handles the subscription and invoice events; handled=false leaves the event to
// the rest of handleStripeEvent.
func (s *Service) handleBillingEvent(ctx context.Context, ev *stripe.Event) (bool, error) {
	sc := s.cfg.Stripe
	switch ev.Type {
	case "customer.subscription.created", "customer.subscription.updated", "customer.subscription.deleted",
		"customer.subscription.paused", "customer.subscription.resumed":
		var b stripe.BillingSub
		if err := json.Unmarshal(ev.Data.Object, &b); err != nil || !strings.HasPrefix(b.ID, "sub_") {
			return true, aerr(400, "bad_event", "unreadable event")
		}
		// the event may be older than the subscription's current state: read it back from Stripe
		if cur, err := sc.Client.GetBillingSub(ctx, b.ID); err == nil {
			return true, s.syncStripeSub(ctx, cur, ev.Type == "customer.subscription.deleted" || cur.Status == "canceled")
		} else if ev.Type == "customer.subscription.deleted" {
			return true, s.syncStripeSub(ctx, &b, true)
		} else {
			return true, providerError(err, "subscription")
		}
	case "invoice.paid", "invoice.payment_succeeded", "invoice.payment_failed":
		subID := stripe.InvoiceSubscription(ev.Data.Object)
		if subID == "" {
			return true, nil // not a subscription invoice
		}
		b, err := sc.Client.GetBillingSub(ctx, subID)
		if err != nil {
			return true, providerError(err, "subscription")
		}
		if ev.Type == "invoice.payment_failed" && b.Status == "active" {
			b.Status = "past_due" // Stripe flips it shortly; access still runs to the period end
		}
		return true, s.syncStripeSub(ctx, b, false)
	}
	return false, nil
}

func (s *Service) billingRoutes(ses func(string, bool, apiHandler), pub func(string, apiHandler)) {
	pub("GET /v1/billing/plans", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.BillingPlans(r.Context())
		if err != nil {
			return err
		}
		writeJSON(w, 200, c)
		return nil
	})
	ses("POST /v1/billing/checkout", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		var in PlanCheckoutIn
		if err := decode(r, &in); err != nil {
			return err
		}
		c, err := s.StartPlanCheckout(r.Context(), a, in)
		if err != nil {
			return err
		}
		writeJSON(w, 200, c)
		return nil
	})
	ses("POST /v1/billing/product-checkout", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		var in ProductCheckoutIn
		if err := decode(r, &in); err != nil {
			return err
		}
		c, err := s.StartReviewCheckout(r.Context(), a, in)
		if err != nil {
			return err
		}
		writeJSON(w, 200, c)
		return nil
	})
	ses("GET /v1/billing/checkout/{session}", false, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		c, err := s.PlanCheckoutOf(r.Context(), a, r.PathValue("session"))
		if err != nil {
			return err
		}
		writeJSON(w, 200, c)
		return nil
	})
	ses("POST /v1/billing/portal", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		u, err := s.BillingPortalURL(r.Context(), a)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]string{"url": u})
		return nil
	})
}

// ReviewLookupKey is the one-time Stripe price of the normal paid review (QuickLaunch sells it too).
const ReviewLookupKey = "ra_paid_review_once"

// ExpeditedReviewLookupKey is the one-time Stripe price of the $50 expedited (≤6h) review.
const ExpeditedReviewLookupKey = "ra_expedited_review_once"

// ProductCheckoutIn opens a one-time product on the themed page: the paid review or the expedited review.
type ProductCheckoutIn struct {
	Product        string `json:"product"` // review | expedited_review
	IdempotencyKey string `json:"idempotencyKey"`
	ReturnTo       string `json:"returnTo,omitempty"`
	ReturnPort     int    `json:"returnPort,omitempty"`
}

// StartReviewCheckout sells the normal $10 paid review or the $50 expedited review on the themed page
// (Payment Element). It is the same order and Checkout record the hosted path makes (kind review or
// expedited_review), so completeCheckout fulfils it from the signed webhook, after checking the amount.
func (s *Service) StartReviewCheckout(ctx context.Context, acct *Account, in ProductCheckoutIn) (*PlanCheckout, error) {
	sc := s.cfg.Stripe
	if sc == nil || sc.Client == nil {
		return nil, errNoStripe()
	}
	if sc.PublishableKey == "" {
		return nil, aerr(503, "stripe_not_configured", "STRIPE_PUBLISHABLE_KEY is not set")
	}
	kind, lookupKey, label := "review", ReviewLookupKey, "paid review"
	switch in.Product {
	case "review":
	case "expedited_review":
		kind, lookupKey, label = "expedited_review", ExpeditedReviewLookupKey, "expedited review"
	default:
		return nil, aerr(400, "unknown_product", "unknown product %q", in.Product)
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
	ci := CheckoutIn{Kind: kind, IdempotencyKey: in.IdempotencyKey}
	amount, _, team, err := s.checkoutPrice(ctx, acct, &ci)
	if err != nil {
		return nil, err
	}
	price, err := sc.Client.PriceByLookupKey(ctx, lookupKey)
	if err != nil {
		if errors.Is(err, stripe.ErrPriceNotFound) {
			return nil, aerr(409, "not_for_sale", "the %s has no Stripe price yet", label)
		}
		return nil, providerError(err, "checkout")
	}
	if price.UnitAmount != amount || price.Recurring != nil {
		return nil, aerr(409, "price_mismatch", "the Stripe price of the %s does not match the store's (%d vs %d)", label, price.UnitAmount, amount)
	}
	id := orderID(acct.ID, in.IdempotencyKey)
	s.mu.Lock()
	var cur Checkout
	ok, err := s.get(ctx, fCommerce, "Checkout", id, &cur)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if ok && cur.Kind != kind {
		return nil, aerr(409, "idempotency_mismatch", "that idempotencyKey was used for something else")
	}
	cus, err := s.stripeCustomer(ctx, strconv.FormatInt(acct.ID, 10))
	if err != nil {
		return nil, providerError(err, "checkout")
	}
	ret, err := s.checkoutReturnURL(in.ReturnTo, in.ReturnPort)
	if err != nil {
		return nil, err
	}
	cs, err := sc.Client.CreateSubscriptionCheckout(ctx, stripe.SubscriptionCheckout{ // same key: Stripe replays the same session
		IdempotencyKey: fmt.Sprintf("ra-checkout-el-%d", id), Mode: "payment", Customer: cus, PriceID: price.ID,
		ReturnURL:         ret,
		ClientReferenceID: strconv.FormatInt(id, 10),
		Metadata:          map[string]string{"app": "rotten-apple", "order": strconv.FormatInt(id, 10), "account": strconv.FormatInt(acct.ID, 10), "kind": kind, "plan": kind},
	})
	if err != nil {
		return nil, providerError(err, "checkout")
	}
	if !ok {
		c := &Checkout{ID: id, Account: acct.ID, Kind: kind, Team: team, AmountCents: amount, Idem: in.IdempotencyKey, Session: cs.ID, State: "open", CreatedMs: s.nowMs()}
		s.mu.Lock()
		err = s.put(ctx, fCommerce, "Checkout", id, c, nil)
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
	}
	return &PlanCheckout{Session: cs.ID, ClientSecret: cs.ClientSecret, PublishableKey: sc.PublishableKey, Plan: kind, AmountCents: amount, Period: "once"}, nil
}

// logPriceLookup says why a plan is not on sale. Errors from the Stripe client are already redacted
// (no key, not even Stripe's masked echo of one); the lookup key is not secret.
func (s *Service) logPriceLookup(lookupKey string, err error) {
	if s.cfg.Logf == nil {
		return
	}
	if errors.Is(err, stripe.ErrPriceNotFound) {
		s.cfg.Logf("billing: %s is not on sale: no active Stripe price has this lookup key", lookupKey)
		return
	}
	s.cfg.Logf("billing: %s is not on sale: Stripe price lookup failed: %v", lookupKey, err)
}
