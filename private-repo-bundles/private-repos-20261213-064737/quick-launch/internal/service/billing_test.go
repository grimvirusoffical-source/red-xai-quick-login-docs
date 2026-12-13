package service

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"quicklaunch/internal/engine"
	"strings"
	"testing"
)

func TestCheckoutPageCSPAllowsOnlyStripe(t *testing.T) {
	if !strings.Contains(CheckoutCSP, "script-src 'self' https://js.stripe.com") || !strings.Contains(CheckoutCSP, "frame-ancestors 'none'") || strings.Contains(CheckoutCSP, "unsafe") {
		t.Fatal(CheckoutCSP)
	}
	for _, id := range []string{"cs_live_a1B2", "cs_test_x"} {
		if !sessionRe.MatchString(id) {
			t.Fatal(id)
		}
	}
	for _, id := range []string{"cs_live_../x", "sub_1", "cs_test_a?b"} {
		if sessionRe.MatchString(id) {
			t.Fatal(id)
		}
	}
	_ = httptest.NewRecorder
}

// QL-2: the Subscriptions page takes its prices from /api/billing/offers, not from hardcoded text.
func TestSubscriptionsPagePricesComeFromTheStore(t *testing.T) {
	b, err := webFS.ReadFile("web/app.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, bad := range []string{"$100", "$50", "$10"} {
		if strings.Contains(src, bad) {
			t.Fatalf("app.js still hardcodes %s", bad)
		}
	}
	if !strings.Contains(src, `api("GET", "/api/billing/offers")`) || !strings.Contains(src, "Nothing is on sale right now.") {
		t.Fatal("app.js does not build the buy buttons from the store's offers")
	}
}

// QL-1: checkout.js items() drops what the store has not got on sale (run with node when it is installed).
func TestCheckoutPageDropsUnavailableOffers(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	dir := t.TempDir()
	for _, f := range []string{"checkout.js", "checkout-engine.js"} {
		b, err := webFS.ReadFile("web/" + f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`), 0o600)
	script := `import { items } from "./checkout.js";
const got = items([{ key: "license_mega", amountCents: 10000, period: "year", available: true },
  { key: "review", amountCents: 1000, period: "once", available: false }, { key: 5 }, null, { key: "x", amountCents: 0 }]);
if (got.length !== 1 || got[0].key !== "license_mega" || got[0].amountCents !== 10000) { console.error(JSON.stringify(got)); process.exit(1); }
if (items([{ key: "review", amountCents: 1000, available: false }]).length !== 0) process.exit(2);
console.log("ok");`
	_ = os.WriteFile(filepath.Join(dir, "t.mjs"), []byte(script), 0o600)
	cmd := exec.Command(node, "t.mjs")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

// QA belt and braces: POST /api/billing/checkout asks the store what is on sale and refuses the rest,
// before any session is opened.
func TestCheckoutRefusesOffersNotOnSale(t *testing.T) {
	posted := 0
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/v1/billing/plans" {
			w.Write([]byte(`{"enabled":true,"plans":[{"key":"license_mega","amountCents":10000,"period":"year","available":false}],"products":[{"key":"review","amountCents":1000,"period":"once","available":true}]}`))
			return
		}
		posted++
		w.WriteHeader(500)
	}))
	defer store.Close()
	c := newTC(t)
	c.s.E.Update(func(cf *engine.Config) { cf.Store.URL = store.URL })
	st, _, body := c.do("POST", "/api/billing/checkout", c.s.UIToken, "", map[string]string{"item": "license_mega", "idempotencyKey": "k-12345678"})
	if st != 400 || !strings.Contains(body, "not on sale") || posted != 0 {
		t.Fatalf("unavailable offer: %d %s (store posts %d)", st, body, posted)
	}
	// on sale: it gets past the check (and then needs the signed-in session)
	st, _, body = c.do("POST", "/api/billing/checkout", c.s.UIToken, "", map[string]string{"item": "review", "idempotencyKey": "k-12345678"})
	if strings.Contains(body, "not on sale") || st == 200 {
		t.Fatalf("on-sale offer: %d %s", st, body)
	}
	// the store cannot be asked: refused too
	store.Close()
	if st, _, _ := c.do("POST", "/api/billing/checkout", c.s.UIToken, "", map[string]string{"item": "review", "idempotencyKey": "k-12345678"}); st == 200 {
		t.Fatal("checkout without the store's offers")
	}
}

// The listing page's Quick Post prices come from the store too.
func TestQuickPostPricesComeFromTheStore(t *testing.T) {
	b, _ := webFS.ReadFile("web/app.js")
	src := string(b)
	for _, bad := range []string{"$20/mo", "$30/mo"} {
		if strings.Contains(src, bad) {
			t.Fatalf("app.js still hardcodes %s", bad)
		}
	}
	if !strings.Contains(src, "d && d.quickPost") || !strings.Contains(src, "Quick Post is not on sale right now.") {
		t.Fatal("Quick Post prices are not read from /api/billing/offers")
	}
}
