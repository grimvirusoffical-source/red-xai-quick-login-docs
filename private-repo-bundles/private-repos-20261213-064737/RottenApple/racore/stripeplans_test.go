package racore

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"rottenapple/payments/stripe"
)

// fakeBilling is the part of Stripe Billing the plan checkout uses (prices by lookup key, subscription
// Checkout Sessions with ui_mode=elements, subscriptions, the customer portal). No keys needed.
type fakeBilling struct {
	mu       sync.Mutex
	n        int
	prices   map[string]stripe.Price // by lookup key
	sessions map[string]map[string]interface{}
	subs     map[string]map[string]interface{}
	forms    []map[string]string
	idem     map[string][]byte
}

func newFakeBilling() *fakeBilling {
	f := &fakeBilling{prices: map[string]stripe.Price{}, sessions: map[string]map[string]interface{}{}, subs: map[string]map[string]interface{}{}, idem: map[string][]byte{}}
	amounts := map[string]int64{"license_regular": 4000, "license_mega": 10000, "spore": 500, "blight": 2500, "music": 1500, "qp_silver": 2000, "qp_gold": 3000, "bundle": 24900}
	for plan, lk := range PlanLookupKeys {
		f.prices[lk] = stripe.Price{ID: "price_" + plan, Active: true, Currency: "usd", UnitAmount: amounts[plan], LookupKey: lk}
	}
	f.prices[ReviewLookupKey] = stripe.Price{ID: "price_review", Active: true, Currency: "usd", UnitAmount: 1000, LookupKey: ReviewLookupKey}
	f.prices[ExpeditedReviewLookupKey] = stripe.Price{ID: "price_expedited_review", Active: true, Currency: "usd", UnitAmount: 5000, LookupKey: ExpeditedReviewLookupKey}
	return f
}

func (f *fakeBilling) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer sk_test_") {
		w.WriteHeader(401)
		return
	}
	k := r.Header.Get("Idempotency-Key")
	if b, ok := f.idem[r.URL.Path+"|"+k]; ok && r.Method == "POST" {
		w.Write(b)
		return
	}
	r.ParseForm()
	form := map[string]string{"_path": r.Method + " " + r.URL.Path}
	for key := range r.Form {
		form[key] = r.Form.Get(key)
	}
	f.forms = append(f.forms, form)
	f.n++
	var out interface{}
	switch {
	case r.Method == "GET" && r.URL.Path == "/v1/prices":
		l := []stripe.Price{}
		if p, ok := f.prices[r.Form.Get("lookup_keys[0]")]; ok {
			l = append(l, p)
		}
		out = map[string]interface{}{"data": l}
	case r.Method == "POST" && r.URL.Path == "/v1/customers":
		out = map[string]interface{}{"id": fmt.Sprintf("cus_%d", f.n)}
	case r.Method == "POST" && r.URL.Path == "/v1/checkout/sessions":
		id := fmt.Sprintf("cs_test_%d", f.n)
		cs := map[string]interface{}{"id": id, "client_secret": id + "_secret_x", "status": "open", "payment_status": "unpaid",
			"customer": r.Form.Get("customer"), "client_reference_id": r.Form.Get("client_reference_id"),
			"metadata": formMeta(r),
			"_price":   r.Form.Get("line_items[0][price]")}
		f.sessions[id] = cs
		out = cs
	case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/checkout/sessions/"):
		cs := f.sessions[strings.TrimPrefix(r.URL.Path, "/v1/checkout/sessions/")]
		if cs == nil {
			w.WriteHeader(404)
			w.Write([]byte(`{"error":{"type":"invalid_request_error","code":"resource_missing","message":"no such session"}}`))
			return
		}
		out = cs
	case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/subscriptions/"):
		s := f.subs[strings.TrimPrefix(r.URL.Path, "/v1/subscriptions/")]
		if s == nil {
			w.WriteHeader(404)
			w.Write([]byte(`{"error":{"type":"invalid_request_error","code":"resource_missing","message":"no such subscription"}}`))
			return
		}
		out = s
	case r.Method == "POST" && r.URL.Path == "/v1/billing_portal/sessions":
		out = map[string]string{"url": "https://billing.stripe.test/p/" + r.Form.Get("customer")}
	default:
		w.WriteHeader(404)
		w.Write([]byte(`{"error":{"type":"invalid_request_error","message":"not in the fake"}}`))
		return
	}
	b, _ := json.Marshal(out)
	if k != "" {
		f.idem[r.URL.Path+"|"+k] = b
	}
	w.Write(b)
}

