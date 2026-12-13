package launcher

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"rottenapple"
	"rottenapple/racore"
)

// The store-backed in-app services against the real demo store: license, listing, updates, restore and
// Core Players answer from the signed-in account; pay.purchase is refused without a purchase sheet and
// goes to the store with one.
func TestSDKHooksAgainstDemoStore(t *testing.T) {
	w, err := racore.NewDemo(t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	srv := httptest.NewServer(w.Svc.Handler())
	defer srv.Close()
	tok := demoSession(t, srv.URL, w.Emails.User, w.Password)
	l := &Launcher{Dir: t.TempDir(), Roots: w.Roots, StoreKeys: []ed25519.PublicKey{w.StorePub}, OS: "macos", Arch: "arm64", OSVersion: "14.0", Version: rottenapple.Version()}
	sc := &StoreClient{Base: srv.URL, CacheDir: t.TempDir(), Token: tok}
	f := &Flow{L: l, KnownStores: []string{srv.URL}, Stores: func(string) (*StoreClient, error) { return sc, nil },
		Confirm: func(ConfirmRequest) bool { return true }, Pay: func(ConfirmRequest) string { return "tok_ok" }}
	link := "rottenapple://install?app=com.acme.quietnotes&store=" + strings.ReplaceAll(strings.ReplaceAll(srv.URL, ":", "%3A"), "/", "%2F")
	if _, err := f.InstallFromLink(context.Background(), link); err != nil {
		t.Fatal(err)
	}
	h := NewHost(l, &SettingsStore{Dir: l.Dir + "/settings"})
	signedIn := true
	SDKHooks(h, f, func() *StoreClient {
		if !signedIn {
			return nil
		}
		return sc
	}, nil)
	ctx := context.Background()
	const app = "com.acme.quietnotes"
	if owned, err := h.License(ctx, app); err != nil || !owned {
		t.Fatalf("license: %v %v", owned, err)
	}
	if lst, err := h.Listing(ctx, app); err != nil || lst.AppID != app {
		t.Fatalf("listing: %+v %v", lst, err)
	}
	if u, err := h.Updates(ctx, app); err != nil || u.Newer {
		t.Fatalf("updates: %+v %v", u, err)
	}
	if _, err := h.Restore(ctx, app); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if p, err := h.CorePlayer(ctx); err != nil || !p.Available {
		t.Fatalf("core players: %+v %v", p, err)
	}
	// R25 game data against the store: achievements, a board, a versioned cloud save
	raw := func(v string) json.RawMessage { return json.RawMessage(v) }
	if res, err := h.Game(ctx, app, "coreplayers.achievements", raw(`{"unlock":"first_note"}`)); err != nil || !strings.Contains(mustJSON(res), `"new":true`) {
		t.Fatalf("achievement: %v %v", res, err)
	}
	if res, err := h.Game(ctx, app, "coreplayers.leaderboard", raw(`{"board":"words","score":42}`)); err != nil || !strings.Contains(mustJSON(res), `"best":42`) {
		t.Fatalf("score: %v %v", res, err)
	}
	if _, err := h.Game(ctx, app, "coreplayers.leaderboard", raw(`{"board":"words"}`)); err != nil {
		t.Fatalf("board: %v", err)
	}
	if res, err := h.Game(ctx, app, "coreplayers.cloudsave", raw(`{"slot":"main","data":"aGk=","ifVersion":0}`)); err != nil || !strings.Contains(mustJSON(res), `"version":1`) {
		t.Fatalf("save: %v %v", res, err)
	}
	if _, err := h.Game(ctx, app, "coreplayers.cloudsave", raw(`{"slot":"main","data":"aGk=","ifVersion":0}`)); err == nil {
		t.Fatal("a stale save was accepted")
	}
	if res, err := h.Game(ctx, app, "coreplayers.cloudsave", raw(`{"slot":"main"}`)); err != nil || !strings.Contains(mustJSON(res), `"data":"aGk="`) {
		t.Fatalf("load: %v %v", res, err)
	}
	if _, err := h.Purchase(ctx, app, "coins.100"); !errors.Is(err, ErrNoPurchaseSheet) {
		t.Fatalf("purchase without a sheet: %v", err)
	}
	// with a sheet the purchase reaches the store (the demo listing has no such product: a store refusal)
	SDKHooks(h, f, func() *StoreClient { return sc }, func(string, string) (string, bool) { return "tok_ok", true })
	if _, err := h.Purchase(ctx, app, "coins.100"); err == nil || errors.Is(err, ErrNoPurchaseSheet) {
		t.Fatalf("purchase of an unknown product: %v", err)
	}
	signedIn = false
	SDKHooks(h, f, func() *StoreClient {
		if !signedIn {
			return nil
		}
		return sc
	}, nil)
	if _, err := h.License(ctx, app); err == nil {
		t.Fatal("license answered while signed out")
	}
}

// Over the socket: pay.* and coreplayers.profile need their service, a valid product key, and a store.
func TestPayAndCorePlayersOverTheSocket(t *testing.T) {
	h, _, c := hostFixture(t, "corepay", "coreplayers")
	if _, code := c.call("pay.purchase", map[string]string{"product": "Bad Key!"}); code != errParams {
		t.Fatalf("bad key: %d", code)
	}
	if _, code := c.call("pay.purchase", map[string]string{"product": "coins.100"}); code != errNotAvail {
		t.Fatalf("no store: %d", code)
	}
	h.Purchase = func(_ context.Context, app, product string) (*PurchaseResult, error) {
		return &PurchaseResult{Product: product, Status: "paid", Order: 7}, nil
	}
	h.CorePlayer = func(context.Context) (*CorePlayer, error) {
		return &CorePlayer{Handle: "drifter", Avatar: "a1", Available: true}, nil
	}
	if res, code := c.call("pay.purchase", map[string]string{"product": "coins.100"}); code != 0 || !strings.Contains(mustJSON(res), `"order":7`) {
		t.Fatalf("%v %d", res, code)
	}
	if res, code := c.call("coreplayers.profile", nil); code != 0 || !strings.Contains(mustJSON(res), `"handle":"drifter"`) {
		t.Fatalf("%v %d", res, code)
	}
	if _, code := c.call("coreplayers.friends", nil); code != errNotImpl {
		t.Fatalf("leaderboard: %d", code)
	}
}
