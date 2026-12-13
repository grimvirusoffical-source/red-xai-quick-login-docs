package racore

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"rottenapple/payments/stripe"
)

// fakeStripe is the part of the Stripe API ra-core uses (no keys needed). Requests are form-encoded like
// the real API; Idempotency-Key replays return the first answer.
type fakeStripe struct {
	mu       sync.Mutex
	n        int
	sessions map[string]*stripe.CheckoutSession
	idem     map[string][]byte
	paths    []string
}

func newFakeStripe() *fakeStripe {
	return &fakeStripe{sessions: map[string]*stripe.CheckoutSession{}, idem: map[string][]byte{}}
}

func (f *fakeStripe) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer sk_test_") {
		w.WriteHeader(401)
		return
	}
	f.paths = append(f.paths, r.Method+" "+r.URL.Path)
	k := r.Header.Get("Idempotency-Key")
	if r.Method == "POST" {
		if k == "" {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":{"type":"invalid_request_error","message":"idempotency key required"}}`))
			return
		}
		if b, ok := f.idem[r.URL.Path+"|"+k]; ok {
			w.Write(b)
			return
		}
	}
	r.ParseForm()
	f.n++
	var out interface{}
	switch {
	case r.Method == "POST" && r.URL.Path == "/v1/customers":
		out = map[string]interface{}{"id": fmt.Sprintf("cus_%d", f.n)}
	case r.Method == "POST" && r.URL.Path == "/v1/checkout/sessions":
		var amt int64
		fmt.Sscan(r.PostForm.Get("line_items[0][price_data][unit_amount]"), &amt)
		cs := &stripe.CheckoutSession{ID: fmt.Sprintf("cs_test_%d", f.n), URL: fmt.Sprintf("https://checkout.stripe.test/%d", f.n), Status: "open",
			PaymentStatus: "unpaid", AmountTotal: amt, ClientRef: r.PostForm.Get("client_reference_id"), Customer: r.PostForm.Get("customer"),
			Metadata: map[string]string{"order": r.PostForm.Get("metadata[order]")}}
		f.sessions[cs.ID] = cs
		out = cs
	case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/checkout/sessions/"):
		cs := f.sessions[strings.TrimPrefix(r.URL.Path, "/v1/checkout/sessions/")]
		if cs == nil {
			w.WriteHeader(404)
			w.Write([]byte(`{"error":{"type":"invalid_request_error","code":"resource_missing","message":"no such session"}}`))
			return
		}
		out = cs
	case r.Method == "POST" && r.URL.Path == "/v1/accounts":
		out = map[string]interface{}{"id": fmt.Sprintf("acct_%d", f.n)}
	case r.Method == "POST" && r.URL.Path == "/v1/account_links":
		out = map[string]interface{}{"url": "https://connect.stripe.test/onboard/" + r.PostForm.Get("account")}
	case r.Method == "POST" && r.URL.Path == "/v1/transfers":
		var amt int64
		fmt.Sscan(r.PostForm.Get("amount"), &amt)
		out = map[string]interface{}{"id": fmt.Sprintf("tr_%d", f.n), "amount": amt, "destination": r.PostForm.Get("destination")}
	case r.Method == "POST" && r.URL.Path == "/v1/refunds":
		out = map[string]interface{}{"id": fmt.Sprintf("re_%d", f.n), "payment_intent": r.PostForm.Get("payment_intent")}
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

// pay marks a session paid (or completed but unpaid for ACH) like the hosted page would.
func (f *fakeStripe) pay(id string, paid bool) *stripe.CheckoutSession {
	f.mu.Lock()
	defer f.mu.Unlock()
	cs := f.sessions[id]
	cs.Status = "complete"
	if paid {
		cs.PaymentStatus, cs.PaymentIntent = "paid", "pi_"+strings.TrimPrefix(id, "cs_test_")
	}
	c := *cs
	return &c
}

func (f *fakeStripe) called(p string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, x := range f.paths {
		if x == p {
			n++
		}
	}
	return n
}

const testWhsec = "whsec_test_secret"

var evN int

func signedEvent(t *testing.T, typ string, obj interface{}, live bool, at time.Time) ([]byte, string) {
	t.Helper()
	evN++
	o, _ := json.Marshal(obj)
	body, _ := json.Marshal(map[string]interface{}{"id": fmt.Sprintf("evt_%d", evN), "type": typ, "livemode": live, "created": at.Unix(),
		"data": map[string]json.RawMessage{"object": o}})
	return body, stripe.SignWebhook(body, testWhsec, at)
}

func TestStripeCheckoutWebhooksAndPayouts(t *testing.T) {
	fs := newFakeStripe()
	srv := httptest.NewServer(fs)
	defer srv.Close()
	sc, err := stripe.New("sk_test_fake", false)
	if err != nil {
		t.Fatal(err)
	}
	sc.Base = srv.URL
	c := newComEnv(t, func(cfg *Config) {
		cfg.Stripe = &StripeConfig{Client: sc, WebhookSecret: testWhsec}
		cfg.Payments = nil
		cfg.PayoutMinCents = 100
	})
	app := c.live(300)
	u := c.buyer("s@e.com")
	hook := func(typ string, obj interface{}) error {
		b, sig := signedEvent(t, typ, obj, false, c.clk.Now())
		return c.svc.HandleStripeWebhook(c.ctx, b, sig)
	}

	// a paid install through Checkout
	k := idem("co")
	co, err := c.svc.StartCheckout(c.ctx, u, CheckoutIn{Kind: "app", App: app.ID, IdempotencyKey: k})
	c.must(err)
	if co.URL == "" || co.AmountCents != 300 || co.State != "open" {
		t.Fatalf("%+v", co)
	}
	again, err := c.svc.StartCheckout(c.ctx, u, CheckoutIn{Kind: "app", App: app.ID, IdempotencyKey: k})
	c.must(err)
	if again.Session != co.Session || fs.called("POST /v1/checkout/sessions") != 1 {
		t.Fatal("a repeated key opened a second checkout")
	}
	_, err = c.svc.StartCheckout(c.ctx, u, CheckoutIn{Kind: "topup", AmountCents: 900, IdempotencyKey: k})
	wantCode(t, err, 409, "idempotency_mismatch")
	// completed but not paid yet (ACH): nothing granted
	c.must(hook("checkout.session.completed", fs.pay(co.Session, false)))
	if c.has(u, fmt.Sprintf("app:%d", app.ID)) {
		t.Fatal("granted before the money arrived")
	}
	if x, _ := c.svc.CheckoutOf(c.ctx, u, co.ID); x.State != "processing" {
		t.Fatalf("%+v", x)
	}
	paid := fs.pay(co.Session, true)
	b, sig := signedEvent(t, "checkout.session.async_payment_succeeded", paid, false, c.clk.Now())
	c.must(c.svc.HandleStripeWebhook(c.ctx, b, sig))
	c.must(c.svc.HandleStripeWebhook(c.ctx, b, sig)) // the same event again: handled once
	if !c.has(u, fmt.Sprintf("app:%d", app.ID)) {
		t.Fatal("paid checkout did not grant")
	}
	if x, _ := c.svc.CheckoutOf(c.ctx, u, co.ID); x.State != "paid" {
		t.Fatalf("%+v", x)
	}
	if _, err := c.svc.CheckoutOf(c.ctx, c.buyer("o@e.com"), co.ID); err == nil {
		t.Fatal("someone else read the checkout")
	}
	// signatures: forged, stale and live events are refused
	_, sig2 := signedEvent(t, "checkout.session.completed", paid, false, c.clk.Now())
	wantCode(t, c.svc.HandleStripeWebhook(c.ctx, b, sig2), 400, "bad_signature")
	ob, osig := signedEvent(t, "checkout.session.completed", paid, false, c.clk.Now().Add(-time.Hour))
	wantCode(t, c.svc.HandleStripeWebhook(c.ctx, ob, osig), 400, "bad_signature")
	lb, lsig := signedEvent(t, "checkout.session.completed", paid, true, c.clk.Now())
	wantCode(t, c.svc.HandleStripeWebhook(c.ctx, lb, lsig), 400, "live_event")
	_, err = c.svc.StartCheckout(c.ctx, u, CheckoutIn{Kind: "app", App: app.ID, IdempotencyKey: idem("co")})
	wantCode(t, err, 409, "already_owned")

	// a wallet top-up through Checkout: $5 minimum
	_, err = c.svc.StartCheckout(c.ctx, u, CheckoutIn{Kind: "topup", AmountCents: 499, IdempotencyKey: idem("co")})
	wantCode(t, err, 400, "below_minimum")
	tc, err := c.svc.StartCheckout(c.ctx, u, CheckoutIn{Kind: "topup", AmountCents: 2000, IdempotencyKey: idem("co")})
	c.must(err)
	c.must(hook("checkout.session.completed", fs.pay(tc.Session, true)))
	if w, _ := c.svc.Wallet(c.ctx, u.ID); w.BalanceCents != 2000 {
		t.Fatalf("wallet %d", w.BalanceCents)
	}

	// a session whose amount does not match the order is not fulfilled; an owner refunds it
	t2, err := c.svc.StartCheckout(c.ctx, u, CheckoutIn{Kind: "topup", AmountCents: 1500, IdempotencyKey: idem("co")})
	c.must(err)
	fs.mu.Lock()
	fs.sessions[t2.Session].AmountTotal = 100
	fs.mu.Unlock()
	c.must(hook("checkout.session.completed", fs.pay(t2.Session, true)))
	if x, _ := c.svc.CheckoutOf(c.ctx, u, t2.ID); x.State != "needs_refund" {
		t.Fatalf("%+v", x)
	}
	if w, _ := c.svc.Wallet(c.ctx, u.ID); w.BalanceCents != 2000 {
		t.Fatalf("a short payment credited the wallet: %d", w.BalanceCents)
	}

	// a refund made in the Stripe dashboard is mirrored without refunding twice
	c.must(hook("charge.refunded", map[string]interface{}{"payment_intent": paid.PaymentIntent, "amount": 300, "amount_refunded": 300}))
	if c.has(u, fmt.Sprintf("app:%d", app.ID)) {
		t.Fatal("refunded in Stripe but still owned")
	}
	if fs.called("POST /v1/refunds") != 0 {
		t.Fatal("asked Stripe to refund again")
	}

	// the paid review: a credit bought through Checkout, used by a submission
	rc, err := c.svc.StartCheckout(c.ctx, c.lead, CheckoutIn{Kind: "review", IdempotencyKey: idem("co")})
	c.must(err)
	if rc.AmountCents != 1000 {
		t.Fatalf("%+v", rc)
	}
	c.must(hook("checkout.session.completed", fs.pay(rc.Session, true)))
	if n, _ := c.svc.ReviewCredits(c.ctx, rc.Team); n != 1 {
		t.Fatalf("credits %d", n)
	}
	pay := c.svc.cfg.Payments
	ref, err := pay.Authorize(c.ctx, ReviewCharge{Team: rc.Team, Kind: "fast_review", AmountCents: 1000, IdempotencyKey: "fast:1:1"})
	c.must(err)
	if ref2, _ := pay.Authorize(c.ctx, ReviewCharge{Team: rc.Team, Kind: "fast_review", AmountCents: 1000, IdempotencyKey: "fast:1:1"}); ref2 != ref {
		t.Fatalf("replay used a second credit: %q %q", ref, ref2)
	}
	if _, err := pay.Authorize(c.ctx, ReviewCharge{Team: rc.Team, Kind: "fast_review", AmountCents: 1000, IdempotencyKey: "fast:1:2"}); err == nil {
		t.Fatal("a review without a credit was authorized")
	}
	c.must(pay.Release(c.ctx, ref))
	if n, _ := c.svc.ReviewCredits(c.ctx, rc.Team); n != 1 {
		t.Fatal("release did not return the credit")
	}

	// a $50 expedited credit is a separate kind: a $10 credit can never pay for a $50 review and vice versa
	ec, err := c.svc.StartCheckout(c.ctx, c.lead, CheckoutIn{Kind: "expedited_review", IdempotencyKey: idem("ex")})
	c.must(err)
	if ec.AmountCents != 5000 {
		t.Fatalf("%+v", ec)
	}
	c.must(hook("checkout.session.completed", fs.pay(ec.Session, true)))
	// now one unused fast credit and one unused expedited credit: a fast review takes the fast credit
	if _, err := pay.Authorize(c.ctx, ReviewCharge{Team: rc.Team, Kind: "fast_review", AmountCents: 1000, IdempotencyKey: "fast:2:1"}); err != nil {
		t.Fatalf("fast review should use the fast credit: %v", err)
	}
	// only the $50 expedited credit is left: a $10 fast review must not consume it
	if _, err := pay.Authorize(c.ctx, ReviewCharge{Team: rc.Team, Kind: "fast_review", AmountCents: 1000, IdempotencyKey: "fast:2:2"}); err == nil {
		t.Fatal("a fast review consumed a $50 expedited credit")
	}
	// the expedited charge consumes the expedited credit; then nothing is left for another
	if _, err := pay.Authorize(c.ctx, ReviewCharge{Team: rc.Team, Kind: "expedited_review", AmountCents: 5000, IdempotencyKey: "exp:2:1"}); err != nil {
		t.Fatalf("expedited review should use the expedited credit: %v", err)
	}
	if _, err := pay.Authorize(c.ctx, ReviewCharge{Team: rc.Team, Kind: "expedited_review", AmountCents: 5000, IdempotencyKey: "exp:2:2"}); err == nil {
		t.Fatal("an expedited review without a credit was authorized")
	}

	// Connect: onboard the team, Stripe says payouts are on, the owner pays out the team's balance
	link, conn, err := c.svc.ConnectOnboard(c.ctx, c.lead)
	c.must(err)
	if !strings.Contains(link, conn.Account) {
		t.Fatal(link)
	}
	if out, err := c.svc.RunPayouts(c.ctx, c.owner); err != nil || len(out) != 0 {
		t.Fatalf("paid out before onboarding finished: %v %+v", err, out)
	}
	c.must(hook("account.updated", map[string]interface{}{"id": conn.Account, "payouts_enabled": true, "details_submitted": true}))
	// the team earns from a second paid install
	u2 := c.buyer("s2@e.com")
	co2, err := c.svc.StartCheckout(c.ctx, u2, CheckoutIn{Kind: "app", App: app.ID, IdempotencyKey: idem("co")})
	c.must(err)
	c.must(hook("checkout.session.completed", fs.pay(co2.Session, true)))
	before := c.balanced()[fmt.Sprintf("payable:team:%d", app.Team)]
	if before >= 0 {
		t.Fatalf("team owed nothing: %d", before)
	}
	if _, err := c.svc.RunPayouts(c.ctx, c.lead); err == nil {
		t.Fatal("a developer ran payouts")
	}
	out, err := c.svc.RunPayouts(c.ctx, c.owner)
	c.must(err)
	if len(out) != 1 || out[0].State != "paid" || out[0].AmountCents != -before || out[0].Recipient != conn.Account {
		t.Fatalf("%+v", out)
	}
	if c.balanced()[fmt.Sprintf("payable:team:%d", app.Team)] != 0 {
		t.Fatal("the team's balance was not paid out")
	}
	if out, _ := c.svc.RunPayouts(c.ctx, c.owner); len(out) != 0 {
		t.Fatal("paid out twice")
	}
}

func TestCheckoutNeedsStripe(t *testing.T) {
	c := newComEnv(t)
	app := c.live(300)
	_, err := c.svc.StartCheckout(context.Background(), c.buyer("n@e.com"), CheckoutIn{Kind: "app", App: app.ID, IdempotencyKey: idem("co")})
	wantCode(t, err, 501, "checkout_unavailable")
	wantCode(t, c.svc.HandleStripeWebhook(context.Background(), []byte("{}"), "t=1,v1=00"), 501, "checkout_unavailable")
}