func formMeta(r *http.Request) map[string]string {
	md := map[string]string{}
	for k := range r.Form {
		if strings.HasPrefix(k, "metadata[") {
			md[strings.TrimSuffix(strings.TrimPrefix(k, "metadata["), "]")] = r.Form.Get(k)
		}
	}
	return md
}

// complete pays the session like the Payment Element would and creates the subscription.
func (f *fakeBilling) complete(sessionID string, periodEnd time.Time) map[string]interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	cs := f.sessions[sessionID]
	subID := "sub_" + strings.TrimPrefix(sessionID, "cs_test_")
	cs["status"], cs["payment_status"], cs["subscription"] = "complete", "paid", subID
	md := cs["metadata"].(map[string]string)
	var lk string
	for k, p := range f.prices {
		if p.ID == cs["_price"] {
			lk = k
		}
	}
	f.subs[subID] = f.subObj(subID, "active", lk, md, periodEnd)
	return f.subs[subID]
}

func (f *fakeBilling) subObj(id, status, lk string, md map[string]string, end time.Time) map[string]interface{} {
	p := f.prices[lk]
	return map[string]interface{}{"id": id, "status": status, "customer": "cus_x", "metadata": md,
		"items": map[string]interface{}{"data": []interface{}{map[string]interface{}{"current_period_start": end.AddDate(0, -1, 0).Unix(),
			"current_period_end": end.Unix(), "price": p}}}}
}

func (f *fakeBilling) set(id string, mut func(m map[string]interface{})) map[string]interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	mut(f.subs[id])
	return f.subs[id]
}

