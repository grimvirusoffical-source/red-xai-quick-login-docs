package launcher

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// The listing cache is per computer; the age rules are per account. A restricted listing fetched for a
// signed-in adult must not be handed to a visitor who is not signed in, and a hidden app says why it may be missing.
func TestRestrictedListingsAreNotServedFromCacheWithoutSignIn(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(404)
			w.Write([]byte(`{"error":"not_found","message":"not found"}`))
			return
		}
		w.Write([]byte(`{"id":7,"appId":"com.acme.nightrot","name":"Night Rot","ageRating":"18+","version":"1.0.0","priceCents":0}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	adult := &StoreClient{Base: srv.URL, CacheDir: dir, Token: "ra_sess_adult"}
	if _, _, err := adult.Listing(context.Background(), "com.acme.nightrot"); err != nil {
		t.Fatal(err)
	}
	anon := &StoreClient{Base: srv.URL, CacheDir: dir}
	_, _, err := anon.Listing(context.Background(), "com.acme.nightrot")
	var se *StoreError
	if !errors.As(err, &se) || se.Status != 404 || !strings.Contains(se.Msg, "age group") {
		t.Fatalf("an anonymous visitor got the cached 18+ listing, or a bad message: %v", err)
	}
	if atomic.LoadInt32(&hits) != 2 {
		t.Fatalf("the cache answered for the anonymous visitor (%d requests)", hits)
	}
}
