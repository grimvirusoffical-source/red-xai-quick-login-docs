package devstore

import (
	"context"
	"net/http/httptest"
	"testing"

	"quicklaunch/internal/storeapi"
)

func TestWorldAccounts(t *testing.T) {
	w, err := New(t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	srv := httptest.NewServer(w.Handler)
	defer srv.Close()
	ctx := context.Background()
	toks := []string{w.Owner.Token, w.Regular.Token, w.Mega.Token}
	for _, d := range w.Testers {
		toks = append(toks, d.Token)
	}
	if len(toks) != 6 {
		t.Fatal("want 3 testers")
	}
	for _, tok := range toks {
		cl, _ := storeapi.New(srv.URL, tok, false)
		if _, err := cl.TokenWhoami(ctx); err != nil {
			t.Fatal(err)
		}
	}
	cl, _ := storeapi.New(srv.URL, w.Mega.Token, false)
	e, err := cl.Entitlements(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, x := range e {
		found = found || x.Key == "dev:mega"
	}
	if !found {
		t.Fatalf("mega entitlements %v", e)
	}
}