func TestPlanCheckoutBillingWebhooks(t *testing.T) {
	fb := newFakeBilling()
	srv := httptest.NewServer(fb)
	defer srv.Close()
	sc, err := stripe.New("sk_test_fake", false)
	if err != nil {
		t.Fatal(err)
	}
	sc.Base = srv.URL
	c := newComEnv(t, func(cfg *Config) {
		cfg.Stripe = &StripeConfig{Client: sc, WebhookSecret: testWhsec, PublishableKey: "pk_test_fake", PortalConfig: "bpc_ra"}
		cfg.Payments = nil
	})
	hook := func(typ string, obj interface{}) error {
		b, sig := signedEvent(t, typ, obj, false, c.clk.Now())
		return c.svc.HandleStripeWebhook(c.ctx, b, sig)
	}
	u := c.buyer("plans@e.com")

	// the plans list shows Stripe's amounts and the publishable key
	cfgOut, err := c.svc.BillingPlans(c.ctx)
	c.must(err)
	if !cfgOut.Enabled || cfgOut.PublishableKey != "pk_test_fake" || len(cfgOut.Plans) != len(planDefs) {
		t.Fatalf("%+v", cfgOut)
	}
	for _, p := range cfgOut.Plans {
		if !p.Available || p.LookupKey == "" {
			t.Fatalf("plan without a Stripe price: %+v", p)
		}
		if p.Key == "bundle" && p.AmountCents != 24900 || p.Key == "license_mega" && p.AmountCents != 10000 {
			t.Fatalf("wrong amount: %+v", p)
		}
	}

	// developer plans need a developer account
	_, err = c.svc.StartPlanCheckout(c.ctx, u, PlanCheckoutIn{Plan: "license_mega", IdempotencyKey: idem("pc")})
	wantCode(t, err, 403, "developer_approval_required")
	_, err = c.svc.StartPlanCheckout(c.ctx, u, PlanCheckoutIn{Plan: "nope", IdempotencyKey: idem("pc")})
	wantCode(t, err, 400, "unknown_plan")

	// Spore checkout: subscription mode, elements UI, price by lookup key, metadata on the subscription
	pc, err := c.svc.StartPlanCheckout(c.ctx, u, PlanCheckoutIn{Plan: "spore", IdempotencyKey: idem("pc")})
	c.must(err)
	if pc.ClientSecret == "" || pc.PublishableKey != "pk_test_fake" || pc.AmountCents != 500 {
		t.Fatalf("%+v", pc)
	}
	var form map[string]string
	for _, f := range fb.forms {
		if f["_path"] == "POST /v1/checkout/sessions" {
			form = f
		}
	}
	if form["mode"] != "subscription" || form["ui_mode"] != "elements" || form["line_items[0][price]"] != "price_spore" ||
		form["subscription_data[metadata][account]"] != fmt.Sprint(u.ID) || form["subscription_data[metadata][plan]"] != "spore" ||
		!strings.Contains(form["return_url"], "/billing/return?session_id={CHECKOUT_SESSION_ID}") || form["payment_method_types[0]"] != "" {
		t.Fatalf("%+v", form)
	}
	if c.has(u, EntNoAds) {
		t.Fatal("granted before payment")
	}
	// someone else cannot read the session
	if _, err := c.svc.PlanCheckoutOf(c.ctx, c.buyer("other@e.com"), pc.Session); err == nil {
		t.Fatal("another account read the session")
	}

	// paid: subscription.created grants the plan to the period end
	end := c.clk.Now().AddDate(0, 1, 0)
	sub := fb.complete(pc.Session, end)
	c.must(hook("customer.subscription.created", sub))
	if !c.has(u, EntNoAds) || !c.has(u, EntDiscSpore) || c.has(u, EntMusic) {
		t.Fatal("spore not granted")
	}
	st, err := c.svc.PlanCheckoutOf(c.ctx, u, pc.Session)
	c.must(err)
	if !st.Active || st.Plan != "spore" || st.Payment != "paid" {
		t.Fatalf("%+v", st)
	}
	subs, _ := c.svc.Subscriptions(c.ctx, u.ID)
	if len(subs) != 1 || !isStripeManaged(&subs[0]) || subs[0].PeriodEndMs != end.Unix()*1000 {
		t.Fatalf("%+v", subs)
	}
	// local cancel/change is refused: Stripe owns it (portal)
	_, err = c.svc.CancelSubscription(c.ctx, u, subs[0].ID)
	wantCode(t, err, 409, "manage_in_portal")
	_, err = c.svc.ChangePlan(c.ctx, u, subs[0].ID, "blight", idem("cp"))
	wantCode(t, err, 409, "manage_in_portal")
	// a second tier is a plan change, and the same plan again is refused
	_, err = c.svc.StartPlanCheckout(c.ctx, u, PlanCheckoutIn{Plan: "blight", IdempotencyKey: idem("pc")})
	wantCode(t, err, 409, "use_plan_change")
	_, err = c.svc.StartPlanCheckout(c.ctx, u, PlanCheckoutIn{Plan: "spore", IdempotencyKey: idem("pc")})
	wantCode(t, err, 409, "already_subscribed")
	// RenewDue never charges a Stripe-billed plan itself
	c.clk.Advance(32 * 24 * time.Hour)
	rep, err := c.svc.RenewDue(c.ctx)
	c.must(err)
	if rep.Renewed != 0 {
		t.Fatalf("renewed locally: %+v", rep)
	}
	// invoice.paid: Stripe renewed; the store re-reads the subscription and extends
	end2 := end.AddDate(0, 1, 0)
	subID := sub["id"].(string)
	fb.set(subID, func(m map[string]interface{}) {
		m["items"].(map[string]interface{})["data"].([]interface{})[0].(map[string]interface{})["current_period_end"] = end2.Unix()
	})
	c.must(hook("invoice.paid", map[string]interface{}{"id": "in_1", "parent": map[string]interface{}{"subscription_details": map[string]interface{}{"subscription": subID}}}))
	if !c.has(u, EntNoAds) {
		t.Fatal("renewal did not extend")
	}

	// switched to Blight in the portal: Music granted, the Spore discount revoked
	fb.set(subID, func(m map[string]interface{}) {
		m["items"].(map[string]interface{})["data"].([]interface{})[0].(map[string]interface{})["price"] = fb.prices["ra_blight_monthly"]
	})
	c.must(hook("customer.subscription.updated", fb.subs[subID]))
	if !c.has(u, EntMusic) || !c.has(u, EntDiscBlight) || c.has(u, EntDiscSpore) {
		t.Fatal("plan switch not mirrored")
	}
	// payment failed: past due, access runs to the period end
	fb.set(subID, func(m map[string]interface{}) { m["status"] = "past_due" })
	c.must(hook("invoice.payment_failed", map[string]interface{}{"id": "in_2", "subscription": subID}))
	if !c.has(u, EntMusic) {
		t.Fatal("past due cut access before the period end")
	}
	// deleted: everything revoked now
	fb.set(subID, func(m map[string]interface{}) { m["status"] = "canceled" })
	c.must(hook("customer.subscription.deleted", fb.subs[subID]))
	if c.has(u, EntMusic) || c.has(u, EntNoAds) {
		t.Fatal("canceled plan still grants")
	}

	// a subscription of another app on the same Stripe account is ignored
	fb.mu.Lock()
	fb.subs["sub_redx"] = fb.subObj("sub_redx", "active", "ra_music_monthly", map[string]string{"app": "redx", "account": fmt.Sprint(u.ID)}, end2)
	fb.mu.Unlock()
	c.must(hook("customer.subscription.created", fb.subs["sub_redx"]))
	if c.has(u, EntMusic) {
		t.Fatal("another app's subscription granted store access")
	}

	// the portal uses the store's configuration
	url, err := c.svc.BillingPortalURL(c.ctx, u)
	c.must(err)
	last := fb.forms[len(fb.forms)-1]
	if !strings.HasPrefix(url, "https://billing.stripe.test/") || last["configuration"] != "bpc_ra" {
		t.Fatalf("%s %+v", url, last)
	}
	// RA-2: the store is a hash-routed page, so the portal returns to #/account (not /account = the store page)
	if !strings.HasSuffix(last["return_url"], "/#/account") {
		t.Fatalf("portal return_url %q", last["return_url"])
	}

	// forged and live-mode events are refused
	b, _ := signedEvent(t, "customer.subscription.created", sub, false, c.clk.Now())
	wantCode(t, c.svc.HandleStripeWebhook(c.ctx, b, "t=1,v1=00"), 400, "bad_signature")
	lb, lsig := signedEvent(t, "customer.subscription.created", sub, true, c.clk.Now())
	wantCode(t, c.svc.HandleStripeWebhook(c.ctx, lb, lsig), 400, "live_event")
}

