package launcher

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"rottenapple"
)

// QA B6: every store request says which launcher version is asking, so the store never hands this launcher
// a package it cannot read (and never hands an older one a dev-hub package).
func TestStoreRequestsSendLauncherVersion(t *testing.T) {
	got := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-RA-Launcher")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"docs":[]}`))
	}))
	defer srv.Close()
	c := &StoreClient{Base: srv.URL}
	_, _ = c.Legal(context.Background())
	if got == "" || got != rottenapple.Version() {
		t.Fatalf("X-RA-Launcher %q, want %q", got, rottenapple.Version())
	}
}
