package racore

import (
	"crypto/ed25519"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"rottenapple/payments"
	"rottenapple/rarxai"
)

// Core Purchases: subscription products renew and end, receipts verify (offline and online with refund
// state), the events feed and the signed webhook report purchases, refunds, renewals and expiry, and paid
// installs are listed in the status ticket and the account's license ticket.
func TestCorePurchasesAndLicenses(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	c := newComEnv(t, func(cfg *Config) { cfg.StoreKey = priv; cfg.WebhookAllowInsecure = true })
	app := c.live(300)

	// webhook receiver
	var mu sync.Mutex
	var got []string
	var secret string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		ts := strings.TrimPrefix(strings.SplitN(r.Header.Get("RA-Signature"), ",", 2)[0], "t=")
		mu.Lock()
		defer mu.Unlock()
		want := SignWebhookBody(secret, b, time.Unix(atoiT(t, ts), 0))
		if r.Header.Get("RA-Signature") != want {
			t.Errorf("bad webhook signature")
		}
		got = append(got, string(b))
	}))
	defer srv.Close()
	sec, err := c.svc.SetPurchaseWebhook(c.ctx, c.lead, app.ID, srv.URL)
	c.must(err)
	mu.Lock()
	secret = sec
	mu.Unlock()
	if _, err := c.svc.SetPurchaseWebhook(c.ctx, c.buyer("x@e.com"), app.ID, srv.URL); err == nil {
		t.Fatal("outsider set the webhook")
	}
	if err := checkWebhookURL("http://10.0.0.1/x", false); err == nil {
		t.Fatal("private http webhook accepted")
	}

	// a subscription product
	_, err = c.svc.SetProduct(c.ctx, c.lead, app.ID, ProductInput{Key: "pro.monthly", Name: "Pro", Kind: ProdSubscription, PriceCents: 499, Active: true})
	wantCode(t, err, 400, "bad_period")
	c.must2(c.svc.SetProduct(c.ctx, c.lead, app.ID, ProductInput{Key: "pro.monthly", Name: "Pro", Kind: ProdSubscription, Period: "month", PriceCents: 499, Active: true}))

	u := c.buyer("p@e.com")
	o, err := c.svc.PurchaseProduct(c.ctx, u, app.ID, "pro.monthly", payments.TokOK, idem("sub"))
	c.must(err)
	if !c.has(u, "iap:"+itoa(app.ID)+":pro.monthly") {
		t.Fatal("subscription did not grant")
	}
	_, err = c.svc.PurchaseProduct(c.ctx, u, app.ID, "pro.monthly", payments.TokOK, idem("sub"))
	wantCode(t, err, 409, "already_owned")

	// receipt: offline and online
	sig, err := c.svc.PurchaseReceiptFor(c.ctx, o)
	c.must(err)
	r, err := rarxai.VerifyPurchase([]ed25519.PublicKey{pub}, sig)
	c.must(err)
	if r.AppID != app.AppID || r.Kind != ProdSubscription || r.ExpiresMs == 0 || !strings.HasPrefix(r.User, "u_") || r.User == itoa(u.ID) {
		t.Fatalf("%+v", r)
	}
	chk, err := c.svc.VerifyPurchaseForDev(c.ctx, c.lead, sig)
	c.must(err)
	if !chk.Valid || !chk.Active {
		t.Fatalf("%+v", chk)
	}
	if _, err := c.svc.VerifyPurchaseForDev(c.ctx, c.buyer("y@e.com"), sig); err == nil {
		t.Fatal("outsider verified a receipt for an app it does not own")
	}

	// renewal after a month, then cancel: ends at period end
	c.clk.Advance(32 * 24 * time.Hour)
	n, _, err := c.svc.RenewIAPSubs(c.ctx)
	c.must(err)
	if n != 1 || !c.has(u, "iap:"+itoa(app.ID)+":pro.monthly") {
		t.Fatalf("renewed %d", n)
	}
	_, err = c.svc.CancelIAPSub(c.ctx, u, app.ID, "pro.monthly", true)
	c.must(err)
	c.clk.Advance(32 * 24 * time.Hour)
	_, ended, err := c.svc.RenewIAPSubs(c.ctx)
	c.must(err)
	if ended != 1 || c.has(u, "iap:"+itoa(app.ID)+":pro.monthly") {
		t.Fatalf("ended %d", ended)
	}

	// refund of the first order: online check says refunded / inactive
	_, err = c.svc.RefundOrder(c.ctx, c.owner, o.ID, "test")
	c.must(err)
	chk, err = c.svc.VerifyPurchaseForDev(c.ctx, c.lead, sig)
	c.must(err)
	if chk.State != OrderRefunded || chk.Active {
		t.Fatalf("%+v", chk)
	}

	evs, err := c.svc.PurchaseEvents(c.ctx, c.lead, app.ID, 0, 0)
	c.must(err)
	var types []string
	for _, e := range evs {
		types = append(types, e.Type)
		if e.User != r.User {
			t.Fatalf("pseudonym changed: %+v", e)
		}
	}
	if strings.Join(types, ",") != "purchased,renewed,cancelled,expired,refunded" {
		t.Fatalf("%v", types)
	}
	if sent, err := c.svc.DeliverPurchaseWebhooks(c.ctx); err != nil || sent != 5 {
		t.Fatalf("delivered %d %v", sent, err)
	}
	if sent, _ := c.svc.DeliverPurchaseWebhooks(c.ctx); sent != 0 {
		t.Fatal("redelivered")
	}
	mu.Lock()
	if len(got) != 5 || !strings.Contains(got[4], `"refunded"`) {
		t.Fatalf("%v", got)
	}
	mu.Unlock()

	// paid installs: the status ticket lists the paid app, the buyer's license ticket lists it
	st, err := c.svc.StatusTicket(c.ctx)
	c.must(err)
	stt, err := rarxai.VerifyStatus([]ed25519.PublicKey{pub}, st)
	c.must(err)
	if !stt.IsPaid(app.AppID) {
		t.Fatalf("paid app missing from the status ticket: %+v", stt.PaidApps)
	}
	b := c.buyer("b@e.com")
	lt0, err := c.svc.LicenseTicketFor(c.ctx, b)
	c.must(err)
	l0, _ := rarxai.VerifyLicense([]ed25519.PublicKey{pub}, lt0)
	if l0.Has(app.AppID) {
		t.Fatal("license before buying")
	}
	_, _, err = c.svc.PurchaseApp(c.ctx, b, app.ID, payments.TokOK, idem("app"))
	c.must(err)
	lt, err := c.svc.LicenseTicketFor(c.ctx, b)
	c.must(err)
	l, err := rarxai.VerifyLicense([]ed25519.PublicKey{pub}, lt)
	c.must(err)
	if !l.Has(app.AppID) || !l.Valid(c.clk.Now().UnixMilli()) {
		t.Fatalf("%+v", l)
	}
	c.balanced()
}

func atoiT(t *testing.T, s string) int64 {
	var n int64
	for _, ch := range s {
		if ch < '0' || ch > '9' {
			t.Fatalf("bad number %q", s)
		}
		n = n*10 + int64(ch-'0')
	}
	return n
}
