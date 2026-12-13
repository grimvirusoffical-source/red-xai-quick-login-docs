package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A fake store: the plans list is public; checkout and status need the session (ra_sess_).
func TestBillingAgainstFakeStore(t *testing.T) {
	var got map[string]interface{}
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/billing/plans":
			w.Write([]byte(`{"enabled":true,"publishableKey":"pk_test_x","plans":[{"key":"license_mega","amountCents":10000,"period":"year"}],"products":[{"key":"review","amountCents":1000,"period":"once"}]}`))
		case r.Header.Get("Authorization") != "Bearer ra_sess_abc":
			w.WriteHeader(401)
			w.Write([]byte(`{"error":"unauthorized"}`))
		case r.Method == "POST":
			gotPath = r.URL.Path
			json.NewDecoder(r.Body).Decode(&got)
			w.Write([]byte(`{"session":"cs_test_1","clientSecret":"cs_test_1_secret","publishableKey":"pk_test_x"}`))
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/billing/checkout/"):
			w.Write([]byte(`{"session":"cs_test_1","status":"complete","payment":"paid","active":true}`))
		}
	}))
	defer srv.Close()
	e, err := Open(Options{Home: t.TempDir(), SecretBackend: "file"})
	if err != nil {
		t.Fatal(err)
	}
	e.Update(func(c *Config) { c.Store.URL = srv.URL })
	ctx := context.Background()
	if _, err := e.BillingCheckout(ctx, "license_mega", "k-12345678", 47821); err == nil {
		t.Fatal("checkout without a store session")
	}
	if err := e.setSecret(SecSession, "ra_sess_abc", "Rotten Apple"); err != nil {
		t.Fatal(err)
	}
	cfg, err := e.BillingOffers(ctx)
	if err != nil || cfg["publishableKey"] != "pk_test_x" {
		t.Fatal(cfg, err)
	}
	out, err := e.BillingCheckout(ctx, "license_mega", "k-12345678", 47821)
	if err != nil || out["clientSecret"] != "cs_test_1_secret" || gotPath != "/v1/billing/checkout" || got["plan"] != "license_mega" ||
		got["returnTo"] != "quicklaunch" || got["returnPort"].(float64) != 47821 {
		t.Fatal(out, err, gotPath, got)
	}
	if _, err := e.BillingCheckout(ctx, "review", "k-22345678", 47821); err != nil || gotPath != "/v1/billing/product-checkout" || got["product"] != "review" {
		t.Fatal(err, gotPath, got)
	}
	st, err := e.BillingStatus(ctx, "cs_test_1")
	if err != nil || st["active"] != true {
		t.Fatal(st, err)
	}
}

func TestOffersFromFiltersAndNeverPanics(t *testing.T) {
	var cfg map[string]interface{}
	raw := `{"plans":[
	  {"key":"license_mega","amountCents":10000,"period":"year","available":true},
	  {"key":"spore","amountCents":500,"available":true},
	  {"key":7,"amountCents":1},
	  "not an object", null,
	  {"amountCents":100,"available":true},
	  {"key":"license_mega","amountCents":1,"available":true}
	],"products":[
	  {"key":"review","amountCents":1000,"period":"once","available":false}
	]}`
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	got := OffersFrom(cfg)
	if len(got) != 1 || got[0]["key"] != "license_mega" || got[0]["amountCents"] != float64(10000) {
		t.Fatalf("got %v", got) // review is not on sale, spore is not ours, malformed and duplicates are skipped
	}
	for _, bad := range []string{`{}`, `{"plans":"x","products":5}`, `{"plans":[{"key":"review","available":"yes","amountCents":1000}]}`,
		`{"products":[{"key":"review","available":true,"amountCents":"50"}]}`, `{"products":[{"key":"review","available":true,"amountCents":49.5}]}`,
		`{"products":[{"key":"review","available":true,"amountCents":-1000}]}`} {
		var c map[string]interface{}
		_ = json.Unmarshal([]byte(bad), &c)
		if got := OffersFrom(c); len(got) != 0 {
			t.Fatalf("%s gave %v", bad, got)
		}
	}
	if got := OffersFrom(nil); got == nil || len(got) != 0 {
		t.Fatal("nil config must give an empty (non-null) list")
	}
}

func TestOnSaleAndQuickPostPrices(t *testing.T) {
	cfg := map[string]interface{}{}
	json.Unmarshal([]byte(`{"plans":[{"key":"license_mega","amountCents":10000,"available":false},{"key":"qp_silver","amountCents":2000,"period":"month","available":true},{"key":"qp_gold","amountCents":3000,"period":"month","available":false}],"products":[{"key":"review","amountCents":1000,"available":true}]}`), &cfg)
	if OnSale(cfg, "license_mega") || !OnSale(cfg, "review") || OnSale(cfg, "qp_silver") || OnSale(cfg, "nope") || OnSale(nil, "review") {
		t.Fatal("OnSale")
	}
	qp := PickOffers(cfg, QuickPostPlans)
	if len(qp) != 1 || qp[0]["key"] != "qp_silver" {
		t.Fatalf("quick post %v", qp)
	}
}
