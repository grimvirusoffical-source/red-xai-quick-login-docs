package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The favicon, touch icon and PWA manifest are served, and the manifest is allowed by the CSP.
func TestIconsAndManifestServed(t *testing.T) {
	srv := httptest.NewServer(Handler())
	defer srv.Close()
	for path, ct := range map[string]string{"/icons/rotten-apple-32.png": "image/png", "/icons/rotten-apple-512.png": "image/png", "/manifest.webmanifest": ""} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 || (ct != "" && resp.Header.Get("Content-Type") != ct) {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "manifest-src 'self'") {
			t.Fatal("manifest not allowed by the CSP")
		}
	}
}

func TestCheckoutPageCSP(t *testing.T) {
	for _, p := range []string{"/billing/checkout?plan=spore", "/billing/return?session_id=cs_test_1"} {
		rr := httptest.NewRecorder()
		Handler().ServeHTTP(rr, httptest.NewRequest("GET", p, nil))
		csp := rr.Header().Get("Content-Security-Policy")
		if rr.Code != 200 && rr.Code != 301 || !strings.Contains(csp, "https://js.stripe.com") || !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Fatalf("%s: %d %q", p, rr.Code, csp)
		}
	}
	rr := httptest.NewRecorder()
	Handler().ServeHTTP(rr, httptest.NewRequest("GET", "/", nil))
	if strings.Contains(rr.Header().Get("Content-Security-Policy"), "stripe") {
		t.Fatal("the store page allows Stripe scripts")
	}
}
