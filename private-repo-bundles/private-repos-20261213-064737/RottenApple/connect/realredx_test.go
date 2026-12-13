package connect

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"rottenapple/internal/redxtest"
)

// The store's own database connection (provider "rottenapple") against a real RedX 0.4.3+ redxd: the
// test plays the owner (start and approve with the admin key); the Manager exchanges the code and, on
// Disconnect, revokes the key at RedX. Needs RA_REDX_BIN (a release-built RedX); otherwise it skips.
func TestStoreConnectionAgainstRealRedX(t *testing.T) {
	rx := redxtest.Start(t, "../../redx")
	if !rx.Packaged {
		t.Skip("set RA_REDX_BIN to a release-built RedX 0.4.3+")
	}
	r := newRig(t)
	r.installed["redx"] = true
	req, err := r.m.Begin("redx", "", rx.Base, "", "")
	if err != nil {
		t.Fatal(err)
	}
	r.m.Consent(req.ID, true)
	if _, err := r.m.Continue(context.Background(), req.ID); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(r.opened[len(r.opened)-1])
	q := u.Query()
	link := map[string]string{}
	for k := range q {
		link[k] = q.Get(k)
	}
	code, ok := rx.ConnectApprove(t, link)
	if !ok {
		t.Skipf("redxd %s has no /v1/connect endpoints", rx.Version)
	}
	// Rotten Apple matches the state before anything is sent to RedX
	if _, err := r.m.HandleCallback(context.Background(), "redx", code, "wrong-state", rx.Base, ""); err == nil {
		t.Fatal("a callback with an unknown state was accepted")
	}
	c, err := r.m.HandleCallback(context.Background(), "redx", code, q.Get("state"), rx.Base, "")
	if err != nil {
		t.Fatalf("exchange: %v\n%s", err, rx.Out)
	}
	if c.ConnectionID == "" || c.Workspace != "ra" || c.KeyID == "" {
		t.Fatalf("%+v", c)
	}
	key, _ := r.m.Key("redx")
	if !strings.HasPrefix(key, "rx_live_") || !rx.KeyWorks(t, key, "ra") {
		t.Fatal("the minted key does not work")
	}
	msg, err := r.m.Disconnect("redx")
	if err != nil || !strings.Contains(msg, "was revoked") {
		t.Fatal(msg, err)
	}
	if rx.KeyWorks(t, key, "ra") {
		t.Fatal("the key still works after Disconnect")
	}
}