func TestPlanCheckoutNeedsPublishableKey(t *testing.T) {
	fb := newFakeBilling()
	srv := httptest.NewServer(fb)
	defer srv.Close()
	sc, _ := stripe.New("sk_test_fake", false)
	sc.Base = srv.URL
	c := newComEnv(t, func(cfg *Config) {
		cfg.Stripe = &StripeConfig{Client: sc, WebhookSecret: testWhsec}
		cfg.Payments = nil
	})
	_, err := c.svc.StartPlanCheckout(c.ctx, c.buyer("x@e.com"), PlanCheckoutIn{Plan: "music", IdempotencyKey: idem("pc")})
	wantCode(t, err, 503, "stripe_not_configured")
}

func TestReviewCheckoutOnThemedPage(t *testing.T) {
	fb := newFakeBilling()
	srv := httptest.NewServer(fb)
	defer srv.Close()
	sc, _ := stripe.New("sk_test_fake", false)
	sc.Base = srv.URL
	c := newComEnv(t, func(cfg *Config) {
		cfg.Stripe = &StripeConfig{Client: sc, WebhookSecret: testWhsec, PublishableKey: "pk_test_fake"}
		cfg.Payments = nil
	})
	k := idem("rv")
	pc, err := c.svc.StartReviewCheckout(c.ctx, c.lead, ProductCheckoutIn{Product: "review", IdempotencyKey: k})
	c.must(err)
	if pc.AmountCents != 1000 || pc.ClientSecret == "" || pc.Period != "once" {
		t.Fatalf("%+v", pc)
	}
	again, err := c.svc.StartReviewCheckout(c.ctx, c.lead, ProductCheckoutIn{Product: "review", IdempotencyKey: k})
	c.must(err)
	if again.Session != pc.Session {
		t.Fatal("a repeated key opened a second session")
	}
	var form map[string]string
	for _, f := range fb.forms {
		if f["_path"] == "POST /v1/checkout/sessions" {
			form = f
		}
	}
	if form["mode"] != "payment" || form["line_items[0][price]"] != "price_review" || form["payment_intent_data[metadata][kind]"] != "review" {
		t.Fatalf("%+v", form)
	}
	// paid on the page; the existing fulfilment buys one review credit for the team
	fb.mu.Lock()
	cs := fb.sessions[pc.Session]
	cs["status"], cs["payment_status"], cs["amount_total"], cs["payment_intent"] = "complete", "paid", 1000, "pi_rv"
	obj := map[string]interface{}{}
	for kk, v := range cs {
		obj[kk] = v
	}
	fb.mu.Unlock()
	b, sig := signedEvent(t, "checkout.session.completed", obj, false, c.clk.Now())
	c.must(c.svc.HandleStripeWebhook(c.ctx, b, sig))
	st, err := c.svc.PlanCheckoutOf(c.ctx, c.lead, pc.Session)
	c.must(err)
	if !st.Active {
		co, _ := c.svc.CheckoutOf(c.ctx, c.lead, orderID(c.lead.ID, k))
		t.Fatalf("review not fulfilled: %+v %+v", st, co)
	}
	// QuickLaunch return: only the local app, never an arbitrary URL
	ql, err := c.svc.StartReviewCheckout(c.ctx, c.lead, ProductCheckoutIn{Product: "review", IdempotencyKey: idem("rv"), ReturnTo: "quicklaunch", ReturnPort: 47321})
	c.must(err)
	for _, f := range fb.forms {
		if f["_path"] == "POST /v1/checkout/sessions" && f["client_reference_id"] != "" && strings.Contains(f["return_url"], "127.0.0.1:47321/checkout.html?return=1") {
			ql = nil
		}
	}
	if ql != nil {
		t.Fatal("QuickLaunch return URL not used")
	}
	_, err = c.svc.StartReviewCheckout(c.ctx, c.lead, ProductCheckoutIn{Product: "review", IdempotencyKey: idem("rv"), ReturnTo: "https://evil.example"})
	wantCode(t, err, 400, "bad_return")
	cfgOut, err := c.svc.BillingPlans(c.ctx)
	c.must(err)
	if len(cfgOut.Products) != 2 || !cfgOut.Products[0].Available || cfgOut.Products[0].AmountCents != 1000 ||
		cfgOut.Products[1].Key != "expedited_review" || !cfgOut.Products[1].Available || cfgOut.Products[1].AmountCents != 5000 {
		t.Fatalf("%+v", cfgOut.Products)
	}
	// the $50 expedited review is sold on the same themed page (its own kind and Stripe price)
	ex, err := c.svc.StartReviewCheckout(c.ctx, c.lead, ProductCheckoutIn{Product: "expedited_review", IdempotencyKey: idem("ex")})
	c.must(err)
	if ex.AmountCents != 5000 || ex.Plan != "expedited_review" {
		t.Fatalf("expedited checkout: %+v", ex)
	}
	var exForm map[string]string
	for _, f := range fb.forms {
		if f["_path"] == "POST /v1/checkout/sessions" && f["line_items[0][price]"] == "price_expedited_review" {
			exForm = f
		}
	}
	if exForm == nil || exForm["payment_intent_data[metadata][kind]"] != "expedited_review" {
		t.Fatalf("expedited form: %+v", exForm)
	}
	_, err = c.svc.StartReviewCheckout(c.ctx, c.lead, ProductCheckoutIn{Product: "boost", IdempotencyKey: idem("rv")})
	wantCode(t, err, 400, "unknown_product")
}

func TestPriceLookupFailureIsLoggedWithoutKey(t *testing.T) {
	var lines []string
	s := &Service{cfg: Config{Logf: func(f string, a ...interface{}) { lines = append(lines, fmt.Sprintf(f, a...)) }}}
	s.logPriceLookup("ra_spore_monthly", stripe.ErrPriceNotFound)
	s.logPriceLookup("ra_blight_monthly", errors.New("stripe: 401 invalid_request_error : Invalid API Key provided: [redacted]"))
	if len(lines) != 2 || !strings.Contains(lines[0], "ra_spore_monthly is not on sale: no active Stripe price") ||
		!strings.Contains(lines[1], "401") || strings.Contains(strings.Join(lines, " "), "sk_") {
		t.Fatalf("%q", lines)
	}
}
