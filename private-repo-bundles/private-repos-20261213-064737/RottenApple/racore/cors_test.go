package racore

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// QuickLaunch request 3: the extension may read developer routes cross-origin, nothing else may.
func TestCORSForTheExtension(t *testing.T) {
	const ext = "chrome-extension://abcdefghijklmnopabcdefghijklmnop"
	e := newEnv(t, func(c *Config) { c.ExtensionOrigins = []string{ext} })
	h := e.svc.Handler()
	do := func(method, path, origin, reqMethod string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Origin", origin)
		if reqMethod != "" {
			r.Header.Set("Access-Control-Request-Method", reqMethod)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := do("OPTIONS", "/v1/dev/apps", ext, "GET"); w.Code != 204 || w.Header().Get("Access-Control-Allow-Origin") != ext || w.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatalf("preflight %d %v", w.Code, w.Header())
	}
	if w := do("GET", "/v1/dev/apps", ext, ""); w.Header().Get("Access-Control-Allow-Origin") != ext {
		t.Fatalf("GET %d %v", w.Code, w.Header())
	}
	for _, c := range []struct{ method, path, origin, req string }{
		{"OPTIONS", "/v1/dev/apps", ext, "POST"},                       // writes are not opened
		{"OPTIONS", "/v1/dev/apps", "https://evil.example", "GET"},     // web pages are not
		{"OPTIONS", "/v1/dev/apps", "chrome-extension://other", "GET"}, // other extensions are not
		{"OPTIONS", "/v1/login", ext, "GET"},                           // nor other routes
	} {
		if w := do(c.method, c.path, c.origin, c.req); w.Header().Get("Access-Control-Allow-Origin") != "" || w.Code == http.StatusNoContent {
			t.Errorf("%+v opened: %d", c, w.Code)
		}
	}
	if w := do("GET", "/v1/dev/apps", "https://evil.example", ""); w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("page origin allowed")
	}
}
