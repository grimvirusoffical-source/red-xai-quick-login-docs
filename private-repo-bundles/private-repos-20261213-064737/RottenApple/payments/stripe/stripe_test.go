package stripe

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"rottenapple/payments"
	"rottenapple/payments/paymentstest"
)

func TestKeysAreCheckedAndNeverEchoed(t *testing.T) {
	if _, err := New("sk_live_abc", false); err == nil {
		t.Fatal("a live key was accepted")
	}
	if _, err := New("pk_test_abc", false); err == nil {
		t.Fatal("a publishable key was accepted")
	}
	if _, err := New("sk_test_abc", false); err != nil {
		t.Fatal(err)
	}
	msg := redact("bad key sk_test_51Habcdef and whsec_XYZ123 and sk_live_q")
	if strings.Contains(msg, "51Habcdef") || strings.Contains(msg, "XYZ123") || strings.Contains(msg, "sk_live_q") {
		t.Fatal(msg)
	}
}

// fake is a tiny Stripe stand-in that records requests and answers by payment method.
type fake struct {
	mu   sync.Mutex
	reqs []*http.Request
	form []url.Values
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	v, _ := url.ParseQuery(string(b))
	f.mu.Lock()
	f.reqs = append(f.reqs, r)
	f.form = append(f.form, v)
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.Header.Get("Authorization") != "Bearer sk_test_fake" {
		w.WriteHeader(401)
		io.WriteString(w, `{"error":{"type":"invalid_request_error","message":"Invalid API Key provided: sk_test_fake"}}`)
		return
	}
	switch {
	case r.URL.Path == "/v1/payment_intents":
		switch v.Get("payment_method") {
		case "pm_card_visa":
			st := "succeeded"
			if v.Get("capture_method") == "manual" {
				st = "requires_capture"
			}
			io.WriteString(w, `{"id":"pi_1","status":"`+st+`","amount":`+v.Get("amount")+`,"currency":"usd"}`)
		case "pm_usBankAccount_success":
			io.WriteString(w, `{"id":"pi_2","status":"processing","amount":500,"currency":"usd"}`)
		case "pm_card_threeDSecureRequired":
			io.WriteString(w, `{"id":"pi_3","status":"requires_action","amount":500,"currency":"usd"}`)
		case "pm_card_chargeDeclined":
			w.WriteHeader(402)
			io.WriteString(w, `{"error":{"type":"card_error","code":"card_declined","decline_code":"generic_decline","message":"Your card was declined."}}`)
		case "pm_outage":
			w.WriteHeader(500)
			io.WriteString(w, `{"error":{"type":"api_error","message":"boom"}}`)
		case "pm_reuse":
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"type":"idempotency_error","message":"Keys for idempotent requests can only be used with the same parameters"}}`)
		}
	case r.URL.Path == "/v1/refunds":
		io.WriteString(w, `{"id":"re_1","amount":500,"payment_intent":"pi_1"}`)
	case r.URL.Path == "/v1/transfers":
		io.WriteString(w, `{"id":"tr_1"}`)
	default:
		w.WriteHeader(404)
		io.WriteString(w, `{"error":{"type":"invalid_request_error","code":"resource_missing","message":"No such thing"}}`)
	}
}

func TestProviderMapsStripeOutcomes(t *testing.T) {
	f := &fake{}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c, _ := New("sk_test_fake", false)
	c.Base = srv.URL
	p := &Provider{C: c}
	ctx := context.Background()
	req := func(pm string) payments.Request {
		return payments.Request{IdempotencyKey: "k-" + pm, AmountCents: 500, Method: payments.Method(pm), Metadata: map[string]string{"order": "7"}}
	}
	ch, err := p.Charge(ctx, req("pm_card_visa"))
	if err != nil || ch.ID != "pi_1" || ch.Pending {
		t.Fatalf("%+v %v", ch, err)
	}
	last := f.reqs[len(f.reqs)-1]
	if last.Header.Get("Idempotency-Key") != "k-pm_card_visa" || last.Header.Get("Stripe-Version") != APIVersion || f.form[len(f.form)-1].Get("metadata[order]") != "7" {
		t.Fatal("idempotency key, version or metadata not sent")
	}
	if ch, err := p.Charge(ctx, req("pm_usBankAccount_success")); err != nil || !ch.Pending {
		t.Fatalf("ACH must be pending: %+v %v", ch, err)
	}
	if _, err := p.Charge(ctx, req("pm_card_threeDSecureRequired")); !errors.Is(err, ErrRequiresAction) || !errors.Is(err, payments.ErrDeclined) {
		t.Fatalf("3DS: %v", err)
	}
	for pm, want := range map[string]error{"pm_card_chargeDeclined": payments.ErrDeclined, "pm_outage": payments.ErrUnavailable, "pm_reuse": payments.ErrIdempotencyMismatch} {
		if _, err := p.Charge(ctx, req(pm)); !errors.Is(err, want) {
			t.Errorf("%s: %v", pm, err)
		}
	}
	if a, err := p.Authorize(ctx, req("pm_card_visa")); err != nil || a.ID != "pi_1" || f.form[len(f.form)-1].Get("capture_method") != "manual" {
		t.Fatalf("%+v %v", a, err)
	}
	if _, err := p.Capture(ctx, "pi_missing", 0); !errors.Is(err, payments.ErrNotFound) {
		t.Fatal(err)
	}
	if r, err := p.Refund(ctx, "pi_1", 0, "rf-1"); err != nil || r.ID != "re_1" {
		t.Fatal(err)
	}
	if _, err := p.Payout(ctx, "bank-123", 100, "usd", "po-1"); !errors.Is(err, payments.ErrNotFound) {
		t.Fatal("a non-Connect recipient was accepted")
	}
	if po, err := p.Payout(ctx, "acct_123", 100, "usd", "po-2"); err != nil || po.ID != "tr_1" || f.form[len(f.form)-1].Get("destination") != "acct_123" {
		t.Fatal(err)
	}
	if _, err := p.Charge(ctx, payments.Request{AmountCents: 1, Method: "pm_card_visa"}); err == nil {
		t.Fatal("a charge without an idempotency key was sent")
	}
	// a wrong key: the error says not configured and never carries the key
	c2, _ := New("sk_test_other", false)
	c2.Base = srv.URL
	_, err = (&Provider{C: c2}).Charge(ctx, req("pm_card_visa"))
	if !errors.Is(err, payments.ErrNotConfigured) || strings.Contains(err.Error(), "sk_test_") {
		t.Fatalf("%v", err)
	}
}

func TestWebhookSignatures(t *testing.T) {
	body := []byte(`{"id":"evt_1","type":"checkout.session.completed","created":1,"data":{"object":{"id":"cs_1","payment_status":"paid","client_reference_id":"42"}}}`)
	now := time.Unix(1_800_000_000, 0)
	h := SignWebhook(body, "whsec_a", now)
	ev, err := VerifyWebhook(body, h, "whsec_a", 0, now.Add(time.Minute))
	if err != nil || ev.ID != "evt_1" || ev.Type != "checkout.session.completed" {
		t.Fatalf("%+v %v", ev, err)
	}
	if _, err := VerifyWebhook(append([]byte{}, append(body[:len(body)-1], ' ', '}')...), h, "whsec_a", 0, now); !errors.Is(err, ErrBadSignature) {
		t.Fatal("tampered body accepted")
	}
	if _, err := VerifyWebhook(body, h, "whsec_b", 0, now); !errors.Is(err, ErrBadSignature) {
		t.Fatal("wrong secret accepted")
	}
	if _, err := VerifyWebhook(body, h, "whsec_a", 0, now.Add(10*time.Minute)); !errors.Is(err, ErrTooOld) {
		t.Fatal("replayed old event accepted")
	}
	if _, err := VerifyWebhook(body, "v1=abc", "whsec_a", 0, now); !errors.Is(err, ErrNoSignature) {
		t.Fatal("no timestamp accepted")
	}
	// rotation: two v1 signatures, one matches
	h2 := SignWebhook(body, "whsec_old", now)
	both := h + ",v1=" + strings.SplitN(h2, "v1=", 2)[1]
	if _, err := VerifyWebhook(body, both, "whsec_old", 0, now); err != nil {
		t.Fatal(err)
	}
}

func TestCheckoutFormRules(t *testing.T) {
	base := CheckoutRequest{IdempotencyKey: "co-1", Mode: "payment", SuccessURL: "https://x/ok", CancelURL: "https://x/no",
		Lines: []LineItem{{Name: "Star Drift", AmountCents: 499}}, Methods: MethodsAll, Metadata: map[string]string{"order": "9"},
		Destination: "acct_dev", ApplicationFee: 150}
	f, err := base.form()
	if err != nil {
		t.Fatal(err)
	}
	v := f.v
	if v.Get("payment_intent_data[transfer_data][destination]") != "acct_dev" || v.Get("payment_intent_data[application_fee_amount]") != "150" ||
		v.Get("payment_method_options[us_bank_account][financial_connections][permissions][0]") != "payment_method" || v.Get("allowed_payment_method_types[2]") != "paypal" {
		t.Fatal(v.Encode())
	}
	bad := base
	bad.Lines = []LineItem{{Name: "x", AmountCents: 100, Interval: "month"}}
	if _, err := bad.form(); err == nil {
		t.Fatal("a recurring line in payment mode was accepted")
	}
	bad = base
	bad.IdempotencyKey = ""
	if _, err := bad.form(); err == nil {
		t.Fatal("no idempotency key accepted")
	}
}

// mockBase returns stripe-mock's URL (STRIPE_MOCK_URL or localhost:12111) or "" if it is not running.
func mockBase() string {
	u := os.Getenv("STRIPE_MOCK_URL")
	if u == "" {
		u = "http://localhost:12111"
	}
	pu, err := url.Parse(u)
	if err != nil {
		return ""
	}
	c, err := net.DialTimeout("tcp", pu.Host, 300*time.Millisecond)
	if err != nil {
		return ""
	}
	c.Close()
	return u
}

// Every request shape the adapter sends is accepted by stripe-mock (which validates against Stripe's
// OpenAPI spec). stripe-mock does not simulate outcomes, so only "no 400/404" is checked here.
func TestRequestShapesAgainstStripeMock(t *testing.T) {
	base := mockBase()
	if base == "" {
		t.Skip("stripe-mock is not running (go install github.com/stripe/stripe-mock@latest; stripe-mock -http-port 12111)")
	}
	c, _ := New("sk_test_mock", false)
	c.Base = base
	ctx := context.Background()
	shape := func(what string, err error) {
		var se *Error
		if errors.As(err, &se) {
			t.Errorf("%s: stripe-mock refused the request: %v (param %s)", what, se, se.Param)
		}
	}
	p := &Provider{C: c, PaymentMethodTypes: []string{"card", "us_bank_account"}}
	_, err := p.Charge(ctx, payments.Request{IdempotencyKey: "m1", AmountCents: 500, Method: "pm_card_visa", Description: "x", Metadata: map[string]string{"order": "1"}})
	shape("payment intent", err)
	_, err = p.Authorize(ctx, payments.Request{IdempotencyKey: "m2", AmountCents: 500, Method: "pm_card_visa"})
	shape("authorize", err)
	_, err = p.Capture(ctx, "pi_123", 300)
	shape("capture", err)
	shape("void", p.Void(ctx, "pi_123"))
	_, err = p.Refund(ctx, "pi_123", 100, "m3")
	shape("refund", err)
	_, err = p.Payout(ctx, "acct_123", 100, "usd", "m4")
	shape("transfer", err)
	for i, r := range []CheckoutRequest{
		{IdempotencyKey: "m5", Mode: "payment", SuccessURL: "https://x/ok", CancelURL: "https://x/no", Lines: []LineItem{{Name: "App", AmountCents: 499}},
			Methods: MethodsAll, Metadata: map[string]string{"order": "5"}, Destination: "acct_123", ApplicationFee: 100, CustomerEmail: "a@example.com"},
		{IdempotencyKey: "m6", Mode: "subscription", SuccessURL: "https://x/ok", CancelURL: "https://x/no", Lines: []LineItem{{Name: "Get It All", AmountCents: 999, Interval: "month"}},
			Methods: MethodsNoACH, Metadata: map[string]string{"plan": "getitall"}, Customer: "cus_123"},
		{IdempotencyKey: "m7", Mode: "setup", SuccessURL: "https://x/ok", CancelURL: "https://x/no", Methods: []string{"card", "us_bank_account"}, Customer: "cus_123"},
	} {
		_, err := c.CreateCheckout(ctx, r)
		shape("checkout "+r.Mode+string(rune('0'+i)), err)
	}
	_, err = c.CreateCustomer(ctx, "acct-1", "a@example.com", "m8")
	shape("customer", err)
	_, err = c.CancelAtPeriodEnd(ctx, "sub_123", true, "m9")
	shape("cancel subscription", err)
	_, err = c.BillingPortal(ctx, "cus_123", "https://x/back", "m10")
	shape("portal", err)
	_, err = c.CreateExpressAccount(ctx, "team-1", "dev@example.com", "m11")
	shape("express account", err)
	_, err = c.OnboardingLink(ctx, "acct_123", "https://x/r", "https://x/back", "m12")
	shape("account link", err)
	_, err = c.GetPaymentMethod(ctx, "pm_123")
	shape("payment method", err)
}

// With a Stripe TEST key in the environment, run the conformance suite against test mode.
func TestConformanceInStripeTestMode(t *testing.T) {
	c, ok, err := FromEnv()
	if !ok {
		t.Skipf("no Stripe test key (STRIPE_SECRET_KEY): %v", err)
	}
	p := &Provider{C: c}
	for _, f := range paymentstest.Check(p, paymentstest.Tokens{OK: "pm_card_visa", Declined: "pm_card_chargeDeclined"}) {
		if strings.Contains(f, "ayout") { // Stripe payouts need a real connected account id
			t.Log("skipped:", f)
			continue
		}
		t.Error(f)
	}
}
